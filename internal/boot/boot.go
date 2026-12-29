// Package boot 装配根：config → Secrets/LLM/Store 端口 → 会话 → 主循环的装配与运行
// 全在这一个包里（§8 布局 / M0 验收）。对外只暴露 Run 与 Opts：cmd/ 下的四个
// 入口（aquarius 与三份固定角色产物）只负责 version 注入、角色声明、pluginext 编译期
// 接入口与 Windows 资源；flag 名的契约在本包（bootflags.go）。
// 装配细节一律非导出。
//
// 依赖方向：boot → port/app/adapter/domain 单向。
package boot

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/adapter/acpgate"
	"github.com/Tonyjh07/Aquarius/internal/adapter/characterfs"
	"github.com/Tonyjh07/Aquarius/internal/adapter/confirmjournal"
	"github.com/Tonyjh07/Aquarius/internal/adapter/ctl"
	"github.com/Tonyjh07/Aquarius/internal/adapter/decorate"
	"github.com/Tonyjh07/Aquarius/internal/adapter/diagram"
	"github.com/Tonyjh07/Aquarius/internal/adapter/draftfs"
	"github.com/Tonyjh07/Aquarius/internal/adapter/envhub"
	"github.com/Tonyjh07/Aquarius/internal/adapter/exchange"
	"github.com/Tonyjh07/Aquarius/internal/adapter/ingestclip"
	"github.com/Tonyjh07/Aquarius/internal/adapter/ingestfile"
	"github.com/Tonyjh07/Aquarius/internal/adapter/ingestmic"
	"github.com/Tonyjh07/Aquarius/internal/adapter/inhistory"
	"github.com/Tonyjh07/Aquarius/internal/adapter/jobproc"
	"github.com/Tonyjh07/Aquarius/internal/adapter/memoryfs"
	"github.com/Tonyjh07/Aquarius/internal/adapter/outputfile"
	"github.com/Tonyjh07/Aquarius/internal/adapter/outputtts"
	"github.com/Tonyjh07/Aquarius/internal/adapter/plugingo"
	"github.com/Tonyjh07/Aquarius/internal/adapter/secretbin"
	"github.com/Tonyjh07/Aquarius/internal/adapter/skillfs"
	"github.com/Tonyjh07/Aquarius/internal/adapter/toolrun"
	"github.com/Tonyjh07/Aquarius/internal/adapter/uicommon"
	"github.com/Tonyjh07/Aquarius/internal/adapter/upgrade"
	"github.com/Tonyjh07/Aquarius/internal/app"
	"github.com/Tonyjh07/Aquarius/internal/app/backup"
	appsignal "github.com/Tonyjh07/Aquarius/internal/app/signal"
	"github.com/Tonyjh07/Aquarius/internal/app/task"
	"github.com/Tonyjh07/Aquarius/internal/app/update"
	"github.com/Tonyjh07/Aquarius/internal/boot/logging"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/plugin"
	"github.com/Tonyjh07/Aquarius/internal/plugin/tierone"
	"github.com/Tonyjh07/Aquarius/internal/port"
	v1 "github.com/Tonyjh07/Aquarius/pluginapi"
)

// Opts 装配根的全部输入。Factories 是外部插件的工厂列表（pluginext 编译期接入口经
// main 传入，默认构建为空）。
type Opts struct {
	// Version 构建版本号（-ldflags -X main.version 注入进 main 后传入）。
	Version string
	// Role 构建期固定的角色：固定角色产物传 server / ui / runtime，全量产物留零值。
	// 角色决定 -mode 是否存在，也决定前端形态（服务器不开图形界面）。
	Role Role
	// Args 启动参数（os.Args[1:]）；flag 名的契约在 bootflags.go，cmd/aquarius 不重复解析。
	Args []string
	// Factories 编译进二进制的 Tier-1 插件工厂（全量产物的 pluginext.go 供给）。
	Factories []v1.Factory

	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
}

// version 构建版本号与 extFactories 外部插件工厂：Run 从 Opts 落进来（-ldflags 注入
// main 后传入；pluginext 接入口留在 cmd/aquarius，不随包搬家）。测试直接调 run 时
// 保持 dev 与空表，与原 cmd/aquarius 单包时代的默认值一致。
var (
	version      = "dev"
	extFactories []v1.Factory
	// procRole 本次进程的角色：全量构建从 -mode 取，固定角色构建由 main 传入。
	procRole = RoleFull
)

// Run 装配并启动 Aquarius，返回进程退出码。version/内存策略/崩溃留痕都在这一层收口，
// main 里没有第二个入口。
func Run(opts Opts) int {
	version, extFactories = opts.Version, opts.Factories
	procRole = opts.Role
	// 常驻内存策略：压低 GC 摆动倍数 + 装泄漏保险上限（GOMEMLIMIT / GOGC 显式设置时尊重用户规则）。
	applyMemoryPolicy()
	// 顶层 panic 写入磁盘（D299）：双击启动没有控制台，崩溃不能等于什么都没留下。
	return guard(func() int { return run(opts.Args, opts.Stdin, opts.Stdout, opts.Stderr) }, opts.Stderr, opts.Version)
}

// fatal 启动期致命错误：stderr 报因并返回退出码 1；控制台不可见（GUI 双击启动，
// D108 已隐藏自建控制台、stderr 无处可看）时补系统消息框（D110 修订④——旧格式
// 与配置错误必须清晰可见，不得静默退出）。
func fatal(stderr io.Writer, format string, args ...any) int {
	msg := fmt.Sprintf(format, args...)
	fmt.Fprintln(stderr, msg)
	notifyFatal(msg)
	return 1
}

// abort 启动失败的三处留痕：运行日志、stderr、消息框。
//
// 只给 stderr 是不够的——终端里滚动几屏就没了，双击那侧 stderr 干脆不可达；只弹框也不够，
// 用户点了「确定」以后什么都没留下。日志是唯一事后可查的那份，所以凡是进到装配阶段的
// 致命错误都从这里出去；日志还没开就先排队（noteText 的既有行为）。
func (w *wiring) abort(format string, args ...any) int {
	msg := fmt.Sprintf(format, args...)
	w.noteText(logging.LevelError, logging.Boot, "log.boot.aborted", "log.act.boot_aborted", msg)
	return fatal(w.stderr, "%s", msg)
}

// resolveProfile 解析当前 profile 名（D110①/修订②）：--profile flag > 根 config.json
// 指针，两者仅决定「读哪个 profile」。指针不存在 = 首次运行，写指针指向 default；
// 旧单文件 config 经 parsePointerFile 显式报 ErrLegacyConfig（D95 同规则，不做自动迁移）。
// flag 显式选择视为用户断言：指向不存在的 profile 报因列出可用名，不自动创建、不写回指针。
func resolveProfile(dir, flagName string) (string, error) {
	pointerPath := filepath.Join(dir, "config.json")
	var name string
	data, err := os.ReadFile(pointerPath)
	switch {
	case err == nil:
		var perr error
		if name, perr = parsePointerFile(pointerPath, data); perr != nil {
			return "", perr
		}
	case errors.Is(err, os.ErrNotExist):
		if flagName == "" {
			// 首次运行：写指针指向 default（profile 配置模板随后由 run 的模板分支写入磁盘）。
			if werr := writeConfigFile(pointerPath, []byte(pointerContent(defaultProfileName))); werr != nil {
				return "", fmt.Errorf("%s: %w",
					i18n.Tf("cmd.profile.err.write_pointer", "path", pointerPath), werr)
			}
		}
	default:
		return "", fmt.Errorf("%s: %w",
			i18n.Tf("cmd.profile.err.read_pointer", "path", pointerPath), err)
	}
	if flagName != "" {
		if err := validProfileName(flagName); err != nil {
			return "", err
		}
		name = flagName
		avail := listProfiles(dir)
		if !slices.Contains(avail, name) {
			joined := strings.Join(avail, ", ")
			if joined == "" {
				joined = i18n.T("ui.common.none")
			}
			return "", fmt.Errorf("%s", i18n.Tf("cmd.profile.err.not_found",
				"name", name, "available", joined))
		}
		return name, nil
	}
	if name == "" {
		name = defaultProfileName
	}
	return name, nil
}

// minOutputReserve 硬保底截断为本轮输出预留的最小 token 数（§7.1）。
const minOutputReserve = 1024

// uiFrontend 装配根消费的前端面：repl 与 TUI 同权实现（D33 换壳不换核）。
type uiFrontend interface {
	port.Presenter
	port.Prompter
	port.Confirmer
	port.Asker
	// Say 输出一行会话文本（命令输出、启动提示）。
	Say(text string)
	// Prompt 输入提示（TUI 输入行常驻，等价 no-op）。
	Prompt()
	// SetInterrupt 注入 Ctrl+C 行为（repl = no-op 走 os.Interrupt；TUI = 取消当前 Turn）。
	SetInterrupt(fn func())
	// Wake 空闲唤醒（D167）：后台任务完成等外部生产者敲醒 Next；不是用户输入。
	Wake()
	// Close 前端收尾（TUI 恢复终端；repl no-op）。
	Close() error
}

// run 程序主体（标准流可注入，便于端到端回放测试）。返回进程退出码。
// uiKindDefault ui.kind 键缺失回落（D51：与模板/文档同默认 = gui；显式值原样保留）。
// 独立成函数 = 缺省规则可测，避免测试真开窗。
func uiKindDefault(kind string) string {
	if kind == "" {
		return "gui"
	}
	return kind
}

// hostSurface 界面形态的一句话自述（HOST-1）。由装配根写整句：三种界面「输出长什么样」
// 的答案不同（气泡里的 Markdown / 终端里的 Markdown / 纯文本），这个判断只在这里做得了。
//
// 只说界面与渲染结果，不写渲染库也不写操作系统：Gio 是实现细节，系统名归 `@env.platform`。
// hostRender 本构建实际能渲染什么（HOST-1 的 `@host.render`）：只在图形界面里出像素，
// 命令行与纯文本终端保持源码。写错一句比不写更糟——模型据此决定用图还是用文字。
func hostRender(kind string) []string {
	if kind != "gui" {
		return []string{"Markdown structure renders; math and diagram fences are shown as source text."}
	}
	return []string{
		"Markdown structure blocks, block math (a paragraph that is exactly $$...$$) and inline " +
			"math ($...$ inside a sentence) are typeset.",
		"Mermaid fences are drawn as images for flowchart, sequence, class, er and state syntax; " +
			"other diagram types and unparsable source stay as code blocks with a note saying why.",
	}
}

// hostFacts 给 `@host` 的常驻事实。常驻块与 host_help 的说明页必须同源：两处各拼一份，
// 迟早出现「常驻块说能画图、说明页说不能」这类自相矛盾，而模型两边都读。
func (w *wiring) hostFacts() app.HostFacts {
	return app.HostFacts{
		Surface: hostSurface(w.cfg.UI.Kind),
		Render:  hostRender(w.cfg.UI.Kind),
		DataDir: w.profileDir,
	}
}

func hostSurface(kind string) string {
	switch kind {
	case "gui":
		return "desktop app; replies render as Markdown inside a chat bubble, tool output and file contents as plain text"
	case "tui":
		return "terminal UI; replies render as Markdown, wide tables and long lines wrap"
	default:
		return "plain text terminal; Markdown markers are shown as typed"
	}
}

// uiLangSetting 选出真正生效的 `ui.lang` 写法：`AQUARIUS_UI_LANG` 环境变量 > 配置 > 空
// （空 = auto，D275/§7.8）。环境变量这一层不长在配置里，是因为首跑路径还没有配置文件，
// 而界面语言必须在写模板之前就定下来；便携安装也用 `AQUARIUS_UI_LANG` 临时换语言而不改配置。
func uiLangSetting(env, cfg string) string {
	if v := strings.TrimSpace(env); v != "" {
		return v
	}
	return cfg
}

// logLevelSetting 选出真正生效的日志级别：`-log-level` > `AQUARIUS_LOG_LEVEL` > `ui.log_level`
// （D276/§7.9）。三层都空 = 交给 ParseLevel 取 info。环境变量这一层是给「改配置太慢」的
// 现场用的：级别只在排查时调，改完启动就生效。
func logLevelSetting(flagVal, env, cfg string) string {
	for _, v := range []string{flagVal, env, cfg} {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

// stderrProxy 转发到「此刻的」w.stderr：TUI/GUI 启动后会重绑这个字段（D114 恢复控制台），
// 日志句柄若在装配期抓住旧 writer，之后的行就写去了已废弃的流。
type stderrProxy struct{ w *wiring }

func (p stderrProxy) Write(b []byte) (int, error) { return p.w.stderr.Write(b) }

// stdoutProxy 同 stderrProxy，供日志的终端回显用（D288）：gui 从终端启动时日志写到
// 这一刻的 stdout，D114 恢复控制台重绑后跟着走，不会停在旧句柄上。
type stdoutProxy struct{ w *wiring }

func (p stdoutProxy) Write(b []byte) (int, error) { return p.w.stdout.Write(b) }

// pendingLog 打开日志之前攒下的一条（bootstrap 段：profile 已经知道，级别还没读出来）。
type pendingLog struct {
	level  logging.Level
	ctx    logging.Context
	event  string
	action string
	msg    string // 非空 = 整句已给（不经 event 取词）
	kv     []any
}

// note 记一条运行日志。日志句柄还没开就先排队：bootstrap 读配置那一段已经在报因
// （语音配了却连不上、链比模型窄），而级别要从同一份配置里读——就地打一行只能落 stderr，
// GUI 双击启动等于没留痕。openLog 之后按原顺序补记，级别过滤照着走。
func (w *wiring) note(lv logging.Level, ctx logging.Context, event, action string, kv ...any) {
	w.emit(pendingLog{level: lv, ctx: ctx, event: event, action: action, kv: kv})
}

// noteText 同 note，但整句已由调用方给出（句子本身就是事件的那几处：降级说明、回放失败、
// 明文密钥）。
func (w *wiring) noteText(lv logging.Level, ctx logging.Context, event, action, msg string) {
	w.emit(pendingLog{level: lv, ctx: ctx, event: event, action: action, msg: msg})
}

func (w *wiring) emit(p pendingLog) {
	w.logMu.Lock()
	defer w.logMu.Unlock()
	if w.log == nil {
		w.pendingLog = append(w.pendingLog, p)
		return
	}
	w.log.Write(p.level, p.ctx, p.event, p.action, p.msg, p.kv...)
}

// logFrom 注入给适配器与内核组件的结构化日志出口（`port.Log`，D276）：适配器给级别、
// 上下文与两个 key，这里翻成 logging 的类型再交 note——适配器不许 import 日志包，翻这一下
// 就是那条边界的落点。认不出的级别按 warn：宁可多报一行，也不能把一条错误静默成 info。
func (w *wiring) logFrom(lv port.LogLevel, ctx, event, act string, kv ...any) {
	level := logging.LevelWarn
	switch lv {
	case port.LogDebug:
		level = logging.LevelDebug
	case port.LogInfo:
		level = logging.LevelInfo
	case port.LogWarn:
		level = logging.LevelWarn
	case port.LogError:
		level = logging.LevelError
	}
	w.note(level, logging.Context(ctx), event, act, kv...)
}

// wiring 装配态：run() 的装配段拆为方法后共享的上下文——原闭包捕获变
// 字段。bootstrap 填 profile/配置/权限组；assemble_* 填端口组；host/sess 由后续
// 构造回填（记忆投影与 surfaces 经字段地址读取，等价原闭包对局部变量的捕获）。
type wiring struct {
	stdin  io.Reader
	stdout io.Writer
	stderr io.Writer

	// version 构建版本号与 extFactories 外部插件工厂，都由 Opts 传入（-ldflags 注入与
	// pluginext 接入口留在 cmd/aquarius，不随包搬家）。
	version      string
	extFactories []v1.Factory
	// role 本次进程的角色：服务器与运行端不开图形界面，界面端只做呈现与输入。
	role Role
	// listenAddr / token 服务器角色的监听参数（命令行给；空 = 只用回环缺省端口）。
	listenAddr   string
	token        string
	allowNoToken bool
	connect      string
	devName      string

	// log 运行日志（D276/§7.9）：bootstrap 之后开，全量写入磁盘、warn 以上同时上 stderr。
	// pendingLog 是开日志之前攒下的启动告警，Open 之后按序补记（见 note）。两者由 logMu
	// 保护：启动期后台 goroutine（上限变更的离线会话扫描等）也会经 note 记日志。
	log        *logging.Logger
	pendingLog []pendingLog
	logMu      sync.Mutex

	// bootstrap_profile.go 填充
	dir         string // 数据根 <data>
	profileName string
	profileDir  string
	// backupTargets 校验后的异机备份目标；backupSvc 在日志打开后随 profile 装配启停。
	backupTargets []backup.TargetConfig
	backupSvc     *backup.Service
	// taskSvc 主动任务服务（AUTO）：会话外壳与工具面就绪后启动，停止函数随退出链先于会话。
	taskSvc     *task.Service
	taskBaseCtx context.Context
	// 插件供给面的消费侧容器（D356）：装配期插入既有链路，插件启停换内里。
	llmRoute *llmRoute        // primary 链最内层：按请求模型名路由到插件模型
	ingRoute *ingestRoute     // SessionDeps.Ingestors 尾位：插件摄取器集合
	asrRoute *transcribeRoute // 识别槽位（w.asr 的真身或替身）
	ttsRoute *synthesizeRoute // 合成槽位（w.ttsSynth 的真身或替身）
	// 启停挂载的记账（pluginports_wire.go）：输出器按名、独占面记接管者、挂过面记还原日志。
	pluginOuts          map[string]port.OutputAdapter
	pluginTTSOut        bool   // 播报输出路是接管时现挂的（内置 TTS 没配过）
	secretExtraOwner    string // 密钥兜底档的接管者（独占，第一个赢）
	pluginPortsAttached map[string]bool
	// wipePending 设置窗「删除数据目录」标记（datadiradmin.go）：退出链最后一步消费。
	wipePending atomic.Bool
	sandboxDir  string
	cfgPath     string
	cfg         *fileConfig
	// presetLive 提示词预设的活目录：配置里预设/模块保存后整份换新，所有会话共享同一实例。
	presetLive *livePresets
	// 版本检查（UPDATE）：惰性创建一次，跨「关于页」与启动检查共用同一份缓存。
	updateOnce sync.Once
	updateChk  *update.Checker
	updateSrc  port.ReleaseSource
	updateInst *upgrade.Installer
	primary    *providerConfig
	lvl        *levelHolder // 权限档活值（唯一事实源，D331）
	defLevel   *levelHolder // 部署默认档（CFGSC：新会话的初值，不被会话覆盖）
	// settingsDefault 建会话时物化的那一份（CFGSC）：启动期算好，运行期只有权限档与
	// 无人值守两项会从 holder 现取（设置窗能在跑着的时候改它们）。
	settingsDefault conversation.Settings
	// permCeiling 部署级档位上限（CFGSC/PERM）的活值；"" = 不设上限。运行期可收紧或放开，
	// 会话侧持有镜像原子读；改动统一走 changePermCeiling。
	permCeiling *levelHolder
	// permScanMu / permScanSeq 串行化并合并离线会话上限扫描：只让最近一次上限变更落盘，
	// 旧目标的后台扫描自动跳过，避免连点设置后被过期上限写回。
	permScanMu  sync.Mutex
	permScanSeq atomic.Uint64
	policy      *policyHolder
	unattended  *unattendedHolder
	persist     *cfgWriter
	// decide 模型辅助决策（D290）：bootstrap 归一并校验，装配根按需建客户端。
	// decider 为 nil = 不启用（off、没配全或建不出来），确认链原样透传。
	decide  decideOptions
	decider port.Decider
	// lore 世界书激活规则（§5.17/D294）：bootstrap 校验，装配时交给 Agent。
	lore app.LoreOptions
	// firstRun 本次为该 profile 首次运行（已写模板，D141）；setupTried 装配前向导窗
	// 本进程只尝试一次（向导后仍不完整即报因退出，不循环弹窗）。
	firstRun   bool
	setupTried bool
	// keys 输入栏三键（§5.19 / ui.keys）：bootstrap 解析并校验（撞键/非法键名启动即报），
	// 装配时注入两个前端。repl 不用这组键位——那里一行就是一次发送，没有「生成中途再说话」。
	keys uicommon.KeyBindings
	// lang 本次启动生效的界面语言（D275/§7.8）：bootstrap 定好后写进取词口，这里留一份
	// 只读副本，供启动日志与诊断说话（前端取词直接走 i18n.T，不再传参）。
	lang i18n.Lang
	// startup 启动耗时观测（startup.go）：逐阶段时刻。UI 首帧那条来自界面 goroutine，
	// 所以要带锁——它不是装配期单线程的产物。startupDone 保证总账只打一次：首帧与
	// 无界面的前端各有一条收尾路径。
	startup     startupMarks
	startupDone atomic.Bool

	// 本机密钥库（D151/D161）：secrets 装配根读链（库里没有才查同名环境变量）、
	// secretsBin 库本体（界面明文密钥的写入口）。bootstrap 填（profileDir 一就位就有）。
	secrets    *secretChain
	secretsBin *secretbin.Store

	// assemble 段填充
	store      port.ConversationStore
	sessionDir string      // 会话目录：/doctor 逐个解码（D306；命令行入口只认路径，不装配存储）
	budget     port.Budget // 每日花费预算台账（BUDGET）：所有会话槽共享，随 quota-YYYY-MM-DD.json 续账
	trashDir   string      // 会话回收站目录（D311）：/rmconv 的删除落点，启动时扫 30 天超龄条目
	blobs      port.AttachmentStore
	blobFS     blobFiles // 附件库的磁盘面（列文件 / 人工清理），与 blobs 是同一个实例
	mem        *memoryfs.Store
	merged     *mergedMemory
	jobs       port.JobManager
	jobMgr     *jobproc.Manager // 具体实现：关停时等已结束任务的收尾写完
	jobWatch   *app.JobWatcher
	watcher    *app.Watcher
	// signals 信号总线（BUS）：进程级 Hub，流水与 dead letter 落 <profile>/signals。
	signals *appsignal.Hub
	// 外部代理转交（§5.18/D244）：delegates 是套了收尾观察者装饰器的面（工具与命令共用），
	// delegateMgr 保留具体实现只为关停时终止进程组；delegateAgents 是可用清单快照。
	delegates      port.Delegate
	delegateMgr    *acpgate.Manager
	delegateWatch  *app.DelegateWatcher
	delegateAgents []port.DelegateInfo
	skills         *skillfs.Catalog
	// skillInstall 技能安装面内核（D202；装配根在 skillsadmin.go 适配两套消费方接口）。
	skillInstall *skillfs.Installer
	// characters 角色卡目录（§5.17）：`<profile>/characters`；读侧实现 port.CharacterCatalog，
	// 导入 / 删除实现 app.CharacterAdmin（命令面与设置窗共用同一份）。
	characters *characterfs.Store
	// exchange 会话进出适配器（/export 与 /import，§5.16）：导入侧要往附件库
	// 回填归档里的字节，故与 blobs 同期装配。
	exchange *exchange.Exchange
	runner   *toolrun.Runner
	audit    *decorate.Audit
	// auditTried 开过一次就不再试（也用来避免两处 openAudit 各报一遍同一个错）。
	auditTried bool
	// plugins1 Tier-1 注册表（装配期建，关停时 Close）；启停状态另存 config plugins 段。
	// 外部插件的工厂从 pluginext.go 的 externalFactories 来，本结构不持有。
	plugins1 *tierone.Registry
	// 插件入站面的消费侧视图（PLGIN）与 Host 注入/信号配额；装配期惰性建。
	inboundRoute *inboundRoute
	pluginQuota  *pluginQuota
	// now 入站配额等用的时钟（nil = time.Now；测试可覆盖）。
	now func() time.Time
	// pluginSets 已挂进 Runner 的插件工具源（停用时按名摘除；接口值相等靠这张表）。
	pluginSets map[string]*plugingo.ToolSet
	// cmdTables 动态命令的两个来源合并处：Tier-2 的 MCP prompts 与 Tier-1 插件的
	// CommandProvider。会话的命令表只有整体替换一个写入口，两边必须在这里合流。
	cmdTables *cmdTables
	// memRoute 记忆挂载点的运行期切换（D337）：内置文档记忆与接管插件之间的路由。
	memRoute *memoryRoute
	// inputHist 输入历史的磁盘存储（GUI 与 TUI 共用一份文件）：newUI 时惰性打开。
	inputHist *inhistory.Store
	// drafts 输入草稿的磁盘存储（DRAFT/D397）：newUI 时惰性打开，之后一直用同一个。
	drafts    *draftfs.Store
	client    port.LLM
	ui        uiFrontend
	presenter *outputsPresenter
	// notifier 进程内系统通知口（D415）：仅在 output.notify 开启且前端平台支持时非 nil，
	// 供内置通知输出器与插件 Host.Notify 共用（PLGDX）。
	notifier port.Notifier
	// 控制台（CTL）：事件流水、确认中转与本地 socket 服务端；装入 run 后常驻。
	ctlEvents   *ctl.EventLog
	ctlConfirms *confirmBroker
	ctlServer   *ctl.Server
	// envHub 服务器角色的运行环境注册表与反向调用（SRV4b）；全量端本地模式为 nil。
	envHub *envhub.Hub
	// confirmJournal 待确认标记 sidecar（SRV4b）；打开失败为 nil（不拦启动）。
	confirmJournal *confirmjournal.Journal

	// assembleAudio 填充（D179）：录音/播放恒在，识别与合成按配置现建；mic 是
	// /mic 与界面语音键共用的摄取器。
	recorder port.Recorder
	player   port.AudioPlayer
	asr      port.Transcriber
	ttsSynth port.Synthesizer
	mic      *ingestmic.Ingestor
	ttsOut   *outputtts.Adapter
	fileOut  *outputfile.Adapter

	// buildLLMs / stackDecorators 填充（D382：逐 provider 一套客户端与装饰链）
	providerClients  map[string]port.LLM
	providerCounters map[string]port.TokenCounter
	providerStack    map[string]port.LLM // provider → 它自己的内链（不含降级）
	router           *providerRouter     // 按请求模型名选链（热切链头）
	llmReg           *pluginModels       // 插件模型注册表：所有 provider 共用一份
	fallbackEntries  []decorate.FallbackEntry
	// runModel 运行态模型位置（D382）：`/model provider/model` 与设置窗切换只改这里，
	// cfg.Model 保持启动快照（下次启动才更新）。命令侧写、请求侧读，故用原子指针。
	runModel atomic.Pointer[modelRun]

	toolTimeout time.Duration

	// UI 状态行/分叉条的原子槽（D80/§7.5）：UI 先于 Agent/Session 构造，事件循环
	// goroutine 经原子槽并发读（-race 必须）。
	agentPtr atomic.Pointer[app.Agent]
	sessPtr  atomic.Pointer[app.Session]
	// sessHostPtr 多实例外壳的原子槽：任务观察器/观察器在注入时要按目标会话挑槽，
	// 而那些 goroutine 早于宿主构造（装配顺序），只能惰性现取。
	sessHostPtr atomic.Pointer[sessionHost]
	// sessHost 当前外壳（会话装配之后才有）；启动期的少数几处直接用它。
	sessHost *sessionHost

	// jobPanels 任务面板数据面的原子槽（P4-6）：理由同 sessPtr——UI 构造早于工具装配，
	// 那时 jobproc/acpgate 还没建出来。存的是 jobPanels 值（不可变快照），空槽 = 面板
	// 拿不到数据，按「没有任务」呈现。
	jobPanels atomic.Value

	// 闭包后绑定
	host *plugin.Host
	sess *app.Session

	// D143：工具与 MCP 管理面——内置工具禁用集的运行态持有（启动推导，开关热更）
	// 与快照修订号（host.OnChange + 内置变更递增；设置窗按 Revision 重建行）。
	disabledTools *disabledHolder
	toolsRev      atomic.Int64

	// D161：密钥库管理面快照修订号（设置窗按 Revision 重建条目行；每次写入/删除
	// 递增）。库本体是 secretsBin（本地文件 IO，无进程内缓存）。
	secretsRev atomic.Int64

	// D202/D203：技能管理面快照修订号（安装/卸载/更新/重扫/目录增删都递增）。
	skillsRev atomic.Int64

	// D204：采样参数热生效快照（整链缺省 + 逐模型覆盖）。装配时填一份，设置窗
	// 「保存并应用」后整份换掉——Agent 每轮按当前模型名现取，不必重建。
	sampling atomic.Pointer[samplingTables]
}

// applyRole 把 -mode 落到进程角色（只有全量构建注册了这个键）。返回非零 = 该退出；
// 调用点不再自己写参数校验。
func applyRole(mode string, stderr io.Writer) (int, bool) {
	if mode != "" {
		r, ok := parseMode(mode)
		if !ok {
			fmt.Fprintln(stderr, i18n.Tf("cmd.boot.err.mode_unknown", "mode", strconv.Quote(mode)))
			return 2, true
		}
		procRole = r
	}
	return 0, false
}

// wizardContext 建主循环上下文并跑装配前欢迎向导（D141：配置不完整时先开窗引导，
// 保存后重读配置继续；取消 = 退出 0）。done=true 时 code 是退出码，调用方直接返回。
func (w *wiring) wizardContext(f bootFlags) (context.Context, context.CancelFunc, int, bool) {
	ctx, stop := signal.NotifyContext(context.Background(), stopSignals()...)
	if code, done := w.setupWizard(ctx, f.data, f.profile, f.model, f.baseURL); done {
		stop()
		return ctx, stop, code, true
	}
	return ctx, stop, 0, false
}

// runRemoteUISignal 给界面端接上信号上下文再进入远程界面循环。
func (w *wiring) runRemoteUISignal() int {
	ctx, stop := signal.NotifyContext(context.Background(), stopSignals()...)
	defer stop()
	return w.runRemoteUI(ctx)
}

// preflight 启动前的几件事：解析参数、落角色、跑「打印完就退出」。
// 单独成函数是为了让 run 的体积守住上限，顺序本身是契约（参数错先于版本打印）。
func preflight(args []string, stdout, stderr io.Writer) (f bootFlags, code int, done bool) {
	f, code, done = parseFlags(args, stderr, procRole)
	if done {
		return f, code, true
	}
	if code, done := applyRole(f.mode, stderr); done {
		return f, code, true
	}
	code, done = f.early(stdout, stderr)
	return f, code, done
}

// run 程序主体（标准流可注入，便于端到端回放测试）。返回进程退出码。
func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if code, done := runSubcommand(args, stdin, stdout, stderr); done {
		return code
	}
	f, code, done := preflight(args, stdout, stderr)
	if done {
		return code
	}

	// 双击静默启动（D108/§15.1，D114）：自建控制台即判即脱离（FreeConsole——WT 默认
	// 终端下可见终端随会话销毁关闭）；终端启动（挂载 ≥2）不受影响、日志照常。
	// repl/tui 前端随后恢复控制台并重绑 w.stdin/w.stdout/w.stderr。
	hideSpawnedConsole()

	// 顺序骨架：profile 解析 → 端口装配 → UI → 工具/装饰器 → Agent/插件宿主/Session
	// → 主循环；各段实现见 bootstrap_profile.go / assemble_ports.go / assemble_ui.go。
	w := &wiring{stdin: stdin, stdout: stdout, stderr: stderr,
		version: version, role: procRole, extFactories: extFactories,
		listenAddr: f.listen, token: tokenSetting(f.token), allowNoToken: f.allowNoToken,
		connect: f.connect, devName: f.name}
	// 注册为第一个 defer（后进先出 = 最后跑）：设置窗标记的「退出时删数据目录」
	//（datadiradmin.go）必须等日志句柄、密钥库全部关完才动目录。
	defer w.runPendingWipe()
	w.stage("flags")
	if err := w.bootstrap(f.data, f.profile, f.model, f.baseURL); err != nil {
		if errors.Is(err, errFirstRun) {
			return 0 // 首跑已写模板并打印指引（原契约：生成配置后重跑）
		}
		return w.abort("%v", err)
	}

	// 运行日志（D276/§7.9）：profile 已定、目录已建，从这里起所有运行期事件都写入运行日志。
	// 开不出文件不拦启动——Open 自己降级到 stderr 并记一条 warn。
	w.stage("bootstrap")
	if err := w.openLog(f.logLevel, f.logFmt); err != nil {
		return w.abort("%v", err) // 级别/形态写错是用户能改的错，按启动失败报
	}
	defer w.log.Close()

	// 换文件：旧镜像还没被本进程占住前 rename 能成；换不上就继续用旧版本，不拦启动。
	w.applyPendingUpdate()
	if w.role == RoleUI {
		return w.runRemoteUISignal()
	}
	if w.role == RoleRuntime {
		return w.runRuntimeSignal()
	}
	if w.role == RoleServer {
		w.envHub = envhub.New(envhub.Options{Build: w.version, Log: w.envLogf})
		defer w.envHub.Close()
	}

	// 端口装配：全部经端口契约注入（内置不享特权，D13）。
	w.stage("log")
	ctx, stop, wizCode, wizDone := w.wizardContext(f)
	if wizDone {
		return wizCode
	}
	defer stop()

	w.stage("wizard")
	defer w.startBackupService(ctx)()
	if err := w.assembleStores(ctx); err != nil {
		return w.abort("%v", err)
	}
	w.stage("stores")
	w.assembleAudio(ctx)
	defer w.closeAudio()
	w.stage("audio")
	if err := w.buildLLMs(); err != nil {
		return w.abort("%v", err)
	}
	w.stage("llm")
	// 确认中转要赶在前端启动前就绪：Gio 的活动投影回调在 UI goroutine 里每 200ms
	// 读挂起确认数，不能等前端启动后才第一次赋值（数据竞争）。
	w.ensureCtlRuntime()
	if err := w.newUI(w.stdin, w.stdout); err != nil { // D114：bootstrap 恢复控制台后可能已重绑（脱离→AllocConsole）
		return w.abort("%v", err)
	}
	defer func() {
		// 先停前端事件循环再写收尾换行：TUI 渲染器写同一 stdout，直接 Fprintln 会与
		// 其并发竞争（-race 复现）；走 w.stdout（D114：恢复路径重绑后的控制台流）。
		_ = w.ui.Close()
		fmt.Fprintln(w.stdout)
	}()
	w.stage("ui")
	w.wrapCtlUI()
	w.buildPresenter()
	// 审计要先于确认链就位：决策模型的判定落在同一条 audit.log（D290）。开不出来只降级，
	// 不拦启动——审计是旁路记录，进不去比少记几行严重得多。
	w.stage("presenter")
	// 版本提示（UPDATE）：presenter 就位之后才发得出通知；后台跑，不挡启动。
	w.checkUpdateOnStartup()
	w.openAudit()
	defer w.audit.Close()
	w.openConfirmJournal()
	// 模型辅助决策（D290）：只在模型发起的那条链上，`off` / 没配全时原样透传。
	w.stage("audit")
	w.buildDecider()
	// 逐次确认（§5.11 Confirmer 矩阵）与提问通道（D184）：默认都走前端交互面。
	tc := toolChannelsFor(w.toolUI(), w.unattendedFor, w.wrapDecide)
	w.stage("decide")
	if err := w.assembleTools(ctx, tc.toolConfirmer, tc.toolAsker); err != nil {
		return w.abort("%v", err)
	}
	// 任务管理器在观察者之后关（defer 后进先出）：先停报告，再等收尾写完，之后不再动 jobs 目录（§5.8）。
	defer w.jobMgr.Close()
	// D189：先停任务收尾观察者再关 UI（defer 后进先出）——唤醒不会落到已关闭的前端。
	defer w.jobWatch.Close()
	// D190：观察器同样在 UI 之前停掉（观察器的报告会唤醒前端）。
	defer w.watcher.Close()
	// Tier-1 插件在 UI 之前收尾：Shutdown 里可能还要发通知或改工具面，界面得还在。
	defer w.closeTierOne()
	// §5.18/D262：转交先停收尾观察者（不再注入），退出时再主动终止进程组——ACP 会话
	// 不能恢复（本版不做 session/load），留着只有一个后果：一路失去监督的子代理继续
	// 按自己的判断改文件。
	defer w.delegateMgr.Close()
	defer w.delegateWatch.Close()
	w.stage("tools")
	gen, err := w.stackDecorators(ctx)
	if err != nil {
		return w.abort("%v", err)
	}
	auditedRunner := decorate.AuditTool(w.runner, w.audit)
	ids := systemIDGen{}
	// 人格与工作档位（D37/D144/MODE-1）：整段抽到 persona_setup.go——run 贴着函数行数上限，
	// 而这一段自成一体（运行环境块 + 模块树 + 两个组合器 + 档位校验）。
	ps, err := w.buildPersona()
	if err != nil {
		return w.abort("%v", err)
	}
	// D204：采样参数快照（整链缺省 + 逐模型覆盖）——Agent 每轮按模型名现取。
	w.sampling.Store(w.cfg.Model.samplingTables())
	clockMode, err := w.cfg.clockMode() // D317：词表外启动报错
	if err != nil {
		return w.abort("%v", err)
	}
	contextOff, err := w.cfg.contextOff() // context.disabled：词表外启动报错
	if err != nil {
		return w.abort("%v", err)
	}
	manage, err := w.cfg.contextManage(w.profileDir) // context.manage：词表/阈值双写/提示词读取
	if err != nil {
		return w.abort("%v", err)
	}
	if err := w.prepareSessionSettings(manage); err != nil { // CFGSC：物化那份 + 部署上限
		return w.abort("%v", err)
	}
	w.stage("decorators")
	// 每会话一份 Agent：model / think / 档位 / 上下文预算都是会话态，共用一份
	// `/model` 会串台（多实例的实测结论）。这里只备好「每个会话都一样」的那份配置。
	agentCfg := app.Config{
		Model: w.cfg.Model.Name, Persona: ps.agent, MaxTurns: w.cfg.Limits.MaxTurns,
		CompactThreshold: manage.Threshold, MaxContextTokens: w.maxContextBudget(), // D177：取小
		Manage:          manage,                                                          // context.manage：三态与参数（新键优先，旧阈值退为别名）
		ToolOutputChars: w.cfg.Limits.ToolOutputChars,                                    // tool_first 据此再压一档
		Think:           w.cfg.Model.Think, ReasoningEffort: w.cfg.Model.ReasoningEffort, // D34 初值
		EchoThinking: w.cfg.Model.EchoThinking == nil || *w.cfg.Model.EchoThinking, // D42：键缺失 = 回传
		Caps:         w.cfg.Model.chainCaps(),                                      // D173：降级链取与
		// D307/D309：服务端能力同样取与；端点不认就不发那一项，免得首轮撞 400。
		ServerCaps:   w.cfg.Model.chainServerCaps(),
		TitleEnabled: w.cfg.titleEnabled(),   // D309：标题由模型顺带生成（键缺失 = 开）
		ClockMode:    clockMode,              // D317：装配根显式传（app 零值 = off）
		ModeTier:     ps.modeTier,            // MODE-1：默认工作档位（app 零值 = b）
		ModeForm:     ps.modeForm,            // MODE-1：判据落位（app 零值 = resident）
		ContextOff:   contextOff,             // context.disabled：键缺失 = 全开
		ReadURL:      w.cfg.readURLEnabled(), // D310：本地抓不到正文时改由服务端读
		// §5.17/D247：会话尾部指令（卡的 post_history_instructions）是否随每轮装配发出。
		ApplyPostHistory: w.cfg.applyPostHistory(),
		// §5.17/D294：世界书按关键词激活（缺省开；卡里写了触发词就是想让世界书生效）。
		Lore: w.lore,
		// D204：采样参数走原子快照——整链缺省 + 逐模型覆盖；设置窗保存后换掉整份即热生效。
		Sampling:    w.cfg.Model.Sampling.toSampling(),
		SamplingFor: w.samplingFor,
		// SRV4b：服务器角色常驻环境规则句；全量端本地模式 false，请求零变化。
		EnvRule: w.envHub != nil, SignalTool: w.cfg.signalsEnabled(), // BUS：与工具表同口径
	}

	// 插件宿主（M4，§6.4）：面刷新先备好（host 与 session 互依，经闭包后绑定）。
	w.stage("agent")
	w.newPluginHost(ctx, tc.confirmer)
	// 记忆来源（D372）：必须在会话与插件启动之前定下来——/memory 是否隐藏、内置四工具
	// 是否可见都读它；插件实例稍后由 startTierOne 注册进同一份路由器。
	if err := w.resolveMemorySource(); err != nil {
		return w.abort("%v", err)
	}

	// 服务端文件解析（D315）：purpose 空 = 未接入；词表/区间错启动即报。
	filesUp, filesPurpose, filesTTL, ferr := w.filesUploader2(ctx)
	if ferr != nil {
		return w.abort("%v", ferr)
	}
	// 多实例外壳（MA1）：先立外壳再开第一个会话——「每个会话一份 Agent/Session」由它
	// 统一造，启动这条与后来的 /switch、/new 走同一条路径（少一条路径就少一处不一致）。
	w.sessHost = w.newSessionHost(sessionParts{
		llm: gen, ids: ids, tools: auditedRunner, persona: ps.sess, presets: ps.presets,
		confirmer: tc.confirmer, filesUp: filesUp, filesPurpose: filesPurpose,
		filesTTL: filesTTL, version: w.version, cfg: agentCfg,
	})
	w.sessHostPtr.Store(w.sessHost)
	w.runner.Add(w.sessHost.compactTool())
	if code, done := w.openStartSession(ctx); done {
		return code
	}

	// 插件宿主启动（发现 + 授权 + 连接，软启动：单插件失败只记状态）；
	// 退出时优雅关闭（§6.4 #4）。OnChange 已在 Start 内把工具/动态命令同步到位。
	w.stage("session")
	w.host.Start(ctx)
	defer w.host.Close()
	// 编译进二进制的插件按 config 恢复启停（键缺失 = 启用）。放在工具源与会话都就绪之后：
	// 启用即挂工具源，挂不上就等于启用了却没有工具面。
	w.stage("plugins")
	w.startTierOne(ctx)

	// 启动提示：GUI 做成 logo 悬浮 tips（§15.1，不入转写区、初始即空）；
	// repl/TUI 照常一行。
	if w.cfg.UI.Kind != "gui" {
		w.ui.Say(i18n.T("cmd.boot.banner"))
	}
	w.stage("tier1")
	w.reconcileAndReplay(ctx)
	w.stage("loop")
	return w.finishAndLoop(ctx)
}

// finishAndLoop 启动的最后一段：发启动提示、等首帧、进主循环。抽出来是因为 run() 贴着
// 行数上限，而这四件事自成一段（都在主循环之前，都只跟「什么时候算能用了」有关）。
func (w *wiring) finishAndLoop(ctx context.Context) int {
	// 启动提示：GUI 做成 logo 悬浮 tips（§15.1，不入转写区、初始即空）；
	// repl/TUI 照常一行。
	if w.cfg.UI.Kind != "gui" {
		w.ui.Say(i18n.T("cmd.boot.banner"))
	}
	if w.cfg.UI.Kind != "gui" {
		w.finishStartup() // 没有首帧可等：进主循环前就是「能用了」
	}
	// 最后登记的 defer = 最先收：先停会话（取消在跑的轮次、等 goroutine 退出、落盘热值），
	// 再关插件宿与前端。反过来收，可能在插件已经断开、窗口已经销毁之后还有一轮在跑。
	defer w.sessHost.shutdown()
	// 主动任务服务（AUTO）：会话外壳、工具面与插件宿主都就绪后才启动；停止早于会话收尾
	//（最后注册的 defer 最先执行）。
	w.stage("tasks")
	defer w.startTaskService(ctx)()
	return w.mainLoop(ctx)
}

// reconcileAndReplay 启动期的两笔对账与历史回放。抽出来是因为 run() 贴着行数上限，
// 而这三件事自成一段：都是「上次退出留下的东西，现在补一句事实」，且都在主循环之前。
func (w *wiring) reconcileAndReplay(ctx context.Context) {
	// 启动对账（D262）：上次退出时没来得及收尾的任务，补一条「该任务当时在跑/已结束」的
	// 事实注入；紧接着的历史回放会把这条事实铺出来。台账读即清，补过就不会再报一次。
	if items, jerr := w.jobs.Unfinished(ctx); jerr != nil {
		w.note(logging.LevelWarn, logging.Job, "log.job.ledger_unreadable",
			"log.act.continue", "err", jerr)
	} else if rerr := w.sess.ReportUnfinished(ctx, items); rerr != nil {
		w.note(logging.LevelWarn, logging.Job, "log.job.unfinished_report_failed",
			"log.act.continue", "err", rerr)
	}
	// 转交对账（D269）：上次退出时还在跑的转交，进程早被终止，报告也不会自己回来——
	// 补一条事实注入（同时给用户一行提示，否则模型忽然知道某件活的存在、用户却不知道）。
	if w.delegateMgr != nil {
		if items, derr := w.delegateMgr.Unfinished(ctx); derr != nil {
			w.note(logging.LevelWarn, logging.Delegate, "log.delegate.ledger_unreadable",
				"log.act.continue", "err", derr)
		} else if len(items) > 0 {
			if rerr := w.sess.ReportUnfinishedDelegates(ctx, items); rerr != nil {
				w.note(logging.LevelWarn, logging.Delegate, "log.delegate.unfinished_report_failed",
					"log.act.continue", "err", rerr)
			}
			w.ui.Say(i18n.Tf("cmd.boot.interrupted_delegates", "n", len(items)))
		}
	}
	// 启动历史回放（D40/§7.4）：恢复的会话把水位→Head 的可见历史重放进转写区，
	// 让用户知道当前是哪个会话、此前聊了什么（新建会话无历史，no-op）。
	if _, rerr := w.sess.ReplayHistory(ctx); rerr != nil {
		// 这句话已经由 app 侧包好（`err.replay_history` 前缀），整句交给日志，不再套一层。
		w.noteText(logging.LevelWarn, logging.Session, "log.session.replay_failed",
			"log.act.continue", rerr.Error())
	}
	// replay 停止键中断后立刻要发的那句引导（D274）：有这句引导就不等用户再敲一遍。
}

// sessionDeps Session 的装配参数（§7.3）：字面量收进来一处——run() 已在长度上限，
// 新字段（如 D315 的 files 三件）在这里加，别再拉长 run。
// newSessionAgent 造一份会话级 Agent。每会话一份是硬要求：model / think / 档位 /
// 上下文预算都挂在 Agent 上，共享一份就是「A 切了模型，B 也跟着变」。
func (w *wiring) newSessionAgent(p sessionParts, ui port.Presenter) (*app.Agent, error) {
	return app.New(app.Deps{
		LLM: p.llm, UI: ui, IDs: p.ids, Clock: systemClock{},
		Tools: p.tools, Memory: w.memRoute, Blobs: w.blobs,
		Characters: w.characters, // D294：世界书条目按会话绑的 slug 现取
		Budget:     w.budget,     // BUDGET：每日预算闸门与台账（多会话共享）
		Inbound:    w.inbound(),  // PLGIN：插件 prompt 贡献与尾注
	}, p.cfg)
}

// sessionDeps Session 的装配参数（§7.3）：字面量收进来一处——run() 已在长度上限，
// 新字段（如 D315 的 files 三件）在这里加，别再拉长 run。
//
// ui 逐实例传：事件盖 ID 的那层每会话一份（共用一份只能盖焦点会话的 ID，后台会话的
// 增量会被认成别人的）。
func (w *wiring) sessionDeps(agent *app.Agent, ui port.Presenter, p sessionParts) app.SessionDeps {
	return app.SessionDeps{
		Store:       w.store,
		Agent:       agent,
		IDs:         p.ids,
		Clock:       systemClock{},
		Persona:     p.persona,
		Presets:     p.presets,
		Level:       w.lvl.Get, // 部署默认档：只在会话还没裁决过自己的档位时兜底（D331）
		SandboxPath: w.sandboxDir,
		Perms:       permSettings{w: w},
		Confirmer:   p.confirmer,
		Jobs:        w.jobs,
		Delegate:    w.delegates,
		Watches:     w.watcher,
		Skills:      w.skills,
		SkillAdmin:  skillsAdminApp{w: w},
		WatchCancel: watchCancel{w: w},
		Log:         w.logFrom,
		Ingestors:   []port.Ingestor{ingestfile.New(w.blobs), ingestclip.New(w.blobs), w.mic, w.pluginIngest()}, // 尾位 = 插件摄取器集合（内置优先，D356）
		UI:          ui,
		Wake:        w.uiWake,
		Memories:    memoryOpener{w: w},
		MemoryState: w.memoryState, // D372：/context 头部与 /memory 无参读的来源状态
		Plugins: pluginAdminAll{
			mcp: hostAdmin{h: w.host, auditPath: filepath.Join(w.profileDir, "audit.log")},
			t1:  tierOneAdmin{w: w},
		},
		Backup:           backupAdmin{w: w},
		Tasks:            taskAdminProxy{w: w},
		Models:           modelCatalog{w: w},
		DefaultSettings:  w.defaultSettings,  // CFGSC：建会话时物化的那一份（现取，权限档会变）
		PermCeiling:      w.permCeilingNow(), // 部署上限：会话档位压在这条线以下（PERM 起可热更）
		Audit:            sessionAudit{w: w}, // kind=session：会话级设置改动的留痕
		Actor:            auditActor,
		Client:           auditClient(w),
		ModelOwners:      modelOwnersOf(w.cfg.Model), // USAGEUI：模型 → provider 的离线映射
		ModelSwitch:      modelCatalog{w: w},
		Exporter:         w.exchange,
		Importer:         w.exchange,
		ExportsDir:       filepath.Join(w.profileDir, "exports"),
		ImportSourcesDir: filepath.Join(w.profileDir, "import-sources"),
		TrashDir:         w.trashDir,
		AuditPath:        filepath.Join(w.profileDir, "audit.log"),
		Version:          p.version,
		Doctor:           healthProbe{w: w},
		// 图错回写（MERMAID-2）：体检器只在需要时才解析，不占启动时间。
		DiagramLint:      diagram.NewLinter(),
		DiagramRepairOff: w.cfg.UI.Diagram.Repair == "off",
		Characters:       w.characters,
		CharacterAdmin:   w.characters,
		CharacterOpts:    w.cfg.characterOptions(),
		Blobs:            w.blobs,          // D315：上传时按引用取原文
		Files:            p.filesUp,        // nil = 未接入，文档只走本地解析
		FilesPurpose:     p.filesPurpose,   // 空 = 不上传
		FilesTTL:         p.filesTTL,       // 0 = 服务端不过期
		EnvDirectory:     w.envDirectory(), // SRV4b：服务器角色启用；本地模式 nil
		EnvAudit:         envBindAudit{w: w},
		ConfirmJournal:   w.confirmJournal,
		Signals:          w.signals,
		SignalTopics:     w.cfg.signalTopics(),
		SignalAuto:       w.cfg.signalAuto(),
		SignalLog:        w.signals,
		Inbound:          w.inbound(), // PLGIN：input 改写链
		InputAudit:       w.audit,     // PLGIN：改写审计（只记长度）
	}
}

// defaultSettings 见 sessionsettings.go——放在这里只是把「装配根给内核什么」收在一处。

// auditClient 留痕里的「从哪个端改的」（gui / tui / repl）。
func auditClient(w *wiring) string {
	if w.cfg == nil {
		return ""
	}
	return w.cfg.UI.Kind
}

// uiSerial 输入与确认是否共用一路。
//
// 行式与 TUI：确认（`[y/N]`）读的是与输入同一条流/同一个通道，所以主循环在一轮跑着
// 的时候不能去读下一行——否则用户的 "y" 会被当成一条新消息。GUI 的确认是弹层，回答
// 不从输入通道来，因此可以在生成中继续取输入（多实例切焦点靠的就是这一点）。
func (w *wiring) uiSerial() bool {
	// 服务器角色的确认与输入走两条 HTTP 路（确认不是「输入流里的一行」），生成期间
	// 照常可以取输入——与 GUI 同一种结构。
	if w.role == RoleServer {
		return false
	}
	return w.cfg != nil && uiKindDefault(w.cfg.UI.Kind) != "gui"
}

// mainLoop 是 run() 的主输入循环。抽出来只搬循环本身：装配期登记的 defer 全部留在
// run() 里，退出时的后进先出顺序（先停前端、再收后台观察者）才不会被打乱。
//
// 循环里不再有「跑一轮」：那一轮在会话执行槽自己的 goroutine 里跑（多实例），这里只
// 负责取输入、分派、等退出。输入取用与轮次解耦之后，「A 正在跑，用户切到 B」才可能。
func (w *wiring) mainLoop(ctx context.Context) int {
	// 输入这一侧单独一个可取消的 ctx：/quit 可能发生在主循环正阻塞等输入的时候，
	// 置标志它看不见，得把等待打断（轮次用的是外层 ctx，不受这里影响）。
	loopCtx, stopWaiting := context.WithCancel(ctx)
	defer stopWaiting()
	w.sessHost.armQuit(stopWaiting)
	w.startCtlServer()
	defer w.closeCtlServer()
	serial := w.uiSerial()
	for {
		if serial {
			// 行式前端（repl / TUI）的确认回答与普通输入共用一路：这一轮没跑完就去读
			// 下一行，会把确认的 y 当成一条用户消息吃掉（工具因此被判成拒绝）。提示符
			// 也一样等这一轮写完再打——打在一句话中间，读起来就是「> 回答」。
			w.sessHost.waitIdle(loopCtx)
		}
		w.ui.Prompt()
		in, err := w.ui.Next(loopCtx)
		if err != nil {
			if w.sessHost.quitting() {
				return 0
			}
			if errors.Is(err, io.EOF) || errors.Is(err, context.Canceled) {
				// 输入没有了，但排着队的活还要干完（一轮回答可能正跑着）：等它们收尾，
				// 否则最后一句问了也白问。外部取消（Ctrl+C / 信号）时不等。
				w.sessHost.waitIdle(ctx)
				return 0 // 收尾换行由 ui.Close 后的 defer 统一处理
			}
			w.note(logging.LevelError, logging.UI, "log.ui.input_failed",
				"log.act.exit", "err", err)
			return 1
		}
		if err := w.sessHost.route(ctx, in); err != nil {
			_ = w.ui.Emit(ctx, port.ErrorEvent{Err: err})
		}
	}
}
