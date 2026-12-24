// Package plugin Tier-2 插件宿主（§6.4）：MCP server 的发现、校验、授权（grant）、
// 生命周期与可观测。Tier-1（进程内 Go 插件）不在此包：注册表与状态机在
// internal/plugin/tierone/，宿主适配在 internal/adapter/plugingo/。
//
// 依赖方向：adapter/mcpgate ← plugin（宿主编排协议适配器）；本包只依赖 domain/port/标准库。
package plugin

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
)

// 传输方式与风险档的合法取值：只认 stdio 与 streamable-http 两种传输（D30，声明规则见
// §6.3、§8）。
const (
	TransportStdio = "stdio"
	TransportHTTP  = "streamable-http"
	RiskSafe       = "safe"
	RiskConfirm    = "confirm"
)

// MCPConfig MCP server 启动描述（§6.3）：config `mcpServers.<name>` 的 mcp 段
// 与 `plugin.json` 的 `mcp` 段**字段一致**（声明与状态分离，D31）。
type MCPConfig struct {
	Transport string            `json:"transport"` // TransportStdio | TransportHTTP
	Command   string            `json:"command,omitempty"`
	Args      []string          `json:"args,omitempty"`
	Env       map[string]string `json:"env,omitempty"`     // 值可用 "secret:<环境变量名>" 引用
	URL       string            `json:"url,omitempty"`     // streamable-http 端点
	Headers   map[string]string `json:"headers,omitempty"` // 值可用 "secret:<环境变量名>" 引用
}

// Validate 启动声明自检（fail-fast）。
func (m MCPConfig) Validate(name string) error {
	switch m.Transport {
	case TransportStdio:
		if strings.TrimSpace(m.Command) == "" {
			return errors.New(i18n.Tf("plugin.cfg.stdio_no_command", "name", name))
		}
	case TransportHTTP:
		if strings.TrimSpace(m.URL) == "" {
			return errors.New(i18n.Tf("plugin.cfg.http_no_url", "name", name))
		}
	case "":
		return errors.New(i18n.Tf("plugin.cfg.transport_required",
			"name", name, "stdio", TransportStdio, "http", TransportHTTP))
	default:
		return errors.New(i18n.Tf("plugin.cfg.unknown_transport",
			"name", name, "transport", m.Transport, "stdio", TransportStdio, "http", TransportHTTP))
	}
	return nil
}

// MCPServer config `mcpServers.<name>` 条目：启动描述 + 能力与风险声明（§8）。
type MCPServer struct {
	MCPConfig // 匿名内嵌：JSON 字段平铺（transport/command/…）
	// Capabilities 所需能力（如 network）；首次启用逐项确认后写入 State.Granted（D31）。
	Capabilities []string `json:"capabilities,omitempty"`
	// Risk 工具风险（"" 视为 safe）：confirm 的工具逐次走 Confirmer。
	Risk string `json:"risk,omitempty"`
}

// Validate 条目自检（启动 fail-fast）。
func (s MCPServer) Validate(name string) error {
	if err := validateServerName(name); err != nil {
		return err
	}
	if err := s.MCPConfig.Validate(name); err != nil {
		return err
	}
	return validateRisk(s.Risk, name)
}

// State config `plugins.<name>`：启停与授权状态（D31；键缺失 = 启用、未授权）。
type State struct {
	// Enabled 启停；nil = 默认启用（D31）。
	Enabled *bool `json:"enabled,omitempty"`
	// Granted capability allowlist（grant 确认后写入磁盘的地方）。
	Granted []string `json:"granted,omitempty"`
	// Trusted 启动信任指纹（D138）：发现源 = plugins 时，用户在信任门里确认过一次的
	// 启动描述指纹（`Decl.Fingerprint()`）。**随 profile 走**（config 就在 profiles/<name>/）。
	// 空 = 从未确认（启动期弹一次）；与当前声明指纹不符 = 描述被改过，重新问。
	Trusted string `json:"trusted,omitempty"`
	// InboundMuted 逐通道静音（PLGIN）：列出 input / prompt / inject / signal 中被关掉的
	// 入站通道。空 = 全部按 Manifest 声明生效。
	InboundMuted []string `json:"inbound_muted,omitempty"`
}

// IsEnabled 键缺失按启用（D31 默认值）。
func (s State) IsEnabled() bool { return s.Enabled == nil || *s.Enabled }

// HasGranted capability 是否已授权。
func (s State) HasGranted(cap string) bool { return slices.Contains(s.Granted, cap) }

// Decl 一个 server 的完整声明：config `mcpServers` 条目或 `plugin.json` 的合并产物
// （D31 声明与状态分离）。Source 标注发现来源，供 /plugin list 展示。
type Decl struct {
	Name string `json:"name"`
	MCPConfig
	Capabilities []string `json:"capabilities,omitempty"`
	Risk         string   `json:"risk,omitempty"`
	Source       string   `json:"source"` // "config" | "plugins"
}

// 发现来源取值（/plugin list 展示）。
const (
	SourceConfig  = "config"  // config mcpServers 条目
	SourcePlugins = "plugins" // ~/.aquarius/plugins/<name>/plugin.json
)

// ToolRisk 声明风险 → 工具风险（domain/tool；confirm 逐次走 Confirmer，§9）。
// 显式声明照旧生效；未声明（"" = safe）时按发现源取默认（D328）：config 条目是用户
// 逐条写进配置的，默认 Safe；plugins 目录来源「放进去就加载」，默认 Confirm。
func (d Decl) ToolRisk() tool.Risk {
	if d.Risk == RiskConfirm {
		return tool.Confirm
	}
	if d.Risk == "" && d.Source == SourcePlugins {
		return tool.Confirm
	}
	return tool.Safe
}

// LaunchDesc 人类可读的启动描述（D138 信任门提示词用）：stdio = 命令行原文，
// http = 端点 URL。env/headers 不进正文（键值里可能有 secret 引用）。
func (d Decl) LaunchDesc() string {
	switch d.Transport {
	case TransportStdio:
		parts := append([]string{d.Command}, d.Args...)
		return strings.Join(parts, " ")
	case TransportHTTP:
		return d.URL
	}
	return ""
}

// Fingerprint 启动描述的稳定指纹（D138）：transport + command + args + url。
// env/headers **不进**指纹——这两项的值是 secret 引用，随环境变化，且不改变信任的
// 对象（「跑的是哪个程序」）。指纹只用于「描述被改过 ⇒ 重新信任」，不做安全边界。
func (d Decl) Fingerprint() string {
	var b strings.Builder
	b.WriteString(d.Transport)
	if d.Command != "" {
		b.WriteString("\x00" + d.Command)
		for _, a := range d.Args {
			b.WriteString("\x00" + a)
		}
	}
	if d.URL != "" {
		b.WriteString("\x00" + d.URL)
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:8])
}

// Manifest `plugin.json`（§6.3）：与 config `mcpServers` 同为声明来源（D31）。
type Manifest struct {
	Name         string    `json:"name"`
	MCP          MCPConfig `json:"mcp"`
	Capabilities []string  `json:"capabilities,omitempty"`
	Risk         string    `json:"risk,omitempty"`
	// Entry Tier-3 动态插件的入口声明（D357）：有这段的清单是 Tier-3 的对象，Tier-2 的
	// 发现扫描静默跳过（dynamic-plugin-design.md §6）。只识别不校验——校验归 Tier-3 装载器。
	Entry struct {
		Pkg  string `json:"pkg"`
		Func string `json:"func"`
	} `json:"entry,omitempty"`
}

// ParseManifest 解析并校验 plugin.json 字节。
func ParseManifest(data []byte) (*Manifest, error) {
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("%s: %w", i18n.T("plugin.cfg.parse"), err)
	}
	if m.Entry.Pkg != "" || m.Entry.Func != "" {
		// Tier-3 动态插件的清单（D357）：不按 MCP 形状校验（没有 mcp 段是常态），交给
		// Tier-3 装载器；调用方按 Entry 段静默跳过。
		return &m, nil
	}
	if err := m.Validate(); err != nil {
		return nil, err
	}
	return &m, nil
}

// Validate manifest 自检（§6.4 #2）。
func (m *Manifest) Validate() error {
	if err := validateServerName(m.Name); err != nil {
		return fmt.Errorf("plugin.json: %w", err)
	}
	if err := m.MCP.Validate(m.Name); err != nil {
		return fmt.Errorf("plugin.json: %w", err)
	}
	if err := validateRisk(m.Risk, m.Name); err != nil {
		return fmt.Errorf("plugin.json: %w", err)
	}
	return nil
}

// validateServerName 服务器名同时出现在 `mcp:<server>:<tool>` 工具名与
// `/mcp:<server>:<prompt>` 命令里——禁止冒号与空白，保证按冒号切分无歧义。
func validateServerName(name string) error {
	if name == "" {
		return errors.New(i18n.T("plugin.cfg.name_empty"))
	}
	if strings.ContainsAny(name, ": \t") {
		return errors.New(i18n.Tf("plugin.cfg.name_chars", "name", name))
	}
	return nil
}

// validateRisk 风险取值校验（"" = safe）。
func validateRisk(risk, name string) error {
	switch risk {
	case "", RiskSafe, RiskConfirm:
		return nil
	default:
		return errors.New(i18n.Tf("plugin.cfg.unknown_risk",
			"name", name, "risk", risk, "safe", RiskSafe, "confirm", RiskConfirm))
	}
}
