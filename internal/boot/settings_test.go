package boot

// 设置窗装配根侧测试：内核命令计划 diff、文本键写读往返与主题档拒写（§15.7/D61）。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
	"github.com/Tonyjh07/Aquarius/internal/port/uiapi"
)

// TestSettingsCommands 命令计划：diff 才发命令、空模型名跳过、空档位 = off 清除、
// 文本键（provider/base_url/api_key/hotkey/theme）不进命令计划。
func TestSettingsCommands(t *testing.T) {
	t.Parallel()
	cur := uiapi.SettingsSnapshot{
		Permission: "strict",
		Model:      "m1", Think: true, Effort: "medium", Hotkey: "", Theme: "system",
	}
	base := func() uiapi.SettingsPatch {
		return uiapi.SettingsPatch{
			Permission: "strict",
			Model:      "m1", Think: true, Effort: "medium", Theme: "system",
		}
	}
	cases := []struct {
		name string
		mut  func(*uiapi.SettingsPatch)
		want []string // "name arg..."；nil = 不发命令
	}{
		{"无变更不发命令", nil, nil},
		{"权限切换", func(p *uiapi.SettingsPatch) { p.Permission = "permissive" },
			[]string{"permission permissive"}},
		{"无人值守开启", func(p *uiapi.SettingsPatch) { p.Unattended = true },
			[]string{"unattended on"}},
		{"无人值守关闭", func(p *uiapi.SettingsPatch) { p.Unattended = false },
			nil /* cur 已 false */},
		{"模型切换", func(p *uiapi.SettingsPatch) { p.Model = "m2" },
			[]string{"model m2"}},
		{"空模型名保持当前", func(p *uiapi.SettingsPatch) { p.Model = "" }, nil},
		{"思考关闭", func(p *uiapi.SettingsPatch) { p.Think = false },
			[]string{"think off"}},
		{"思考开启", func(p *uiapi.SettingsPatch) { p.Think = true },
			nil /* cur 已 true */},
		{"档位清除", func(p *uiapi.SettingsPatch) { p.Effort = "" },
			[]string{"effort off"}},
		{"档位切换", func(p *uiapi.SettingsPatch) { p.Effort = "high" },
			[]string{"effort high"}},
		{"多键并发变更", func(p *uiapi.SettingsPatch) {
			p.Permission = "full-access"
			p.Model = "m2"
			p.Think = false
			p.Effort = "low"
		}, []string{"permission full-access", "model m2", "think off", "effort low"}},
		{"文本键不进命令计划", func(p *uiapi.SettingsPatch) {
			p.Hotkey = "Ctrl+B"
			p.Theme = "dark"
		}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := base()
			if c.mut != nil {
				c.mut(&p)
			}
			got := settingsCommands(cur, p)
			if len(got) != len(c.want) {
				t.Fatalf("命令数 = %d (%+v), want %d (%v)", len(got), got, len(c.want), c.want)
			}
			for i, cmd := range got {
				line := cmd.Name
				if len(cmd.Args) > 0 {
					line += " " + strings.Join(cmd.Args, " ")
				}
				if line != c.want[i] {
					t.Errorf("命令[%d] = %q, want %q", i, line, c.want[i])
				}
			}
		})
	}
}

// TestPersistReadTextSettingsRoundTrip 文本键写读往返：写回后 readTextSettings
// 读回同值；其余键（permissions 段等）经泛键改写保留。D110②：provider 编辑走
// ProviderManager.Apply（providers 列表结构），不在文本键范围（见 providers_test）。
func TestPersistReadTextSettingsRoundTrip(t *testing.T) {
	t.Parallel()
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(cfgPath, []byte(defaultConfig), 0o644); err != nil {
		t.Fatalf("写模板: %v", err)
	}
	p := uiapi.SettingsPatch{
		Permission: "permissive", Model: "m9",
		Hotkey: "Ctrl+Alt+K", Theme: "dark",
		Notify: true, TTS: false,
		MaxTurns: 12, MaxContextTokens: 32000, CompactThreshold: 0.8,
		ToolOutputChars: 15000, ToolTimeoutSec: 90,
		BackupKeep:   7,
		SystemPrompt: "你是个简洁的助手",
	}
	// 模板里 backup.keep = 3：未写前读回默认值。
	if s := readTextSettings(cfgPath); s.BackupKeep != 3 {
		t.Fatalf("模板 backup.keep 读回 = %d, want 3", s.BackupKeep)
	}
	if err := persistSettingsTextKeys(cfgPath, p); err != nil {
		t.Fatalf("persistSettingsTextKeys: %v", err)
	}
	s := readTextSettings(cfgPath)
	if s.Hotkey != "Ctrl+Alt+K" || s.Theme != "dark" {
		t.Errorf("文本键读回 = %+v", s)
	}
	if !s.Notify || s.TTS || s.MaxTurns != 12 || s.MaxContextTokens != 32000 ||
		s.CompactThreshold != 0.8 || s.ToolOutputChars != 15000 || s.ToolTimeoutSec != 90 {
		t.Errorf("输出/限额读回 = %+v", s)
	}
	if s.BackupKeep != 7 {
		t.Errorf("backup.keep 读回 = %d, want 7", s.BackupKeep)
	}
	if s.SystemPrompt != "你是个简洁的助手" {
		t.Errorf("system_prompt = %q", s.SystemPrompt)
	}
	if len(s.MCPServers) != 0 || len(s.Plugins) != 0 {
		t.Errorf("MCP/插件名 = %v / %v, want 空", s.MCPServers, s.Plugins)
	}
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("读回 config: %v", err)
	}
	if !strings.Contains(string(data), `"level": "strict"`) {
		t.Error("permissions 段未保留（泛键改写规则破坏了无关键）")
	}
	if !strings.Contains(string(data), `"name": "deepseek-flash"`) {
		t.Error("model.name 未保留（命令写回的键不应被文本键改写触碰）")
	}
	var back struct {
		Model struct {
			Primary   string `json:"primary"`
			Providers []struct {
				Keys []struct {
					APIKey string `json:"api_key"`
				} `json:"keys"`
			} `json:"providers"`
		} `json:"model"`
	}
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatalf("解析 config: %v", err)
	}
	if back.Model.Primary != "deepseek" {
		t.Errorf("model.primary = %q, want deepseek（文本键不触碰 provider 段）", back.Model.Primary)
	}
	if len(back.Model.Providers) == 0 || len(back.Model.Providers[0].Keys) == 0 ||
		back.Model.Providers[0].Keys[0].APIKey != "secret:DEEPSEEK_API_KEY" {
		t.Errorf("providers 密钥应不受文本键影响: %+v", back.Model)
	}
}

// TestWriteRawConfig 高级页整文件替换：合法 JSON 写入磁盘（原文即最终态），
// 非法 JSON 拒写且原文件不动。
func TestWriteRawConfig(t *testing.T) {
	t.Parallel()
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(cfgPath, []byte(defaultConfig), 0o644); err != nil {
		t.Fatalf("写模板: %v", err)
	}
	before, _ := os.ReadFile(cfgPath)

	if err := writeRawConfig(cfgPath, "{not json"); err == nil ||
		!strings.Contains(err.Error(), i18n.T("cmd.settings.err.raw_json")+": ") {
		t.Fatalf("非法 JSON err = %v", err)
	}
	after, _ := os.ReadFile(cfgPath)
	if string(before) != string(after) {
		t.Error("解析失败后原文件应保持不变")
	}

	raw := string(before)
	raw = strings.Replace(raw, `"notify": true`, `"notify": false`, 1)
	raw = strings.Replace(raw, `"deepseek-flash"`, `"my-model"`, 2)
	raw = strings.Replace(raw, `  "system_prompt": "",`, `  "system_prompt": "", "custom_key": {"a": 1},`, 1)
	if err := writeRawConfig(cfgPath, raw); err != nil {
		t.Fatalf("合法 raw 写回: %v", err)
	}
	data, _ := os.ReadFile(cfgPath)
	if !strings.Contains(string(data), `"custom_key"`) || !strings.Contains(string(data), `"my-model"`) {
		t.Errorf("raw 替换应整文件生效: %s", data)
	}
	var probe map[string]any
	if err := json.Unmarshal(data, &probe); err != nil {
		t.Fatalf("写入磁盘非合法 JSON: %v", err)
	}
}

// TestReadTextSettingsMCPNames MCP/插件只读名清单（sorted）与 RawJSON 原文。
func TestReadTextSettingsMCPNames(t *testing.T) {
	t.Parallel()
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	cfg := `{"mcpServers": {"web": {"transport":"stdio"}, "docs": {}}, "plugins": {"x": {"enabled": true}}, "output": {"notify": true}}`
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	snap := readTextSettings(cfgPath)
	if len(snap.MCPServers) != 2 || snap.MCPServers[0] != "docs" || snap.MCPServers[1] != "web" {
		t.Errorf("MCPServers = %v, want sorted [docs web]", snap.MCPServers)
	}
	if len(snap.Plugins) != 1 || snap.Plugins[0] != "x" {
		t.Errorf("Plugins = %v", snap.Plugins)
	}
	if !snap.Notify {
		t.Errorf("Notify = %v", snap.Notify)
	}
	if !strings.Contains(snap.RawJSON, "mcpServers") {
		t.Errorf("RawJSON 应为原文: %.60s", snap.RawJSON)
	}
}

// TestPersistSettingsTextKeysThemePreset 配色预设写回：非空归一后写入 ui.theme_preset，
// 空串 = 不改（保留原值），词表外拒写且原文件不动；读侧缺失/非法回落 aqua。
func TestPersistSettingsTextKeysThemePreset(t *testing.T) {
	t.Parallel()
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(cfgPath, []byte(defaultConfig), 0o644); err != nil {
		t.Fatalf("写模板: %v", err)
	}
	if err := persistSettingsTextKeys(cfgPath, uiapi.SettingsPatch{Theme: "system", ThemePreset: "  Forest "}); err != nil {
		t.Fatalf("写配色预设: %v", err)
	}
	if s := readTextSettings(cfgPath); s.ThemePreset != "forest" {
		t.Fatalf("theme_preset 写入磁盘 = %q, want forest", s.ThemePreset)
	}
	cfg, err := loadConfig(cfgPath)
	if err != nil {
		t.Fatalf("回读配置: %v", err)
	}
	if cfg.UI.ThemePreset != "forest" {
		t.Fatalf("config ui.theme_preset = %q, want forest", cfg.UI.ThemePreset)
	}
	// 空串 = 本条写路径不改（窄写回与旧客户端不带该键），不能把用户选的预设拨回默认。
	if err := persistSettingsTextKeys(cfgPath, uiapi.SettingsPatch{Theme: "system"}); err != nil {
		t.Fatalf("空预设保存: %v", err)
	}
	if s := readTextSettings(cfgPath); s.ThemePreset != "forest" {
		t.Fatalf("空预设保存后 theme_preset = %q, want 保留 forest", s.ThemePreset)
	}
	before, _ := os.ReadFile(cfgPath)
	if err := persistSettingsTextKeys(cfgPath, uiapi.SettingsPatch{Theme: "system", ThemePreset: "neon"}); err == nil {
		t.Fatal("词表外配色预设应拒写")
	}
	after, _ := os.ReadFile(cfgPath)
	if string(before) != string(after) {
		t.Error("拒写后文件应保持不变")
	}
}

// TestPersistSettingsTextKeysTheme 主题档归一与拒写："" → system 写入磁盘；枚举外拒写
// 且原文件不动（D61 写入磁盘规则）。
func TestPersistSettingsTextKeysTheme(t *testing.T) {
	t.Parallel()
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(cfgPath, []byte(defaultConfig), 0o644); err != nil {
		t.Fatalf("写模板: %v", err)
	}
	if err := persistSettingsTextKeys(cfgPath, uiapi.SettingsPatch{Theme: ""}); err != nil {
		t.Fatalf("空 theme 应归一为 system: %v", err)
	}
	if s := readTextSettings(cfgPath); s.Theme != "system" {
		t.Errorf("theme 写入磁盘 = %q, want system", s.Theme)
	}
	before, _ := os.ReadFile(cfgPath)
	if err := persistSettingsTextKeys(cfgPath, uiapi.SettingsPatch{Theme: "blue"}); err == nil {
		t.Fatal("枚举外主题档应拒写")
	}
	after, _ := os.ReadFile(cfgPath)
	if string(before) != string(after) {
		t.Error("拒写后文件应保持不变")
	}
}

// TestPersistFallbackChainRoundTrip 降级链写回（D176）：patch.Fallback 全量写回
// model.fallback（空 model 落省略键）；读回快照同值；nil = 这条写路径不管链（保持不变）。
func TestPersistFallbackChainRoundTrip(t *testing.T) {
	t.Parallel()
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(cfgPath, []byte(defaultConfig), 0o644); err != nil {
		t.Fatalf("写模板: %v", err)
	}
	// 先加第二个 provider 与一条链（默认模板只有一个 provider，且 primary=deepseek）。
	add := `{"model":{"providers":[{"name":"openai","kind":"openai-chat","base_url":"https://api.openai.com/v1","keys":[{"api_key":"secret:AQUARIUS_OPENAI_KEY"}],"models":[{"name":"gpt-4o-mini"},{"name":"gpt-4o"}]},{"name":"mimo","base_url":"https://api.mimo.ai/v1","keys":[{"api_key":"secret:MIMO_KEY"}],"models":[{"name":"mimo-v2.6-flash"}]}],"primary":"openai","name":"gpt-4o-mini"}}`
	if err := writeRawConfig(cfgPath, add); err != nil {
		t.Fatalf("预置配置: %v", err)
	}

	if err := persistSettingsTextKeys(cfgPath, uiapi.SettingsPatch{
		Theme:    "system",
		Fallback: []uiapi.FallbackLink{{Provider: "mimo", Model: "mimo-v2.6-flash"}, {Provider: "mimo"}},
	}); err != nil {
		t.Fatalf("persistSettingsTextKeys: %v", err)
	}
	cfg, err := loadConfig(cfgPath)
	if err != nil {
		t.Fatalf("回读配置: %v", err)
	}
	if len(cfg.Model.Fallback) != 2 || cfg.Model.Fallback[0].Provider != "mimo" ||
		cfg.Model.Fallback[0].Model != "mimo-v2.6-flash" || cfg.Model.Fallback[1].Model != "" {
		t.Fatalf("降级链写回 = %+v", cfg.Model.Fallback)
	}
	// provider 段与密钥不受文本键改写影响。
	if len(cfg.Model.Providers) != 2 || cfg.Model.Providers[1].keyRefs()[0] != "secret:MIMO_KEY" {
		t.Fatalf("provider 段被触碰: %+v", cfg.Model.Providers)
	}

	// nil = 不管链（高级页/其它窄写路径），原链保持不变。
	if err := persistSettingsTextKeys(cfgPath, uiapi.SettingsPatch{Theme: "dark"}); err != nil {
		t.Fatalf("nil 链写回: %v", err)
	}
	cfg, _ = loadConfig(cfgPath)
	if len(cfg.Model.Fallback) != 2 {
		t.Fatalf("nil 链不应改动原链: %+v", cfg.Model.Fallback)
	}

	// 空链 = 清空（键存在但为空数组语义）。
	if err := persistSettingsTextKeys(cfgPath, uiapi.SettingsPatch{Theme: "dark", Fallback: []uiapi.FallbackLink{}}); err != nil {
		t.Fatalf("清空链: %v", err)
	}
	cfg, _ = loadConfig(cfgPath)
	if len(cfg.Model.Fallback) != 0 {
		t.Fatalf("空链应清空: %+v", cfg.Model.Fallback)
	}
}

// TestFallbackChainValidation 降级链保存前校验（D176）：provider 空/未知、
// 指向 primary 当前模型、重复项都拦下且原文件不动。
func TestFallbackChainValidation(t *testing.T) {
	t.Parallel()
	base := func(t *testing.T) string {
		t.Helper()
		cfgPath := filepath.Join(t.TempDir(), "config.json")
		cfg := `{"model":{"providers":[{"name":"openai","base_url":"http://a/v1","models":[{"name":"m1"},{"name":"m2"}]},{"name":"b","base_url":"http://b/v1","models":[{"name":"mb"}]}],"primary":"openai","name":"m1"}}`
		if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
			t.Fatalf("写配置: %v", err)
		}
		return cfgPath
	}
	cases := []struct {
		name  string
		links []uiapi.FallbackLink
		want  string // "" = 通过
	}{
		{"正常", []uiapi.FallbackLink{{Provider: "b", Model: "mb"}}, ""},
		{"空 provider", []uiapi.FallbackLink{{Provider: "", Model: "x"}}, "提供者"},
		{"未知 provider", []uiapi.FallbackLink{{Provider: "zz", Model: "x"}}, "不在 provider 列表内"},
		{"指向 primary 当前模型", []uiapi.FallbackLink{{Provider: "openai", Model: "m1"}}, "当前生效"},
		{"重复项", []uiapi.FallbackLink{{Provider: "b", Model: "mb"}, {Provider: "b", Model: "mb"}}, "重复"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cfgPath := base(t)
			before, _ := os.ReadFile(cfgPath)
			err := persistSettingsTextKeys(cfgPath, uiapi.SettingsPatch{Theme: "system", Fallback: c.links})
			if c.want == "" {
				if err != nil {
					t.Fatalf("应通过但报错: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want 含 %q", err, c.want)
			}
			after, _ := os.ReadFile(cfgPath)
			if string(before) != string(after) {
				t.Error("校验失败后原文件应保持不变")
			}
		})
	}
}

// TestReadTextSettingsFallback 读失败/解析失败返回零值（快照容错不阻断开窗）。
func TestReadTextSettingsFallback(t *testing.T) {
	t.Parallel()
	if s := readTextSettings(filepath.Join(t.TempDir(), "missing.json")); s.Hotkey != "" || s.Theme != "" ||
		s.Notify || s.SystemPrompt != "" || s.RawJSON != "" || len(s.MCPServers) > 0 {
		t.Errorf("缺失文件读回 = %+v, want 零值", s)
	}
	bad := filepath.Join(t.TempDir(), "bad.json")
	if err := os.WriteFile(bad, []byte("{not json"), 0o644); err != nil {
		t.Fatalf("写坏文件: %v", err)
	}
	if s := readTextSettings(bad); s.Hotkey != "" || s.Theme != "" || s.MaxTurns != 0 {
		t.Errorf("坏文件读回 = %+v, want 零值（RawJSON 照空）", s)
	}
}

// TestPersistReadTextSettingsZoomKnobs D90 三旋钮写读往返：scale/font_size/
// window_width/window_height 写回后读回同值，无关键（permissions/limits）不受影响。
func TestPersistReadTextSettingsZoomKnobs(t *testing.T) {
	t.Parallel()
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(cfgPath, []byte(defaultConfig), 0o644); err != nil {
		t.Fatalf("写模板: %v", err)
	}
	if err := persistSettingsTextKeys(cfgPath, uiapi.SettingsPatch{
		Theme: "system", Scale: 1.5, FontSize: 20,
		WindowWidth: 304, WindowHeight: 920,
	}); err != nil {
		t.Fatalf("persistSettingsTextKeys: %v", err)
	}
	s := readTextSettings(cfgPath)
	if s.Scale != 1.5 || s.FontSize != 20 || s.WindowWidth != 304 || s.WindowHeight != 920 {
		t.Errorf("旋钮读回 = %v/%v %dx%d, want 1.5/20 304x920",
			s.Scale, s.FontSize, s.WindowWidth, s.WindowHeight)
	}
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("读回 config: %v", err)
	}
	if !strings.Contains(string(data), `"max_context_tokens": 256000`) {
		t.Error("limits 段未保留（泛键改写规则破坏了无关键）")
	}
}

// TestPersistAudioSettingsRoundTrip 语音页写读往返（D179）：识别/合成的服务、模型、
// 音色、描述、风格、标签与录音语种都按表单写入磁盘并可读回。
func TestPersistAudioSettingsRoundTrip(t *testing.T) {
	t.Parallel()
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(cfgPath, []byte(defaultConfig), 0o644); err != nil {
		t.Fatalf("写模板: %v", err)
	}
	p := uiapi.SettingsPatch{
		Theme:       "system",
		ASRProvider: "deepseek", ASRModel: "mimo-v2.5-asr", ASRLang: "zh",
		TTSProvider: "deepseek", TTSModel: "mimo-v2.5-tts", TTSVoice: "冰糖",
		TTSDesign: "温柔女声", TTSStyle: "语速稍快", TTSTags: "温柔 慢速",
	}
	if err := persistSettingsTextKeys(cfgPath, p); err != nil {
		t.Fatalf("persistSettingsTextKeys: %v", err)
	}
	s := readTextSettings(cfgPath)
	if s.ASRProvider != "deepseek" || s.ASRModel != "mimo-v2.5-asr" || s.ASRLang != "zh" {
		t.Errorf("识别读回 = %q/%q/%q", s.ASRProvider, s.ASRModel, s.ASRLang)
	}
	if s.TTSProvider != "deepseek" || s.TTSModel != "mimo-v2.5-tts" || s.TTSVoice != "冰糖" ||
		s.TTSDesign != "温柔女声" || s.TTSStyle != "语速稍快" || s.TTSTags != "温柔 慢速" {
		t.Errorf("合成读回 = %q/%q/%q/%q/%q/%q",
			s.TTSProvider, s.TTSModel, s.TTSVoice, s.TTSDesign, s.TTSStyle, s.TTSTags)
	}
	// 配置能过启动侧归一（不因写回造出非法 kind 或空模型之类的组合）。
	cfg, err := loadConfig(cfgPath)
	if err != nil {
		t.Fatalf("读配置: %v", err)
	}
	if cfg.Audio.ASR.Model != "mimo-v2.5-asr" || cfg.Audio.TTS.Voice != "冰糖" {
		t.Errorf("loadConfig 语音 = %+v", cfg.Audio)
	}
}

// TestPersistAudioSettingsKeepsKindAndValidates 语音写回不动 kind（高级页手写值原样
// 保留）；非法 provider、缺模型名、非法语种一律拒写。
func TestPersistAudioSettingsKeepsKindAndValidates(t *testing.T) {
	t.Parallel()
	raw := strings.Replace(defaultConfig,
		`"audio": { "asr": {}, "tts": {}, "vad": { "enabled": true } }`,
		`"audio": { "asr": { "kind": "chat-audio" }, "tts": { "kind": "chat-audio" }, "vad": { "enabled": true } }`, 1)
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(cfgPath, []byte(raw), 0o644); err != nil {
		t.Fatalf("写模板: %v", err)
	}
	if err := persistSettingsTextKeys(cfgPath, uiapi.SettingsPatch{
		Theme: "system", ASRProvider: "deepseek", ASRModel: "mimo-v2.5-asr", ASRLang: "auto",
	}); err != nil {
		t.Fatalf("persistSettingsTextKeys: %v", err)
	}
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("读回 config: %v", err)
	}
	if strings.Count(string(data), `"kind": "chat-audio"`) != 2 {
		t.Errorf("kind 未保留:\n%s", data)
	}

	cases := []struct {
		name string
		mut  func(*uiapi.SettingsPatch)
		want string
	}{
		{"失联的提供者", func(p *uiapi.SettingsPatch) { p.ASRProvider = "nope" }, "provider 列表"},
		{"有服务无模型", func(p *uiapi.SettingsPatch) { p.TTSProvider = "deepseek"; p.TTSModel = "" }, "模型名"},
		{"非法语种", func(p *uiapi.SettingsPatch) { p.ASRLang = "ja" }, "语种"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := uiapi.SettingsPatch{Theme: "system"}
			c.mut(&p)
			err := persistSettingsTextKeys(cfgPath, p)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want 含 %q", err, c.want)
			}
		})
	}
}

// TestPersistAudioKindAndModelPath 协议位与本地模型路径往返：whisper 只写模型路径也能
// 写入磁盘并通过校验；协议位写进 config 的 kind 键。
func TestPersistAudioKindAndModelPath(t *testing.T) {
	t.Parallel()
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(cfgPath, []byte(defaultConfig), 0o644); err != nil {
		t.Fatalf("写模板: %v", err)
	}
	modelPath := filepath.Join(t.TempDir(), "ggml-base-q5_1.bin")
	if err := persistSettingsTextKeys(cfgPath, uiapi.SettingsPatch{
		Theme:        "system",
		ASRKind:      "whisper",
		ASRModelPath: modelPath,
		TTSKind:      "vits",
		TTSBaseURL:   "http://127.0.0.1:23456",
		TTSVoice:     "3",
	}); err != nil {
		t.Fatalf("persistSettingsTextKeys: %v", err)
	}
	cfg, err := loadConfig(cfgPath)
	if err != nil {
		t.Fatalf("读配置: %v", err)
	}
	if cfg.Audio.ASR.Kind != "whisper" || cfg.Audio.ASR.ModelPath != modelPath {
		t.Fatalf("识别配置 = %+v", cfg.Audio.ASR)
	}
	if cfg.Audio.TTS.Kind != "vits" || cfg.Audio.TTS.BaseURL != "http://127.0.0.1:23456" {
		t.Fatalf("合成配置 = %+v", cfg.Audio.TTS)
	}
	if !cfg.Audio.ASR.configured() {
		t.Fatal("填了模型路径应算已配置")
	}
	// 写进去的配置必须能过启动校验（否则重启后连对话都起不来）。
	if err := cfg.normalizeAudio(); err != nil {
		t.Fatalf("写入磁盘配置过不了启动校验: %v", err)
	}
}

// TestPersistAudioRejectsBadKind 协议位写错时保存就拦住（启动期同样会拒）。
func TestPersistAudioRejectsBadKind(t *testing.T) {
	t.Parallel()
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(cfgPath, []byte(defaultConfig), 0o644); err != nil {
		t.Fatalf("写模板: %v", err)
	}
	cases := []struct {
		name string
		p    uiapi.SettingsPatch
		want string
	}{
		{"识别侧写了合成协议", uiapi.SettingsPatch{
			Theme: "system", ASRKind: "vits", ASRBaseURL: "https://x", ASRModel: "m",
		}, "audio.asr.kind"},
		{"合成侧写了识别协议", uiapi.SettingsPatch{
			Theme: "system", TTSKind: "funasr", TTSBaseURL: "https://x",
		}, "audio.tts.kind"},
		{"whisper 缺模型路径", uiapi.SettingsPatch{
			Theme: "system", ASRKind: "whisper",
		}, "model_path"},
		{"选了协议却没端点", uiapi.SettingsPatch{
			Theme: "system", ASRKind: "openai", ASRModel: "whisper-1",
		}, "端点"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := persistSettingsTextKeys(cfgPath, c.p)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want 含 %q", err, c.want)
			}
		})
	}
}

// TestPersistAudioEndpointRoundTrip 语音的独立端点与密钥（D222）：端点写读往返，
// 密钥留空 = 保持原引用（只写不回显，patch 里的空没有「清空」语义）。
func TestPersistAudioEndpointRoundTrip(t *testing.T) {
	t.Parallel()
	raw := strings.Replace(defaultConfig,
		`"audio": { "asr": {}, "tts": {}, "vad": { "enabled": true } }`,
		`"audio": {"asr": {"api_key": "secret:OLD_ASR"}, "tts": {}, "vad": { "enabled": true }}`, 1)
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(cfgPath, []byte(raw), 0o644); err != nil {
		t.Fatalf("写模板: %v", err)
	}
	p := uiapi.SettingsPatch{
		Theme:      "system",
		ASRBaseURL: "https://asr.example.com/v1", ASRModel: "m1", ASRKey: "", // 留空 = 保持
		TTSBaseURL: "https://tts.example.com/v1", TTSModel: "m2", TTSKey: "secret:NEW_TTS",
	}
	if err := persistSettingsTextKeys(cfgPath, p); err != nil {
		t.Fatalf("persistSettingsTextKeys: %v", err)
	}
	cfg, err := loadConfig(cfgPath)
	if err != nil {
		t.Fatalf("读配置: %v", err)
	}
	if cfg.Audio.ASR.BaseURL != "https://asr.example.com/v1" ||
		cfg.Audio.TTS.BaseURL != "https://tts.example.com/v1" {
		t.Fatalf("端点未写入磁盘: %+v", cfg.Audio)
	}
	if cfg.Audio.ASR.APIKey != "secret:OLD_ASR" {
		t.Fatalf("留空应保持原引用，得 %q", cfg.Audio.ASR.APIKey)
	}
	if cfg.Audio.TTS.APIKey != "secret:NEW_TTS" {
		t.Fatalf("新引用未写入磁盘，得 %q", cfg.Audio.TTS.APIKey)
	}
	// 只填端点也能通过保存前校验（不借任何 provider）。
	if err := persistSettingsTextKeys(cfgPath, uiapi.SettingsPatch{
		Theme:      "system",
		ASRBaseURL: "https://asr2.example.com/v1", ASRModel: "m3",
	}); err != nil {
		t.Fatalf("独立端点应可保存: %v", err)
	}
}

// TestPersistSettingsTextKeysLang 界面语言写回（D275/§7.8）：三态归一（"" = auto）、
// 读回快照同值、枚举外拒写且原文件不动。写进去的值必须过得了下次启动的同一条解析。
func TestPersistSettingsTextKeysLang(t *testing.T) {
	t.Parallel()
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(cfgPath, []byte(defaultConfig), 0o644); err != nil {
		t.Fatalf("写模板: %v", err)
	}
	if err := persistSettingsTextKeys(cfgPath, uiapi.SettingsPatch{Theme: "system", Lang: "en"}); err != nil {
		t.Fatalf("写 en: %v", err)
	}
	if s := readTextSettings(cfgPath); s.Lang != "en" {
		t.Fatalf("lang 写入磁盘 = %q, want en", s.Lang)
	}
	cfg, err := loadConfig(cfgPath)
	if err != nil {
		t.Fatalf("回读配置: %v", err)
	}
	if cfg.UI.Lang != "en" {
		t.Fatalf("config ui.lang = %q, want en", cfg.UI.Lang)
	}
	// 空串 = auto（与 config 键缺失同档），不是「保持原值」——语言档没有留空语义。
	if err := persistSettingsTextKeys(cfgPath, uiapi.SettingsPatch{Theme: "system"}); err != nil {
		t.Fatalf("空 lang 应归一为 auto: %v", err)
	}
	if s := readTextSettings(cfgPath); s.Lang != "auto" {
		t.Fatalf("空 lang 写入磁盘 = %q, want auto", s.Lang)
	}
	before, _ := os.ReadFile(cfgPath)
	if err := persistSettingsTextKeys(cfgPath, uiapi.SettingsPatch{Theme: "system", Lang: "fr"}); err == nil {
		t.Fatal("枚举外语言应拒写")
	}
	after, _ := os.ReadFile(cfgPath)
	if string(before) != string(after) {
		t.Error("拒写后文件应保持不变")
	}
}

// TestPersistSettingsTextKeysPlaceholder 输入框占位文字写回（D279/§7.8）：换行折成单行、
// 读回快照同值、清空 = 回落内置（写 ""，不是「保持原值」）、超长拒写且原文件不动。
func TestPersistSettingsTextKeysPlaceholder(t *testing.T) {
	t.Parallel()
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(cfgPath, []byte(defaultConfig), 0o644); err != nil {
		t.Fatalf("写模板: %v", err)
	}
	// 多行输入折成一行：占位是灰字，换行会把输入胶囊撑变形（单行档在界面侧已挡，配置面兜底）。
	if err := persistSettingsTextKeys(cfgPath, uiapi.SettingsPatch{
		Theme: "system", Placeholder: "  随便问\n或 /help  ",
	}); err != nil {
		t.Fatalf("写占位: %v", err)
	}
	if s := readTextSettings(cfgPath); s.Placeholder != "随便问 或 /help" {
		t.Fatalf("占位写入磁盘 = %q, want 折成单行", s.Placeholder)
	}
	cfg, err := loadConfig(cfgPath)
	if err != nil {
		t.Fatalf("回读配置: %v", err)
	}
	if cfg.UI.InputPlaceholder != "随便问 或 /help" {
		t.Fatalf("config ui.input_placeholder = %q", cfg.UI.InputPlaceholder)
	}
	// 清空 = 清掉自定义（与语言档同理：这条设置最常用的操作之一就是恢复默认）。
	if err := persistSettingsTextKeys(cfgPath, uiapi.SettingsPatch{Theme: "system"}); err != nil {
		t.Fatalf("清空占位: %v", err)
	}
	if s := readTextSettings(cfgPath); s.Placeholder != "" {
		t.Fatalf("清空后 = %q, want 空", s.Placeholder)
	}
	// 超长拒写：存得进去的值必须过得了下次启动的同一条归一（启动路径会截断，写回路径不许）。
	before, _ := os.ReadFile(cfgPath)
	if err := persistSettingsTextKeys(cfgPath, uiapi.SettingsPatch{
		Theme: "system", Placeholder: strings.Repeat("x", port.SettingsPlaceholderMax+1),
	}); err == nil {
		t.Fatal("超长占位应拒写")
	}
	after, _ := os.ReadFile(cfgPath)
	if string(before) != string(after) {
		t.Error("拒写后文件应保持不变")
	}
	// 正好到上限应放行（边界属于可用区间）。
	if err := persistSettingsTextKeys(cfgPath, uiapi.SettingsPatch{
		Theme: "system", Placeholder: strings.Repeat("x", port.SettingsPlaceholderMax),
	}); err != nil {
		t.Fatalf("上限值应可保存: %v", err)
	}
}
