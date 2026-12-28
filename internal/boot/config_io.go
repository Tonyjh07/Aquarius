package boot

// config 文件的读写与档案：首次运行模板、解析与旧格式判别、profile 指针，以及写回
// （persistConfig 与 cfgWriter）。结构与各节的转换在 config.go。

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/Tonyjh07/Aquarius/internal/adapter/atomicfile"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/perm"
	"github.com/Tonyjh07/Aquarius/internal/plugin"
)

// legacyConfigError 旧格式哨兵的可比较载体：值语义（零宽结构体）让 `errors.Is` 与
// `==` 照旧成立，Error() 才去取词——哨兵是控制流，但那句话也会印给用户，不能钉死成英文。
type legacyConfigError struct{}

func (legacyConfigError) Error() string { return i18n.T("cmd.config.err.legacy_config") }

// ErrLegacyConfig D110 前的旧单文件 config（沿 storejson ErrLegacyFormat 规则：
// 显式识别报因、绝不静默当零值解析、不做自动迁移——旧文件留存原地由用户手工处置）。
var ErrLegacyConfig error = legacyConfigError{}

// legacyFlatSample / legacyShapeSample 旧格式报错里的 JSON 示例：与语言无关、逐字不译，
// 两种语言共用同一份——示例里的花括号若进了文案表，会被占位符扫描当成 {name}。
const (
	legacyFlatSample = `  "model": { "providers": [ { "name": "openai", "kind": "openai-chat",
    "base_url": "…", "keys": [ { "api_key": "secret:…" } ],
    "models": [ { "name": "…" } ], "tokenizer": "", "unsupported_params": [] } ],
    "primary": "openai", "fallback": [], "name": "…", … }
`

	legacyShapeSample = `  "model": { "providers": [ { "name": "openai", "kind": "openai-chat",
    "base_url": "…",
    "keys": [ { "label": "main", "api_key": "secret:…" } ],
    "models": [ { "name": "gpt-4o-mini" },
                 { "name": "gpt-4o", "caps": ["tools","reasoning","vision"] } ],
    "tokenizer": "", "unsupported_params": [] } ],
    "primary": "openai",
    "fallback": [ { "provider": "mimo", "model": "mimo-v2.6-flash" } ],
    "name": "…", … }
`
)

// defaultProfileName 首次运行创建的 profile 名（指针缺省指向 `default`）。
const defaultProfileName = "default"

// legacyConfigKeys D110 前单文件 config 的顶层键：根 config.json 任一出现即判旧格式
// （encoding/json 对未知键静默零值——旧文件「看起来正常」地丢光配置，必须显式识别，D95 同规则）。
var legacyConfigKeys = []string{
	"model", "ui", "mcpServers", "plugins", "permissions",
	"limits", "system_prompt", "output", "input",
}

// persistSkillDirs 把额外技能根写回 config 的 `skills.dirs`（设置窗「技能」页的目录增删）。
//
// 只写「额外目录」：兜底根 `<profile>/skills` 恒在最后，不进配置（D201 规则二）。
// 空表 = 删掉 `dirs` 这个子键（老配置里只有空数组时不留下 `"dirs": []` 噪音）；`skills`
// 段本身只在它空了之后才整段删——HOST-4 的 `disabled` 也在同一段里，整段删会顺手把用户
// 的隐藏开关清掉。
func (w *wiring) persistSkillDirs(dirs []string) error {
	return persistConfig(w.cfgPath, func(generic map[string]any) {
		sec, _ := generic["skills"].(map[string]any)
		if len(dirs) == 0 {
			if sec == nil {
				return
			}
			delete(sec, "dirs")
			if len(sec) == 0 {
				delete(generic, "skills")
			}
			return
		}
		if sec == nil {
			sec = map[string]any{}
			generic["skills"] = sec
		}
		list := make([]any, 0, len(dirs))
		for _, d := range dirs {
			list = append(list, d)
		}
		sec["dirs"] = list
	})
}

// persistSkillDisabled 把隐藏的内置技能名写回 config 的 `skills.disabled`（HOST-4）。
// 空表 = 删掉子键（全部恢复时不留 `"disabled": []`）。
func (w *wiring) persistSkillDisabled(names []string) error {
	return persistConfig(w.cfgPath, func(generic map[string]any) {
		sec, _ := generic["skills"].(map[string]any)
		if len(names) == 0 {
			if sec == nil {
				return
			}
			delete(sec, "disabled")
			if len(sec) == 0 {
				delete(generic, "skills")
			}
			return
		}
		if sec == nil {
			sec = map[string]any{}
			generic["skills"] = sec
		}
		list := make([]any, 0, len(names))
		for _, n := range names {
			list = append(list, n)
		}
		sec["disabled"] = list
	})
}

// defaultConfig 首次运行写入的模板：§8 示例的可运行子集
// （ui.kind 取 gui——D51 模板默认 = 悬浮球前端，tui 显式指定、repl 为测试/e2e
// 后端；mcpServers/plugins 为 M4 MCP 接入的声明与状态，缺省皆空）。
//
// 模板里的 provider 是 DeepSeek：国内可达、OpenAI 兼容协议，密钥引用直接用官方的
// DEEPSEEK_API_KEY，用户按官方文档设好环境变量即可跑通。两个模型条目正好覆盖
// 「省略」与「显式」两条解析路径：flash 显式声明工具 / 思考 / 图像全开（flash 确实收图），
// v4-pro 省略 caps（按 openai-chat 协议缺省 = 工具 + 思考，无图像——正好对上 v4-pro 不收图）。
const defaultConfig = `{
  "model": {
    "providers": [
      { "name": "deepseek",
        "kind": "openai-chat",
        "base_url": "https://api.deepseek.com/v1",
        "keys": [ { "label": "main", "api_key": "secret:DEEPSEEK_API_KEY" } ],
        "models": [
          { "name": "deepseek-flash", "caps": ["tools", "reasoning", "vision"], "context_window": 1000000 },
          { "name": "deepseek-v4-pro", "context_window": 1000000 }
        ],
        "tokenizer": "",
        "unsupported_params": [] }
    ],
    "primary": "deepseek",
    "fallback": [],
    "name": "deepseek-flash",
    "think": true,
    "reasoning_effort": "",
    "think_tool": false,
    "echo_thinking": true
  },
  "tools": { "disabled": ["think"] },
  "skills": { "dirs": [] },
  "ui": { "kind": "gui", "lang": "auto", "log_level": "info", "theme": "system", "theme_preset": "aqua", "scale": 1.0, "font_size": 15, "window_width": 0, "window_height": 0, "welcomed": false },
  "system_prompt": "",
  "prompts": { "modules": {}, "persona": [], "user_name": "User" },
  "characters": { "prefer_system_prompt": false, "apply_post_history": true,
                  "inject_constant_book": true, "inject_examples": true },
  "title": { "enabled": true },
  "update": { "enabled": true },
  "backup": { "keep": 3 },
  "input": { "language": "auto" },
  "audio": { "asr": {}, "tts": {}, "vad": { "enabled": true } },
  "output": { "tts": false, "notify": true, "file": "" },
  "web": {
    "search": { "providers": [], "count": 8 },
    "fetch": { "providers": [ { "kind": "local" } ], "max_chars": 16000 },
    "read_url": { "enabled": true }
  },
  "delegate": { "agents": [], "timeout_sec": 1800, "max_concurrent": 2, "max_total": 4, "outside_read_max": 8,
                "terminal": true, "terminal_ask_max": 8 },
  "mcpServers": {},
  "plugins": {},
  "permissions": { "level": "strict", "unattended": false },
  "tasks": { "notify": true, "auto_background": true },
  "limits": {
    "max_turns": 64,
    "max_context_tokens": 256000,
    "compact_threshold": 0.7,
    "tool_output_chars": 20000,
    "tool_timeout_sec": 60
  }
}
`

// loadConfig 读取并解析配置；model 段为 D110 前单 provider 平铺字段时显式报
// ErrLegacyConfig（detectLegacyModelConfig：Unmarshal 对旧键静默零值，必须先判别）。
func loadConfig(path string) (*fileConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", i18n.Tf("cmd.config.err.read", "path", path), err)
	}
	if err := detectLegacyModelConfig(path, data); err != nil {
		return nil, err
	}
	data = migrateLegacyToolNamesJSON(path, data)
	var cfg fileConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("%s: %w", i18n.Tf("cmd.config.err.parse", "path", path), err)
	}
	return &cfg, nil
}

// detectLegacyModelConfig 旧形状判别（D110② 单 provider 平铺 / D173 之前 provider 列表
// 单值密钥）：两种都报 ErrLegacyConfig 与手工改写指引。Unmarshal 对旧键静默零值——
// 不先判别的话，旧配置会「看起来正常」地丢光模型与密钥（D95 影子结构同规则）。
func detectLegacyModelConfig(path string, data []byte) error {
	var probe struct {
		Model struct {
			Providers []map[string]json.RawMessage `json:"providers"`
			Fallback  []json.RawMessage            `json:"fallback"`
			BaseURL   string                       `json:"base_url"`
			APIKey    string                       `json:"api_key"`
			Tokenizer string                       `json:"tokenizer"`
			Provider  string                       `json:"provider"`
		} `json:"model"`
	}
	if err := json.Unmarshal(data, &probe); err != nil {
		return nil // 非 JSON：交由后续解析报因
	}
	m := probe.Model
	if len(m.Providers) == 0 {
		if m.BaseURL == "" && m.APIKey == "" && m.Tokenizer == "" && m.Provider == "" {
			return nil // 无 model 段：交由后续校验（providers 不可为空）
		}
		msg := i18n.Tf("cmd.config.err.legacy_flat", "path", path) +
			legacyFlatSample +
			i18n.T("cmd.config.err.legacy_flat_tail")
		return fmt.Errorf("%w: %s", ErrLegacyConfig, msg)
	}
	// D173 前的 provider 列表：api_key 是单值字符串、models 是字符串数组、vision 挂在
	// provider 上。三者任一出现即判旧形状。
	for i, p := range m.Providers {
		_, hasKey := p["api_key"]
		_, hasVision := p["vision"]
		var models []json.RawMessage
		if raw, ok := p["models"]; ok {
			_ = json.Unmarshal(raw, &models)
		}
		oldModels := len(models) > 0 && len(models[0]) > 0 && models[0][0] == '"'
		if hasKey || hasVision || oldModels {
			msg := i18n.Tf("cmd.config.err.legacy_shape", "path", path, "index", i) +
				legacyShapeSample +
				i18n.T("cmd.config.err.legacy_shape_notes") +
				i18n.T("cmd.config.err.legacy_shape_tail")
			return fmt.Errorf("%w: %s", ErrLegacyConfig, msg)
		}
	}
	for _, fb := range m.Fallback {
		if len(fb) > 0 && fb[0] == '"' {
			return fmt.Errorf("%w: %s", ErrLegacyConfig,
				i18n.Tf("cmd.config.err.legacy_fallback", "path", path))
		}
	}
	return nil
}

// writeDefaultConfig 落首次运行模板。
func writeDefaultConfig(path string) error {
	return writeConfigFile(path, []byte(defaultConfig))
}

// configFileMode 配置文件权限：`config.json` 允许内联明文 `model.api_key`（也可写
// `secret:<名>`），按密钥同级对待——同机其他用户不该读得到。后台任务日志与密钥库
// 都是 0600，这里是同一套规则的第三处。
const configFileMode fs.FileMode = 0o600

// writeConfigFile 原子写 config 并把权限位**收紧**到 0600。
//
// atomicfile 的「覆盖沿用既有权限位」只守一个方向（不把 0600 放宽），配置文件要的
// 是相反方向：早先按 0644 建出来的那份也得收回来，否则手写的密钥对同机他人一直是
// 可读的。chmod 失败不回滚写入——内容已经写入磁盘，把 chmod 失败报成「写失败」只会误导调用方；
// 权限收紧下次写回还会再来一次。
func writeConfigFile(path string, data []byte) error {
	if err := atomicfile.WriteFile(path, data, configFileMode); err != nil {
		return err
	}
	_ = os.Chmod(path, configFileMode)
	return nil
}

// pointerTemplate 根 config.json 的指针模板（D110①：仅存当前 profile 名）。
const pointerTemplate = `{
  "profile": "default"
}
`

// pointerContent 指定 profile 名的指针文件内容（切换面写回用，D110③）。
func pointerContent(name string) string {
	return fmt.Sprintf("{\n  \"profile\": %q\n}\n", name)
}

// validProfileName profile 名合法性（目录名安全子集）：非空、无路径分隔/盘符/控制
// 字符、非 . ..、长度 ≤64。指针解析与设置窗新建/复制共用，防手改与注入。
func validProfileName(name string) error {
	if name == "" {
		return fmt.Errorf("%s", i18n.T("cmd.profile.err.empty"))
	}
	if name != strings.TrimSpace(name) {
		return fmt.Errorf("%s", i18n.Tf("cmd.profile.err.whitespace", "name", name))
	}
	if name == "." || name == ".." {
		return fmt.Errorf("%s", i18n.Tf("cmd.profile.err.invalid", "name", name))
	}
	if strings.ContainsAny(name, `/\:`) || len(name) > 64 {
		return fmt.Errorf("%s", i18n.Tf("cmd.profile.err.charset", "name", name))
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("%s", i18n.Tf("cmd.profile.err.control", "name", name))
		}
	}
	return nil
}

// parsePointerFile 解析根 config.json 指针（D110①），返回当前 profile 名。
// 旧单文件 config 显式判别报 ErrLegacyConfig 并给出手工迁移步骤——普通 Unmarshal
// 会把旧键静默丢成零值指针，「看起来正常」地换到空 profile，绝不允许（D95 同规则）。
func parsePointerFile(path string, data []byte) (string, error) {
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		return "", fmt.Errorf("%s: %w", i18n.Tf("cmd.config.err.parse_short", "path", path), err)
	}
	for _, k := range legacyConfigKeys {
		if _, ok := raw[k]; ok {
			pointer := fmt.Sprintf(`{"profile": %q}`, defaultProfileName)
			return "", fmt.Errorf("%w: %s", ErrLegacyConfig, i18n.Tf("cmd.config.err.legacy_keys",
				"path", path, "key", k, "profile", defaultProfileName,
				"target", filepath.Join(filepath.Dir(path), "profiles", defaultProfileName, "config.json"),
				"pointer", pointer))
		}
	}
	v, ok := raw["profile"]
	if !ok {
		return "", fmt.Errorf("%s", i18n.Tf("cmd.config.err.pointer_no_key", "path", path))
	}
	name, ok := v.(string)
	if !ok || name == "" {
		return "", fmt.Errorf("%s", i18n.Tf("cmd.config.err.pointer_not_string", "path", path))
	}
	if err := validProfileName(name); err != nil {
		return "", fmt.Errorf("%s: %w", path, err)
	}
	return name, nil
}

// listProfiles 枚举 profiles/ 下可用的 profile 名（含 config.json 的目录）。
// 目录不存在 = 无可用 profile（返回空）。
func listProfiles(dir string) []string {
	entries, err := os.ReadDir(filepath.Join(dir, "profiles"))
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, "profiles", e.Name(), "config.json")); err != nil {
			continue
		}
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names
}

// cfgWriteMu 串行化全部 config 写回（/permission、/model、/think、/effort、
// /plugin 与 llm 的 unsupported_params 记录可能并发——读-改-写须互斥防丢更新）。
var cfgWriteMu sync.Mutex

// persistConfig 通用 config 键改写：读入 → mutate 只动目标键（map 级重排保留
// 其余键与注释性空白）→ 唯一临时文件 + 原子换入（按 writeConfigFile 收紧权限）。
// /permission、/model、/think、/effort、/plugin 与 unsupported_params 共用。
func persistConfig(cfgPath string, mutate func(generic map[string]any)) error {
	cfgWriteMu.Lock()
	defer cfgWriteMu.Unlock()
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		return err
	}
	var generic map[string]any
	if err := json.Unmarshal(data, &generic); err != nil {
		return fmt.Errorf("%s: %w", i18n.Tf("cmd.config.err.parse_short", "path", cfgPath), err)
	}
	mutate(generic)
	out, err := json.MarshalIndent(generic, "", "  ")
	if err != nil {
		return fmt.Errorf("%s: %w", i18n.T("cmd.config.err.encode"), err)
	}
	if err := writeConfigFile(cfgPath, append(out, '\n')); err != nil {
		return fmt.Errorf("%s: %w", i18n.Tf("cmd.config.err.write", "path", cfgPath), err)
	}
	return nil
}

// modelSection 取/建 config 的 model 段（各写回闭包共用）。
func modelSection(generic map[string]any) map[string]any {
	model, _ := generic["model"].(map[string]any)
	if model == nil {
		model = map[string]any{}
		generic["model"] = model
	}
	return model
}

// providerSection 定位 model.providers 中指定名字的条目（D110②）：
// primary 缺省 = model.primary 键，再缺省 = 首个条目。未命中返回 nil。
func providerSection(generic map[string]any, name string) map[string]any {
	model := modelSection(generic)
	providers, _ := model["providers"].([]any)
	if len(providers) == 0 {
		return nil
	}
	target := name
	if target == "" {
		target, _ = model["primary"].(string)
	}
	for _, pv := range providers {
		p, ok := pv.(map[string]any)
		if !ok {
			continue
		}
		if n, _ := p["name"].(string); target == "" || n == target {
			return p
		}
	}
	return nil
}

// cfgWriter 把 UI/命令面触发的 config 写回收拢为一处：path 即当前 profile
// 的 config.json，lvl 供 persistLevel 写回成功后同步部署活档位。
type cfgWriter struct {
	path       string
	lvl        *levelHolder
	unattended *unattendedHolder
	// defLevel 部署默认档（= config 里那个值，与活档位分开）：活档位是「没有会话时的
	// 兜底」，而「新会话的默认档」「跟随默认」要读的始终是部署这一份。
	defLevel *levelHolder
}

// persistLevel 写回 config 的 permissions.level：部署默认档（D22）。
//
// 会话内的改档不走这里——档位是会话级设置的一项，落在会话文件里，活值由会话自己
// 留着（app.Session.LevelNow）。这一条管的是「之后新建的会话继承哪一档」。
//
// 顺序是运行态**先**切、再写盘（D331）：写盘失败只影响下次启动的默认档，本进程
// 已经按新值走；调用方据返回值把这一点说清楚。
func (c *cfgWriter) persistLevel(l perm.Level) error {
	c.lvl.Set(l) // 部署活档位：没有会话时工具判定与界面兜底读它
	if c.defLevel != nil {
		c.defLevel.Set(l) // 部署默认档同步：之后新建的会话物化的就是新值
	}
	return persistConfig(c.path, func(generic map[string]any) {
		perms, _ := generic["permissions"].(map[string]any)
		if perms == nil {
			perms = map[string]any{}
			generic["permissions"] = perms
		}
		perms["level"] = string(l)
	})
}

// persistUnattended 写回 config 的 permissions.unattended：部署默认开关（D185 规则四）。
// 成功后同步部署活开关——会话自己的那份由会话级设置给（见 sessionHost.unattendedFor）。
func (c *cfgWriter) persistUnattended(on bool) error {
	if err := persistConfig(c.path, func(generic map[string]any) {
		perms, _ := generic["permissions"].(map[string]any)
		if perms == nil {
			perms = map[string]any{}
			generic["permissions"] = perms
		}
		perms["unattended"] = on
	}); err != nil {
		return err
	}
	if c.unattended != nil {
		c.unattended.Set(on)
	}
	return nil
}

// persistPluginEnabled 写回 config 的 plugins.<name>.enabled（Tier-1 启停，§7 操作面）。
// 只改这一个键，不整体重写 plugins 段：Tier-2 的 granted / trusted 由宿主自己维护，两边
// 各写各的才不会被对方的旧快照覆盖。
func (c *cfgWriter) persistPluginEnabled(name string, on bool) error {
	return persistConfig(c.path, func(generic map[string]any) {
		plugins, _ := generic["plugins"].(map[string]any)
		if plugins == nil {
			plugins = map[string]any{}
			generic["plugins"] = plugins
		}
		entry, _ := plugins[name].(map[string]any)
		if entry == nil {
			entry = map[string]any{}
			plugins[name] = entry
		}
		entry["enabled"] = on
	})
}

// persistPlugins 实现 /plugin 状态写回 config 的 plugins 段（D31）：键缺失语义靠
// 省略表达（enabled 缺省启用、granted 缺省空、trusted 缺省未信任）。
// trusted 是 D138 的启动信任指纹：**随 profile 走**（本文件就在 profiles/<name>/ 下）——两个
// profile 对同一个插件可以有各自的信任决定，不会因切 profile 而串味。
func (c *cfgWriter) persistPlugins(states map[string]plugin.State) error {
	return persistConfig(c.path, func(generic map[string]any) {
		pm := make(map[string]any, len(states))
		for name, st := range states {
			entry := map[string]any{}
			if st.Enabled != nil {
				entry["enabled"] = *st.Enabled
			}
			if len(st.Granted) > 0 {
				entry["granted"] = st.Granted
			}
			if st.Trusted != "" {
				entry["trusted"] = st.Trusted
			}
			if len(st.InboundMuted) > 0 {
				entry["inbound_muted"] = st.InboundMuted
			}
			pm[name] = entry
		}
		generic["plugins"] = pm
	})
}

// persistMCPServer 写回 config `mcpServers.<name>`（v1.2.0）：srv == nil = 删掉这条。
// 写前校验归调用方（写坏的条目会让下次启动 fail-fast）。删最后一条时保留空表：模板里
// `mcpServers: {}` 就是这个形态，「删光了」与「没这个键」在语义上是一回事。
func (c *cfgWriter) persistMCPServer(name string, srv *plugin.MCPServer) error {
	return persistConfig(c.path, func(generic map[string]any) {
		servers, _ := generic["mcpServers"].(map[string]any)
		if servers == nil {
			servers = map[string]any{}
			generic["mcpServers"] = servers
		}
		if srv == nil {
			delete(servers, name)
			return
		}
		servers[name] = srv // 结构体按 json tag 展开，与手写的键同形
	})
}

// persistModelRef 写回 model.primary 与 model.name（D32 / D382）：**一次** persistConfig
// 写两个键，不会留下「主家换了、模型名还指着旧家」的半个状态。provider 空 = 只改模型名
// （裸名兼容：老配置与 `-model` 的旧用法都不用改）。
func (c *cfgWriter) persistModelRef(provider, model string) error {
	return persistConfig(c.path, func(generic map[string]any) {
		m := modelSection(generic)
		m["name"] = model
		if provider != "" {
			m["primary"] = provider
		}
	})
}

// persistThink / persistEffort 实现 /think /effort 写回 config 的 model 段（D34；
// effort 空档 = 清除键，不发送）。
func (c *cfgWriter) persistThink(on bool) error {
	return persistConfig(c.path, func(generic map[string]any) {
		modelSection(generic)["think"] = on
	})
}

func (c *cfgWriter) persistEffort(level string) error {
	return persistConfig(c.path, func(generic map[string]any) {
		model := modelSection(generic)
		if level == "" {
			delete(model, "reasoning_effort") // off = 清除（不发送）
			return
		}
		model["reasoning_effort"] = level
	})
}

// persistToolsDisabled 写回 config 的 tools.disabled（D143）：只在设置窗动开关时
// 调用（推导态不写盘）；空集 = 显式空数组（≠ 键缺失的推导 ["think"]，见 builtinDisabled）。
func (c *cfgWriter) persistToolsDisabled(disabled []string) error {
	return persistConfig(c.path, func(generic map[string]any) {
		tools, _ := generic["tools"].(map[string]any)
		if tools == nil {
			tools = map[string]any{}
			generic["tools"] = tools
		}
		if len(disabled) == 0 {
			disabled = []string{} // 显式空数组（≠ 键缺失推导 ["think"]；nil 会编码成 null）
		}
		tools["disabled"] = disabled
	})
}

// persistMemorySource 写回 config 的 memory.source（D372）：只由设置窗与「用户停用了
// 当前选中的插件」两条路径调用。写原值（off / builtin / plugin:<名>），不做归一。
func (c *cfgWriter) persistMemorySource(source string) error {
	return persistConfig(c.path, func(generic map[string]any) {
		mem, _ := generic["memory"].(map[string]any)
		if mem == nil {
			mem = map[string]any{}
			generic["memory"] = mem
		}
		mem["source"] = source
	})
}

// persistPolicyOverrides 写回 config 的 permissions.overrides（D280）：设置窗改一条就
// 调一次。空表写显式空数组而不是删键——「用户删掉了最后一条例外」与「没设过」在
// 语义上不同，留着这个键能让下一次读配置的人分得清。
func (c *cfgWriter) persistPolicyOverrides(list []policyOverride) error {
	rows := make([]map[string]any, 0, len(list))
	for _, ov := range list {
		row := map[string]any{"origin": ov.Origin, "mode": ov.Mode}
		if ov.Tool != "" {
			row["tool"] = ov.Tool // 空工具 = 整个来源（acpgate），不写键
		}
		if ov.Dir != "" {
			row["dir"] = ov.Dir // 目录级放宽（D282）：只有「以后都允许」会写
		}
		rows = append(rows, row)
	}
	return persistConfig(c.path, func(generic map[string]any) {
		perms, _ := generic["permissions"].(map[string]any)
		if perms == nil {
			perms = map[string]any{}
			generic["permissions"] = perms
		}
		perms["overrides"] = rows
	})
}
