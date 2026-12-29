package boot

// 设置窗装配根侧（§15.7 读写契约，D60/D61）：读 = config 文本键 + 运行态快照；
// 写 = 单一 patch 回调——文本键泛键改写（persistConfig 复用），权限/模型/思考/档位
// 给出内核命令计划交设置窗排队执行（与键入命令同路径：串行、回执进转写区——
// 壳内不旁路，热生效与 /permission /model /think /effort 同规则）。

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/adapter/releasegh"
	"github.com/Tonyjh07/Aquarius/internal/adapter/uicommon"
	"github.com/Tonyjh07/Aquarius/internal/app"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/toolsearch"
	"github.com/Tonyjh07/Aquarius/internal/port"
	"github.com/Tonyjh07/Aquarius/internal/port/uiapi"
)

// textSettings 设置窗文本键与全量分组页数据（config 文件即事实源）。D110②：
// provider/base_url/api_key 编辑走 ProviderManager（providers 列表结构），不在
// 此处；MCPServers/Plugins 只读取名（结构化编辑走高级页 raw JSON）。
type textSettings struct {
	SystemPrompt string        `json:"system_prompt"`
	Prompts      promptsConfig `json:"prompts"`
	Output       outputConfig  `json:"output"`
	Input        inputConfig   `json:"input"` // D179：录音语种
	Audio        audioConfig   `json:"audio"` // D179：识别与合成
	Web          webConfig     `json:"web"`   // D200：联网搜索与抓取
	Limits       limitsConfig  `json:"limits"`
	Context      contextConfig `json:"context"` // 上下文管理（2026-12-03）：阈值新键是设置页的真源
	Backup       backupConfig  `json:"backup"`  // D254：会话树备份代数
	// Tools / Decide 工具页两段（v1.0.0；均为实验性，段缺失 = 功能「不存在」）。
	Tools  toolsConfig  `json:"tools"`
	Decide decideConfig `json:"decide"`
	// Title / Clock / Files / Characters：会话标题、时间感知、文档解析与角色投影。
	// 都是装配期读的段，设置窗只写不回显别的（这里读的是原文，用于回填）。
	Title      titleConfig      `json:"title"`
	Clock      clockConfig      `json:"clock"`
	Files      filesConfig      `json:"files"`
	Characters charactersConfig `json:"characters"`
	// Model 采样参数（D204）：只读 model.sampling 这一段——provider/模型编辑走
	// ProviderManager，不在这里。
	Model struct {
		Sampling samplingConfig `json:"sampling"`
	} `json:"model"`
	Budget   budgetConfig   `json:"budget"`
	Computer computerConfig `json:"computer"`
	Update   updateConfig   `json:"update"`
	Delegate delegateConfig `json:"delegate"`
	// Tasks / Signals 自动化页两段（2026-12-29）：读写都按启动期同一套归一与校验。
	Tasks      tasksConfig   `json:"tasks"`
	Signals    signalsConfig `json:"signals"`
	MCPServers map[string]struct {
		Transport string `json:"transport"`
	} `json:"mcpServers"`
	Plugins map[string]struct {
		Enabled *bool `json:"enabled"`
	} `json:"plugins"`
	UI struct {
		// Lang 界面语言（D275/§7.8）：auto | zh | en；键缺失 = auto（= ""）。
		Lang string `json:"lang"`
		// LogLevel 运行日志级别（§7.9）：debug | info | warn | error；键缺失 = info。
		LogLevel string `json:"log_level"`
		// InputPlaceholder 输入框占位文字（D279/§7.8）：用户自定义的灰字，空 = 内置文案。
		InputPlaceholder string  `json:"input_placeholder"`
		Hotkey           string  `json:"hotkey"`
		Theme            string  `json:"theme"`
		ThemePreset      string  `json:"theme_preset"`
		Scale            float64 `json:"scale"`         // D90：元素缩放倍率（0 = 缺省 1.0）
		FontSize         float64 `json:"font_size"`     // D90：正文字号 sp（0 = 缺省 15）
		WindowWidth      int     `json:"window_width"`  // D90：主窗像素宽（0 = 缺省）
		WindowHeight     int     `json:"window_height"` // D90：主窗像素高
		// Keys 输入栏三键（§5.19）：发送 / 引导 / 换行；空 = 该项用缺省。
		Keys uiKeysConfig `json:"keys"`
		// Diagram 图错回写（MERMAID-2）：repair = auto | off；空 = auto。
		Diagram uiDiagramConfig `json:"diagram"`
	} `json:"ui"`
}

// promptModeText 设置页显示的默认工作档（MODE-2）：键缺失/词表外归 b——与启动期
// promptMode() 的缺省同一套词表。词表外只在「配置被手改过而进程还在跑」时出现，
// 这里给生效值而不是空值：表单因此永远有一个选中项。
func promptModeText(v *string) string {
	if v != nil {
		switch m := strings.ToLower(strings.TrimSpace(*v)); m {
		case "a", "b", "c":
			return m
		}
	}
	return "b"
}

// promptModeFormText 设置页显示的判据落位（MODE-2）：键缺失/词表外归 resident。
func promptModeFormText(v *string) string {
	if v != nil {
		switch m := strings.ToLower(strings.TrimSpace(*v)); m {
		case "resident", "inline", "off":
			return m
		}
	}
	return "resident"
}

// effectiveThreshold 设置页显示的自动压缩阈值：新键是真源，旧键是兼容别名。
// 与 contextManage 的解析同一套优先级——设置页不能另算一个数，否则打开一次再保存
// 就会把用户没动过的阈值改掉。
func effectiveThreshold(raw *textSettings) float64 {
	if raw.Context.Manage.Compact.Threshold != nil && *raw.Context.Manage.Compact.Threshold > 0 {
		return *raw.Context.Manage.Compact.Threshold
	}
	if raw.Limits.CompactThreshold != nil && *raw.Limits.CompactThreshold > 0 {
		return *raw.Limits.CompactThreshold
	}
	return app.DefaultCompactThreshold
}

// readTextSettings 读 config 的设置窗文本键与全量分组页数据（运行态四键由调用方
// 补；读失败/解析失败返回零值——快照容错不阻断开窗；RawJSON 原文照带）。
func readTextSettings(cfgPath string) uiapi.SettingsSnapshot {
	var raw textSettings
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		return uiapi.SettingsSnapshot{}
	}
	_ = json.Unmarshal(data, &raw) // 解析失败 = 快照零值 + 原文照呈（高级页手工修）
	snap := uiapi.SettingsSnapshot{
		SystemPrompt:   raw.SystemPrompt,
		PromptModules:  promptViewsOf(raw.Prompts),
		PromptPersona:  append([]string(nil), raw.Prompts.Persona...),
		PromptMode:     promptModeText(raw.Prompts.Mode),
		PromptModeForm: promptModeFormText(raw.Prompts.ModeForm),
		Builtins:       builtinModuleViews(),
		Notify:         raw.Output.Notify, TTS: raw.Output.TTS, OutputFile: raw.Output.File,
		MaxTurns:               raw.Limits.MaxTurns,
		MaxContextTokens:       raw.Limits.MaxContextTokens,
		CompactThreshold:       effectiveThreshold(&raw),
		ToolOutputChars:        raw.Limits.ToolOutputChars,
		ToolTimeoutSec:         raw.Limits.ToolTimeoutSec,
		BackupKeep:             raw.Backup.Keep,
		BudgetCurrency:         budgetCurrencyText(raw.Budget.Currency),
		BudgetDaily:            raw.Budget.Daily,
		BudgetSessionDaily:     raw.Budget.SessionDaily,
		BudgetSoftRatio:        budgetSoftRatioText(raw.Budget.SoftRatio),
		ComputerEnabled:        raw.Computer.Enabled != nil && *raw.Computer.Enabled,
		UpdateEnabled:          raw.Update.Enabled == nil || *raw.Update.Enabled,
		UpdateRepo:             raw.Update.Repo,
		DelegateTimeoutSec:     delegateTimeoutText(raw.Delegate.TimeoutSec),
		DelegateMaxConcurrent:  delegateMaxConcurrentText(raw.Delegate.MaxConcurrent),
		DelegateMaxTotal:       delegateMaxTotalText(raw.Delegate.MaxTotal),
		DelegateOutsideReadMax: delegateOutsideReadText(raw.Delegate.OutsideReadMax),
		DelegateTerminal:       delegateTerminalText(raw.Delegate.Terminal),
		DelegateTerminalAskMax: delegateTerminalAskText(raw.Delegate.TerminalAskMax),
		TasksNotify:            raw.Tasks.notifyEnabled(),
		TasksAutoBackground:    raw.Tasks.autoBackgroundEnabled(),
		TasksMaxConcurrent:     raw.Tasks.maxConcurrent(),
		Lang:                   raw.UI.Lang,
		Placeholder:            raw.UI.InputPlaceholder,
		Hotkey:                 raw.UI.Hotkey,
		Theme:                  raw.UI.Theme,
		ThemePreset:            port.NormalizeThemePreset(raw.UI.ThemePreset),
		Scale:                  raw.UI.Scale,
		FontSize:               raw.UI.FontSize,
		WindowWidth:            raw.UI.WindowWidth,
		WindowHeight:           raw.UI.WindowHeight,
		RawJSON:                string(data),
		// 联网（D200）：提供商列表与本地抓取参数，文件即事实源。
		WebSearchProviders: webProviderViewsOf(raw.Web.Search.Providers),
		WebSearchCount:     raw.Web.Search.Count,
		WebFetchProviders:  webProviderViewsOf(raw.Web.Fetch.Providers),
		WebFetchMaxChars:   raw.Web.Fetch.MaxChars,
		WebFetchProxy:      raw.Web.Fetch.Proxy,
		WebFetchUserAgent:  raw.Web.Fetch.UserAgent,
		WebFetchRobots:     raw.Web.Fetch.RespectRobots == nil || *raw.Web.Fetch.RespectRobots,
		WebFetchPrivate:    raw.Web.Fetch.AllowPrivateIPs,
		WebFetchTimeoutSec: raw.Web.Fetch.TimeoutSec,
		// 采样参数（D204）：整链缺省；空串 = 该项不发送（与写 0 区分）。
		SamplingTemperature: numText(raw.Model.Sampling.Temperature),
		SamplingTopP:        numText(raw.Model.Sampling.TopP),
		SamplingMaxTokens:   intText(raw.Model.Sampling.MaxTokens),
		SamplingStop:        stopsText(raw.Model.Sampling.Stop),
		// 工具页（v1.0.0）：呈现模式与 decide 现值（文件即事实源，改动重启生效）。
		// decide 阈值带生效默认值回填（表单空 = 保持现值，键缺失时「现值」就是默认）。
		ToolsMode:         toolsModeText(raw.Tools.Mode),
		ContextMode:       contextModeText(raw.Context.Manage.Mode),
		ContextStrategy:   contextStrategyText(raw.Context.Manage.Truncate.Strategy),
		ContextKeepTurns:  raw.Context.Manage.Truncate.KeepRecentTurns,
		DiagramRepairOff:  raw.UI.Diagram.Repair == "off",
		DeferFold:         deferNames(raw.Tools.Defer, true),
		DeferUnfold:       deferNames(raw.Tools.Defer, false),
		DecideMode:        strings.ToLower(strings.TrimSpace(raw.Decide.Mode)),
		DecideBaseURL:     raw.Decide.BaseURL,
		DecideModel:       raw.Decide.Model,
		DecideTimeoutMS:   decideTimeoutText(raw.Decide.TimeoutMS),
		DecideTaskChars:   decideTaskCharsText(raw.Decide.TaskChars),
		DecideWarmup:      raw.Decide.Warmup == nil || *raw.Decide.Warmup,
		DecideRiskBelow:   decideThresholdText(raw.Decide.Allow.RiskBelow, 0.5),
		DecideHumanBelow:  decideThresholdText(raw.Decide.Allow.HumanBelow, 0.15),
		DecideDenyEnabled: raw.Decide.Deny.Enabled,
		DecideHumanAbove:  decideThresholdText(raw.Decide.Deny.HumanAbove, 0.85),
	}
	finalizeTextSnapshot(&snap, &raw)
	return snap
}

// readContextOff 注入开关的现值（context.disabled）：读侧只回答「关没关」，词表与装配根的
// 解析同一套名字（拼错的名字在那里启动报错，这里不重判）。
func readContextOff(snap *uiapi.SettingsSnapshot, raw *textSettings) {
	snap.ContextOffNote = contextPartOff(raw.Context.Disabled, "note")
	snap.ContextOffDate = contextPartOff(raw.Context.Disabled, "date_note")
	snap.ContextOffBranch = contextPartOff(raw.Context.Disabled, "branch_note")
	snap.ContextOffUnattended = contextPartOff(raw.Context.Disabled, "unattended")
	snap.ContextOffSignals = contextPartOff(raw.Context.Disabled, "signals")
	snap.ContextOffPluginPrompt = contextPartOff(raw.Context.Disabled, "plugin_prompt")
}

// readSessionSnapshot 会话 / 文档 / 角色 / 目录 / 日志 / 三键的快照字段。都是装配期读的
// 段，读侧给**生效值**（键缺失按启动期默认），页面因此不必各自再猜一遍缺省。
func readSessionSnapshot(snap *uiapi.SettingsSnapshot, raw *textSettings) {
	snap.WarnAt = contextWarnText(raw.Context.Manage.WarnAt)
	snap.TargetRatio = contextTargetText(raw.Context.Manage.Truncate.TargetRatio)
	snap.CompactPromptFile = raw.Context.Manage.Compact.PromptFile
	snap.TitleEnabled = raw.Title.Enabled == nil || *raw.Title.Enabled
	snap.ClockMode = clockModeText(raw.Clock.Mode)
	snap.FilesPurpose = filesPurposeText(raw.Files.Purpose)
	snap.FilesTTLHours = raw.Files.TTLSeconds / 3600
	snap.CharPreferSystemPrompt = raw.Characters.PreferSystemPrompt
	snap.CharApplyPostHistory = raw.Characters.ApplyPostHistory == nil || *raw.Characters.ApplyPostHistory
	snap.CharInjectConstantBook = raw.Characters.InjectConstantBook == nil || *raw.Characters.InjectConstantBook
	snap.CharInjectExamples = raw.Characters.InjectExamples == nil || *raw.Characters.InjectExamples
	snap.LoreEnabled = raw.Characters.Lore.Enabled == nil || *raw.Characters.Lore.Enabled
	snap.LoreScanDepth = raw.Characters.Lore.ScanDepth
	snap.LoreBudgetRatio = raw.Characters.Lore.BudgetRatio
	snap.CatalogTokens = catalogTokensText(raw.Tools.PTC.CatalogTokens)
	snap.Pinned = pinnedText(raw.Tools.PTC.Pinned)
	snap.LogLevel = strings.ToLower(strings.TrimSpace(raw.UI.LogLevel))
	snap.KeySend = raw.UI.Keys.Send
	snap.KeySteer = raw.UI.Keys.Steer
	snap.KeyNewline = raw.UI.Keys.Newline
}

// keyShapeOf 一条密钥引用的界面形态（D35：值永不回显）：已入库的给引用名，明文的只标
// 形态，空 = 没填（按借用/回落处理）。
func keyShapeOf(ref string) (saved, plain bool, name string) {
	ref = strings.TrimSpace(ref)
	switch {
	case ref == "":
		return false, false, ""
	case strings.HasPrefix(ref, "secret:"):
		return true, false, ref
	}
	return false, true, ""
}

// toolsModeText tools.mode 指针 → 快照值（键缺失 = ""，表单归一为 native）。
func toolsModeText(mode *string) string {
	if mode == nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(*mode))
}

// contextModeText / contextStrategyText 设置页显示的生效档位：键缺失或词表外按启动期
// 默认（compact / oldest）——与 contextManage 的兜底同一套，页面不能另算一个值。
func contextModeText(v *string) string {
	if v != nil {
		switch m := strings.ToLower(strings.TrimSpace(*v)); m {
		case "none", "truncate", "compact":
			return m
		}
	}
	return "compact"
}

func contextStrategyText(v *string) string {
	if v != nil {
		if s := strings.ToLower(strings.TrimSpace(*v)); s == "oldest" || s == "tool_first" {
			return s
		}
	}
	return "oldest"
}

// writeContextDisabled 写 context.disabled：设置页管四个开关位（note / date_note /
// branch_note / unattended），其余未进表单的值（如 signals）从原列表原样保留——否则
// 保存任何无关设置都会把用户手写的关闭位抹掉。四项全开且无保留值时删键回到缺省形状。
func writeContextDisabled(ctxSec map[string]any, p uiapi.SettingsPatch) {
	var off []any
	for _, raw := range contextDisabledValue(ctxSec["disabled"]) {
		name, ok := raw.(string)
		if ok && contextOffManaged(name) {
			continue
		}
		off = append(off, raw)
	}
	if p.ContextOffNote {
		off = append(off, "note")
	}
	if p.ContextOffDate {
		off = append(off, "date_note")
	}
	if p.ContextOffBranch {
		off = append(off, "branch_note")
	}
	if p.ContextOffUnattended {
		off = append(off, "unattended")
	}
	if p.ContextOffSignals {
		off = append(off, "signals")
	}
	if p.ContextOffPluginPrompt {
		off = append(off, "plugin_prompt")
	}
	if len(off) == 0 {
		delete(ctxSec, "disabled")
		return
	}
	ctxSec["disabled"] = off
}

// contextDisabledValue 取现有 disabled 列表（JSON 解码一般是 []any，测试可能给 []string）。
func contextDisabledValue(v any) []any {
	switch list := v.(type) {
	case []any:
		return list
	case []string:
		out := make([]any, 0, len(list))
		for _, s := range list {
			out = append(out, s)
		}
		return out
	}
	return nil
}

// contextOffManaged 设置页四个开关位之一（大小写与空白不敏感，与启动解析同口径）。
func contextOffManaged(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "note", "date_note", "branch_note", "unattended", "signals", "plugin_prompt":
		return true
	}
	return false
}

// contextPartOff context.disabled 是否含某个名字（大小写不敏感、去空白，与启动期同一套
// 归一；拼错的名字启动就报错，设置页看到的仍是磁盘里那份原文）。
func contextPartOff(list []string, want string) bool {
	for _, raw := range list {
		if strings.ToLower(strings.TrimSpace(raw)) == want {
			return true
		}
	}
	return false
}

// contextWarnText / contextTargetText 两个比例 → 设置页显示的生效值：键缺失或越界按
// 启动期默认（0.85 / 0.6）——与 contextManage 的兜底同一套，页面不能另算一个数。
func contextWarnText(v *float64) float64 {
	if v == nil || *v <= 0 || *v >= 1 {
		return 0.85
	}
	return *v
}

func contextTargetText(v *float64) float64 {
	if v == nil || *v <= 0 || *v >= 1 {
		return 0.6
	}
	return *v
}

// clockModeText 时间感知档 → 设置页显示的生效值（键缺失 / 词表外按 live）。
func clockModeText(v *string) string {
	if v != nil {
		switch m := strings.ToLower(strings.TrimSpace(*v)); m {
		case "off", "live", "tree":
			return m
		}
	}
	return "live"
}

// filesPurposeText 文档用途档 → 设置页显示的生效值：键缺失 = text_recognition（该档是
// 缺省），空串是**显式不上传**，原样保留。
func filesPurposeText(v *string) string {
	if v == nil {
		return "text_recognition"
	}
	switch p := strings.TrimSpace(*v); p {
	case "", "text_recognition", "rich_layout_recognition":
		return p
	}
	return "text_recognition"
}

// catalogTokensText 工具目录预算 → 设置页显示的生效值（键缺失 = 内置缺省）。
func catalogTokensText(v *int) int {
	if v == nil {
		return toolsearch.DefaultCatalogTokens
	}
	return *v
}

// pinnedText 目录恒列名单 → 设置页显示的生效值（键缺失 = 内置缺省名单；显式空表照实给）。
func pinnedText(v *[]string) []string {
	if v == nil {
		return append([]string(nil), toolsearch.DefaultPinned...)
	}
	return append([]string(nil), (*v)...)
}

// deferNames tools.defer 里值为 want 的名字：跳过空白键与「默认折叠」的 mcp:*，
// 按名排序（界面按行展示，顺序稳定才不会每次开窗都换一遍）。
func deferNames(m *map[string]bool, want bool) []string {
	if m == nil {
		return nil
	}
	out := make([]string, 0, len(*m))
	for name, on := range *m {
		name = strings.TrimSpace(name)
		if name == "" || name == "mcp:*" || on != want {
			continue
		}
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// decideTimeoutText / decideTaskCharsText / decideThresholdText decide 数值键 →
// 快照值：0 或省略按生效默认回填（表单空 = 保持现值，「现值」就是默认）。
func decideTimeoutText(ms int) int {
	if ms <= 0 {
		return 1500
	}
	return ms
}

func decideTaskCharsText(n *int) int {
	if n == nil || *n <= 0 {
		return 80
	}
	return *n
}

func decideThresholdText(v *float64, def float64) float64 {
	if v == nil || *v <= 0 {
		return def
	}
	return *v
}

// validateThemePresetPatch 校验并归一设置补丁里的配色预设：空串表示本条路径不改；非空
// 必须在词表内，非法拒写（不改磁盘），避免把界面认不出的键值落盘。
func validateThemePresetPatch(p *port.SettingsPatch) error {
	if p.ThemePreset == "" {
		return nil
	}
	preset, ok := port.CanonicalThemePreset(p.ThemePreset)
	if !ok {
		return errors.New(i18n.Tf("cmd.settings.err.theme_preset", "preset", strconv.Quote(p.ThemePreset)))
	}
	p.ThemePreset = preset
	return nil
}

// persistSettingsTextKeys 无内核命令覆盖的键一次泛键改写（ui.theme/hotkey + D90 三
// 旋钮 scale/font_size/window_width/window_height。D110②：provider/base_url/api_key
// 由 ProviderManager.Apply 全量写回，不在此列。有覆盖的键由命令各自写回，cfgWriteMu
// 串行防丢更新）。
// theme 先归一校验（"" → system），非法值拒写防写入磁盘；旋钮数值原样写入磁盘（UI 侧
// clampWindowPx/clampKnobs 统一夹取，config 侧不重复校验）。
func persistSettingsTextKeys(cfgPath string, p uiapi.SettingsPatch) error {
	switch p.Theme {
	case "":
		p.Theme = "system"
	case "system", "light", "dark":
	default:
		return errors.New(i18n.Tf("cmd.settings.err.theme", "theme", strconv.Quote(p.Theme)))
	}
	// 配色预设（THEME）：空 = 不改；非空按词表校验归一，词表外拒写。
	if err := validateThemePresetPatch(&p); err != nil {
		return err
	}
	// 界面语言（D275/§7.8）：三态归一（"" = auto），枚举外拒写——与启动期 i18n.Parse 用
	// 同一个解析器，界面存得进去的值必定过得了下次启动的校验。
	sel, err := i18n.Parse(p.Lang)
	if err != nil {
		return err
	}
	p.Lang = string(sel)
	// 输入框占位文字（D279/§7.8）：折成单行；超长拒写——与界面侧同一组常量
	// （port.SettingsPlaceholderMax），存得进去的值必定过得了下次启动的同一条归一。
	if p.Placeholder, err = placeholderForWrite(p.Placeholder); err != nil {
		return err
	}
	// 回答镜像文件（output.file）：去空白并拒控制字符；非空且是已有目录时拒写。
	if err := normalizeOutputFile(cfgPath, &p); err != nil {
		return err
	}
	if err := validatePromptModules(p.PromptModules); err != nil {
		return err
	}
	// MODE-2：默认档与判据落位按启动期同一套词表归一，词表外拒写。
	if err := normalizePromptModes(&p); err != nil {
		return err
	}
	// 降级链（D176）：仅当 patch 带链（nil = 本条路径不管链）时才校验与写回；
	// 高级页整文件替换时跳过校验（那时 facts 来自用户手写的文件本身）。
	if p.Fallback != nil && p.RawJSON == "" {
		if err := validateFallbackChain(cfgPath, p.Fallback); err != nil {
			return err
		}
	}
	// 语音（D179）：引用的 provider 必须存在、配了服务就要有模型名，语种只认三档。
	// 高级页整文件替换时跳过（与降级链同规则：那一份配置以用户手写的文件为准）。
	if p.RawJSON == "" {
		if err := validateAudioSettings(cfgPath, p); err != nil {
			return err
		}
		// 联网（D200）：kind / 借用的对话 provider / 数值范围，与启动期 normalizeWeb 同规则。
		if err := validateWebSettings(cfgPath, p); err != nil {
			return err
		}
	}
	if err := normalizePatchPermMax(&p); err != nil {
		return err
	}
	if p.RawJSON != "" {
		// 高级页：整文件替换——JSON 对象校验后原子写（cfgWriteMu 串行与其他
		// 写回互斥）；原文即最终态，未知键天然保留。后续 mutate 在新文件上照常叠加
		// 本 patch 的其余键（读-改-写重新读盘，规则一致）。
		if err := writeRawConfig(cfgPath, p.RawJSON); err != nil {
			return err
		}
	}
	// 采样参数（D204）：只有设置窗整段提交时才管这一段（窄写回不碰采样）。写前跑一遍
	// 启动期同一条 normalize——写入磁盘的配置必须能过启动校验，否则重启后连对话都起不来。
	var sampling samplingConfig
	if p.SamplingSet && p.RawJSON == "" {
		var err error
		if sampling, err = formSampling(p); err != nil {
			return err
		}
		if err := validateSamplingSettings(cfgPath, sampling); err != nil {
			return err
		}
	}
	if err := validateToolAndConfigExtras(p); err != nil {
		return err
	}
	if err := validateToolsPatch(p); err != nil {
		return err
	}
	if err := validateContextPatch(p); err != nil {
		return err
	}
	if err := validateDeferPatch(p); err != nil {
		return err
	}
	if err := validateSessionPatch(cfgPath, p); err != nil {
		return err
	}
	return persistConfig(cfgPath, func(generic map[string]any) {
		applySettingsPatch(generic, p, sampling)
	})
}

// normalizePromptModes 按启动期同一套词表归一默认档与判据落位（空 = 本路径不管这两项）。
func normalizePromptModes(p *uiapi.SettingsPatch) error {
	switch strings.ToLower(strings.TrimSpace(p.PromptMode)) {
	case "":
	case "a", "b", "c":
		p.PromptMode = strings.ToLower(strings.TrimSpace(p.PromptMode))
	default:
		return fmt.Errorf("%s", i18n.Tf("cmd.config.err.mode", "value", p.PromptMode))
	}
	switch strings.ToLower(strings.TrimSpace(p.PromptModeForm)) {
	case "":
	case "resident", "inline", "off":
		p.PromptModeForm = strings.ToLower(strings.TrimSpace(p.PromptModeForm))
	default:
		return fmt.Errorf("%s", i18n.Tf("cmd.config.err.mode_form", "value", p.PromptModeForm))
	}
	return nil
}

// normalizeOutputFile 归一设置提交的 output.file：去空白、拒控制字符；非空时按
// profile 目录解析并拒绝指向已有目录（写文件必然失败）。
func normalizeOutputFile(cfgPath string, p *uiapi.SettingsPatch) error {
	clean, ok := port.CleanOutputFilePath(p.OutputFile)
	if !ok {
		return errors.New(i18n.T("cmd.settings.err.output_file"))
	}
	p.OutputFile = clean
	if clean == "" {
		return nil
	}
	resolved := clean
	if !filepath.IsAbs(resolved) {
		resolved = filepath.Join(filepath.Dir(cfgPath), resolved)
	}
	if st, err := os.Stat(resolved); err == nil && st.IsDir() {
		return errors.New(i18n.Tf("cmd.settings.err.output_file_is_dir", "path", clean))
	}
	return nil
}

// applySettingsPatch 把设置窗的一段 patch 写进配置映射。抽出来只搬写回动作，
// 归一、校验与整文件替换仍留在调用方：写盘顺序和 cfgWriteMu 的保护范围不能变。
func applySettingsPatch(generic map[string]any, p uiapi.SettingsPatch, sampling samplingConfig) {
	uiSec, _ := generic["ui"].(map[string]any)
	if uiSec == nil {
		uiSec = map[string]any{}
		generic["ui"] = uiSec
	}
	uiSec["theme"] = p.Theme
	if p.ThemePreset != "" {
		uiSec["theme_preset"] = p.ThemePreset
	}
	uiSec["lang"] = p.Lang
	// PERM：权限上限写进 permissions.max（空 = 删键，不设上限）。
	if p.PermMaxSet {
		perms, _ := generic["permissions"].(map[string]any)
		if p.PermMax == "" {
			if perms != nil {
				delete(perms, "max")
			}
		} else {
			if perms == nil {
				perms = map[string]any{}
				generic["permissions"] = perms
			}
			perms["max"] = p.PermMax
		}
	}
	uiSec["input_placeholder"] = p.Placeholder
	uiSec["hotkey"] = p.Hotkey
	uiSec["scale"] = p.Scale
	uiSec["font_size"] = p.FontSize
	uiSec["window_width"] = p.WindowWidth
	uiSec["window_height"] = p.WindowHeight
	// 运行日志级别（§7.9）：空 = 不改；写显式值（info 也写），下次启动按它定级别。
	if p.LogLevel != "" {
		uiSec["log_level"] = p.LogLevel
	}
	// 输入栏三键（§5.19）：空键删掉，三键都空则整段删——「键缺失 = 用缺省」的语义
	// 只能靠删键表达，写空串会留下一个空壳。
	if p.KeysSet {
		keys := map[string]any{}
		if v := strings.TrimSpace(p.KeySend); v != "" {
			keys["send"] = v
		}
		if v := strings.TrimSpace(p.KeySteer); v != "" {
			keys["steer"] = v
		}
		if v := strings.TrimSpace(p.KeyNewline); v != "" {
			keys["newline"] = v
		}
		if len(keys) == 0 {
			delete(uiSec, "keys")
		} else {
			uiSec["keys"] = keys
		}
	}
	// 图错回写（MERMAID-2）：auto 是缺省，删键即回到 auto；off 才落显式值。
	if p.DiagramSet {
		if p.DiagramRepairOff {
			dSec, _ := uiSec["diagram"].(map[string]any)
			if dSec == nil {
				dSec = map[string]any{}
				uiSec["diagram"] = dSec
			}
			dSec["repair"] = "off"
		} else {
			delete(uiSec, "diagram")
		}
	}
	// 输出（布尔无留空语义，恒写）。
	outSec, _ := generic["output"].(map[string]any)
	if outSec == nil {
		outSec = map[string]any{}
		generic["output"] = outSec
	}
	outSec["notify"] = p.Notify
	outSec["tts"] = p.TTS
	outSec["file"] = p.OutputFile
	applyAudioPatch(generic, p)
	// 限额（数值 0 = 不改，表单留空规则）。
	limSec, _ := generic["limits"].(map[string]any)
	if limSec == nil {
		limSec = map[string]any{}
		generic["limits"] = limSec
	}
	if p.MaxTurns > 0 {
		limSec["max_turns"] = p.MaxTurns
	}
	if p.MaxContextTokens > 0 {
		limSec["max_context_tokens"] = p.MaxContextTokens
	}
	if p.CompactThreshold > 0 {
		// 新键是真源：config 里写了 context.manage.compact.threshold 就回写那里，否则
		// 设置页一保存就变成「两处都写」，下次启动撞双写报错。
		written := false
		if ctxSec, ok := generic["context"].(map[string]any); ok {
			if man, ok := ctxSec["manage"].(map[string]any); ok {
				if comp, ok := man["compact"].(map[string]any); ok {
					if _, has := comp["threshold"]; has {
						comp["threshold"] = p.CompactThreshold
						written = true
					}
				}
			}
		}
		if !written {
			limSec["compact_threshold"] = p.CompactThreshold
		}
	}
	if p.ToolOutputChars > 0 {
		limSec["tool_output_chars"] = p.ToolOutputChars
	}
	if p.ToolTimeoutSec > 0 {
		limSec["tool_timeout_sec"] = p.ToolTimeoutSec
	}
	// 上下文管理（2026-12-03）：mode / 截断参数与常驻注入开关。阈值不在这里写——它
	// 走上面那一段（新键与旧键的优先级在 effectiveThreshold 与 contextManage 里定）。
	if p.ContextSet {
		ctxSec, _ := generic["context"].(map[string]any)
		if ctxSec == nil {
			ctxSec = map[string]any{}
			generic["context"] = ctxSec
		}
		man, _ := ctxSec["manage"].(map[string]any)
		if man == nil {
			man = map[string]any{}
			ctxSec["manage"] = man
		}
		man["mode"] = p.ContextMode
		tr, _ := man["truncate"].(map[string]any)
		if tr == nil {
			tr = map[string]any{}
			man["truncate"] = tr
		}
		tr["strategy"] = p.ContextStrategy
		if p.ContextKeepTurns != nil {
			tr["keep_recent_turns"] = *p.ContextKeepTurns
		}
		// 常驻注入：设置页只管四个开关位；手写的其它位（如 signals）原样保留。
		writeContextDisabled(ctxSec, p)
	}
	applyManageExtras(generic, p)
	// 备份轮转（D254）：留空（0）= 保持 config 现值，只在填了值时才写键。
	if p.BackupKeep > 0 {
		bSec, _ := generic["backup"].(map[string]any)
		if bSec == nil {
			bSec = map[string]any{}
			generic["backup"] = bSec
		}
		bSec["keep"] = p.BackupKeep
	}
	writeConfigExtras(generic, p)
	writeAutomationConfig(generic, p)
	// 人格（恒写：清空 = 合法语义「内置默认」，D20）。
	generic["system_prompt"] = p.SystemPrompt
	// 人格模块树（D144，恒全量写）：modules = name → {text?, children?[]}，persona = 有序引用。
	pSec, _ := generic["prompts"].(map[string]any)
	if pSec == nil {
		pSec = map[string]any{}
		generic["prompts"] = pSec
	}
	mods := map[string]any{}
	for _, m := range p.PromptModules {
		name := strings.TrimSpace(m.Name)
		if name == "" {
			continue // 未填名的新增行 = 尚未创建
		}
		node := map[string]any{}
		if text := strings.TrimSpace(m.Text); text != "" {
			node["text"] = m.Text
		}
		if children := cleanRefs(m.Children); len(children) > 0 {
			node["children"] = children
		}
		mods[name] = node
	}
	pSec["modules"] = mods
	pSec["persona"] = cleanRefs(p.PromptPersona)
	// MODE-2：默认档与判据落位。空 = 这条写路径不管（窄写回只交人格时不能把档位拨回默认）。
	// 两项都只被建会话读取，写盘后下次新建会话生效。
	if p.PromptMode != "" {
		pSec["mode"] = p.PromptMode
	}
	if p.PromptModeForm != "" {
		pSec["mode_form"] = p.PromptModeForm
	}
	// 降级链（D176 规则三）：恒全量写（空 = 清空）；链条目 {provider, model?}。
	if p.Fallback != nil {
		fbs := make([]any, 0, len(p.Fallback))
		for _, l := range p.Fallback {
			entry := map[string]any{"provider": strings.TrimSpace(l.Provider)}
			if m := strings.TrimSpace(l.Model); m != "" {
				entry["model"] = m
			}
			fbs = append(fbs, entry)
		}
		model := modelSection(generic)
		model["fallback"] = fbs
	}
	// 联网（D200）：提供商列表恒全量写（nil = 这条路径不管联网）；本地抓取参数
	// 数值 0 = 不改、布尔恒写。
	writeWebSection(generic, p)
	// 采样参数（D204）：整段替换（空 = 删掉该段 = 全不发送）。
	if p.SamplingSet {
		writeSamplingSection(generic, sampling)
	}
	writeToolsSection(generic, p)
	applySessionPatch(generic, p)
}

// applyManageExtras 上下文管理的两个比例与自定义压缩提示词。与 ContextSet 分开写：
// 这几项各自有独立的「空 / 0 = 不改」语义，不该被「这次保存管不管档位」绑住。
// warn_at 只对「不处理」档有意义、target_ratio 只对「截断」档有意义，但都照写——
// 档位随时可能切回来，值不该丢。
func applyManageExtras(generic map[string]any, p uiapi.SettingsPatch) {
	if p.WarnAt <= 0 && p.TargetRatio <= 0 && p.CompactPromptFile == nil {
		return
	}
	ctxSec, _ := generic["context"].(map[string]any)
	if ctxSec == nil {
		ctxSec = map[string]any{}
		generic["context"] = ctxSec
	}
	man, _ := ctxSec["manage"].(map[string]any)
	if man == nil {
		man = map[string]any{}
		ctxSec["manage"] = man
	}
	if p.WarnAt > 0 {
		man["warn_at"] = p.WarnAt
	}
	if p.TargetRatio > 0 {
		tr, _ := man["truncate"].(map[string]any)
		if tr == nil {
			tr = map[string]any{}
			man["truncate"] = tr
		}
		tr["target_ratio"] = p.TargetRatio
	}
	if p.CompactPromptFile != nil {
		path := strings.TrimSpace(*p.CompactPromptFile)
		comp, _ := man["compact"].(map[string]any)
		if path == "" {
			if comp != nil {
				delete(comp, "prompt_file")
			}
			return
		}
		if comp == nil {
			comp = map[string]any{}
			man["compact"] = comp
		}
		comp["prompt_file"] = path
	}
}

// applySessionPatch 会话标题、时间感知、文档解析、角色投影四组（「对话」「角色」两页）。
// 都写显式值而不是删键：这几项的默认值是「开」或「发」，删键会被读成默认，用户关掉
// 之后又被打开。lore 的两个数值 0 表示「按内置缺省」，所以只在 > 0 时才落键。
func applySessionPatch(generic map[string]any, p uiapi.SettingsPatch) {
	if p.TitleEnabled != nil {
		sec, _ := generic["title"].(map[string]any)
		if sec == nil {
			sec = map[string]any{}
			generic["title"] = sec
		}
		sec["enabled"] = *p.TitleEnabled
	}
	if p.ClockMode != "" {
		sec, _ := generic["clock"].(map[string]any)
		if sec == nil {
			sec = map[string]any{}
			generic["clock"] = sec
		}
		sec["mode"] = p.ClockMode
	}
	if p.FilesSet {
		sec, _ := generic["files"].(map[string]any)
		if sec == nil {
			sec = map[string]any{}
			generic["files"] = sec
		}
		// purpose 的空串是有效取值（显式不上传），照写。
		sec["purpose"] = p.FilesPurpose
		if p.FilesTTLHours != nil {
			sec["ttl_seconds"] = *p.FilesTTLHours * 3600
		}
	}
	if !p.CharacterSet {
		return
	}
	sec, _ := generic["characters"].(map[string]any)
	if sec == nil {
		sec = map[string]any{}
		generic["characters"] = sec
	}
	sec["prefer_system_prompt"] = p.CharPreferSystemPrompt
	sec["apply_post_history"] = p.CharApplyPostHistory
	sec["inject_constant_book"] = p.CharInjectConstantBook
	sec["inject_examples"] = p.CharInjectExamples
	if p.LoreEnabled != nil {
		lore, _ := sec["lore"].(map[string]any)
		if lore == nil {
			lore = map[string]any{}
			sec["lore"] = lore
		}
		lore["enabled"] = *p.LoreEnabled
		if p.LoreScanDepth > 0 {
			lore["scan_depth"] = p.LoreScanDepth
		}
		if p.LoreBudgetRatio > 0 {
			lore["budget_ratio"] = p.LoreBudgetRatio
		}
	}
}

// applyAudioPatch 写语音与语音输入两段。asr / tts 的空值语义只在这里用，
// 所以连两个内部助手一起留在函数内，不提到包级；调用顺序仍由 applySettingsPatch 定。
func applyAudioPatch(generic map[string]any, p uiapi.SettingsPatch) {
	// 语音（D179/D222，恒全量写）：audio.asr / audio.tts 各自是一份完整配置——
	// provider 空 = 不借任何条目；base_url 空 = 用借来的（即清掉自己的覆盖）。
	// kind 不在此管理（高级页手写的值原样保留），voice/design/style/tags 清空 = 回到缺省。
	//
	// api_key 例外：空 = **保持**原引用（密钥只写不回显，patch 里的空没有「清空」
	// 语义——与 provider 页、联网页同规则）。要换端点又不碰密钥时，用户只会填端点。
	audioSec, _ := generic["audio"].(map[string]any)
	if audioSec == nil {
		audioSec = map[string]any{}
		generic["audio"] = audioSec
	}
	setChannel := func(name string, ch map[string]any) {
		sec, _ := audioSec[name].(map[string]any)
		if sec == nil {
			sec = map[string]any{}
			audioSec[name] = sec
		}
		for k, v := range ch {
			if s, ok := v.(string); ok && strings.TrimSpace(s) == "" {
				delete(sec, k) // 空值不落键（读侧「空 = 缺省」的语义才成立）
				continue
			}
			sec[k] = v
		}
	}
	setKey := func(name, key string) {
		if k := strings.TrimSpace(key); k != "" {
			setChannel(name, map[string]any{"api_key": k})
		}
	}
	setChannel("asr", func() map[string]any {
		m := map[string]any{
			"provider":   p.ASRProvider,
			"base_url":   p.ASRBaseURL,
			"model":      p.ASRModel,
			"model_path": p.ASRModelPath,
		}
		// 协议位留空 = 这条写路径不管协议（高级页手写的值原样保留）。
		// 设置窗保存时循环档恒有值，所以正常改协议不会走到这个分支。
		if k := strings.TrimSpace(p.ASRKind); k != "" {
			m["kind"] = k
		}
		return m
	}())
	setKey("asr", p.ASRKey)
	setChannel("tts", func() map[string]any {
		m := map[string]any{
			"provider": p.TTSProvider,
			"base_url": p.TTSBaseURL,
			"model":    p.TTSModel,
			"voice":    p.TTSVoice,
			"design":   p.TTSDesign,
			"style":    p.TTSStyle,
			"tags":     p.TTSTags,
		}
		if k := strings.TrimSpace(p.TTSKind); k != "" {
			m["kind"] = k
		}
		return m
	}())
	setKey("tts", p.TTSKey)
	inSec, _ := generic["input"].(map[string]any)
	if inSec == nil {
		inSec = map[string]any{}
		generic["input"] = inSec
	}
	lang := strings.TrimSpace(p.ASRLang)
	if lang == "" {
		lang = "auto"
	}
	inSec["language"] = lang
	// 按说话分段（D295）：写显式 true/false——这一项的默认是「开」，删键会让用户
	// 关掉之后又被读成开，所以不能沿用「空值不落键」的规则。VADSet 为假（窄写回）
	// 时整段不动，免得一次人格模板保存就把用户的开关抹掉。
	if p.VADSet {
		vadSec, _ := audioSec["vad"].(map[string]any)
		if vadSec == nil {
			vadSec = map[string]any{}
			audioSec["vad"] = vadSec
		}
		vadSec["enabled"] = p.VADEnabled
	}
}

// validateFallbackChain 降级链校验（D176）：provider 名不得为空、必须存在于
// config 的 providers 列表；二元组不得重复；不得指向当前生效的 primary 当前模型。
// 与启动期 modelConfig.normalize 同规则，只是运行在这里以「设置窗保存前」拦截
// （否则写入磁盘即进入一份启动会被拒的配置）。
func validateFallbackChain(cfgPath string, links []uiapi.FallbackLink) error {
	cfg, err := loadConfig(cfgPath)
	if err != nil {
		return err
	}
	known := map[string]bool{}
	for _, p := range cfg.Model.Providers {
		known[p.Name] = true
	}
	curModel := cfg.Model.Name
	if curModel == "" {
		if pp := cfg.Model.primaryProvider(); pp != nil {
			curModel = pp.models0()
		}
	}
	seen := map[string]bool{}
	for _, l := range links {
		prov := strings.TrimSpace(l.Provider)
		model := strings.TrimSpace(l.Model)
		if prov == "" {
			return errors.New(i18n.T("cmd.settings.err.fallback_required"))
		}
		if !known[prov] {
			return errors.New(i18n.Tf("cmd.settings.err.fallback_unknown", "provider", strconv.Quote(prov)))
		}
		if prov == cfg.Model.Primary && (model == "" || model == curModel) {
			return errors.New(i18n.Tf("cmd.settings.err.fallback_primary", "provider", prov, "model", curModel))
		}
		key := prov + "/" + model
		if seen[key] {
			return errors.New(i18n.Tf("cmd.settings.err.fallback_dup", "key", strconv.Quote(key)))
		}
		seen[key] = true
	}
	return nil
}

// validateAudioSettings 语音配置保存前校验（D179/D222）：一路语音要么借一个存在的
// provider，要么自己填端点；必填项按协议位判定（模型名 / 本地模型文件）。语种只认三档。
// 与启动期的 normalizeAudio 共用同一套判定，只是提前到写入磁盘前——否则写进去的是一份
// 启动会拒的配置。密钥能不能取到不在这里拦（启动时警告并让该能力不可用，其余照常）。
func validateAudioSettings(cfgPath string, p uiapi.SettingsPatch) error {
	cfg, err := loadConfig(cfgPath)
	if err != nil {
		return err
	}
	known := map[string]bool{}
	for _, pc := range cfg.Model.Providers {
		known[pc.Name] = true
	}
	// check 校验「引用的服务存在」，再把这一路交给启动期同一套归一逻辑。
	check := func(name, label, prov, baseURL, key, kind, model, modelPath string, kinds []string) error {
		ch := audioChannel{
			Provider: prov, BaseURL: baseURL, APIKey: key,
			Kind: kind, Model: model, ModelPath: modelPath,
		}
		if p := strings.TrimSpace(prov); p != "" && !known[p] {
			return errors.New(i18n.Tf("cmd.settings.err.audio_unknown",
				"label", label, "provider", strconv.Quote(p)))
		}
		return normalizeAudioChannel(name, &ch, kinds)
	}
	if err := check("audio.asr", i18n.T("cmd.settings.audio.asr_label"), p.ASRProvider, p.ASRBaseURL, p.ASRKey,
		p.ASRKind, p.ASRModel, p.ASRModelPath, asrKinds); err != nil {
		return err
	}
	if err := check("audio.tts", i18n.T("cmd.settings.audio.tts_label"), p.TTSProvider, p.TTSBaseURL, p.TTSKey,
		p.TTSKind, p.TTSModel, "", ttsKinds); err != nil {
		return err
	}
	switch strings.TrimSpace(p.ASRLang) {
	case "", "auto", "zh", "en":
	default:
		return errors.New(i18n.T("cmd.settings.err.lang"))
	}
	return nil
}

// fallbackLinksOf 降级链配置 → 设置窗快照项（model 空 = 该 provider 的缺省模型）。
func fallbackLinksOf(fbs []fallbackEntry) []uiapi.FallbackLink {
	out := make([]uiapi.FallbackLink, 0, len(fbs))
	for _, fb := range fbs {
		out = append(out, uiapi.FallbackLink{Provider: fb.Provider, Model: fb.Model})
	}
	return out
}

// writeRawConfig 高级页整文件替换（D110③）：JSON 对象校验通过才写入磁盘，
// 解析失败报因且原文件不动。
func writeRawConfig(cfgPath, raw string) error {
	var probe map[string]any
	if err := json.Unmarshal([]byte(raw), &probe); err != nil {
		return fmt.Errorf("%s: %w", i18n.T("cmd.settings.err.raw_json"), err)
	}
	cfgWriteMu.Lock()
	defer cfgWriteMu.Unlock()
	if err := writeConfigFile(cfgPath, []byte(raw)); err != nil {
		return fmt.Errorf("%s: %w", i18n.Tf("cmd.settings.err.write_config", "path", cfgPath), err)
	}
	return nil
}

// settingsCommands 内核命令计划：patch 与运行态快照 diff 才发命令（无变更不进
// 转写区）。空值语义：空模型名 = 保持当前不发；空档位 = 清除（/effort off，D34）。
func settingsCommands(cur uiapi.SettingsSnapshot, p uiapi.SettingsPatch) []port.Command {
	var cmds []port.Command
	if p.Permission != "" && p.Permission != cur.Permission {
		cmds = append(cmds, port.Command{Name: "permission", Args: []string{p.Permission}})
	}
	if p.Unattended != cur.Unattended {
		// D185：开关是布尔，命令面要显式档位（无参 = 切换，设置窗必须能表达「设成这个值」）。
		on := "off"
		if p.Unattended {
			on = "on"
		}
		cmds = append(cmds, port.Command{Name: "unattended", Args: []string{on}})
	}
	if p.Model != "" && p.Model != cur.Model {
		cmds = append(cmds, port.Command{Name: "model", Args: []string{p.Model}})
	}
	if p.Think != cur.Think {
		on := "off"
		if p.Think {
			on = "on"
		}
		cmds = append(cmds, port.Command{Name: "think", Args: []string{on}})
	}
	if p.Effort != cur.Effort {
		e := p.Effort
		if e == "" {
			e = "off"
		}
		cmds = append(cmds, port.Command{Name: "effort", Args: []string{e}})
	}
	return cmds
}

// validateContextPatch 上下文管理几项与启动期同一套词表：存得进去的值必定过得了下次
// 启动的校验（与 theme / lang / tools.mode 同一条规矩）。档位与策略拼错会变成「以为选了
// 其实还在原档」，所以这里拒写而不是静默归默认。
func validateContextPatch(p uiapi.SettingsPatch) error {
	if !p.ContextSet {
		return nil
	}
	switch p.ContextMode {
	case "none", "truncate", "compact":
	default:
		return errors.New(i18n.Tf("cmd.settings.err.context_mode", "value", p.ContextMode))
	}
	switch p.ContextStrategy {
	case "oldest", "tool_first":
	default:
		return errors.New(i18n.Tf("cmd.settings.err.context_strategy", "value", p.ContextStrategy))
	}
	if p.ContextKeepTurns != nil && (*p.ContextKeepTurns < 0 || *p.ContextKeepTurns > port.SettingsKeepTurnsMax) {
		return errors.New(i18n.Tf("cmd.settings.err.keep_turns", "max", port.SettingsKeepTurnsMax))
	}
	return nil
}

// validateSessionPatch 会话 / 文档 / 角色 / 工具目录 / 日志 / 三键的写前校验。词表与区间
// 全按启动期同一套判定（clockMode / filesOptions / contextManage / loreOptions /
// ptcLimits / logging.ParseLevel / uicommon.ParseKeyBindings）：存得进去的值必定过得了
// 下次启动，不会出现「设置窗能存、重启却起不来」。
func validateSessionPatch(cfgPath string, p uiapi.SettingsPatch) error {
	switch p.ClockMode {
	case "", "off", "live", "tree":
	default:
		return fmt.Errorf("%s", i18n.Tf("cmd.config.err.clock_mode", "value", strconv.Quote(p.ClockMode)))
	}
	if p.FilesSet {
		switch p.FilesPurpose {
		case "", "text_recognition", "rich_layout_recognition":
		default:
			return fmt.Errorf("%s", i18n.Tf("cmd.config.files.bad_purpose", "value", p.FilesPurpose))
		}
		if p.FilesTTLHours != nil {
			if h := *p.FilesTTLHours; h < 0 || h > port.SettingsFilesTTLHoursMax {
				return fmt.Errorf("%s", i18n.Tf("cmd.config.files.bad_ttl", "value", h*3600))
			}
		}
	}
	for _, r := range []struct {
		key string
		v   float64
	}{
		{"warn_at", p.WarnAt},
		{"target_ratio", p.TargetRatio},
	} {
		if r.v != 0 && (r.v <= 0 || r.v >= 1) {
			return fmt.Errorf("%s", i18n.Tf("cmd.config.err.context_ratio", "key", r.key, "value", r.v))
		}
	}
	// 压缩提示词：相对路径按 profile 目录（config.json 所在目录）解析，与启动期同规则。
	// 读不到就拒写——写进去的是一份启动会被拒的配置。
	if p.CompactPromptFile != nil {
		if path := strings.TrimSpace(*p.CompactPromptFile); path != "" {
			full := path
			if !filepath.IsAbs(full) {
				full = filepath.Join(filepath.Dir(cfgPath), full)
			}
			if _, err := os.ReadFile(full); err != nil {
				return fmt.Errorf("%s", i18n.Tf("cmd.config.err.context_prompt_file", "path", path, "err", err))
			}
		}
	}
	if p.LoreScanDepth < 0 || p.LoreScanDepth > port.SettingsLoreScanMax {
		return errors.New(i18n.T("cmd.config.err_lore_scan_depth"))
	}
	if p.LoreBudgetRatio < 0 || p.LoreBudgetRatio > 1 {
		return errors.New(i18n.T("cmd.config.err_lore_budget"))
	}
	if p.CatalogTokens != nil {
		if n := *p.CatalogTokens; n < 0 || n > port.SettingsCatalogTokensMax {
			return errors.New(i18n.Tf("cmd.config.err.ptc_limits", "key", "catalog_tokens",
				"value", n, "lo", 0, "hi", port.SettingsCatalogTokensMax))
		}
	}
	switch p.LogLevel {
	case "", "debug", "info", "warn", "error":
	default:
		return errors.New(i18n.Tf("cmd.settings.err.log_level", "value", strconv.Quote(p.LogLevel)))
	}
	if p.KeysSet {
		if _, err := uicommon.ParseKeyBindings(p.KeySend, p.KeySteer, p.KeyNewline); err != nil {
			return fmt.Errorf("%s: %w", i18n.T("cmd.settings.err.keys"), err)
		}
	}
	return nil
}

// validateDeferPatch 折叠名单里的空白名字是写坏了，不是「全部不折叠」——与启动期
// `tools.defer` 对空白键的判定同一口径。
func validateDeferPatch(p uiapi.SettingsPatch) error {
	if !p.DeferSet {
		return nil
	}
	for _, list := range [][]string{p.DeferFold, p.DeferUnfold} {
		for _, name := range list {
			if strings.TrimSpace(name) == "" {
				return errors.New(i18n.T("cmd.settings.err.defer_name"))
			}
		}
	}
	return nil
}

// validateToolsPatch 工具页两组装配期配置的写前校验（呈现模式与 decide；词表与区间
// 与启动期归一化同规则——config_decide.go 的 decideOptions / toolsConfig.toolsMode），
// 写进去的值必须过得了下次启动的校验。
func validateToolsPatch(p uiapi.SettingsPatch) error {
	if p.ToolsMode != "" {
		switch p.ToolsMode {
		case "native", "ptc":
		default:
			return errors.New(i18n.Tf("cmd.config.err.tools_mode", "value", strconv.Quote(p.ToolsMode)))
		}
	}
	if !p.DecideSet {
		return nil
	}
	switch p.DecideMode {
	case "off", "shadow", "on":
	default:
		return errors.New(i18n.Tf("cmd.config.err.decide_mode", "value", strconv.Quote(p.DecideMode)))
	}
	type rng struct {
		key      string
		n        int
		min, max int
	}
	for _, r := range []rng{
		{"decide.timeout_ms", p.DecideTimeoutMS, port.SettingsDecideTimeoutMin, port.SettingsDecideTimeoutMax},
		{"decide.task_chars", p.DecideTaskChars, 0, port.SettingsDecideTaskCharsMax},
	} {
		if r.n != 0 && (r.n < r.min || r.n > r.max) {
			return errors.New(i18n.Tf("cmd.config.err.decide_range",
				"key", r.key, "min", r.min, "max", r.max))
		}
	}
	type frng struct {
		key    string
		v, max float64
	}
	for _, r := range []frng{
		{"decide.allow.risk_below", p.DecideRiskBelow, port.SettingsDecideRiskBelowMax},
		{"decide.allow.human_below", p.DecideHumanBelow, port.SettingsDecideHumanBelowMax},
		{"decide.deny.human_above", p.DecideHumanAbove, port.SettingsDecideHumanAboveMax},
	} {
		if r.v != 0 && r.v > r.max {
			return errors.New(i18n.Tf("cmd.config.err.decide_range",
				"key", r.key, "min", 0, "max", r.max))
		}
	}
	return nil
}

// writeToolsSection 把工具页两段写进配置映射（键级语义：文本空 = 不写该键——清空走
// 高级页；数值 0 = 不改；布尔带指针才写；api_key 非空才写，只写不回显、留空 = 保持
// 原引用）。decide 段不存在即创建；DecideSet 才动这一段——没改过的保存不得顺手创建
// 段（段缺失 = 实验功能「不存在」的默认形态）。
func writeToolsSection(generic map[string]any, p uiapi.SettingsPatch) {
	if p.ToolsMode != "" {
		tSec, _ := generic["tools"].(map[string]any)
		if tSec == nil {
			tSec = map[string]any{}
			generic["tools"] = tSec
		}
		tSec["mode"] = p.ToolsMode
	}
	// 工具折叠（TSC-4）：界面管理的口径是「MCP 默认折叠 + 例外名单」，所以这张表
	// 恒带 `mcp:*: true`；用户手写在高级页的其它折叠项（DeferFold）原样保留。
	if p.DeferSet {
		tSec, _ := generic["tools"].(map[string]any)
		if tSec == nil {
			tSec = map[string]any{}
			generic["tools"] = tSec
		}
		rules := map[string]any{"mcp:*": true}
		for _, name := range p.DeferFold {
			rules[strings.TrimSpace(name)] = true
		}
		for _, name := range p.DeferUnfold {
			rules[strings.TrimSpace(name)] = false
		}
		tSec["defer"] = rules
	}
	// 工具目录（TSC-3）：预算与恒列名单。显式空数组是有效取值「一个都不 pin」，
	// 所以用 []any{} 而不是跳过——写回侧与启动期对「键缺失 / 显式空表」判定不同。
	if p.CatalogTokens != nil || p.Pinned != nil {
		tSec, _ := generic["tools"].(map[string]any)
		if tSec == nil {
			tSec = map[string]any{}
			generic["tools"] = tSec
		}
		ptc, _ := tSec["ptc"].(map[string]any)
		if ptc == nil {
			ptc = map[string]any{}
			tSec["ptc"] = ptc
		}
		if p.CatalogTokens != nil {
			ptc["catalog_tokens"] = *p.CatalogTokens
		}
		if p.Pinned != nil {
			list := make([]any, 0, len(*p.Pinned))
			for _, name := range *p.Pinned {
				list = append(list, strings.TrimSpace(name))
			}
			ptc["pinned"] = list
		}
	}
	if !p.DecideSet {
		return
	}
	dSec, _ := generic["decide"].(map[string]any)
	if dSec == nil {
		dSec = map[string]any{}
		generic["decide"] = dSec
	}
	dSec["mode"] = p.DecideMode
	for k, v := range map[string]string{
		"base_url": p.DecideBaseURL,
		"api_key":  p.DecideKey,
		"model":    p.DecideModel,
	} {
		if s := strings.TrimSpace(v); s != "" {
			dSec[k] = s
		}
	}
	if p.DecideTimeoutMS != 0 {
		dSec["timeout_ms"] = p.DecideTimeoutMS
	}
	if p.DecideTaskChars != 0 {
		dSec["task_chars"] = p.DecideTaskChars
	}
	if p.DecideWarmup != nil {
		dSec["warmup"] = *p.DecideWarmup
	}
	allow, _ := dSec["allow"].(map[string]any)
	if allow == nil {
		allow = map[string]any{}
		dSec["allow"] = allow
	}
	if p.DecideRiskBelow != 0 {
		allow["risk_below"] = p.DecideRiskBelow
	}
	if p.DecideHumanBelow != 0 {
		allow["human_below"] = p.DecideHumanBelow
	}
	deny, _ := dSec["deny"].(map[string]any)
	if deny == nil {
		deny = map[string]any{}
		dSec["deny"] = deny
	}
	if p.DecideDenyEnabled != nil {
		deny["enabled"] = *p.DecideDenyEnabled
	}
	if p.DecideHumanAbove != 0 {
		deny["human_above"] = p.DecideHumanAbove
	}
}

// budgetCurrencyText 读侧归一花费预算币种：空 = USD。
func budgetCurrencyText(v string) string {
	if c := strings.ToUpper(strings.TrimSpace(v)); c != "" {
		return c
	}
	return port.CurrencyUSD
}

// budgetSoftRatioText 读侧归一软线比例：0/缺省 = 0.8。
func budgetSoftRatioText(v float64) float64 {
	if v == 0 {
		return budgetDefaultSoftRatio
	}
	return v
}

// delegateTimeoutText 等读侧给外部代理限额的生效值（键缺失回端口缺省，与 delegateOptions 同规则）。
func delegateTimeoutText(v *int) int {
	if v != nil {
		return *v
	}
	return int(port.DefaultDelegateTimeout / time.Second)
}

func delegateMaxConcurrentText(n int) int {
	if n > 0 {
		return n
	}
	return port.DefaultDelegateMaxConcurrent
}

func delegateMaxTotalText(n int) int {
	if n > 0 {
		return n
	}
	return port.DefaultDelegateMaxTotal
}

func delegateOutsideReadText(v *int) int {
	if v != nil {
		return *v
	}
	return port.DefaultDelegateOutsideReadAsks
}

func delegateTerminalText(v *bool) bool {
	if v != nil {
		return *v
	}
	return true
}

func delegateTerminalAskText(v *int) int {
	if v != nil {
		return *v
	}
	return port.DefaultDelegateTerminalAsks
}

// readSignalsSnapshot 信号配置 → 快照字段：mode 归一 observe / auto（缺省 observe），
// 配额缺键按 0 回填（写回时会显式给出），agent 缺失时除全局日预算外全为默认。
func readSignalsSnapshot(snap *uiapi.SettingsSnapshot, raw *textSettings) {
	snap.SignalsBudgetGlobalPerDayUSD = raw.Signals.BudgetGlobalPerDayUSD
	snap.SignalsAgentMode = "observe"
	a := raw.Signals.Agent
	if a == nil {
		return
	}
	if strings.EqualFold(strings.TrimSpace(a.Mode), "auto") {
		snap.SignalsAgentMode = "auto"
	}
	snap.SignalsTopics = append([]string(nil), a.Topics...)
	if a.Quota.PerHour != nil {
		snap.SignalsQuotaPerHour = *a.Quota.PerHour
	}
	if a.Quota.PerDayUnanswered != nil {
		snap.SignalsQuotaPerDayUnanswered = *a.Quota.PerDayUnanswered
	}
	snap.SignalsBudgetPerDayUSD = a.Budget.PerDayUSD
}

// validateToolAndConfigExtras 校验预算、更新源与外部代理限额（与启动期同一套规则，
// 写盘前拦住存进去重启就报错的取值）。
func validateToolAndConfigExtras(p uiapi.SettingsPatch) error {
	if p.BudgetSet {
		cur := strings.ToUpper(strings.TrimSpace(p.BudgetCurrency))
		if cur != "" && !isCurrencyCode(cur) {
			return errors.New(i18n.Tf("cmd.config.err.budget_currency", "cur", cur))
		}
		if p.BudgetDaily < 0 || p.BudgetSessionDaily < 0 ||
			math.IsNaN(p.BudgetDaily) || math.IsNaN(p.BudgetSessionDaily) ||
			math.IsInf(p.BudgetDaily, 0) || math.IsInf(p.BudgetSessionDaily, 0) {
			return errors.New(i18n.T("cmd.config.err.budget_negative"))
		}
		r := p.BudgetSoftRatio
		if r == 0 {
			r = budgetDefaultSoftRatio
		}
		if math.IsNaN(r) || r <= 0 || r > 1 {
			return errors.New(i18n.Tf("cmd.config.err.budget_soft", "ratio", r))
		}
	}
	if p.UpdateSet && strings.TrimSpace(p.UpdateRepo) != "" {
		if _, _, err := releasegh.ParseRepo(p.UpdateRepo); err != nil {
			return errors.New(i18n.T("cmd.settings.err.update_repo"))
		}
	}
	if d := p.DelegateLimits; d != nil {
		if d.TimeoutSec != nil {
			n := *d.TimeoutSec
			if n < 0 {
				return errors.New(i18n.Tf("cmd.config.err.delegate_timeout_neg", "n", n))
			}
			if time.Duration(n)*time.Second > port.MaxDelegateTimeout {
				return errors.New(i18n.Tf("cmd.config.err.delegate_timeout_max",
					"max", int(port.MaxDelegateTimeout/time.Second), "n", n))
			}
		}
		if (d.MaxConcurrent != nil && *d.MaxConcurrent < 0) || (d.MaxTotal != nil && *d.MaxTotal < 0) {
			return errors.New(i18n.T("cmd.config.err.delegate_negative"))
		}
		if d.OutsideReadMax != nil && *d.OutsideReadMax < port.DelegateOutsideReadUnlimited {
			return errors.New(i18n.Tf("cmd.config.err.delegate_outside_read",
				"n", *d.OutsideReadMax, "min", port.DelegateOutsideReadUnlimited))
		}
		if d.TerminalAskMax != nil && *d.TerminalAskMax < port.DelegateTerminalAskUnlimited {
			return errors.New(i18n.Tf("cmd.config.err.delegate_terminal_ask",
				"n", *d.TerminalAskMax, "min", port.DelegateTerminalAskUnlimited))
		}
	}
	if err := validateAutomationPatch(p); err != nil {
		return err
	}
	return nil
}

// validateAutomationPatch 校验 tasks / signals 两段（与启动期 normalizeTasks /
// normalizeSignals 同一套规则：并发正整数、mode 两档、话题可订阅、配额与预算非负）。
func validateAutomationPatch(p uiapi.SettingsPatch) error {
	if p.TasksSet && p.TasksMaxConcurrent < 1 {
		return fmt.Errorf("%s", i18n.Tf("cmd.config.err.tasks_max_concurrent", "value", p.TasksMaxConcurrent))
	}
	if !p.SignalsSet {
		return nil
	}
	if badFloat(p.SignalsBudgetGlobalPerDayUSD) || badFloat(p.SignalsBudgetPerDayUSD) {
		return errors.New(i18n.T("cmd.config.err.signal_budget"))
	}
	mode := strings.ToLower(strings.TrimSpace(p.SignalsAgentMode))
	if mode != "" && mode != "observe" && mode != "auto" {
		return errors.New(i18n.Tf("cmd.config.err.signal_mode", "value", p.SignalsAgentMode))
	}
	seen := map[string]bool{}
	for _, raw := range p.SignalsTopics {
		t := strings.TrimSpace(raw)
		if t == "" || seen[t] {
			continue
		}
		if !port.SubscribableSignalTopic(t) {
			return errors.New(i18n.Tf("cmd.config.err.signal_topic", "value", raw))
		}
		seen[t] = true
	}
	if p.SignalsQuotaPerHour < 0 || p.SignalsQuotaPerDayUnanswered < 0 {
		return errors.New(i18n.T("cmd.config.err.signal_quota_negative"))
	}
	return nil
}

// badFloat 非有限数或负数（预算类配置统一拒收）。
func badFloat(v float64) bool {
	return math.IsNaN(v) || math.IsInf(v, 0) || v < 0
}

// writeConfigExtras 写回预算、桌面操作、更新源与外部代理限额四段（budget/computer/
// update/delegate）；各自只在 patch 带对应字段时碰 config，窄写回不误伤。
func writeConfigExtras(generic map[string]any, p uiapi.SettingsPatch) {
	if p.BudgetSet {
		bSec, _ := generic["budget"].(map[string]any)
		if bSec == nil {
			bSec = map[string]any{}
			generic["budget"] = bSec
		}
		cur := strings.ToUpper(strings.TrimSpace(p.BudgetCurrency))
		if cur == "" {
			cur = port.CurrencyUSD
		}
		r := p.BudgetSoftRatio
		if r == 0 {
			r = budgetDefaultSoftRatio
		}
		bSec["currency"] = cur
		bSec["daily"] = p.BudgetDaily
		bSec["session_daily"] = p.BudgetSessionDaily
		bSec["soft_ratio"] = r
	}
	if p.ComputerSet {
		cSec, _ := generic["computer"].(map[string]any)
		if cSec == nil {
			cSec = map[string]any{}
			generic["computer"] = cSec
		}
		cSec["enabled"] = p.ComputerEnabled
	}
	if p.UpdateSet {
		uSec, _ := generic["update"].(map[string]any)
		if uSec == nil {
			uSec = map[string]any{}
		}
		if p.UpdateEnabled != nil {
			if *p.UpdateEnabled {
				delete(uSec, "enabled")
			} else {
				uSec["enabled"] = false
			}
		}
		if repo := strings.TrimSpace(p.UpdateRepo); repo == "" {
			delete(uSec, "repo")
		} else {
			uSec["repo"] = repo
		}
		if len(uSec) == 0 {
			delete(generic, "update")
		} else {
			generic["update"] = uSec
		}
	}
	if d := p.DelegateLimits; d != nil {
		dSec, _ := generic["delegate"].(map[string]any)
		if dSec == nil {
			dSec = map[string]any{}
			generic["delegate"] = dSec
		}
		if d.TimeoutSec != nil {
			dSec["timeout_sec"] = *d.TimeoutSec
		}
		if d.MaxConcurrent != nil {
			dSec["max_concurrent"] = *d.MaxConcurrent
		}
		if d.MaxTotal != nil {
			dSec["max_total"] = *d.MaxTotal
		}
		if d.OutsideReadMax != nil {
			dSec["outside_read_max"] = *d.OutsideReadMax
		}
		if d.Terminal != nil {
			dSec["terminal"] = *d.Terminal
		}
		if d.TerminalAskMax != nil {
			dSec["terminal_ask_max"] = *d.TerminalAskMax
		}
	}
}

// writeAutomationConfig 写回自动化页的 tasks / signals 两段：只在 patch 带对应 Set 位时
// 碰 config（窄写回不误伤）。tasks 的两项布尔缺省为开，开 = 删键回到缺省形状。
// signals.agent 原本缺失且这次的值全是缺省（observe、无话题、零配额与预算）时不创建，
// 避免在别的页保存一次就把显式订阅与 signal_history 工具顺手打开。
func writeAutomationConfig(generic map[string]any, p uiapi.SettingsPatch) {
	if p.TasksSet {
		tSec, _ := generic["tasks"].(map[string]any)
		if tSec == nil {
			tSec = map[string]any{}
		}
		if p.TasksNotify {
			delete(tSec, "notify")
		} else {
			tSec["notify"] = false
		}
		if p.TasksAutoBackground {
			delete(tSec, "auto_background")
		} else {
			tSec["auto_background"] = false
		}
		tSec["max_concurrent"] = p.TasksMaxConcurrent
		generic["tasks"] = tSec
	}
	if p.SignalsSet {
		sSec, _ := generic["signals"].(map[string]any)
		if sSec == nil {
			sSec = map[string]any{}
		}
		sSec["budget_global_per_day_usd"] = p.SignalsBudgetGlobalPerDayUSD
		writeSignalsAgent(sSec, p)
		generic["signals"] = sSec
	}
}

// writeSignalsAgent 写 signals.agent：保留原有未识别键，更新 mode / topics / quota / budget。
func writeSignalsAgent(sSec map[string]any, p uiapi.SettingsPatch) {
	mode := strings.ToLower(strings.TrimSpace(p.SignalsAgentMode))
	if mode == "" {
		mode = "observe"
	}
	topics := cleanTopicList(p.SignalsTopics)
	aSec, had := sSec["agent"].(map[string]any)
	if aSec == nil {
		aSec = map[string]any{}
	}
	nonDefault := mode == "auto" || len(topics) > 0 || p.SignalsQuotaPerHour > 0 ||
		p.SignalsQuotaPerDayUnanswered > 0 || p.SignalsBudgetPerDayUSD > 0
	if !had && !nonDefault {
		delete(sSec, "agent")
		return
	}
	aSec["mode"] = mode
	if len(topics) > 0 {
		aSec["topics"] = topics
	} else {
		delete(aSec, "topics")
	}
	quota, _ := aSec["quota"].(map[string]any)
	if quota == nil {
		quota = map[string]any{}
	}
	quota["per_hour"] = p.SignalsQuotaPerHour
	quota["per_day_unanswered"] = p.SignalsQuotaPerDayUnanswered
	aSec["quota"] = quota
	budget, _ := aSec["budget"].(map[string]any)
	if budget == nil {
		budget = map[string]any{}
	}
	budget["per_day_usd"] = p.SignalsBudgetPerDayUSD
	aSec["budget"] = budget
	sSec["agent"] = aSec
}

// cleanTopicList 话题清单去空白去重（保序）。
func cleanTopicList(list []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(list))
	for _, raw := range list {
		t := strings.TrimSpace(raw)
		if t == "" || seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	return out
}

// finalizeTextSnapshot 快照收尾：会话/注入/信号读取、密钥形态与只读清单排序。
func finalizeTextSnapshot(snap *uiapi.SettingsSnapshot, raw *textSettings) {
	readSessionSnapshot(snap, raw)
	readContextOff(snap, raw)
	readSignalsSnapshot(snap, raw)
	// 语音（D179/D222）：文件即事实源，端点原样回填，密钥只带形态（D35）。
	snap.ASRProvider, snap.ASRKind = raw.Audio.ASR.Provider, raw.Audio.ASR.Kind
	snap.ASRModel, snap.ASRModelPath = raw.Audio.ASR.Model, raw.Audio.ASR.ModelPath
	snap.ASRLang = raw.Input.Language
	snap.TTSProvider, snap.TTSKind = raw.Audio.TTS.Provider, raw.Audio.TTS.Kind
	snap.TTSModel, snap.TTSVoice = raw.Audio.TTS.Model, raw.Audio.TTS.Voice
	snap.TTSDesign, snap.TTSStyle, snap.TTSTags = raw.Audio.TTS.Design, raw.Audio.TTS.Style, raw.Audio.TTS.Tags
	snap.ASRBaseURL, snap.TTSBaseURL = raw.Audio.ASR.BaseURL, raw.Audio.TTS.BaseURL
	snap.VADEnabled = raw.Audio.VAD.enabled()
	// 语音密钥只带形态（D35）：已入库的给引用名，明文的只标形态。
	snap.ASRKeySaved, snap.ASRKeyPlain, snap.ASRKeyRef = keyShapeOf(raw.Audio.ASR.APIKey)
	snap.TTSKeySaved, snap.TTSKeyPlain, snap.TTSKeyRef = keyShapeOf(raw.Audio.TTS.APIKey)
	// decide 密钥同规则（v1.0.0）。
	snap.DecideKeySaved, snap.DecideKeyPlain, snap.DecideKeyRef = keyShapeOf(raw.Decide.APIKey)
	for name := range raw.MCPServers {
		snap.MCPServers = append(snap.MCPServers, name)
	}
	for name := range raw.Plugins {
		snap.Plugins = append(snap.Plugins, name)
	}
	sort.Strings(snap.MCPServers)
	sort.Strings(snap.Plugins)
}
