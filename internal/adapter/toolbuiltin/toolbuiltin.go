// Package toolbuiltin 实现 §4.3 的内置工具（memory_* / file_* / think），
// 全部经 port.Tool 契约接入（D13 内置不享特权）：权限判定、确认、超时与结果裁剪
// 由 ToolRunner 统一执行（D25），本包只做"参数解析 + 干活 + 申报文件目标"。
//
// 会话作用域：memory_* 按文档名寻址，但只允许操作全局与**当前会话**两份记忆
// （§4.4）——当前会话 ID 经 port.SessionIDFrom 从工具执行上下文取。
package toolbuiltin

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/common/modeltext"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// PathOf 文档名 → 磁盘路径（memory_write 申报 FileTarget 用）。
// 由装配根注入（与 memoryfs 同源，D23 布局单一事实源）；nil 或未命中 = 不申报。
type PathOf func(name string) (string, bool)

// Deps 内置工具的装配依赖（全部来自端口，内置不享特权，D13）。
type Deps struct {
	Memory port.MemoryStore // 记忆存储；nil = memory_* 报未配置
	PathOf PathOf           // 记忆文档名 → 磁盘路径（FileTarget 申报）
	// Jobs 任务端口（job_*）
	Jobs port.JobManager
	// ToolTimeout limits.tool_timeout_sec：Runner 对非交互类工具的缺省超时，也是
	// job_run 这类自己管理等待的工具的默认等待上限（TASK：等待上限语义）。
	ToolTimeout time.Duration
	// AutoBackground tasks.auto_background：nil = 开。关 = job_run 等待到点终止任务。
	AutoBackground *bool
	// OnJobCall 前台 job_run / job_wait 绑定到任务时的通知（界面把聊天工具卡关联到任务）；
	// nil = 不通知（无界面/测试）。
	OnJobCall func(tool.CallID, port.Job)
	// OnJobWait 等待开始/结束通知（TASK）：waiting=true 表示这次调用正阻塞在任务上
	// （带会话 ID 与任务快照），false 表示等待结束（只看调用 ID 与任务 ID）。
	// 界面据此在输入栏上方铺等待条；nil = 不通知。
	OnJobWait func(session conversation.ID, callID tool.CallID, j port.Job, waiting bool)
	// Secrets 模型侧的密钥读写面（SEC-3）：命令里的 @@secret:NAME@@ 与 env 的
	// secret:NAME 都经它取值。nil = 引用一律报「用不了」，工具本身照常可用。
	Secrets port.ModelSecrets
	// SecretAdmin 模型侧的密钥写面（SEC-7）：secret_put / secret_forget 的唯一入口。
	// nil = 这两个工具明确报「本构建未提供」，secret_list 仍按 Secrets 列出名字。
	SecretAdmin port.SecretAdmin
	// SecretAudit 密钥操作审计（SEC-7）：每次写入/删除记一行 kind=secret（只有名字）。
	// nil = 不记（审计没开出来时装配层留的就是 nil）。
	SecretAudit port.SecretAudit
	Sandbox     string               // 特权沙盒目录（相对路径报错时给可行动的替代提示）
	Blobs       port.AttachmentStore // 附件库：file_read 读图片时写入磁盘（nil = 图片不可用）
	Vision      bool                 // 当前模型是否接受图片输入（D169/D173：装配根按整链 caps 取与；false 必须明确报因）
	// Computer 桌面操作（§5.24）：nil 或能力协商报不可读/不可动作（开关关、平台没实现、没有交互桌面）
	// 时对应工具**不注册**——不给必然失败的入口。
	//
	// 装配层给它套过桌面串行槽（internal/adapter/computerqueue），工具不必知道队列存在。
	Computer port.Computer
	Asker    port.Asker        // 提问通道（D184；nil = ask_user 明确报「本构建未提供」）
	Watches  port.WatchManager // 观察器（D190）：watch_* 工具；nil = 明确报「本构建未提供」。
	// WebSearch / WebFetch 联网能力（D197）：nil = 未配置提供商，对应工具明确报因。
	WebSearch port.WebSearch
	WebFetch  port.WebFetch
	// WebCount / WebMaxChars 联网工具的缺省预算（0 = 内置缺省）。
	WebCount    int
	WebMaxChars int
	// Skills 技能目录（D201）：nil = skill 工具明确报「本构建未提供」。
	Skills port.SkillCatalog
	// Delegates 外部代理转交（§5.18/D244）。nil 或清单为空时 delegate* 三个工具**不注册**：
	// 零可用代理时工具面里不该出现一个必然失败的入口（§5.18 第 8 步）。
	Delegates port.Delegate
	// DelegateAgents 可用代理的装配期快照（工具描述里列出；PATH 不随运行变）。
	DelegateAgents []port.DelegateInfo
	// SignalHistory 信号流水查询（BUS）：nil = 不声明 signal_history（未启用 signals 配置）。
	SignalHistory port.SignalHistory
	// Host 宿主说明的事实来源（HOST-2）。DataDir 为空 = 本构建没有可说的，host_help 不注册
	// （与 delegate 同规则：不给必然失败的入口）。
	Host HostFacts
}

// IsEnvTool 判断内置工具是否属于「运行环境工具」（SRV4b）：碰执行这台机器资源的一类。
// 文件、后台任务（job_run/wait/list/logs/kill 共享同一台机器上的 job 注册表）与桌面操作
// 随运行端走；内核工具（记忆、思考、联网、技能、秘密、提问、观察器、宿主说明、委派）留
// 服务器。全量端本地装配不经过这里，工具面保持不变。
func IsEnvTool(name string) bool {
	switch name {
	case "file_read", "file_list", "file_search", "file_grep",
		"file_edit", "file_write", "file_delete",
		"job_run", "job_wait", "job_list", "job_logs", "job_kill",
		"computer_read", "computer_act":
		return true
	}
	return false
}

// New 返回全部内置工具实例（main 装配进 ToolRunner；实例无状态）。
// 缺依赖时对应工具执行会明确报"本构建未提供该能力"，而不是 panic。
func New(d Deps) []port.Tool {
	return allTools(d)
}

// allTools 内置工具清单（装配序 = Spec 注册序 = Names 序；D143 词表对照的
// 单一事实源——New 与 Names/DisplayName 不得各自维护一份）。
func allTools(d Deps) []port.Tool {
	base := []port.Tool{
		&memoryList{mem: d.Memory},
		&memoryRead{mem: d.Memory},
		&memorySearch{mem: d.Memory},
		&memoryWrite{mem: d.Memory, pathOf: d.PathOf},
		&fileRead{sandbox: d.Sandbox, blobs: d.Blobs, vision: d.Vision},
		&fileList{sandbox: d.Sandbox},
		&fileSearch{sandbox: d.Sandbox},
		&fileGrep{sandbox: d.Sandbox},
		&fileEdit{sandbox: d.Sandbox},
		&fileWrite{sandbox: d.Sandbox},
		&fileDelete{sandbox: d.Sandbox},
		&thinkTool{},
		&sleepTool{},
		&jobRun{jobs: d.Jobs, secrets: d.Secrets, waitLimit: d.ToolTimeout,
			autoBackground: d.AutoBackground, onCall: d.OnJobCall, onWait: d.OnJobWait},
		&secretPut{admin: d.SecretAdmin, audit: d.SecretAudit},
		&secretForget{admin: d.SecretAdmin, audit: d.SecretAudit},
		&secretList{secrets: d.Secrets},
		&jobWait{jobs: d.Jobs, onCall: d.OnJobCall, onWait: d.OnJobWait},
		&jobList{jobs: d.Jobs},
		&jobLogs{jobs: d.Jobs},
		&jobKill{jobs: d.Jobs},
		&watchStart{watches: d.Watches},
		&watchList{watches: d.Watches},
		&watchStop{watches: d.Watches},
		&askUser{asker: d.Asker},
		&webSearchTool{search: d.WebSearch, count: d.WebCount},
		&webFetchTool{fetch: d.WebFetch, maxChars: d.WebMaxChars},
		&skillTool{skills: d.Skills},
	}
	base = append(base, computerTools(d)...)
	if d.SignalHistory != nil {
		// signal_history 只在启用信号配置时声明：默认用户的工具表不进项。
		base = append(base, &signalHistoryTool{hist: d.SignalHistory})
	}
	return append(append(base, hostTools(d)...), delegateTools(d)...)
}

// computerTools 桌面操作（§5.24）：读（Safe）与写（Confirm）分两个工具。
//
// 按能力协商裁剪：可读（有交互桌面且能读树或截图）注册 computer_read；可动作（有交互桌面且
// 能读树发动作）注册 computer_act。!vision 与 Blobs==nil 不挡注册，执行截图时再明确报因。
func computerTools(d Deps) []port.Tool {
	if d.Computer == nil {
		return nil
	}
	caps := d.Computer.Capabilities()
	var tools []port.Tool
	if caps.Readable() {
		tools = append(tools, &computerRead{computer: d.Computer, blobs: d.Blobs, vision: d.Vision, caps: caps})
	}
	if caps.Actable() {
		tools = append(tools, &computerAct{computer: d.Computer})
	}
	return tools
}

// computerNames 桌面操作工具名：管理页恒可见，不可用时模型面不出现。
var computerNames = []string{"computer_read", "computer_act"}

// hostTools host_help（HOST-2）：没有数据目录就没有可说的，连入口都不出现。
func hostTools(d Deps) []port.Tool {
	if strings.TrimSpace(d.Host.DataDir) == "" {
		return nil
	}
	return []port.Tool{&hostHelp{d: d.Host}}
}

// delegateTools delegate* 工具集（零可用代理时为空：连入口都不出现）。
func delegateTools(d Deps) []port.Tool {
	if d.Delegates == nil || len(d.DelegateAgents) == 0 {
		return nil
	}
	return []port.Tool{
		&delegateTool{jobs: d.Delegates, list: d.DelegateAgents},
		&delegateWait{jobs: d.Delegates},
		&delegateKill{jobs: d.Delegates},
	}
}

// delegateNames delegate* 工具名（清单里恒有，注册时才出现——见 delegateTools）。
//
// 这两件事必须分开：**能不能用**取决于是否配了外部代理，**在不在清单里**是管理面的
// 事实。合成一份的话，零代理的机器上工具页看不到这三行，也就永远停不掉这三个工具；而真配了
// 代理之后，用户更没有地方把其中某一个关掉（只能改 config 的 tools.disabled 手写）。
var delegateNames = []string{"delegate", "delegate_wait", "delegate_kill"}

// hostNames 恒注册的内置工具里，Host 依赖缺失时不注册的那一个（HOST-2）。
//
// 与 delegateNames 同构：管理页要能看见并停用它，模型面则在没有事实可讲时不出现。
var hostNames = []string{"host_help"}

// Names 内置工具名清单（装配序；D143 工具管理页清单的事实源）。
//
// 尾部 host_help 与三个 delegate* 恒在名单里，但不一定在工具表里（没有数据目录/零可用代理
// 时不注册）：管理页要能看见并停用它们，模型面则不该出现一个必然失败的入口。桌面操作同此
// （computerNames，开关关或平台没实现时不注册）。测试锁定「前段 = New(Deps{}) 的名、其后 =
// computerNames、hostNames、末三个 = delegateNames」。
func Names() []string {
	all := allTools(Deps{})
	out := make([]string, 0, len(all)+len(computerNames)+len(hostNames)+len(delegateNames))
	for _, t := range all {
		out = append(out, t.Spec().Name)
	}
	out = append(out, computerNames...)
	out = append(out, hostNames...)
	return append(out, delegateNames...)
}

// displayNameKeys 内置工具词表（D143 工具管理页展示；仅界面文案，非契约）。
//
// 词表里存 key 而不是句子：语言在 main 才定，包级字面量会在 init 期就钉死在本机
// locale（§7.1 的同一类毛病）。取词放在 DisplayName 里按调用时的语言来。
var displayNameKeys = map[string]string{
	"memory_list":   "tool.label.memory_list",
	"memory_read":   "tool.label.memory_read",
	"memory_search": "tool.label.memory_search",
	"memory_write":  "tool.label.memory_write",
	"file_read":     "tool.label.file_read",
	"file_list":     "tool.label.file_list",
	"file_search":   "tool.label.file_search",
	"file_grep":     "tool.label.file_grep",
	"file_edit":     "tool.label.file_edit",
	"file_write":    "tool.label.file_write",
	"file_delete":   "tool.label.file_delete",
	"think":         "tool.label.think",
	"sleep":         "tool.label.sleep",
	"secret_put":    "tool.label.secret_put",
	"secret_forget": "tool.label.secret_forget",
	"secret_list":   "tool.label.secret_list",
	"job_run":       "tool.label.job_run",
	"job_wait":      "tool.label.job_wait",
	"job_list":      "tool.label.job_list",
	"job_logs":      "tool.label.job_logs",
	"job_kill":      "tool.label.job_kill",
	"computer_read": "tool.label.computer_read",
	"computer_act":  "tool.label.computer_act",
	"watch_start":   "tool.label.watch_start",
	"watch_list":    "tool.label.watch_list",
	"watch_stop":    "tool.label.watch_stop",
	"ask_user":      "tool.label.ask_user",
	"web_search":    "tool.label.web_search",
	"web_fetch":     "tool.label.web_fetch",
	"skill":         "tool.label.skill",
	"host_help":     "tool.label.host_help",
	"delegate":      "tool.label.delegate",
	"delegate_wait": "tool.label.delegate_wait",
	"delegate_kill": "tool.label.delegate_kill",
}

// DisplayName 内置工具词表查询（未收录 = 原名字面）。
func DisplayName(name string) string {
	if k, ok := displayNameKeys[name]; ok {
		return i18n.T(k)
	}
	return name
}

// requireJobs 任务类工具的管理器校验（未装配时明确报错，不 panic）。
// 泛型是为了让每个工具用自己的窄接口做校验（§2.2）：返回类型跟着入参走，
// 于是 job_list 拿到的仍是 port.JobReader，不因为过了一次校验就多出一张方法表。
func requireJobs[T any](jobs T, name string) (T, error) {
	if any(jobs) == nil {
		var zero T
		return zero, fmt.Errorf("%s: task tools are not available in this build", name)
	}
	return jobs, nil
}

// decodeArgs 解析工具调用的 JSON 参数；空参数按空对象。
func decodeArgs(call tool.Call, v any) error {
	if len(call.Args) == 0 {
		return nil
	}
	if err := json.Unmarshal(call.Args, v); err != nil {
		return fmt.Errorf("arguments are not a valid JSON object: %w", err)
	}
	return nil
}

// requireSessionDoc 校验记忆文档名只指向全局或当前会话（§4.4），返回规范后的名字。
func requireSessionDoc(ctx context.Context, name string) (string, error) {
	if name == port.GlobalMemoryDoc {
		return name, nil
	}
	sid, ok := port.SessionIDFrom(ctx)
	if !ok {
		return "", fmt.Errorf("no session context; only the global memory %s is accessible", port.GlobalMemoryDoc)
	}
	if name == port.SessionMemoryDoc(sid) {
		return name, nil
	}
	return "", fmt.Errorf("memory_* can only access the global memory %s and the current session's memory %s",
		port.GlobalMemoryDoc, port.SessionMemoryDoc(sid))
}

// allowedDocNames 全局 + 当前会话两个名字的白名单。
func allowedDocNames(ctx context.Context) map[string]bool {
	m := map[string]bool{port.GlobalMemoryDoc: true}
	if sid, ok := port.SessionIDFrom(ctx); ok {
		m[port.SessionMemoryDoc(sid)] = true
	}
	return m
}

// okResult 构造成功结果。
func okResult(out string) tool.Result { return tool.Result{OK: true, Output: out} }

// 空态三档（D171）：模型靠工具名就能区分语义，不需要「no hits / no matches /
// no memory documents yet」这类同义分叉。
const (
	// emptyEntries 列举类工具没有条目（目录为空、没有记忆文档、没有后台任务）。
	emptyEntries = modeltext.ToolEmptyEntries
	// emptyMatches 检索类工具没有命中（文件名搜索、记忆关键词检索）。
	emptyMatches = modeltext.ToolEmptyMatches
)

// 声明 port 接口实现（编译期护栏）。
var (
	_ port.Tool        = (*memoryList)(nil)
	_ port.Tool        = (*memoryRead)(nil)
	_ port.Tool        = (*memorySearch)(nil)
	_ port.Tool        = (*memoryWrite)(nil)
	_ port.FileTarget  = (*memoryWrite)(nil)
	_ port.Tool        = (*fileRead)(nil)
	_ port.FileTarget  = (*fileRead)(nil)
	_ port.Tool        = (*fileList)(nil)
	_ port.FileTarget  = (*fileList)(nil)
	_ port.Tool        = (*fileSearch)(nil)
	_ port.FileTarget  = (*fileSearch)(nil)
	_ port.Tool        = (*fileEdit)(nil)
	_ port.FileTarget  = (*fileEdit)(nil)
	_ port.Tool        = (*fileWrite)(nil)
	_ port.FileTarget  = (*fileWrite)(nil)
	_ port.Tool        = (*fileDelete)(nil)
	_ port.FileTarget  = (*fileDelete)(nil)
	_ port.Tool        = (*thinkTool)(nil)
	_ port.Tool        = (*sleepTool)(nil)
	_ port.Tool        = (*jobRun)(nil)
	_ port.Interactive = (*jobRun)(nil)
	_ port.Tool        = (*jobWait)(nil)
	_ port.Interactive = (*jobWait)(nil)
	_ port.Tool        = (*jobList)(nil)
	_ port.Tool        = (*jobLogs)(nil)
	_ port.Tool        = (*jobKill)(nil)
	_ port.Tool        = (*askUser)(nil)
	_ port.Interactive = (*askUser)(nil)
	_ port.Tool        = (*webSearchTool)(nil)
	_ port.Tool        = (*webFetchTool)(nil)
	_ port.Tool        = (*skillTool)(nil)
)

// 解析辅助（Target 申报共用）：取 path 参数并规约为绝对路径。
// sandbox 仅供绝对路径校验失败时构造提示（Target 层丢弃错误，Execute 层原样上抛）。
func targetPath(call tool.Call, sandbox string) (string, bool) {
	var a struct {
		Path string `json:"path"`
	}
	if err := decodeArgs(call, &a); err != nil {
		return "", false
	}
	p, err := requireAbs(sandbox, a.Path)
	if err != nil {
		return "", false
	}
	return p, true
}
