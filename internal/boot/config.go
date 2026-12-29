package boot

// config 的结构面：fileConfig 的字段与这些字段直接调用的转换（人格组合、角色卡开关、备份
// 代数），加上权限、界面、限额三个小节。`secret:` 引用解析与外部服务端点解析也在这
// ——两处都被模型、语音、联网共用，跟着其中一家走会读成那一家专用。
//
// 其余四面各在自己的文件：文件的读写与档案在 config_io.go、model 段在 config_model.go、
// audio 与 web 各一个。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/adapter/starlarkrun"
	"github.com/Tonyjh07/Aquarius/internal/app"
	"github.com/Tonyjh07/Aquarius/internal/app/task"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/toolsearch"
	"github.com/Tonyjh07/Aquarius/internal/plugin"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// fileConfig config.json 中当前里程碑消费的部分。
// §8 的其余键（input 等）同样写入模板但由对应里程碑启用，
// encoding/json 对未知键宽容。
type fileConfig struct {
	Model        modelConfig       `json:"model"`
	UI           uiConfig          `json:"ui"`
	SystemPrompt string            `json:"system_prompt"` // 人格兜底单串：空 = 内置默认（D20；D144 起由 prompts 段优先组合）
	Prompts      promptsConfig     `json:"prompts"`       // 人格模块化（D144）：模块库 + 有序组合 + 兜底模块
	Permissions  permissionsConfig `json:"permissions"`
	Output       outputConfig      `json:"output"`
	Input        inputConfig       `json:"input"` // 录音语种提示（D179）
	Audio        audioConfig       `json:"audio"` // 语音识别与合成（D179）
	Web          webConfig         `json:"web"`   // 联网搜索与抓取（D197）
	Limits       limitsConfig      `json:"limits"`
	// Budget 每日花费预算（BUDGET）：全局/会话日上限、预算币种与软线；0 = 不设。
	Budget budgetConfig `json:"budget"`
	// Tasks 任务行为开关（TASK）：notify 控制后台完成注入，auto_background 控制等待到点是否
	// 自动转后台；键缺失都按开处理（与既有行为一致）。
	Tasks tasksConfig `json:"tasks"`
	// Tools 工具面（D143）：内置工具禁用清单（热生效）。
	Tools toolsConfig `json:"tools"`
	// Skills 技能目录（D201）：额外技能根（绝对路径、按声明序，先命中者胜）。
	Skills skillsConfig `json:"skills"`
	// Characters 角色卡投影开关（§5.17/D247）：只影响**之后新建**的角色会话；已开始的会话
	// 人格与尾部指令已快照/写入磁盘（`apply_post_history` 例外，该键决定发不发，立即生效）。
	Characters charactersConfig `json:"characters"`
	// Backup 备份轮转（D254）：会话树写盘前保留的 .bak 代数，用户可自定义。
	Backup backupConfig `json:"backup"`
	// Clock Agent 时间感知（D317）：mode 三档，键缺失 = live。
	Clock clockConfig `json:"clock"`
	// Context 上下文注入的开关与管理策略（2026-12-03）：`disabled` 收 `note` /
	// `date_note`，`manage` 选 none / truncate / compact。开关只作用于之后新加进来的
	// 内容，已入树的节点不回溯清理。
	Context contextConfig `json:"context"`
	// Signals 信号总线与主动性（BUS/AUTO）：显式订阅、模式与配额/预算形状；缺块 = 只有自动订阅。
	Signals signalsConfig `json:"signals"`
	// Memory 记忆注入的来源（D372）：`source` 取 off / builtin / plugin:<名>，
	// 键缺失且恰好一个记忆插件已启用时视为选中它（升级前后行为一致）。
	Memory memoryConfig `json:"memory"`
	// Files 文档交给服务端解析（D315）：DeepSeek Files API 的 purpose 档与服务端保留时长。
	Files filesConfig `json:"files"`
	// Delegate 外部代理转交（§5.18/D244）：agents 是唯一事实源（不内置预设）。
	Delegate delegateConfig `json:"delegate"`
	// Decide 模型辅助决策（D290）：实验性，模板不生成这一段。
	Decide decideConfig `json:"decide"`
	// Title 会话标题由模型顺带生成（D309）。
	Title titleConfig `json:"title"`
	// Update 版本检查（UPDATE）：`enabled` 键缺失 = 开；`repo` 换发布源（镜像或内网）。
	Update updateConfig `json:"update"`
	// Computer 桌面操作（§5.24）：`enabled` 键缺失 = 关。
	Computer computerConfig `json:"computer"`
	// MCPServers MCP server 声明（D30/D31，M4 启用；校验见 plugin.MCPServer.Validate）。
	MCPServers map[string]plugin.MCPServer `json:"mcpServers"`
	// Plugins 启停与授权状态（D31，config 与 plugin.json 两种发现源共用）。
	Plugins map[string]plugin.State `json:"plugins"`
}

// titleConfig 会话标题（D309）：开启后首轮请求带 `title.enabled`，由模型顺带生成标题。
// 键缺失 = 开——写了这一项就是要这项能力生效，关掉是例外；端点不认时由 server_caps 收敛，
// 不会因此每次请求都撞 400。
type titleConfig struct {
	Enabled *bool `json:"enabled,omitempty"`
}

// titleEnabled 会话标题开关（D309）：键缺失 = 开。
func (c *fileConfig) titleEnabled() bool {
	return c.Title.Enabled == nil || *c.Title.Enabled
}

// updateConfig 版本检查（UPDATE）。
//
// `enabled` 键缺失 = 开：版本提示的价值恰在于「用户不知道有没有新版」，默认关掉就等于
// 没有这项能力；不想让它联网的人显式写 false。`endpoint` 是清单地址，换镜像或内网源
// 只改这一处，代码不必动。
type updateConfig struct {
	Enabled *bool `json:"enabled,omitempty"`
	// Repo 发布源仓库（`https://github.com/<owner>/<repo>`）；空 = 内置缺省。
	Repo string `json:"repo,omitempty"`
	// Auto 一键更新开关（默认关）：开 = 允许下载并替换程序本体。
	Auto *bool `json:"auto,omitempty"`
}

// updateEnabled 版本检查开关：键缺失 = 开。
func (c *fileConfig) updateEnabled() bool {
	return c.Update.Enabled == nil || *c.Update.Enabled
}

// computerConfig 桌面操作（§5.24）。
//
// `enabled` 键缺失 = 关：打开它就等于允许模型读写整台机器的桌面（看到别的窗口、按下按钮），
// 这种事必须是用户明确要的，不能靠「没写就是开」默认发生。
type computerConfig struct {
	Enabled *bool `json:"enabled,omitempty"`
}

// computerEnabled 桌面操作开关：键缺失 = 关。
func (c *fileConfig) computerEnabled() bool {
	return c.Computer.Enabled != nil && *c.Computer.Enabled
}

// updateRepo 发布源仓库：空 = 内置缺省（项目自己的仓库）。
func (c *fileConfig) updateRepo() string {
	if s := strings.TrimSpace(c.Update.Repo); s != "" {
		return s
	}
	return defaultUpdateRepo
}

// clockConfig Agent 时间感知（D317）：mode 词表 off | live | tree，键缺失 = live。
type clockConfig struct {
	Mode *string `json:"mode,omitempty"`
}

// clockMode 时间感知档位（D317）：键缺失 = live（文件层缺省）；词表外启动报错。
// app 零值 = off 是另一层语义（直接构造 Agent 的路径），由装配根显式传解析后的档位。
func (c *fileConfig) clockMode() (string, error) {
	if c.Clock.Mode == nil {
		return "live", nil
	}
	switch m := strings.ToLower(strings.TrimSpace(*c.Clock.Mode)); m {
	case "off", "live", "tree":
		return m, nil
	default:
		return "", fmt.Errorf("%s", i18n.Tf("cmd.config.err.clock_mode", "value", *c.Clock.Mode))
	}
}

// memoryConfig 记忆注入的来源（D372）：一个值回答「谁在回答」，不设第二个开关。
type memoryConfig struct {
	Source *string `json:"source,omitempty"`
}

// memorySource 解析 `memory.source`：off / builtin / plugin:<名>，返回空串 = 键缺失。
// 词表外、`plugin:` 后为空、`plugin:` 之后是保留字都启动报错——拼错会变成「以为换了来源，
// 其实还在内置」，而这件事除了「记忆内容不对」没有别的可见信号。
func (c *fileConfig) memorySource() (string, error) {
	if c.Memory.Source == nil {
		return "", nil
	}
	v := strings.TrimSpace(*c.Memory.Source)
	switch strings.ToLower(v) {
	case "":
		return "", fmt.Errorf("%s", i18n.Tf("cmd.config.err.memory_source", "value", *c.Memory.Source))
	case memorySourceOff:
		return memorySourceOff, nil
	case memorySourceBuiltin:
		return memorySourceBuiltin, nil
	}
	if name, ok := pluginNameOf(v); ok {
		return memorySourcePlugin + name, nil
	}
	return "", fmt.Errorf("%s", i18n.Tf("cmd.config.err.memory_source", "value", *c.Memory.Source))
}

// contextConfig 上下文注入的开关（`context.disabled`）与管理策略（`context.manage`）。
//
// 与 `tools.disabled` 那类清单不同，拼错的名字在这里**启动报错**而不是忽略：这一位管的是
// 「外部内容是数据还是指令」的边界，静默忽略等于让用户以为关了、其实还开着。
type contextConfig struct {
	Disabled []string     `json:"disabled,omitempty"`
	Manage   manageConfig `json:"manage,omitempty"`
}

// manageConfig 上下文管理三态（2026-12-03）：none 不处理、truncate 截断、compact 自动压缩。
// 键缺失 = compact 且阈值 0.7，即引入本配置之前的形状（请求体逐字节相同）。
type manageConfig struct {
	Mode     *string        `json:"mode,omitempty"`
	WarnAt   *float64       `json:"warn_at,omitempty"` // none：到这个比例先提示
	Truncate truncateConfig `json:"truncate,omitempty"`
	Compact  compactConfig  `json:"compact,omitempty"`
}

// truncateConfig 截断策略与两个正交参数。
type truncateConfig struct {
	Strategy        *string  `json:"strategy,omitempty"` // oldest | tool_first
	KeepRecentTurns int      `json:"keep_recent_turns,omitempty"`
	TargetRatio     *float64 `json:"target_ratio,omitempty"`
}

// compactConfig 自动压缩的阈值与自定义提示词。`threshold` 与 `limits.compact_threshold`
// 是同一个数，两者同时显式写时启动报错。
type compactConfig struct {
	Threshold  *float64 `json:"threshold,omitempty"`
	PromptFile string   `json:"prompt_file,omitempty"`
}

// contextOff 解析 `context.disabled`：键缺失 = 全开（请求体与从前逐字节相同）。
// 名字大小写不敏感、去空白、去重；词表外报错并列出可选值。
func (c *fileConfig) contextOff() (app.ContextOff, error) {
	var off app.ContextOff
	for _, raw := range c.Context.Disabled {
		switch strings.ToLower(strings.TrimSpace(raw)) {
		case "":
			continue
		case "note":
			off.Note = true
		case "date_note":
			off.DateNote = true
		case "branch_note":
			off.BranchNote = true
		case "unattended":
			off.Unattended = true
		case "signals":
			off.Signals = true
		case "plugin_prompt":
			off.PluginPrompt = true
		default:
			return app.ContextOff{}, fmt.Errorf("%s", i18n.Tf("cmd.config.err.context_part", "value", raw))
		}
	}
	return off, c.validateInboundMuted()
}

// validateInboundMuted 逐插件静音词表校验（拼错启动即报，不静默忽略）。
func (c *fileConfig) validateInboundMuted() error {
	for name, st := range c.Plugins {
		for _, ch := range st.InboundMuted {
			ok := false
			for _, want := range inboundChannelNames {
				if ch == want {
					ok = true
					break
				}
			}
			if !ok {
				return fmt.Errorf("%s", i18n.Tf("cmd.config.err.inbound_part", "name", name, "value", ch))
			}
		}
	}
	return nil
}

// contextManage 解析 `context.manage`（2026-12-03）。词表外、区间外、阈值双写、提示词读不到
// 一律启动报错：前三项拼错会变成「以为选了其实还在原档」，最后一项会静默换回内置提示词。
// prompt_file 相对 profileDir 解析（绝对路径照原样）。
func (c *fileConfig) contextManage(profileDir string) (app.ManageConfig, error) {
	m := app.ManageConfig{
		Mode:        app.ManageCompact,
		WarnAt:      0.85,
		Strategy:    app.TruncateOldest,
		TargetRatio: 0.6,
		Threshold:   app.DefaultCompactThreshold,
	}
	if raw := c.Context.Manage.Mode; raw != nil {
		switch mode := strings.ToLower(strings.TrimSpace(*raw)); mode {
		case app.ManageNone, app.ManageTruncate, app.ManageCompact:
			m.Mode = mode
		default:
			return m, fmt.Errorf("%s", i18n.Tf("cmd.config.err.context_mode", "value", *raw))
		}
	}
	if raw := c.Context.Manage.WarnAt; raw != nil {
		if *raw <= 0 || *raw >= 1 {
			return m, fmt.Errorf("%s", i18n.Tf("cmd.config.err.context_ratio", "key", "warn_at", "value", *raw))
		}
		m.WarnAt = *raw
	}
	if raw := c.Context.Manage.Truncate.Strategy; raw != nil {
		switch s := strings.ToLower(strings.TrimSpace(*raw)); s {
		case app.TruncateOldest, app.TruncateToolFirst:
			m.Strategy = s
		default:
			return m, fmt.Errorf("%s", i18n.Tf("cmd.config.err.context_strategy", "value", *raw))
		}
	}
	if n := c.Context.Manage.Truncate.KeepRecentTurns; n < 0 {
		return m, fmt.Errorf("%s", i18n.Tf("cmd.config.err.context_turns", "value", n))
	}
	m.KeepRecentTurns = c.Context.Manage.Truncate.KeepRecentTurns
	if raw := c.Context.Manage.Truncate.TargetRatio; raw != nil {
		if *raw <= 0 || *raw >= 1 {
			return m, fmt.Errorf("%s", i18n.Tf("cmd.config.err.context_ratio", "key", "target_ratio", "value", *raw))
		}
		m.TargetRatio = *raw
	}
	if raw := c.Context.Manage.Compact.Threshold; raw != nil {
		if c.Limits.CompactThreshold != nil {
			return m, fmt.Errorf("%s", i18n.T("cmd.config.err.context_threshold_dup"))
		}
		if *raw <= 0 || *raw >= 1 {
			return m, fmt.Errorf("%s", i18n.Tf("cmd.config.err.context_ratio", "key", "threshold", "value", *raw))
		}
		m.Threshold = *raw
	} else if c.Limits.CompactThreshold != nil && *c.Limits.CompactThreshold > 0 {
		// 旧键是兼容别名：只在显式给了有效值时生效，<=0 仍归默认（改动前的语义）。
		m.Threshold = *c.Limits.CompactThreshold
	}
	if path := strings.TrimSpace(c.Context.Manage.Compact.PromptFile); path != "" {
		full := path
		if !filepath.IsAbs(full) {
			full = filepath.Join(profileDir, full)
		}
		body, err := os.ReadFile(full)
		if err != nil {
			return m, fmt.Errorf("%s", i18n.Tf("cmd.config.err.context_prompt_file", "path", path, "err", err))
		}
		m.Prompt = string(body)
	}
	return m, nil
}

// backupConfig 备份轮转（D254）。只有会话树用这段配置——密钥库按自己的单代规则走。
type backupConfig struct {
	// Keep 保留的备份代数（>=1）；0/省略 = 默认 3。只管会话树 .bak 轮转。
	Keep int `json:"keep,omitempty"`
	// Targets 异机备份目标表（BACKUP）：名字 → 目标对象；这里保留原始 JSON，
	// 启动与保存时由备份目标校验器严格解码。
	Targets map[string]json.RawMessage `json:"targets,omitempty"`
}

// backupKeep 有效的备份代数：键缺失或 <=0 一律归默认 3（D254）。
func (c *fileConfig) backupKeep() int {
	if c.Backup.Keep < 1 {
		return 3
	}
	return c.Backup.Keep
}

// promptsConfig 人格模块树（D144）：模块树 + 有序顶层引用。
// 组合经 app.PersonaComposer（模块树递归展开，见 D144）；`system_prompt` 退居内置 @default 正文来源。
type promptsConfig struct {
	// Modules 模块树：name → 节点（叶 = text；组 = children，亦可带 text 作组头）。
	Modules map[string]promptModule `json:"modules"`
	// Persona 人格 = 有序顶层引用列表；空 = 默认 ["@default","@env"]。
	Persona []string `json:"persona"`
	// UserName 用户希望在卡里被怎么称呼 = `{{user}}` / `<USER>` 的取值（§7.7）；空则
	// 取 "User"。只在装配/投影时替换，不进领域。
	UserName string `json:"user_name,omitempty"`
	// Mode 默认工作档位（MODE-1）：a|b|c；键缺失 = b。只影响新建会话——会话内 `/mode`
	// 不写盘（档位是控制旋钮，写盘会让「改一次」变成永久默认）。
	Mode *string `json:"mode,omitempty"`
	// ModeForm 档位判据的落位（MODE-1）：resident（缺省）| inline | off（不启用工作档位）。
	// 建会话时的快照项：运行期改它等于中途改 system 前缀，前缀整段重算，所以只在下次建会话时生效。
	ModeForm *string `json:"mode_form,omitempty"`
	// Presets 提示词预设（PRESET）：名字 → { user_name, persona 引用列表 }。文本仍写在
	// Modules 里，预设只记引用；名字不得以 @ 开头（保留给内置模块）。
	Presets map[string]promptPresetConfig `json:"presets,omitempty"`
}

// promptPresetConfig 一条提示词预设：称呼 + 一组 persona 顶层引用。
// 两项都可与全局不同；persona 为空 = 用默认顶层引用（与 prompts.persona 同一语义）。
type promptPresetConfig struct {
	UserName string   `json:"user_name,omitempty"`
	Persona  []string `json:"persona,omitempty"`
}

// charactersConfig 角色卡投影开关（§5.17/D247）。两个默认开的开关用 *bool：键缺失 = 开
// （老配置没有这一段时不该把常驻世界书与示例一并关掉）。
type charactersConfig struct {
	// PreferSystemPrompt 替换态：卡的 system_prompt 顶掉用户人格引用（`@env` 保留）。
	// 默认关——用户的人格承载着用户自己的规则与安全约束，静默替换会造成真实损失。
	PreferSystemPrompt bool `json:"prefer_system_prompt,omitempty"`
	// ApplyPostHistory 每轮把会话 Tail（卡的 post_history_instructions）追加在历史之后；
	// 键缺失 = 发（默认开）。
	ApplyPostHistory *bool `json:"apply_post_history,omitempty"`
	// InjectConstantBook 常驻世界书条目进 `@char.book`；键缺失 = 注入（默认开）。
	InjectConstantBook *bool `json:"inject_constant_book,omitempty"`
	// InjectExamples mes_example 落注入节点；键缺失 = 注入（默认开）。
	InjectExamples *bool `json:"inject_examples,omitempty"`
	// Lore 世界书按关键词激活（§5.17/D294）。
	Lore loreConfig `json:"lore"`
}

// loreConfig 世界书激活（§5.17/D294）。`enabled` 键缺失 = 开：卡里写了触发词就是想让世界书生效，
// 关掉是例外不是缺省。另两项省略即取 app 层的缺省值（扫描 4 条、预算占上下文的 15%）。
type loreConfig struct {
	Enabled     *bool   `json:"enabled,omitempty"`
	ScanDepth   int     `json:"scan_depth,omitempty"`
	BudgetRatio float64 `json:"budget_ratio,omitempty"`
}

// loreOptions 世界书激活规则（§5.17/D294）：范围写错在启动期报错（扫描深度 0–100 条、
// 预算比例 0–1），省略的键按缺省走。0 在这里表示「没写」而不是「关」——关有 `enabled`。
func (c *fileConfig) loreOptions() (app.LoreOptions, error) {
	l := c.Characters.Lore
	opt := app.LoreOptions{
		Enabled:     l.Enabled == nil || *l.Enabled,
		ScanDepth:   l.ScanDepth,
		BudgetRatio: l.BudgetRatio,
	}
	if l.ScanDepth < 0 || l.ScanDepth > 100 {
		return app.LoreOptions{}, fmt.Errorf("%s", i18n.T("cmd.config.err_lore_scan_depth"))
	}
	if l.BudgetRatio < 0 || l.BudgetRatio > 1 {
		return app.LoreOptions{}, fmt.Errorf("%s", i18n.T("cmd.config.err_lore_budget"))
	}
	return opt, nil
}

// characterOptions 角色卡投影开关（§5.17/D247）：把 config 三态（键缺失/显式）解析成
// app.CharacterOptions。三处默认开的开关键缺失即视为开。
func (c *fileConfig) characterOptions() app.CharacterOptions {
	on := func(p *bool) bool { return p == nil || *p }
	return app.CharacterOptions{
		PreferSystemPrompt: c.Characters.PreferSystemPrompt,
		InjectConstantBook: on(c.Characters.InjectConstantBook),
		InjectExamples:     on(c.Characters.InjectExamples),
	}
}

// applyPostHistory 会话尾部指令开关（§5.17/D247）：键缺失 = 发。
// filesOptions 服务端文件解析的用途档与保留时长（D315）：词表与区间在这里把守，
// 越界启动报错（写错一个词等于那项能力永远不发，运行期看不出来）。
// purpose 空 = 显式关闭（不上传）；ttl_seconds 0 = 不过期，合法区间 3600–2592000。
func (c *fileConfig) filesOptions() (purpose string, ttl time.Duration, err error) {
	purpose = "text_recognition" // 键缺失 = 缺省档
	if c.Files.Purpose != nil {
		purpose = strings.TrimSpace(*c.Files.Purpose)
	}
	switch purpose {
	case "", "text_recognition", "rich_layout_recognition":
	default:
		return "", 0, fmt.Errorf("%s", i18n.Tf("cmd.config.files.bad_purpose", "value", purpose))
	}
	sec := c.Files.TTLSeconds
	if sec < 0 || sec > 2592000 || (sec > 0 && sec < 3600) {
		return "", 0, fmt.Errorf("%s", i18n.Tf("cmd.config.files.bad_ttl", "value", sec))
	}
	if sec > 0 {
		ttl = time.Duration(sec) * time.Second
	}
	return purpose, ttl, nil
}

// filesConfig 服务端文件解析（D315）。
type filesConfig struct {
	// Purpose 上传用途档：text_recognition（键缺失 = 该档）｜ rich_layout_recognition｜
	// 空串 = 显式关闭。指针区分「没写」与「写了空串」。
	Purpose *string `json:"purpose"`
	// TTLSeconds 服务端保留秒数：0 = 不过期；1 小时 ~ 30 天。
	TTLSeconds int `json:"ttl_seconds"`
}

// applyPostHistory 会话尾部指令开关（§5.17/D247）：键缺失 = 发。
func (c *fileConfig) applyPostHistory() bool {
	return c.Characters.ApplyPostHistory == nil || *c.Characters.ApplyPostHistory
}

// promptModule 模块树节点（D144）。
type promptModule struct {
	// Text 叶正文（组亦可带——作组头）。
	Text string `json:"text,omitempty"`
	// Children 子模块名有序列表（组；可多级嵌套）。
	Children []string `json:"children,omitempty"`
}

// promptSpec 构造人格装配规格（D144）：模块树 + 有序顶层引用 + 兼容单串（system_prompt → @default 正文）。
func (c *fileConfig) promptSpec() app.PromptSpec {
	spec := app.PromptSpec{Persona: c.Prompts.Persona, Legacy: c.SystemPrompt, UserName: c.Prompts.UserName}
	if len(c.Prompts.Modules) > 0 {
		spec.Modules = make(map[string]app.PromptModule, len(c.Prompts.Modules))
		for name, m := range c.Prompts.Modules {
			spec.Modules[name] = app.PromptModule{Text: m.Text, Children: m.Children}
		}
	}
	return spec
}

// promptMode 默认工作档位（MODE-1）：键缺失 = b；词表外启动报错（同 clockMode 口径）。
// 只决定新建会话的初值——会话内 `/mode` 不写盘。
func (c *fileConfig) promptMode() (string, error) {
	if c.Prompts.Mode == nil {
		return "b", nil
	}
	switch m := strings.ToLower(strings.TrimSpace(*c.Prompts.Mode)); m {
	case "a", "b", "c":
		return m, nil
	default:
		return "", fmt.Errorf("%s", i18n.Tf("cmd.config.err.mode", "value", *c.Prompts.Mode))
	}
}

// promptModeForm 档位判据的落位（MODE-1）：键缺失 = resident；off = 不启用工作档位；
// 词表外启动报错。
func (c *fileConfig) promptModeForm() (string, error) {
	if c.Prompts.ModeForm == nil {
		return "resident", nil
	}
	switch m := strings.ToLower(strings.TrimSpace(*c.Prompts.ModeForm)); m {
	case "resident", "inline", "off":
		return m, nil
	default:
		return "", fmt.Errorf("%s", i18n.Tf("cmd.config.err.mode_form", "value", *c.Prompts.ModeForm))
	}
}

// toolsConfig 工具面配置（D143）。
type toolsConfig struct {
	// Disabled 内置工具禁用清单（含 think 草稿工具与 context_compact）；nil = 键缺失
	// → 默认推导（兼容 model.think_tool=true 则空集，否则 ["think"]——D34 现行为）。
	// 只在设置窗动开关时写键（推导态不写盘）。
	Disabled []string `json:"disabled,omitempty"`
	// Mode 工具呈现模式（D319，实验性，模板不生成这一段）：native = 全量声明逐轮发
	// （缺省，键缺失同）；ptc = 模型面只发 run_code 一个声明，脚本内批量调工具。
	// 词表外启动报错（toolsMode）。
	Mode *string `json:"mode,omitempty"`
	// PTC 脚本执行限额（D320，tools.ptc）：四键可配，缺省即 D319 实测值；区间外
	// 启动报错（ptcLimits）。
	PTC ptcConfig `json:"ptc,omitempty"`
	// Defer 折叠规则（TSC-4，native 档）：名字 → 是否折叠，`前缀*` 是通配。键缺失 =
	// 缺省折叠 `mcp:*`（MCP 工具会随 server 数量爆掉上下文）；显式 `{}` = 不折叠。
	// 只对 native 生效——ptc 档模型面本来只有 run_code 一个声明（deferRules）。
	Defer *map[string]bool `json:"defer,omitempty"`
}

// ptcConfig 脚本执行限额（D320）：写进 run_code 工具描述的数字与执行面同源。
type ptcConfig struct {
	MaxSteps     *int `json:"max_steps,omitempty"`
	MaxCalls     *int `json:"max_calls,omitempty"`
	MaxParallel  *int `json:"max_parallel,omitempty"`
	ConfirmLimit *int `json:"confirm_limit,omitempty"`
	// CatalogTokens 工具目录预算（TSC-3）。缺省 1000（内置工具全列约 918 tokens，
	// 见 toolsearch.DefaultCatalogTokens）；0 = 只列命名空间行与 pinned。
	// 区间 [0, 8000]：上限取 8000 是因为再往上目录本身就比「全列」还贵了。
	CatalogTokens *int `json:"catalog_tokens,omitempty"`
	// Pinned 恒列工具名（TSC-3）。键缺失 = 内置缺省名单；显式空数组 = 一个都不 pin。
	Pinned *[]string `json:"pinned,omitempty"`
}

// ptcLimits 解析并校验限额：指针区分「没写」与「写了」，区间外启动报错
// （fail-fast，同 clockMode / toolsMode 口径）。
func (c ptcConfig) ptcLimits() (starlarkrun.Limits, error) {
	lim := starlarkrun.Limits{}
	rules := []struct {
		name string
		p    *int
		def  int
		lo   int
		hi   int
	}{
		{"max_steps", c.MaxSteps, 200_000_000, 1_000_000, 2_000_000_000},
		{"max_calls", c.MaxCalls, 256, 1, 4096},
		{"max_parallel", c.MaxParallel, 10, 1, 64},
		{"confirm_limit", c.ConfirmLimit, 8, 1, 64},
		{"catalog_tokens", c.CatalogTokens, toolsearch.DefaultCatalogTokens, 0, 8000},
	}
	for _, r := range rules {
		v := r.def
		if r.p != nil {
			v = *r.p
			if v < r.lo || v > r.hi {
				return lim, errors.New(i18n.Tf("cmd.config.err.ptc_limits", "key", r.name,
					"value", v, "lo", r.lo, "hi", r.hi))
			}
		}
		switch r.name {
		case "max_steps":
			lim.MaxSteps = v
		case "max_calls":
			lim.MaxCalls = v
		case "max_parallel":
			lim.MaxParallel = v
		case "confirm_limit":
			lim.ConfirmLimit = v
		case "catalog_tokens":
			lim.CatalogTokens = &v
		}
	}
	// pinned 是名单不是数值：键缺失走内置缺省，显式给（含空数组）就照用。
	// 空数组是合法取值——语义是「全靠预算」，不是「没配」。
	if c.Pinned != nil {
		pinned := make([]string, 0, len(*c.Pinned))
		for _, name := range *c.Pinned {
			name = strings.TrimSpace(name)
			if name == "" {
				return lim, errors.New(i18n.Tf("cmd.config.err.ptc_pinned_empty"))
			}
			pinned = append(pinned, name)
		}
		lim.Pinned = pinned
	}
	return lim, nil
}

// toolsMode 解析呈现模式：*string 指针区分「没写」与「写了」（同 clockMode 的口径，
// D317）——键缺失 = native，非法值启动报错。
func (c toolsConfig) toolsMode() (string, error) {
	if c.Mode == nil {
		return "native", nil
	}
	mode := strings.ToLower(strings.TrimSpace(*c.Mode))
	switch mode {
	case "native", "ptc":
		return mode, nil
	}
	return "", errors.New(i18n.Tf("cmd.config.err.tools_mode", "value", mode))
}

// deferRules 解析折叠规则（TSC-4）：键缺失 = 缺省 `mcp:*`；显式给就照用（含空表）。
// 空名字报错——`tools.defer` 里一个空白键不是「全部折叠」，是写坏了。
func (c toolsConfig) deferRules() (map[string]bool, error) {
	if c.Defer == nil {
		return map[string]bool{"mcp:*": true}, nil
	}
	out := make(map[string]bool, len(*c.Defer))
	for name, on := range *c.Defer {
		name = strings.TrimSpace(name)
		if name == "" {
			return nil, errors.New(i18n.T("cmd.config.err.tools_defer_empty"))
		}
		out[name] = on
	}
	return out, nil
}

// skillsConfig 技能配置（D201）：dirs = 追加技能根。
//
// 只有「额外的目录」：<profile>/skills 恒为最后兜底，不需要写在这里。路径必须是绝对路径
// （本仓没有工作区/cwd 概念，相对路径无处可依，启动期直接报错而不是猜）。
type skillsConfig struct {
	Dirs []string `json:"dirs,omitempty"`
	// Disabled 用户隐藏的内置技能名（HOST-4）：隐藏后清单与载入都当它不存在，名字仍被
	// 内置占着（装同名的照样拒）。只写内置名——设置面只给内置技能这个开关。
	Disabled []string `json:"disabled,omitempty"`
}

// outputConfig 输出器开关（§8；M3 启用 notify，tts 见 D179，file 为逐条回答镜像）。
// 键缺失 = false（保守：老配置不自动弹通知，模板默认 notify=true）。
type outputConfig struct {
	Notify bool `json:"notify"`
	TTS    bool `json:"tts"`
	// File 回答镜像文件路径：空 = 关；绝对路径或相对 profile 目录解析。
	File string `json:"file,omitempty"`
}

// inputConfig 输入侧配置（D179）：目前只有录音语种提示。
type inputConfig struct {
	// Language 语种提示，只喂给 ASR：auto | zh | en；空 = auto。
	Language string `json:"language,omitempty"`
}

// normalizeSkills 校验技能目录（启动期一次）：只收绝对路径。
//
// 为什么不「相对 → 转绝对」：本仓没有工作区概念，相对路径的解释要依赖进程 cwd，
// 那是同一个配置在不同启动方式下指向不同技能——静默的不可复现比启动报错更糟。
func (c *fileConfig) normalizeSkills() error {
	out := make([]string, 0, len(c.Skills.Dirs))
	seen := map[string]bool{}
	for i, d := range c.Skills.Dirs {
		d = strings.TrimSpace(d)
		if d == "" {
			continue
		}
		if !filepath.IsAbs(d) {
			return fmt.Errorf("%s", i18n.Tf("cmd.config.skills.dir_not_abs", "i", i, "dir", d))
		}
		d = filepath.Clean(d)
		if seen[d] {
			continue
		}
		seen[d] = true
		out = append(out, d)
	}
	c.Skills.Dirs = out
	return nil
}

// permissionsConfig 权限配置（D22 等级 + D280 例外表；矩阵外一律 ask）。
type permissionsConfig struct {
	Level string `json:"level"` // 空 = strict（perm.DefaultLevel）
	// Max 部署级档位上限（CFGSC）：所有会话的档位都压在这条线以下。空 = 不设上限。
	//
	// 它解决的是「改 profile 收紧后，老会话仍按旧值放行」——那不是缺同步，是缺上限：
	// 物化的会话副本再旧，也越不过这条硬线。
	Max string `json:"max,omitempty"`
	// Unattended 无人值守（D185）：true 时模型发起的越界调用当场拒绝并说明，不阻塞轮次。
	// 权限档本身不变——该开关只关掉「等人点确认」这一环。缺省 false。
	Unattended bool `json:"unattended,omitempty"`
	// Overrides 放行策略例外（D280）：只存用户改过的条目，空 = 全按矩阵。
	// 「禁用」不在这里：禁用清单是 tools.disabled，落在装配层。
	Overrides []policyOverride `json:"overrides,omitempty"`
}

// policyOverride 一条放行策略例外。Tool 为空只对 acpgate 成立（该来源整体）。
type policyOverride struct {
	Origin string `json:"origin"` // toolrun | acpgate
	Tool   string `json:"tool,omitempty"`
	Mode   string `json:"mode"` // ask | assist | allow
	// Dir 收窄到的目录（D282）：空 = 整个工具，非空 = 只对该目录内的目标生效。
	// 由确认框的「以后都允许」写进来（文件类工具），设置窗不设该字段、只管撤销。
	Dir string `json:"dir,omitempty"`
}

// serviceEndpoint 一路外部服务「怎么连」：端点 + 密钥引用（D222）。
type serviceEndpoint struct {
	// BaseURL 端点前缀（已 TrimSpace；空 = 没配，由调用方报因）。
	BaseURL string
	// KeyRef `secret:名` 或明文（空 = 调用方回落缺省引用）。
	KeyRef string
	// Borrowed 借用的 model.providers 条目名（空 = 没借）。只用于报因与键名。
	Borrowed string
}

// resolveEndpoint 解析一路外部服务的端点与密钥（D222）：
//
//	显式字段 → 借 model.providers 里的条目 → 密钥回落 secret:<fallbackSecret>
//
// 借来的值只补**缺的那一项**：显式写了 base_url 就只借密钥，反之亦然。`from` 指定的
// 条目不存在时，只有「端点与密钥都靠借」才报错——用户既然自己写了端点，就没必要
// 因为一条失效的引用把这家整个跳过。
func (c *fileConfig) resolveEndpoint(baseURL, apiKey, from, fallbackSecret string) (serviceEndpoint, error) {
	ep := serviceEndpoint{
		BaseURL: strings.TrimSpace(baseURL),
		KeyRef:  strings.TrimSpace(apiKey),
	}
	from = strings.TrimSpace(from)
	needBase, needKey := ep.BaseURL == "", ep.KeyRef == ""
	if from != "" && (needBase || needKey) {
		pc := c.Model.byName(from)
		if pc == nil {
			if needBase && needKey {
				return ep, fmt.Errorf("%s", i18n.Tf("cmd.config.endpoint.from_missing", "from", from))
			}
		} else {
			ep.Borrowed = from
			if needBase {
				ep.BaseURL = strings.TrimSpace(pc.BaseURL)
			}
			if needKey {
				ep.KeyRef = pc.keyRefs()[0]
			}
		}
	}
	if ep.BaseURL == "" {
		return ep, fmt.Errorf("%s", i18n.T("cmd.config.endpoint.missing"))
	}
	if ep.KeyRef == "" && fallbackSecret != "" {
		ep.KeyRef = "secret:" + fallbackSecret
	}
	return ep, nil
}

// uiConfig UI 形态：repl | tui | gui（D33/D43；模板与键缺省为 tui，repl 为测试/e2e
// 后端）+ GUI 全局呼出快捷键 + 主题档 + 缩放/字号/窗口尺寸三旋钮（D90，全热生效）
// + 欢迎引导标记（D141）。
type uiConfig struct {
	Kind string `json:"kind"`
	// Lang 界面语言（D275/§7.8）：auto | zh | en；空 = auto（读系统界面语言，认不出回落
	// zh）。启动时定一次，改完重启；AQUARIUS_UI_LANG 环境变量优先于本键。
	Lang string `json:"lang,omitempty"`
	// LogLevel 运行日志级别（D276/§7.9）：debug | info | warn | error；空 = info。启动时定
	// 一次，改完重启；-log-level 与 AQUARIUS_LOG_LEVEL 优先于本键，非法值启动报错。
	LogLevel string `json:"log_level,omitempty"`
	// InputPlaceholder 输入框占位文字（D279/§7.8）：用户自己写的一行灰字，**不翻译**——
	// ui.lang 切到哪套都用这段文字；空 = 回落内置文案（那一条随语言变）。单行、最多
	// port.SettingsPlaceholderMax 字符；启动期把换行折成空格，超长截断（手改的值不该拦住启动）。
	InputPlaceholder string `json:"input_placeholder,omitempty"`
	// Hotkey GUI 全局呼出快捷键（§15.1，如 "Alt+A"）；空 = 默认 Alt+A。仅 ui.kind=gui 用。
	Hotkey string `json:"hotkey,omitempty"`
	// Theme GUI 深浅主题（§15.4/D61）：system | light | dark；空 = system（跟随系统，
	// 其余未识别值亦按 system 处理）。仅 ui.kind=gui 用。
	Theme string `json:"theme,omitempty"`
	// ThemePreset GUI 配色预设（§15.4/THEME）：aqua | amber | forest | plum；空或未识别 =
	// aqua（与 Theme 正交：深浅档决定明暗，预设决定整套颜色令牌）。仅 ui.kind=gui 用。
	ThemePreset string `json:"theme_preset,omitempty"`
	// Scale 元素缩放倍率（D90/§15.8）：默认 1.0；界面按 port.SettingsScale* 夹取，越界回落
	// 1.0（这是显示规则的兜底，不是拒绝启动——手改过配置的旧值仍照旧被夹到可用档位）。
	Scale float64 `json:"scale,omitempty"`
	// FontSize 正文字号 sp（D90/§15.8）：默认 15；界面按 port.SettingsFontSize* 夹取，
	// 最终字号 = FontSize × Scale。
	FontSize float64 `json:"font_size,omitempty"`
	// WindowWidth/WindowHeight 主窗像素尺寸（D90/§15.8）：0 = 缺省 608×460dp 现行为；
	// 配置后按字面 px 建窗，界面按 port.SettingsWindow* 粗界与布局地板夹取。
	WindowWidth  int `json:"window_width,omitempty"`
	WindowHeight int `json:"window_height,omitempty"`
	// Keys 输入栏三键（§5.19/D272）：发送 / 引导 / 换行。空字段取缺省
	//（Enter / Shift+Enter / Ctrl+Enter）；三个值必须互不相同、键名合法，否则启动报错。
	Keys uiKeysConfig `json:"keys,omitempty"`
	// Welcomed 欢迎 / 首次运行引导是否已看（D141/§15.7）：键缺失 = 未看——启动后自动
	// 打开欢迎窗一次（引导完成或用户显式关闭即置位）；入口另在设置窗。
	Welcomed bool `json:"welcomed,omitempty"`
	// ConsentTerms / ConsentPrivacy 已同意的用户协议 / 隐私政策版本（D278 决策 4；
	// 两份文档各自记版本）：0 = 从未同意。与 legal.TermsVersion / PrivacyVersion 比较，
	// **小于**当前版本即需重新同意（只重过向导第 2 页）；大于（回退到旧二进制）视为
	// 已同意——否则一次降级就要重读一遍条款。
	ConsentTerms   int `json:"consent_terms,omitempty"`
	ConsentPrivacy int `json:"consent_privacy,omitempty"`
	// ConsentVersion 旧单版本同意记录（两份文档同版时的历史键）：只在读取时迁移，新写入
	// 走 ConsentTerms / ConsentPrivacy 并删除本键。
	ConsentVersion int `json:"consent_version,omitempty"`
	// Diagram 图渲染的回写策略（MERMAID-2）。
	Diagram uiDiagramConfig `json:"diagram,omitempty"`
}

// consentVersions 已同意的两份文档版本。旧单版本记录（consent_version）只在两份新键都缺时
// 视为两份同版：从旧配置升级上来的记录不能因为换了键名就当成从未同意。
func (u uiConfig) consentVersions() (terms, privacy int) {
	if u.ConsentTerms == 0 && u.ConsentPrivacy == 0 && u.ConsentVersion > 0 {
		return u.ConsentVersion, u.ConsentVersion
	}
	return u.ConsentTerms, u.ConsentPrivacy
}

// uiDiagramConfig 图错回写（MERMAID-2）。
//
// 只控「自动」这一半：off 之后图解析失败仍然只在界面上表现为代码卡，模型不会再收到
// 回写；手动重写入口不受它影响。默认 auto，因为发现图坏了的是宿主，等用户开口等于
// 让一次本来能自修的错误停在原地。
type uiDiagramConfig struct {
	Repair string `json:"repair,omitempty"` // auto | off；空 = auto
}

// uiKeysConfig 输入栏三键写法（`修饰键+键`，键名同 ui.hotkey）。
type uiKeysConfig struct {
	Send    string `json:"send,omitempty"`
	Steer   string `json:"steer,omitempty"`
	Newline string `json:"newline,omitempty"`
}

// limitsConfig 运行限额（§8）。
type limitsConfig struct {
	MaxContextTokens int      `json:"max_context_tokens"`
	MaxTurns         int      `json:"max_turns"`
	CompactThreshold *float64 `json:"compact_threshold,omitempty"` // 自动压缩阈值（D21 轨2）；context.manage.compact.threshold 出现后退为兼容别名
	ToolOutputChars  int      `json:"tool_output_chars"`           // 工具结果截断（ToolRunner，M2）
	ToolTimeoutSec   int      `json:"tool_timeout_sec"`            // 前台工具默认等待上限（TASK：job_run 缺省等待，也是 Runner 非交互工具超时）
}

// tasksConfig 后台任务与主动任务的行为配置：命令任务两键缺省都开，主动任务并发缺省 2。
type tasksConfig struct {
	Notify         *bool `json:"notify,omitempty"`          // 后台任务完成时注入完成报告；关 = 只能 job_wait/list/logs 查
	AutoBackground *bool `json:"auto_background,omitempty"` // job_run 等待到上限自动转后台；关 = 到点终止（旧行为）
	// MaxConcurrent 主动任务同时运行的部署上限（缺省 2；必须 ≥ 1）。
	MaxConcurrent *int `json:"max_concurrent,omitempty"`
}

// normalizeAuto 校验信号与主动任务两段。
func (c *fileConfig) normalizeAuto() error {
	if err := c.normalizeSignals(); err != nil {
		return err
	}
	return c.normalizeTasks()
}

// normalizeTasks 校验 tasks 段（并发上限必须是正整数）。
func (c *fileConfig) normalizeTasks() error {
	if c.Tasks.MaxConcurrent != nil && *c.Tasks.MaxConcurrent < 1 {
		return fmt.Errorf("%s", i18n.Tf("cmd.config.err.tasks_max_concurrent", "value", *c.Tasks.MaxConcurrent))
	}
	return nil
}

// tasksMaxConcurrent 主动任务并发槽数（缺省 2）。
func (c *fileConfig) tasksMaxConcurrent() int {
	if c == nil || c.Tasks.MaxConcurrent == nil {
		return task.DefaultMaxConcurrent
	}
	return *c.Tasks.MaxConcurrent
}

// maxConcurrent 主动任务并发槽数（缺省 2；设置窗读侧与 fileConfig 共用同一口径）。
func (c tasksConfig) maxConcurrent() int {
	if c.MaxConcurrent == nil {
		return task.DefaultMaxConcurrent
	}
	return *c.MaxConcurrent
}

// tasksNotifyEnabled 后台完成注入是否开启（键缺失 = 开）。
func (c tasksConfig) notifyEnabled() bool { return c.Notify == nil || *c.Notify }

// tasksAutoBackgroundEnabled 等待到点是否自动转后台（键缺失 = 开）。
func (c tasksConfig) autoBackgroundEnabled() bool {
	return c.AutoBackground == nil || *c.AutoBackground
}

// defaultSecretRef 密钥引用缺省回落（D35）：api_key 为空时按该常量取用（resolveAPIKey 与
// 一键导入共用同一套规则——不一致会让「启动用环境变量、导入却跳过」看起来像漏导入）。
//
// 跟默认模板的 provider 走：模板预置 DeepSeek，缺省引用就是 DeepSeek 官方文档里的环境变量名。
// 换成 AQUARIUS_DEEPSEEK_API_KEY 反而要多一步——用户照着 DeepSeek 文档设的是
// DEEPSEEK_API_KEY。
const defaultSecretRef = "secret:DEEPSEEK_API_KEY"

// secretName 校验 secret 引用并返回环境变量名。
func secretName(ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	name := strings.TrimPrefix(ref, "secret:")
	if ref == name || name == "" {
		return "", fmt.Errorf("%s", i18n.Tf("cmd.config.secret.name_missing", "ref", ref))
	}
	return name, nil
}

// resolveAPIKey 解析某把密钥引用（D35，文件内值优先；D173 逐 provider、逐钥匙独立）：
//   - 空 → 回落默认引用 secret:DEEPSEEK_API_KEY（经 Secrets 按名取用；
//     库与同名环境变量都缺由 Secrets 报因）
//   - secret:<名> → 经 port.Secrets 按名取用（**先本机密钥库、再同名环境变量**，D151/D161）
//   - 其余 → 视为明文直接使用，启动打印警告（**不回显密钥值**）
func resolveAPIKey(ctx context.Context, provider, ref string, sec port.Secrets, warnPlain func(provider string)) (string, error) {
	return resolveAPIKeyTo(ctx, provider, ref, sec, warnPlain)
}

// resolvePatchKey 界面草稿凭据的一次性解析（探测路径专用，D210）：规则与 resolveAPIKey
// 完全一致，只是**不打明文警告**。
//
// 为什么：那句警告说的是「密钥直接落在 config.json」——一项**已写盘**的事实。但探测用的
// 是编辑框里的草稿，该草稿根本还没写入磁盘（保存时才入库、config 只留引用）；拿草稿警告等于告诉用户
// 一件没发生的事。叠加一个现实后果：欢迎窗的「测试连通」与「获取模型」各探一次，同一份
// 草稿会被警告两遍（用户实测日志里就是两条一模一样的话）。写入磁盘形态的警告仍由真实构造路径
// （resolveAPIKey）负责，那里每次启动最多一遍。
func resolvePatchKey(ctx context.Context, provider, ref string, sec port.Secrets) (string, error) {
	return resolveAPIKeyTo(ctx, provider, ref, sec, nil)
}

// resolveAPIKeyTo 解析主体；warnPlain == nil = 只在内存里用一次、不报写入磁盘形态。
// 明文警告的落点是一个回调而不是 io.Writer：装配根把该回调接到运行日志（D276），
// 这里只负责说出「哪家 provider 用了明文」。
func resolveAPIKeyTo(ctx context.Context, provider, ref string, sec port.Secrets, warnPlain func(provider string)) (string, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		ref = defaultSecretRef
	}
	if !strings.HasPrefix(ref, "secret:") {
		if warnPlain != nil {
			warnPlain(provider)
		}
		return ref, nil
	}
	name, err := secretName(ref)
	if err != nil {
		return "", fmt.Errorf("provider %q: %w", provider, err)
	}
	return sec.Get(ctx, name)
}
