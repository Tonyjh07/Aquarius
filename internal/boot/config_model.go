package boot

// model 段（D173）：provider、密钥池、模型条目、能力位、降级链、采样与单价——声明结构
// 加全部推导（缺省能力位、整链能力取与、降级链快照）与启动期校验（normalize）。

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/app"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// providerConfig 单个 provider 接入（D173 起含协议与密钥池）：承载「怎么连」。
type providerConfig struct {
	// Name provider 唯一标识（model.primary / model.fallback 按名引用）。
	Name string `json:"name"`
	// Kind 协议（D173）：openai-chat（空 = 该档）| openai-responses | anthropic。
	// 决定装配根造哪个适配器；base_url 是路径前缀，适配器在其后追加各自端点。
	Kind string `json:"kind,omitempty"`
	// BaseURL 端点路径前缀（如 https://api.openai.com/v1）。
	BaseURL string `json:"base_url"`
	// Keys 密钥池（D173）：按序轮换，逐把独立冷却。空 = 一条空引用（回落默认 secret）。
	Keys []keyConfig `json:"keys"`
	// Models 模型条目：名字 + 能力位。首个 = 该 provider 的缺省请求模型。
	Models []modelEntry `json:"models"`
	// Tokenizer 本地 tokenizer.json 路径（精确计数②，D26）；空 = 通用估算③。
	Tokenizer string `json:"tokenizer"`
	// UnsupportedParams 服务端已知不认的请求参数（D34 自动记录，启动注入省略）。
	// D173：只对 openai-chat 生效（另两种协议是自家规范，参数写错就是 bug）。
	UnsupportedParams []string `json:"unsupported_params,omitempty"`
	// Family 端点家族（D307）：只决定 server_caps 的缺省值，**不作门禁**。键缺失 = 按
	// base_url 的 host 猜；猜不出来（含自建网关）就是空，一项服务端能力都不发。
	// 用户显式填了就以用户写的为准——网关后面挂着官方模型时，host 猜不出来但用户知道。
	Family string `json:"family,omitempty"`
	// ServerCaps 该端点认的服务端能力（D307）：nil = 键缺失 = 按 family 取缺省；
	// 非 nil = 以声明为准（空数组 = 一项都不认）。指针区分「没写」与「写了空」，与
	// modelEntry.Caps 同一套规则。
	ServerCaps *[]string `json:"server_caps,omitempty"`
	// UnsupportedServerCaps 实测不认的服务端能力（D307 自动记录，发之前剔除）。与
	// UnsupportedParams 同源：收到 400 且错误指向该能力时记一笔，此后不再发。
	UnsupportedServerCaps []string `json:"unsupported_server_caps,omitempty"`
	// Headers 附加到每次 chat 请求的自定义头（D253）：兼容端点（自建网关/镜像）需要的
	// 路由或计费头。**只对 openai-chat 生效**（同 UnsupportedParams 规则）。值原样发送，
	// 同名时覆盖适配器的默认头与鉴权头。
	Headers map[string]string `json:"headers,omitempty"`
}

// keyConfig 密钥池条目（D173）。Label 只用于界面展示（「主账号」「备用」），不参与
// 解析；APIKey 的取值规则与旧 provider.api_key 完全一致（D35/D151/D161）。
type keyConfig struct {
	Label  string `json:"label,omitempty"`
	APIKey string `json:"api_key"`
}

// modelEntry 模型条目（D173）：名字 + 能力位 + 上下文窗口，不继承 provider。
type modelEntry struct {
	Name string `json:"name"`
	// Caps 能力位：nil = 键缺失（按协议缺省，§8 的表）；非 nil = 以声明为准
	// （空数组 = 三项全关——「没写」与「写了空」是两回事，所以要指针区分）。
	Caps *[]string `json:"caps,omitempty"`
	// ContextWindow 该模型的上下文窗口 tokens（D177）；0/省略 = 不声明，预算只看全局
	// limits.max_context_tokens。这是模型的硬上限，不是「想用多少」——想省钱的旋钮仍
	// 是全局那项（见 effectiveMaxContext）。
	ContextWindow int `json:"context_window,omitempty"`
	// Enabled 是否启用（D180）：键缺失 = 启用（旧配置零迁移）；显式 false = 保留声明但
	// 不参与选型（不再出现在降级链选项与缺省模型选择里）。用指针区分「没写」与「写了
	// false」——写回时只有 false 才落键，配置不会因为一次应用长出满屏 enabled: true。
	Enabled *bool `json:"enabled,omitempty"`
	// Sampling 逐模型采样参数覆盖（D204）：只写想改的那几项，其余继承 model.sampling
	// （Overlay 合并）。键缺失 = 完全继承。
	Sampling *samplingConfig `json:"sampling,omitempty"`
	// CostIn / CostOut 单价，**每百万 token**（D205，与厂商报价同规则）；0 = 未声明。
	CostIn  float64 `json:"cost_in,omitempty"`
	CostOut float64 `json:"cost_out,omitempty"`
	// CostCacheRead / CostCacheWrite / CostCacheWrite1h 缓存分量的单价（D392，每百万
	// token）：命中读、5m 写入、1h 写入。**指针区分「没填」与「填了 0」**——没填回落
	// cost_in（全价，与加这三格之前逐字节一致）；填 0 表示这项免费。Anthropic 的
	// 1h 缓存票价 2×、5m 是 1.25×，所以两档必须分开。
	CostCacheRead    *float64 `json:"cost_cache_read,omitempty"`
	CostCacheWrite   *float64 `json:"cost_cache_write,omitempty"`
	CostCacheWrite1h *float64 `json:"cost_cache_write_1h,omitempty"`
	// Currency 这几格单价的币种（ISO-4217 三字母，如 CNY / USD，D392）；空 = USD。
	// **币种是单价的属性**：不同 provider 可以填不同币种，汇总时按币种分开加，不换算汇率。
	Currency string `json:"currency,omitempty"`
}

// rate 本条目的费率（D392）：把「没填」解析成回落值，出去的全是可直接乘的数。
//
// 回落链是**逐档**的，不是全兜到 in：1h → 通用写价 → in。Anthropic 只用 1h 的人只填
// 一格就够；只填 in/out 的人一个字不改，行为与加缓存价之前完全一致（缓存按全价算）。
func (e *modelEntry) rate() port.ModelRate {
	in, out := e.CostIn, e.CostOut
	read := in
	if e.CostCacheRead != nil {
		read = *e.CostCacheRead
	}
	write := in
	if e.CostCacheWrite != nil {
		write = *e.CostCacheWrite
	}
	write1h := write
	if e.CostCacheWrite1h != nil {
		write1h = *e.CostCacheWrite1h
	}
	return port.ModelRate{
		In: in, CacheRead: read, CacheWrite: write, CacheWrite1h: write1h, Out: out,
		Currency: strings.ToUpper(strings.TrimSpace(e.Currency)),
	}
}

// negativeCacheCost 缓存三格里有负值（未填的 nil 不算）。
func (e *modelEntry) negativeCacheCost() bool {
	for _, p := range []*float64{e.CostCacheRead, e.CostCacheWrite, e.CostCacheWrite1h} {
		if p != nil && *p < 0 {
			return true
		}
	}
	return false
}

// isCurrencyCode ISO-4217 形态：三个字母（大小写不敏感）。
//
// 不查「世上是否真有这个币」：那张表每几年加一个，硬编码一份就等于给自己留了个会过期的
// 白名单。长度与字母集已经拦住绝大多数手误（`RMB` 这种常见的非 ISO 写法会被放进来，
// 但它在符号表里认得，见 port.CurrencySymbol）。
func isCurrencyCode(s string) bool {
	if len(s) != 3 {
		return false
	}
	for i := 0; i < 3; i++ {
		c := s[i]
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') {
			return false
		}
	}
	return true
}

// isEnabled 该模型条目是否启用（D180：键缺失 = 启用）。
func (m *modelEntry) isEnabled() bool { return m.Enabled == nil || *m.Enabled }

// fallbackEntry 降级链一项（D173）：provider + 可选模型。Model 空 = 该 provider 的
// models[0]；同一 provider 可重复出现（同家不同型号兜底），但二元组不得重复。
type fallbackEntry struct {
	Provider string `json:"provider"`
	Model    string `json:"model,omitempty"`
}

// samplingConfig 采样参数声明（D204）。**浮点用指针**：键缺失 / null = 不发送（交服务端
// 默认），写 0 就是真的发 0——temperature 0（要确定性输出）不能与「没写」共用零值。
type samplingConfig struct {
	Temperature *float64 `json:"temperature,omitempty"`
	TopP        *float64 `json:"top_p,omitempty"`
	MaxTokens   int      `json:"max_tokens,omitempty"` // 0 = 不发送（真实上限仍由本轮预算决定）
	Stop        []string `json:"stop,omitempty"`       // 空 = 不发送
}

// toSampling 声明 → 端口采样参数。
//
// Stop **原样保留**（不做 trim）：`"\n"`、`" "` 这类本身就是合法停止串，去掉首尾空白
// 会把用户写的串改成另一个串；只拒绝**空串**（那没法当停止条件）。
func (s samplingConfig) toSampling() port.Sampling {
	return port.Sampling{
		Temperature: s.Temperature,
		TopP:        s.TopP,
		MaxTokens:   s.MaxTokens,
		Stop:        append([]string(nil), s.Stop...),
	}
}

// modelOwners 模型 → provider 名的只读表（USAGEUI/P4-7；实现 app.ModelOwners）。
type modelOwners map[string]string

func (o modelOwners) Owner(model string) (string, bool) {
	name, ok := o[model]
	return name, ok
}

// modelOwnersOf 把 `providers[].models[]` 摊平成模型 → provider 的映射：用量视图按商家
// 分项就靠这张表。
//
// 同名模型在多家下都声明时**按声明顺序先到先得**：节点里只记了裸模型名，配置给不出
// 「这一笔来自哪家」的更多信息，猜不了也不该猜。表在装配期建一次——运行中新写的 provider
// 要到下次启动才认得出（认不出的归「未归属」）；分项只是把已经记下的钱归堆，不值得为它
// 在请求路径上加锁读配置。
func modelOwnersOf(m modelConfig) app.ModelOwners {
	table := modelOwners{}
	for _, p := range m.Providers {
		for _, e := range p.Models {
			if e.Name == "" {
				continue
			}
			if _, seen := table[e.Name]; !seen {
				table[e.Name] = p.Name
			}
		}
	}
	return table
}

// modelConfig 模型接入配置（D173 v2：能力位下沉到模型、密钥池、逐项降级链）。
type modelConfig struct {
	// Providers provider 列表，至少一条。
	Providers []providerConfig `json:"providers"`
	// Primary 当前生效 provider（providers 中的 name；缺省 = 首个）。
	Primary string `json:"primary,omitempty"`
	// Fallback 有序降级顺序（仅网络类错误触发；二元组不得重复、不含 primary 当前模型）。
	Fallback []fallbackEntry `json:"fallback,omitempty"`
	// Name 当前模型名（在 primary 的 models 内；缺省 = primary.models[0]）。
	Name string `json:"name"`
	// Think 原生思考总开关（/think 写回，D34）；nil = 键缺失（展示为开、不发布尔）。
	Think *bool `json:"think,omitempty"`
	// ReasoningEffort 推理档位（/effort 写回，D34）；空 = 不发送。
	ReasoningEffort string `json:"reasoning_effort,omitempty"`
	// ThinkTool think 草稿工具可见性（D34）；默认 false（隐藏），改后重启生效。
	ThinkTool bool `json:"think_tool,omitempty"`
	// EchoThinking 思考回传开关（D42）；nil = 键缺失 = 回传（DeepSeek 等兼容端点带
	// tools 时强制回传 reasoning_content，缺失即 400）；显式 false = 不回传，改后重启生效。
	EchoThinking *bool `json:"echo_thinking,omitempty"`
	// Sampling 整链缺省采样参数（D204）；键缺失 = 全不发送。逐模型覆盖见
	// modelEntry.Sampling（Overlay 合并）。
	Sampling samplingConfig `json:"sampling,omitempty"`
}

// 协议标识（D173）；空 kind 归一为 openai-chat。
const (
	kindOpenAIChat      = "openai-chat"
	kindOpenAIResponses = "openai-responses"
	kindAnthropic       = "anthropic"
)

// temperatureMaxAnthropic Anthropic Messages API 只接 temperature 0..1（OpenAI 两协议接 0..2，
// 见 port.SettingsTemperatureMax）。这是协议差异，不是「允许用户填到哪」——上限更宽的那档
// 由设置窗与启动校验共用同一张表，协议细分只在这里再收紧。
const temperatureMaxAnthropic = 1.0

// protocolKind 归一后的协议标识（空 = openai-chat）。
func (p *providerConfig) protocolKind() string {
	if k := strings.TrimSpace(p.Kind); k != "" {
		return k
	}
	return kindOpenAIChat
}

// defaultCaps 协议缺省能力位（D173，§8 的表）：只在模型条目省略 caps 时使用。
func defaultCaps(kind string) port.ModelCaps {
	switch kind {
	case kindOpenAIResponses:
		return port.ModelCaps{Tools: true, Reasoning: true, Vision: true}
	case kindAnthropic:
		// Messages API 全系支持图片与工具；extended thinking 要显式给 budget_tokens，
		// 旧模型不接受——不猜。
		return port.ModelCaps{Tools: true, Vision: true}
	default:
		// openai-chat：思考参数不认时有「剥离重试 + unsupported_params」兜底（D34），
		// 猜错的代价只是一次往返；图片各端点差异太大，不猜。
		return port.ModelCaps{Tools: true, Reasoning: true}
	}
}

// capsOf 解析某模型条目的能力位：键缺失 = 协议缺省；写了就以声明为准。
// 未识别的名字忽略（集合只有三个词；写错一个拼写不该把整条声明作废）。
func (p *providerConfig) capsOf(m modelEntry) port.ModelCaps {
	if m.Caps == nil {
		return defaultCaps(p.protocolKind())
	}
	return port.CapsFromNames(*m.Caps)
}

// 端点家族（D307）：只登记「这一版真给了服务端能力缺省」的那几家。家族名不是身份判定，
// 是缺省值来源——判「是不是官方」技术上做不到（网关可以反代官方模型），也没必要。
const familyDeepSeek = "deepseek"

// knownFamilies 合法家族名（启动校验只拦拼错的词：写错一个字母就等于把全部服务端能力
// 静默关掉，而这件事没有任何运行期报错会提醒）。
func knownFamilies() []string { return []string{familyDeepSeek} }

// endpointFamily 生效家族：显式声明优先，键缺失才按 base_url 的 host 猜。
func (p *providerConfig) endpointFamily() string {
	if f := strings.ToLower(strings.TrimSpace(p.Family)); f != "" {
		return f
	}
	return familyFromHost(p.BaseURL)
}

// familyFromHost 按 base_url 的 host 猜家族（猜不出来返回空）。
//
// 后缀匹配**必须带前导点**：裸 `HasSuffix(host, "deepseek.com")` 会把 `notdeepseek.com`
// 判成同一家；带点之后 `api.deepseek.com.evil.com` 也正确落空。base_url 少了 scheme 时
// 补一个 `//` 再解析——那是常见手写形态，不值得因此猜不出 host。
func familyFromHost(baseURL string) string {
	s := strings.TrimSpace(baseURL)
	u, err := url.Parse(s)
	if err == nil && u.Hostname() == "" {
		u, err = url.Parse("//" + s)
	}
	if err != nil || u == nil {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	if host == familyDeepSeek+".com" || strings.HasSuffix(host, "."+familyDeepSeek+".com") {
		return familyDeepSeek
	}
	return ""
}

// defaultServerCaps 家族与协议共同的缺省服务端能力：键缺失且认得出端点时，缺省值取自这里。
// 空家族且协议不提供缺省 = 一项都不认：不认识的端点不假设能力，猜错的代价是发一次 400
// 而不是静默降级。
//
// 两个入参回答两个不同的问题：family 说的是「这家端点有哪些扩展」（title 这类字段是
// DeepSeek 加的）；kind 说的是「这个协议本身有什么机制」——前缀缓存断点是 Messages API
// 的协议要求（不标就零缓存），与哪一家无关，所以由 kind 给缺省（D393）。
func defaultServerCaps(family, kind string) port.ServerCaps {
	switch family {
	case familyDeepSeek:
		return port.ServerCaps{Title: true, ReadURL: true, Files: true, WebSearch: true, Safety: true,
			PromptCache: kind == kindAnthropic}
	}
	if kind == kindAnthropic {
		return port.ServerCaps{PromptCache: true}
	}
	return port.ServerCaps{}
}

// serverCaps 该端点实际会发的服务端能力：显式 server_caps 优先（空数组 = 一项都不认），
// 键缺失才取家族缺省；再减掉 unsupported_server_caps 里实测不认的那几项。
//
// 三个字段各自回答一件事，别混：「写了什么」（ServerCaps）、「按家族该给什么」
// （Family / host）、「实测不认什么」（UnsupportedServerCaps）。消费方只问这一个函数。
func (p *providerConfig) serverCaps() port.ServerCaps {
	var c port.ServerCaps
	if p.ServerCaps != nil {
		c = port.ServerCapsFromNames(*p.ServerCaps)
	} else {
		c = defaultServerCaps(p.endpointFamily(), p.protocolKind())
	}
	for _, n := range p.UnsupportedServerCaps {
		c = c.Drop(n)
	}
	return c
}

// modelByName 按名取模型条目（未命中返回 nil）。
func (p *providerConfig) modelByName(name string) *modelEntry {
	for i := range p.Models {
		if p.Models[i].Name == name {
			return &p.Models[i]
		}
	}
	return nil
}

// models0 该 provider 的缺省请求模型：首个**启用**的条目（D180）。启动校验会拒掉
// 「一家一个都没启用」的配置，所以正常路径上这里总能拿到名字；末尾的兜底只针对运行期
// 手改内存的行（界面全部取消勾选但还没应用时，类名解析不该炸）。
func (p *providerConfig) models0() string {
	for i := range p.Models {
		if p.Models[i].isEnabled() {
			return p.Models[i].Name
		}
	}
	return p.Models[0].Name
}

// enabledModels 该 provider 参与选型的模型名（D180：禁用项保留声明但不进可选清单）。
func (p *providerConfig) enabledModels() []string {
	out := make([]string, 0, len(p.Models))
	for i := range p.Models {
		if p.Models[i].isEnabled() {
			out = append(out, p.Models[i].Name)
		}
	}
	return out
}

// byName 按名取 provider（未命中返回 nil）。
func (m *modelConfig) byName(name string) *providerConfig {
	for i := range m.Providers {
		if m.Providers[i].Name == name {
			return &m.Providers[i]
		}
	}
	return nil
}

// primaryProvider 当前生效 provider；**一条 provider 都没有时返回 nil**（D278 决策 3：
// 空 `model.providers` 从配置错误降为可启动空态，调用方必须自己接住 nil，不能再假定
// 一定有一家可用）。
func (m *modelConfig) primaryProvider() *providerConfig {
	if p := m.byName(m.Primary); p != nil {
		return p
	}
	if len(m.Providers) == 0 {
		return nil
	}
	return &m.Providers[0]
}

// entryCaps 链上一项的能力位（未声明的模型名按协议缺省，与 currentCaps 同规则）。
func (m *modelConfig) entryCaps(provider, model string) port.ModelCaps {
	p := m.byName(provider)
	if p == nil {
		return port.ModelCaps{}
	}
	var e *modelEntry
	if model == "" {
		e = p.modelByName(p.models0()) // 缺省模型 = 首个启用项（D180）
	} else {
		e = p.modelByName(model)
	}
	if e == nil {
		return defaultCaps(p.protocolKind())
	}
	return p.capsOf(*e)
}

// currentCaps primary 当前模型自己的能力位（不含链上其他环节）。
// 空态（无 provider）：三项全关——没有服务可问，能力位写成「有」只会让界面允诺做不到的事。
func (m *modelConfig) currentCaps() port.ModelCaps {
	p := m.primaryProvider()
	if p == nil {
		return port.ModelCaps{}
	}
	return m.entryCaps(p.Name, m.Name)
}

// samplingTables 采样参数的热生效快照（D204）：整链缺省 + 逐模型覆盖。装配根保存一个
// 原子指针，Agent 每轮按当前模型名现取；设置窗「保存并应用」后换掉整份即可热生效，
// 不必重建 Agent。
type samplingTables struct {
	base    port.Sampling
	byModel map[string]port.Sampling
}

// For 取某模型的生效采样参数：缺省叠该模型的覆盖（没覆盖就只返回缺省）。
func (t *samplingTables) For(model string) port.Sampling {
	if t == nil {
		return port.Sampling{}
	}
	if o, ok := t.byModel[model]; ok {
		return t.base.Overlay(o)
	}
	return t.base
}

// samplingTables 从模型配置现算一份快照。
func (m *modelConfig) samplingTables() *samplingTables {
	return &samplingTables{base: m.Sampling.toSampling(), byModel: m.samplingOverrides()}
}

// samplingFor 某模型（provider+model 二元组）的生效采样参数（D204）：model.sampling 作
// 整链缺省，该模型条目自带的覆盖只改该条目写了的项。
//
// 降级路径要用**降级目标自己那份**：模型名在装饰器里才确定，而参数得跟着改。
func (m *modelConfig) samplingFor(provider, model string) port.Sampling {
	base := m.Sampling.toSampling()
	p := m.byName(provider)
	if p == nil {
		return base
	}
	var e *modelEntry
	if model == "" {
		e = p.modelByName(p.models0())
	} else {
		e = p.modelByName(model)
	}
	if e == nil || e.Sampling == nil {
		return base
	}
	return base.Overlay(e.Sampling.toSampling())
}

// samplingOverrides 逐模型覆盖表（D204）：模型名 → 该条目的覆盖（不含整链缺省）。
// Agent 每轮按当前模型名合并，故这张表只放「这个模型与缺省不同的那几项」。
// 同名模型出现在多个 provider 时取首个声明（primary 在列表前，符合直觉）。
func (m *modelConfig) samplingOverrides() map[string]port.Sampling {
	out := map[string]port.Sampling{}
	for _, p := range m.Providers {
		for _, e := range p.Models {
			if e.Sampling == nil {
				continue
			}
			if _, seen := out[e.Name]; seen {
				continue
			}
			out[e.Name] = e.Sampling.toSampling()
		}
	}
	return out
}

// currentSampling primary 当前模型的生效采样参数（Agent 每轮注入的那份）。
func (m *modelConfig) currentSampling() port.Sampling {
	p := m.primaryProvider()
	if p == nil {
		return m.Sampling.toSampling() // 空态：只剩整链缺省，没有模型可覆盖
	}
	return m.samplingFor(p.Name, m.Name)
}

// rateFor 某模型的费率（D205/D392，每百万 token）；查不到 = 零值（Declared() 为 false，
// 界面不显示费用）。回落链在 modelEntry.rate 里解析完，这里只负责找到条目。
func (m *modelConfig) rateFor(provider, model string) port.ModelRate {
	p := m.byName(provider)
	if p == nil {
		return port.ModelRate{}
	}
	var e *modelEntry
	if model == "" {
		e = p.modelByName(p.models0())
	} else {
		e = p.modelByName(model)
	}
	if e == nil {
		return port.ModelRate{}
	}
	return e.rate()
}

// chainCapsOf 以 provider/model 为链头的整链生效能力（D173：三项各自取与）。
// 降级发生在半路上——图片那时已经进了请求体，剥不掉；工具与思考同规则（发出去就
// 收不回）。
//
// 参数化是为了 `/model` 展示：热切到另一家之后，括号里的能力位不能还停在启动时那个
// 模型上（D382）。链头自己不再作为降级项重复取与。
func (m *modelConfig) chainCapsOf(provider, model string) port.ModelCaps {
	caps := m.entryCaps(provider, model)
	for _, fb := range m.Fallback {
		if fb.Provider == provider && (fb.Model == "" || fb.Model == model) {
			continue // 链头自己（fallback 里可能留着一模一样的二元组）
		}
		c := m.entryCaps(fb.Provider, fb.Model)
		caps.Tools = caps.Tools && c.Tools
		caps.Reasoning = caps.Reasoning && c.Reasoning
		caps.Vision = caps.Vision && c.Vision
	}
	return caps
}

// chainCaps 启动快照那条链的生效能力（primary 的当前模型当链头）。
func (m *modelConfig) chainCaps() port.ModelCaps {
	return m.chainCapsOf(m.primaryName(), m.Name)
}

// chainServerCaps 整条降级链**都认**的服务端能力（D307/D309）：与 chainCaps 同一套取与
// 规则——某一环不认，那个字段就不发。首轮被 400 拒掉换不来标题，只换来一次失败。
//
// 一个 provider 都没有，或链上有认不出的端点，一律返回空集。
func (m *modelConfig) chainServerCaps() port.ServerCaps {
	p := m.primaryProvider()
	if p == nil {
		return port.ServerCaps{}
	}
	caps := p.serverCaps()
	for _, fb := range m.Fallback {
		q := m.byName(fb.Provider)
		if q == nil {
			return port.ServerCaps{}
		}
		caps = caps.And(q.serverCaps())
	}
	return caps
}

// enrichModels 用配置补齐服务端模型列表里缺的元信息（D173/D177）：服务端 `/models`
// 只返回名字，能力位与上下文窗口只能来自 config。只填不删——列表的可用性以服务端为准，
// 但声明过的元信息要能显示出来，否则 `/model` 里满屏都是没有标注的裸名字。
//
// 按每条自己的 Provider 查声明（D382）：链头换到别家时，补的必须是那家的声明；插件
// 模型没有 Provider，也就不进这套补齐（它们不挂在任何 provider 上）。
//
// D180：**声明过但未启用**的模型不进可选清单（「保留声明但不参与选型」）；当前模型例外
// ——当前模型是正在跑的事实，藏起来只会让人以为配错了。
func (m *modelConfig) enrichModels(infos []port.ModelInfo, currentProvider, currentModel string) []port.ModelInfo {
	out := make([]port.ModelInfo, 0, len(infos))
	for _, info := range infos {
		if p := m.byName(info.Provider); p != nil {
			if e := p.modelByName(info.Name); e != nil {
				if !e.isEnabled() && !(info.Provider == currentProvider && info.Name == currentModel) {
					continue
				}
				info.Caps = p.capsOf(*e)
				info.ContextWindow = e.ContextWindow
				// D205/D392：费率每百万 token、来自 config 声明（服务端 /models 不报价格），
				// 回落链在这里已经解析完——`/model` 展示与折算用的是同一份结果。
				info.Cost = e.rate()
			}
		}
		out = append(out, info)
	}
	return out
}

// modelChainOf 以 provider/model 为链头的逐环快照（D173：/model 标注「哪一环拉低了
// 整链」）。首项是链头自己，其后按 fallback 顺序；与链头重复的二元组略过。
// 空态（无 provider）返回空链——`/model` 据此显示「还没配置模型」，而不是一条
// provider 名为空的假链。
func (m *modelConfig) modelChainOf(provider, model string) []app.ModelLink {
	p := m.byName(provider)
	if p == nil {
		return nil
	}
	links := []app.ModelLink{{
		Provider: p.Name, Model: model, Caps: m.entryCaps(p.Name, model), Primary: true,
	}}
	for _, fb := range m.Fallback {
		if fb.Provider == p.Name && (fb.Model == "" || fb.Model == model) {
			continue
		}
		linkModel := fb.Model
		if linkModel == "" {
			if tp := m.byName(fb.Provider); tp != nil {
				linkModel = tp.models0()
			}
		}
		links = append(links, app.ModelLink{
			Provider: fb.Provider, Model: linkModel, Caps: m.entryCaps(fb.Provider, fb.Model),
		})
	}
	return links
}

// modelChain 启动快照那条链（见 modelChainOf）。
func (m *modelConfig) modelChain() []app.ModelLink {
	return m.modelChainOf(m.primaryName(), m.Name)
}

// currentContextWindow primary 当前模型声明的上下文窗口（0 = 未声明）。
func (m *modelConfig) currentContextWindow() int {
	p := m.primaryProvider()
	if p == nil {
		return 0
	}
	e := p.modelByName(m.Name)
	if e == nil {
		return 0
	}
	return e.ContextWindow
}

// effectiveMaxContext 装配用的上下文预算（D177）：min(当前模型的窗口, 全局预算)。
// 全局那项是用户给自己定的上限（想省钱就调小），模型窗口是硬上限（超了服务端直接
// 拒）；两者都生效、谁小听谁的。模型未声明窗口 = 全局值（升级前行为）。
//
// 为什么不参与整链取与：装配发生在请求发出前，那时用的是 primary 的当前模型；
// 降级换模型是半路发生的，按大窗口装好再换小窗口模型只能靠服务端报错。压缩阈值、
// /usage 占用、截断水位三处必须同源，否则「显示还有空间」与「真发得出去」会打架。
func (m *modelConfig) effectiveMaxContext(global int) int {
	if w := m.currentContextWindow(); w > 0 && (global <= 0 || w < global) {
		return w
	}
	return global
}

// narrowNote 链窄于当前模型时的提示（空 = 没窄）。启动期打一行警告——D173：加一条
// 弱模型会静默削能力，不能让人自己发现，所以要指名是哪一环。
func (m *modelConfig) narrowNote() string {
	cur, chain := m.currentCaps(), m.chainCaps()
	sep := i18n.T("cmd.config.sep.list")
	var lost []string
	if cur.Tools && !chain.Tools {
		lost = append(lost, i18n.T("cmd.config.caps.tools"))
	}
	if cur.Reasoning && !chain.Reasoning {
		lost = append(lost, i18n.T("cmd.config.caps.reasoning"))
	}
	if cur.Vision && !chain.Vision {
		lost = append(lost, i18n.T("cmd.config.caps.vision"))
	}
	if len(lost) == 0 {
		return ""
	}
	note := i18n.Tf("cmd.config.narrow.chain", "model", m.Name, "lost", strings.Join(lost, sep))
	var weak []string
	for _, l := range m.modelChain()[1:] {
		var missing []string
		if cur.Tools && !l.Caps.Tools {
			missing = append(missing, i18n.T("cmd.config.caps.tools_short"))
		}
		if cur.Reasoning && !l.Caps.Reasoning {
			missing = append(missing, i18n.T("cmd.config.caps.reasoning"))
		}
		if cur.Vision && !l.Caps.Vision {
			missing = append(missing, i18n.T("cmd.config.caps.vision_short"))
		}
		if len(missing) > 0 {
			weak = append(weak, i18n.Tf("cmd.config.narrow.weak_item",
				"provider", l.Provider, "model", l.Model, "missing", strings.Join(missing, sep)))
		}
	}
	if len(weak) > 0 {
		note += i18n.Tf("cmd.config.narrow.weak", "items",
			strings.Join(weak, i18n.T("cmd.config.sep.item")))
	}
	return note + i18n.T("cmd.config.narrow.tail")
}

// validateSampling 采样参数的取值范围校验（D204，启动期一次）。只拦「服务端必然拒收」的
// 声明，不替用户改值——温度 1.5 被静默截到 1.0，比启动报错更难查（用户以为设的是 1.5）。
//
// 协议差异：Chat Completions / Responses 接受 temperature 0..2；Anthropic Messages API
// 只接受 0..1。top_p 三协议都是 0..1。
func validateSampling(s port.Sampling, kind, where string) error {
	if t := s.Temperature; t != nil {
		hi := port.SettingsTemperatureMax
		if kind == kindAnthropic {
			hi = temperatureMaxAnthropic
		}
		if *t < port.SettingsTemperatureMin || *t > hi {
			return fmt.Errorf("%s", i18n.Tf("cmd.config.err.sampling_temperature",
				"where", where, "value", *t, "max", hi))
		}
	}
	if p := s.TopP; p != nil && (*p < port.SettingsTopPMin || *p > port.SettingsTopPMax) {
		return fmt.Errorf("%s", i18n.Tf("cmd.config.err.sampling_top_p",
			"where", where, "value", *p, "max", port.SettingsTopPMax))
	}
	if s.MaxTokens < 0 {
		return fmt.Errorf("%s", i18n.Tf("cmd.config.err.sampling_max_tokens",
			"where", where, "n", s.MaxTokens))
	}
	for _, v := range s.Stop {
		if v == "" {
			return fmt.Errorf("%s", i18n.Tf("cmd.config.err.sampling_stop", "where", where))
		}
	}
	return nil
}

// isKnownFamily 家族名是否在词表内。
func isKnownFamily(name string) bool {
	for _, f := range knownFamilies() {
		if f == name {
			return true
		}
	}
	return false
}

// validateServerCapList 校验一份服务端能力名单（D307）：词表外的名字直接报错。
//
// 与模型 caps 的「认不出就忽略」不同：那三项有协议缺省兜底，写错一个词只是少一项声明；
// 这里写错等于那项能力永远不发，而没有任何运行期报错会提醒。
func validateServerCapList(i int, provider, field string, list *[]string) error {
	if list == nil {
		return nil
	}
	for _, n := range *list {
		if port.IsServerCap(n) {
			continue
		}
		return fmt.Errorf("%s", i18n.Tf("cmd.config.err.server_cap_unknown",
			"i", i, "provider", provider, "field", field, "cap", n,
			"list", strings.Join(port.ServerCapNames(), i18n.T("cmd.config.sep.list"))))
	}
	return nil
}

// normalize 应用缺省值并 fail-fast 校验 model 段（D173，启动期调用）：
// primary 缺省 = providers 首个；model.name 缺省 = primary.models[0]。
//
// **一条 provider 都没有是合法的**（D278 决策 3）：首跑向导第 3 页可以跳过、用户也可以
// 手写配置把 providers 删光。这时程序照常启动，只是发消息时给一条「还没有配置模型提供商」
// 的提示（`unconfiguredLLM`），配置入口在设置窗「模型服务」。
func (m *modelConfig) normalize() error {
	if len(m.Providers) == 0 {
		// 空态不校验条目，但悬挂的降级链仍是明确的配置错误——那写的是一条指向不存在
		// provider 的引用，不是「还没配」。
		if len(m.Fallback) > 0 {
			return fmt.Errorf("%s", i18n.Tf("cmd.config.err.fallback_missing",
				"provider", strings.TrimSpace(m.Fallback[0].Provider)))
		}
		return nil
	}
	seen := map[string]bool{}
	for i := range m.Providers {
		p := &m.Providers[i]
		if p.Name == "" {
			return fmt.Errorf("%s", i18n.Tf("cmd.config.err.provider_name_empty", "i", i))
		}
		if seen[p.Name] {
			return fmt.Errorf("%s", i18n.Tf("cmd.config.err.provider_name_dup", "i", i, "name", p.Name))
		}
		seen[p.Name] = true
		switch p.protocolKind() {
		case kindOpenAIChat, kindOpenAIResponses, kindAnthropic:
		default:
			return fmt.Errorf("%s", i18n.Tf("cmd.config.err.provider_kind",
				"i", i, "provider", p.Name, "kind", p.Kind,
				"a", kindOpenAIChat, "b", kindOpenAIResponses, "c", kindAnthropic))
		}
		if p.BaseURL == "" {
			return fmt.Errorf("%s", i18n.Tf("cmd.config.err.provider_base_url_empty",
				"i", i, "provider", p.Name))
		}
		// 服务端能力声明（D307）：家族写错等于把能力全关，名单写错等于那项永远不发——
		// 两者都没有运行期报错会提醒，只能启动时拦下。
		p.Family = strings.ToLower(strings.TrimSpace(p.Family))
		if p.Family != "" && !isKnownFamily(p.Family) {
			return fmt.Errorf("%s", i18n.Tf("cmd.config.err.provider_family",
				"i", i, "provider", p.Name, "family", p.Family,
				"list", strings.Join(knownFamilies(), i18n.T("cmd.config.sep.list"))))
		}
		if err := validateServerCapList(i, p.Name, "server_caps", p.ServerCaps); err != nil {
			return err
		}
		if err := validateServerCapList(i, p.Name, "unsupported_server_caps", &p.UnsupportedServerCaps); err != nil {
			return err
		}
		if len(p.Models) == 0 || strings.TrimSpace(p.Models[0].Name) == "" {
			return fmt.Errorf("%s", i18n.Tf("cmd.config.err.provider_models_empty",
				"i", i, "provider", p.Name))
		}
		modelSeen := map[string]bool{}
		enabled := 0
		for j := range p.Models {
			e := &p.Models[j]
			e.Name = strings.TrimSpace(e.Name)
			if e.Name == "" {
				return fmt.Errorf("%s", i18n.Tf("cmd.config.err.model_name_empty",
					"i", i, "provider", p.Name, "j", j))
			}
			if modelSeen[e.Name] {
				return fmt.Errorf("%s", i18n.Tf("cmd.config.err.model_name_dup",
					"i", i, "provider", p.Name, "name", e.Name))
			}
			modelSeen[e.Name] = true
			if e.isEnabled() {
				enabled++
			}
			if e.ContextWindow < 0 {
				return fmt.Errorf("%s", i18n.Tf("cmd.config.err.context_window_neg",
					"i", i, "provider", p.Name, "name", e.Name, "n", e.ContextWindow))
			}
			// 采样参数（D204）：逐模型按**合并后**的生效值校验（该模型自己的覆盖叠在
			// model.sampling 上）——只校验将来真会发出去的那份。
			var overlay port.Sampling
			if e.Sampling != nil {
				overlay = e.Sampling.toSampling()
			}
			if err := validateSampling(m.Sampling.toSampling().Overlay(overlay), p.protocolKind(), p.Name+" / "+e.Name); err != nil {
				return err
			}
			// 单价（D205）与缓存分量价（D392）：负数没有意义，也不该被当成「未声明」静默吞掉。
			// 缓存三格是「填了才算」的加分项，所以负值只可能是写错了。
			if e.CostIn < 0 || e.CostOut < 0 || e.negativeCacheCost() {
				return fmt.Errorf("%s", i18n.Tf("cmd.config.err.cost_neg",
					"i", i, "provider", p.Name, "name", e.Name))
			}
			// 币种（D392）：只接受 ISO-4217 形态的三字母代码。写错一个币种，整份账的
			// 分组合并就会多出一个不存在的桶——这里是唯一能拦住它的地方。
			if cur := strings.TrimSpace(e.Currency); cur != "" && !isCurrencyCode(cur) {
				return fmt.Errorf("%s", i18n.Tf("cmd.config.err.cost_currency",
					"i", i, "provider", p.Name, "name", e.Name, "cur", cur))
			}
		}
		if enabled == 0 {
			return fmt.Errorf("%s", i18n.Tf("cmd.config.err.no_model_enabled",
				"i", i, "provider", p.Name))
		}
		for j := range p.Keys {
			p.Keys[j].Label = strings.TrimSpace(p.Keys[j].Label)
			p.Keys[j].APIKey = strings.TrimSpace(p.Keys[j].APIKey)
		}
	}
	if m.Primary == "" {
		m.Primary = m.Providers[0].Name
	}
	if m.byName(m.Primary) == nil {
		return fmt.Errorf("%s", i18n.Tf("cmd.config.err.primary_missing", "name", m.Primary))
	}
	if m.Name == "" {
		m.Name = m.primaryProvider().models0()
	}
	// 命名空间的落盘形态只有一种（D382）：手写的 `provider/model` 在这里拆成 primary +
	// 裸名。运行期与写回只看拆开后的两份，不必各自再解析一遍；前缀不是已声明的
	// provider 时整串仍是模型名——老配置里带斜杠的名字照常可用。
	if prov, model := m.splitModelRef(m.Name); prov != "" {
		m.Primary, m.Name = prov, model
	}
	fbSeen := map[string]bool{}
	for _, fb := range m.Fallback {
		fb.Provider = strings.TrimSpace(fb.Provider)
		fb.Model = strings.TrimSpace(fb.Model)
		if fb.Provider == "" {
			return fmt.Errorf("%s", i18n.T("cmd.config.err.fallback_no_provider"))
		}
		if m.byName(fb.Provider) == nil {
			return fmt.Errorf("%s", i18n.Tf("cmd.config.err.fallback_missing",
				"provider", fb.Provider))
		}
		if fb.Provider == m.Primary && (fb.Model == "" || fb.Model == m.Name) {
			return fmt.Errorf("%s", i18n.Tf("cmd.config.err.fallback_primary",
				"provider", fb.Provider, "model", m.Name))
		}
		key := fb.Provider + "/" + fb.Model
		if fbSeen[key] {
			return fmt.Errorf("%s", i18n.Tf("cmd.config.err.fallback_dup", "key", key))
		}
		fbSeen[key] = true
	}
	return nil
}

// keyRefs 该 provider 的密钥引用清单（D173）：空 = 一条空引用（沿用 D35 的缺省回落）。
// 空串条目保留——「没填」与「不填」在密钥池里的语义都是「回落缺省引用」，但位置
// 有意义（第 N 把决定派生名后缀）。
func (p *providerConfig) keyRefs() []string {
	if len(p.Keys) == 0 {
		return []string{""}
	}
	out := make([]string, 0, len(p.Keys))
	for _, k := range p.Keys {
		out = append(out, strings.TrimSpace(k.APIKey))
	}
	return out
}

// resolveKeyAt 解析第 i 把钥匙（越界回落缺省引用）。label 只用于报因，不回显值。
func (p *providerConfig) resolveKeyAt(ctx context.Context, i int, sec port.Secrets, warnPlain func(provider string)) (string, error) {
	refs := p.keyRefs()
	if i < 0 || i >= len(refs) {
		i = 0
	}
	return resolveAPIKey(ctx, p.Name, refs[i], sec, warnPlain)
}

// keyLabelAt 第 i 把钥匙的展示名（D173）：用户填的 label 优先，空则「第 N 把」。
// 只用于界面与日志，不参与解析。
func (p *providerConfig) keyLabelAt(i int) string {
	if i >= 0 && i < len(p.Keys) {
		if l := strings.TrimSpace(p.Keys[i].Label); l != "" {
			return l
		}
	}
	return i18n.Tf("cmd.config.key_label", "n", i+1)
}
