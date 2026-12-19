// Package llm 实现 port.LLM 的 OpenAI 兼容适配器（Chat Completions / Responses + SSE 流式）。
//
// 兼容目标：OpenAI / DeepSeek / vLLM / Ollama 等提供 /chat/completions、stream=true SSE 的服务；
// 以及 OpenAI 的 /responses（协议形状见 responses.go，D175）。
// 语义约定：
//   - Params.Temperature == 0 视作"不发送"（交由服务端默认值）；MaxTokens 同理，
//     两者与 Budget.MaxOutputTokens 冲突时以 Budget 为准。
//   - stream_options.include_usage 总是请求；思考参数 reasoning_effort / enable_thinking 按
//     Sampling 发送。服务端点名不认的参数（400）**同请求剥离重试一次**，成功后经
//     NoteUnsupported 记录进 config `model.unsupported_params`（D34，重启后直接省略）。
//   - 思维链回传（D42）：PromptMessage.Reasoning 序列化为 assistant 消息的
//     reasoning_content 字段（兼容生态事实标准；DeepSeek 带 tools 时强制）；端点不认
//     该字段同样剥离重试并记录（unsupported_params 含消息级字段）。
//   - 流末尾 usage 映射为 conversation.Usage（CostUSD 恒为 0：适配器不掌握单价，
//     成本核算由装饰器/上层按 ModelInfo 计算，D14）。
//   - 请求时长由调用方 ctx 控制，故默认 http.Client 不设整体 Timeout（流式不能设整体超时）；
//     **握手**层仍有限（dial / ResponseHeaderTimeout，见 defaultClient，D137）。
package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/adapter/llm/tokenizer"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

const chatPath = "/chat/completions"
const modelsPath = "/models"

var _ port.LLM = (*Client)(nil)

// Protocol 协议形状（D175）：决定 Generate 用哪一套请求体与流解析。取值与 config
// `model.providers[].kind` 同一套词表（`openai-chat` / `openai-responses` / `anthropic`），
// 避免两处各自定义一遍又对不上。零值 = openai-chat。
type Protocol string

const (
	ProtoChat      Protocol = "openai-chat"
	ProtoResponses Protocol = "openai-responses"
	ProtoAnthropic Protocol = "anthropic"
)

// Config 适配器配置。
type Config struct {
	BaseURL string // 如 https://api.openai.com/v1（末尾斜杠可省）
	APIKey  string // 空 = 不带 Authorization（本地服务）
	// Headers 附加到每次 chat 请求的自定义头（D253）：兼容端点需要的网关/路由/计费头。
	// **只对 openai-chat 生效**（同 UnsupportedParams 的规则——Responses/Anthropic 是自家
	// 规范，乱加头会破坏鉴权）。在默认头与鉴权之后设置，故同名时以这里为准。
	Headers map[string]string
	// Protocol 协议形状（D175）；空 = openai-chat。
	Protocol Protocol
	// Tokenizer 本地 tokenizer.json 路径（文件或目录；空 = 不启用精确计数，
	// app 回落通用估算——三级计数链 D26②/③）。
	Tokenizer string
	// UnsupportedParams 启动注入的"服务端已知不认"参数名（D34：由上一次 400 剥离
	// 成功后记录进 config，重启生效）；命中者编码时直接省略。**只对 openai-chat 生效**
	// （D175 规则四：Responses/Anthropic 是自家规范，参数写错就是 bug，不该静默剥离）。
	UnsupportedParams []string
	// NoteUnsupported 剥离成功后的记录回调（装配根写回 config `model.unsupported_params`）；
	// nil = 只在本进程内记住。**只对 openai-chat 生效**（同上）。
	NoteUnsupported func(field string)
	// UnsupportedServerCaps 启动注入的「端点已知不认」的服务端能力（D307，取值见
	// port.ServerCapNames）；命中者请求里直接不发，三套协议都适用。
	UnsupportedServerCaps []string
	// ServerCaps 该端点声明认的服务端能力（D307 的另一半，由装配根的 providerConfig
	// 算好）。目前只有前缀缓存断点读它（D393）：OpenAI 两协议自动缓存、不看这一项。
	// 与 UnsupportedServerCaps 是两件事——那个是「实测被拒」，这个是「配置说认」。
	ServerCaps port.ServerCaps
	// NoteServerCap 端点 400 指向某项服务端能力时的记录回调（装配根写回 config
	// `providers[].unsupported_server_caps`）；nil = 只在本进程内记住。
	NoteServerCap func(capName string)
	// Trace 原始响应留档回调（§7.1，`/raw`）：每次生成收流结束时交出一份有界的响应体
	// 原文与元信息。nil = 不采。回调在收流的那条 goroutine 上执行，必须立即返回。
	Trace func(port.WireTrace)
	// HTTPClient 为 nil 时使用无整体超时的默认客户端（由 ctx 控制时长）。
	HTTPClient *http.Client
}

// Client OpenAI 兼容生成客户端（chat / responses 两套形状共用 HTTP、鉴权、错误分类与
// 计数实现，D175 规则一：差异全在线上格式）。
type Client struct {
	base    string
	key     string
	hc      *http.Client
	proto   Protocol
	tok     *tokenizer.Tokenizer // 配置了本地 tokenizer 时非 nil（D26②）
	mu      sync.Mutex           // 保护 omit / caps（记录回调与编码并发取快照）
	omit    map[string]bool      // 服务端已知不认的参数（启动注入 + 本次运行记录，D34；仅 chat 用）
	caps    map[string]bool      // 端点已知不认的服务端能力（D307；三套协议共用）
	note    func(field string)
	noteCap func(capName string)
	headers map[string]string    // 自定义请求头（D253；仅 chat 用）
	trace   func(port.WireTrace) // 原始响应留档（§7.1；nil = 不采）
	// capsWant 配置声明认的服务端能力（D307 的另一半）。与 caps（不认名单）分开：
	// 一个说「本可以发」，一个说「实测被拒过」，两者都成立才发。
	capsWant port.ServerCaps
}

var _ port.TokenCounter = (*Client)(nil)

// LLM 客户端握手超时（D137）：**只卡「请求发出 → 收到首字节/响应头」这一段，不设整体
// 超时**——流式请求（SSE）头之后可能合法地跑几十分钟，`http.Client.Timeout` 会把长流
// 一刀切掉（ROADMAP 曾有的问题）。原来 `&http.Client{}` 两个旋钮都不设：对面收下连接
// 却永不回首字节节时，本适配器只能干等到用户 Ctrl+C。
//
//   - dialTimeout：TCP/TLS 建连上限。默认 dialer 无超时，靠 OS 重传兜底
//     （Windows 上约 21s 才失败），这里显式收紧到 10s。
//   - headerTimeout：从写完请求到收到响应头的上限。取 10 分钟：推理型模型「想」半分钟
//     才出 header 也合法，而真挂死的服务端会被这一刀切掉，交还给调用方/装饰器重试。
const (
	dialTimeout   = 10 * time.Second
	headerTimeout = 10 * time.Minute
)

// defaultClient 默认 HTTP 客户端：自定义 Transport 提供握手超时（D137）。
func defaultClient() *http.Client {
	dialer := &net.Dialer{Timeout: dialTimeout}
	return &http.Client{
		Transport: &http.Transport{
			// Proxy 保持与 http.DefaultTransport 同规则（走环境变量），免得
			// 仅因自定义 Transport 就丢掉代理设置。
			Proxy: http.ProxyFromEnvironment,
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				return dialer.DialContext(ctx, network, addr)
			},
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          100,
			IdleConnTimeout:       90 * time.Second,
			TLSHandshakeTimeout:   10 * time.Second,
			ExpectContinueTimeout: time.Second,
			ResponseHeaderTimeout: headerTimeout,
		},
	}
}

// New 创建客户端并校验 BaseURL；配置了 Tokenizer 则加载（路径错误 fail-fast，
// 绝不静默降级成估算）。
func New(cfg Config) (*Client, error) {
	raw := strings.TrimSpace(cfg.BaseURL)
	if raw == "" {
		return nil, errors.New(i18n.T("llm.err.base_url_empty"))
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, errors.New(i18n.Tf("llm.err.base_url_invalid", "url", cfg.BaseURL))
	}
	hc := cfg.HTTPClient
	if hc == nil {
		hc = defaultClient()
	}
	c := &Client{
		base:     strings.TrimRight(raw, "/"),
		key:      strings.TrimSpace(cfg.APIKey),
		hc:       hc,
		omit:     make(map[string]bool, len(cfg.UnsupportedParams)),
		caps:     make(map[string]bool, len(cfg.UnsupportedServerCaps)),
		note:     cfg.NoteUnsupported,
		noteCap:  cfg.NoteServerCap,
		trace:    cfg.Trace,
		capsWant: cfg.ServerCaps,
	}
	// 协议校验（D175）：只在认得的取值里挑；写错一个词就 fail-fast——把请求发给
	// 另一套形状的服务端，报回来的错根本看不出是配置还是服务端的问题。
	switch p := Protocol(strings.TrimSpace(string(cfg.Protocol))); p {
	case "":
		c.proto = ProtoChat
	case ProtoChat, ProtoResponses, ProtoAnthropic:
		c.proto = p
	default:
		return nil, errors.New(i18n.Tf("llm.err.unknown_protocol", "protocol", cfg.Protocol))
	}
	for _, f := range cfg.UnsupportedParams {
		if f = strings.TrimSpace(f); f != "" {
			c.omit[f] = true
		}
	}
	for _, n := range cfg.UnsupportedServerCaps {
		if n = strings.ToLower(strings.TrimSpace(n)); n != "" {
			c.caps[n] = true
		}
	}
	// 自定义头只对 chat 生效（D253）：另两种协议是自家规范，附加头会破坏鉴权。
	if c.proto == ProtoChat && len(cfg.Headers) > 0 {
		c.headers = make(map[string]string, len(cfg.Headers))
		for k, v := range cfg.Headers {
			if k = strings.TrimSpace(k); k != "" {
				c.headers[k] = v
			}
		}
	}
	if p := strings.TrimSpace(cfg.Tokenizer); p != "" {
		tok, terr := tokenizer.Load(p)
		if terr != nil {
			return nil, terr
		}
		c.tok = tok
	}
	return c, nil
}

// CountTokens port.TokenCounter（三级计数链②，D26）：本地 tokenizer 精确计数。
// 未配置时报错——app 据此回落通用估算③。
func (c *Client) CountTokens(ctx context.Context, text string) (int, error) {
	if c.tok == nil {
		return 0, errors.New(i18n.T("llm.err.tokenizer_unset"))
	}
	return c.tok.CountContext(ctx, text)
}

// Generate 发起流式生成，返回 SSE 生成流。端口语义与协议无关，形状差异按 c.proto 分派
// （D175 规则一）。
func (c *Client) Generate(ctx context.Context, req port.GenerateRequest) (port.Stream, error) {
	if ctx == nil {
		return nil, errors.New(i18n.T("llm.err.nil_context"))
	}
	if strings.TrimSpace(req.Model) == "" {
		return nil, errors.New(i18n.T("llm.err.empty_model"))
	}
	req.Title = c.wantTitle(req.Title) // D307：记过不认的端点，请求里不再出现
	if c.proto == ProtoResponses {
		return c.generateResponses(ctx, req)
	}
	if c.proto == ProtoAnthropic {
		return c.generateAnthropic(ctx, req)
	}
	return c.generateChat(ctx, req)
}

// generateChat openai-chat 协议的生成（chatPath + 剥离重试，D34）。
func (c *Client) generateChat(ctx context.Context, req port.GenerateRequest) (port.Stream, error) {
	body, err := encodeChatRequest(req, true, c.omitCopy())
	if err != nil {
		return nil, err
	}
	streamCtx, cancel := context.WithCancel(ctx)

	resp, err := c.post(streamCtx, chatPath, body)
	if err != nil {
		cancel()
		return nil, err
	}
	// 每份响应各配一份留档（§7.1）：最终只有「真正用的那份」会被 finish 交出去，
	// 中途那次 400 的身份则以一条 note 留在成功那份上——剥离重试是适配器内部的
	// 决定，不写下来用户只能靠「怎么突然通了」猜。
	tr := c.startTrace(chatPath, req.Model, resp)
	if resp.StatusCode != http.StatusOK {
		code := resp.StatusCode
		sn := tr.readBody(resp.Body)
		after := retryAfter(resp)
		_ = resp.Body.Close()
		resp = nil
		firstCode, firstSn := code, sn
		// D34：服务端点名不认的参数 → 本次剥离重试，成功后记录（装配根写回 config，
		// 以后启动直接省略）。stream_options 的兼容回退并入同一机制（历史规则：报错
		// 片段出现该名即剥，各家措辞不一）。
		//
		// 最多两轮：思维链回传的**键名映射**要多一次机会——端点拒 `reasoning_content`
		// 时第二轮改发 `reasoning`（换键，不是去掉）；那个键也被拒才彻底不发。只有
		// 一面之缘的厂商端点两种键名各认一个，一次剥离就收手的话，这类端点会一直 400。
		omit := c.omitCopy()
		include := true
		var strippedAll []string
		for attempt := 0; resp == nil && attempt < 2; attempt++ {
			stripped := unsupportedFields(sn, req, include)
			if len(stripped) == 0 {
				break
			}
			for _, f := range stripped {
				omit[f] = true
				strippedAll = append(strippedAll, f)
			}
			if containsStripped(stripped, "stream_options") {
				include = false
			}
			plain, e := encodeChatRequest(req, include, omit)
			if e != nil {
				break
			}
			resp2, e := c.post(streamCtx, chatPath, plain)
			if e != nil {
				// 第二次 post 的传输层错误不得被吞成首轮状态码（审查修复：
				// 瞬时断连会误判为 400 非瞬时，装饰器层就不再重试）——
				// 按 post 规则上抛（含 ErrTransient 标注）。
				cancel()
				return nil, e
			}
			tr = c.startTrace(chatPath, req.Model, resp2)
			if resp2.StatusCode == http.StatusOK {
				resp = resp2
				tr.note("llm.trace.stripped", "fields", strings.Join(strippedAll, ", "))
				// title 是请求开关不是采样参数：这一笔记在 unsupported_server_caps
				// （D307），不进 unsupported_params——两件事混在一个清单里，用户会看不出
				// 「这个端点连标题都不认」。
				params := make([]string, 0, len(strippedAll))
				for _, f := range strippedAll {
					if f == port.ServerCapTitle {
						c.markServerCap(port.ServerCapTitle)
						continue
					}
					params = append(params, f)
				}
				c.markUnsupported(params...)
				break
			}
			code = resp2.StatusCode
			sn = tr.readBody(resp2.Body)
			after = retryAfter(resp2)
			_ = resp2.Body.Close()
			tr.note("llm.trace.first_error", "code", firstCode, "body", firstSn)
		}
		if resp == nil {
			cancel()
			tr.finish(port.WireEndStatus)
			return nil, c.statusError(chatPath, code, sn, after)
		}
	}
	s := newStream(streamCtx, cancel, &tracedBody{ReadCloser: resp.Body, tr: tr}, newWireNames(req.Tools))
	s.attachTrace(tr)
	return s, nil
}

// statusError 非 200 响应的统一报因（两套协议共用；D175 规则一）。
//
//   - 429（D173 密钥池）：限流/配额耗尽。标 ErrTransient 照旧走重试，同时包成
//     *port.Quota 带上冷却时长，让密钥池层先换下一把钥匙——多账号场景下「换钥匙」
//     比「退避等同一把」更快也更符合用户意图。
//   - 408/5xx（§10）：标注瞬时错误，供装配根的重试装饰器限次退避。
func (c *Client) statusError(path string, code int, sn string, after time.Duration) error {
	// base 可能带 `?key=` 形状的查询串（部分兼容端点用查询串传密钥）；留档侧已用
	// redactedURL 防守，错误文本同一条规则——报因进了 stderr 与运行日志，密钥
	// 不能跟着端点一起进去。
	msg := i18n.Tf("llm.err.status", "base", redactedURL(c.base), "path", path, "code", code, "body", sn)
	switch {
	case code == http.StatusTooManyRequests:
		return fmt.Errorf("%s: %w", msg, &port.Quota{After: after, Cause: port.ErrTransient})
	case transientStatus(code):
		return fmt.Errorf("%s: %w", msg, port.ErrTransient)
	}
	return errors.New(msg)
}

// unsupportedFields 判定报错片段点名了哪些本次实际发送、但服务端不认的参数（D34）。
// 思考参数要求"字段名 + 未知参数措辞"同时出现——枚举值错误
// （如 "invalid value 'x' for reasoning_effort"）不匹配，照常报错、不掩盖配置问题；
// stream_options 保留历史的"仅出现即剥"规则（各家报错措辞差异大）；
// 消息级思维链回传同走"字段名 + 未知措辞"规则（D42 剥离兜底），两个键名各判一次：
// 点 `reasoning_content` 就剥它（下一轮改发 `reasoning`），点 `reasoning` 才轮到它。
func unsupportedFields(sn string, req port.GenerateRequest, includeUsage bool) []string {
	var out []string
	if includeUsage && strings.Contains(sn, "stream_options") {
		out = append(out, "stream_options")
	}
	if !unknownParamPhrase(sn) {
		return out
	}
	if req.Params.ReasoningEffort != "" && strings.Contains(sn, "reasoning_effort") {
		out = append(out, "reasoning_effort")
	}
	if req.Params.Thinking != nil && strings.Contains(sn, "enable_thinking") {
		out = append(out, "enable_thinking")
	}
	if hasPromptReasoning(req) {
		switch {
		case strings.Contains(sn, "reasoning_content"):
			out = append(out, "reasoning_content")
		case strings.Contains(sn, "reasoning") &&
			!strings.Contains(sn, "reasoning_effort"):
			// 端点只说 `reasoning`：vLLM / GPT-OSS 读的就是这个键。剥离它以后
			// toChatMessage 会先改用 reasoning_content；两个都拒才彻底不发。
			// 排除 reasoning_effort：那是采样参数，不是回传字段。
			out = append(out, "reasoning")
		}
	}
	// 会话标题（D309）：请求里带了 title 才可能被点名。记进的是
	// unsupported_server_caps（见 markServerCap 分支），剥离动作与其它字段同一套。
	if req.Title && strings.Contains(sn, port.ServerCapTitle) {
		out = append(out, port.ServerCapTitle)
	}
	return out
}

// hasPromptReasoning 请求是否携带思维链回传（D42）。
func hasPromptReasoning(req port.GenerateRequest) bool {
	for _, m := range req.Messages {
		if m.Role == port.PromptAssistant && m.Reasoning != "" {
			return true
		}
	}
	return false
}

// unknownParamPhrase 报错是否带"未知/不支持参数"措辞（中英常见措辞）。
func unknownParamPhrase(sn string) bool {
	s := strings.ToLower(sn)
	for _, kw := range []string{
		"unknown", "unrecognized", "unsupported", "not supported",
		"unexpected", "extra input", "not permitted", "not allowed",
		"不支持", "未支持", "无法识别",
	} {
		if strings.Contains(s, kw) {
			return true
		}
	}
	return false
}

// containsStripped 剥离清单内是否含某字段。
func containsStripped(fields []string, want string) bool {
	for _, f := range fields {
		if f == want {
			return true
		}
	}
	return false
}

// wantTitle 本次请求是否真的发 title（D307/D309）：调用方要、且这个端点没被记成不认。
func (c *Client) wantTitle(want bool) bool {
	if !want {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return !c.caps[port.ServerCapTitle]
}

// wantPromptCache 本次请求是否标缓存断点（D393）：配置声明认这一项、且没被记成不认。
// 只有 Messages 协议读它——另两家的缓存由服务端自动做，没有可标的字段。
func (c *Client) wantPromptCache() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.capsWant.PromptCache && !c.caps[port.ServerCapPromptCache]
}

// markServerCap 登记「端点不认这项服务端能力」：本进程内不再发 + 回调写回 config（D307）。
func (c *Client) markServerCap(names ...string) {
	c.mu.Lock()
	var fresh []string
	for _, n := range names {
		if n = strings.ToLower(strings.TrimSpace(n)); n != "" && !c.caps[n] {
			c.caps[n] = true
			fresh = append(fresh, n)
		}
	}
	c.mu.Unlock()
	if c.noteCap != nil {
		for _, n := range fresh {
			c.noteCap(n)
		}
	}
}

// noteCapFrom400 从一次失败响应里认出「不认的是哪项服务端能力」并记一笔（D307）。
//
// 判据与 unsupportedFields 同一条：状态码 400/422、错误文本点到该项的名字、且带
// 「未知/不支持」措辞。只有标题走这条路——另四项的消费方还没到，届时按各自字段名接进来。
func (c *Client) noteCapFrom400(code int, sn string, req port.GenerateRequest) {
	if code != http.StatusBadRequest && code != http.StatusUnprocessableEntity {
		return
	}
	if req.Title && strings.Contains(sn, port.ServerCapTitle) && unknownParamPhrase(sn) {
		c.markServerCap(port.ServerCapTitle)
	}
	// 缓存断点（D393）：报错点名 cache_control 就是「这个端点不认这个字段」。不叠
	// 「未知参数」措辞——兼容端点常回一句「cache_control 不被允许」，那已经说清了。
	if c.wantPromptCache() && strings.Contains(sn, "cache_control") {
		c.markServerCap(port.ServerCapPromptCache)
	}
}

// noteServerToolFrom400 服务端工具被拒时记一笔（D310）。
//
// 与 noteCapFrom400 分开判：服务端工具没有「可剥离的单个字段」，被拒就是这一项能力
// 在这个端点上不可用。判据只到「400 且错误里点名了那个工具」——不叠「不支持」措辞，
// 因为「不能与其他工具共存」这种拒绝也是在说同一件事，措辞里没有那类关键词。
func (c *Client) noteServerToolFrom400(code int, sn string, req port.GenerateRequest) {
	if code != http.StatusBadRequest && code != http.StatusUnprocessableEntity {
		return
	}
	for _, name := range req.ServerTools {
		if name == port.ServerCapReadURL && strings.Contains(sn, "deepseek_read_url") {
			c.markServerCap(port.ServerCapReadURL)
		}
	}
}

// omitCopy 剥离名单快照（map 只在锁内增删，读侧拿副本，避免与记录回调竞争）。
func (c *Client) omitCopy() map[string]bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[string]bool, len(c.omit))
	for k, v := range c.omit {
		out[k] = v
	}
	return out
}

// markUnsupported 剥离成功后登记新字段（进程内记忆 + 回调写回 config，D34）。
func (c *Client) markUnsupported(fields ...string) {
	c.mu.Lock()
	var fresh []string
	for _, f := range fields {
		if !c.omit[f] {
			c.omit[f] = true
			fresh = append(fresh, f)
		}
	}
	c.mu.Unlock()
	if c.note != nil {
		for _, f := range fresh {
			c.note(f)
		}
	}
}

// Models 拉取 /models 列表；能力与单价未知，仅填 Name（§5.1）。
func (c *Client) Models(ctx context.Context) ([]port.ModelInfo, error) {
	if ctx == nil {
		return nil, errors.New(i18n.T("llm.err.nil_context"))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+modelsPath, nil)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", i18n.T("llm.err.build_request"), err)
	}
	c.authorize(req)
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", i18n.Tf("llm.err.get", "path", modelsPath), err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New(i18n.Tf("llm.err.get_status", "path", modelsPath,
			"code", resp.StatusCode, "body", readSnippet(resp.Body)))
	}
	var payload struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, fmt.Errorf("%s: %w", i18n.T("llm.err.parse_models"), err)
	}
	out := make([]port.ModelInfo, 0, len(payload.Data))
	for _, d := range payload.Data {
		if d.ID != "" {
			out = append(out, port.ModelInfo{Name: d.ID})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// post 发送 POST 请求并附加公共头。
func (c *Client) post(ctx context.Context, path string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+path, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", i18n.T("llm.err.build_request"), err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	c.authorize(req)
	// 自定义头最后落（D253）：同名时以用户声明的为准（兼容端点的网关头/计费头）。
	for k, v := range c.headers {
		req.Header.Set(k, v)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		// 传输层失败（连接拒绝/超时/DNS 抖动）视为瞬时；ctx 已取消的不算（§10）。
		msg := i18n.Tf("llm.err.post", "path", path)
		if ctx.Err() == nil {
			return nil, fmt.Errorf("%s: %w: %w", msg, err, port.ErrTransient)
		}
		return nil, fmt.Errorf("%s: %w", msg, err)
	}
	return resp, nil
}

// transientStatus 可重试的 HTTP 状态（限流/请求超时/服务端错误）。
func transientStatus(code int) bool {
	return code == http.StatusTooManyRequests ||
		code == http.StatusRequestTimeout ||
		code >= http.StatusInternalServerError
}

// retryAfter 从响应头读冷却时长（D173 密钥池）：`Retry-After` 支持秒数（RFC 7231 的
// delta-seconds）与 HTTP 日期两种写法；缺省或读不出 = 0（由密钥池取缺省冷却）。
// 负数/过去时刻一律归 0——「早就该能用了」不该被解释成「再等一会儿」。
func retryAfter(resp *http.Response) time.Duration {
	if resp == nil {
		return 0
	}
	raw := strings.TrimSpace(resp.Header.Get("Retry-After"))
	if raw == "" {
		return 0
	}
	if secs, err := strconv.Atoi(raw); err == nil {
		if secs <= 0 {
			return 0
		}
		return time.Duration(secs) * time.Second
	}
	if when, err := http.ParseTime(raw); err == nil {
		if d := time.Until(when); d > 0 {
			return d
		}
	}
	return 0
}

// authorize 附加鉴权头（两套协议各自的规矩）：
//   - openai 系：`Authorization: Bearer <key>`（无密钥 = 本地服务，不发）；
//   - anthropic：密钥走 `x-api-key`，另需 `anthropic-version`（**不论有无密钥都要发**，
//     Messages API 缺版本头直接拒）。
func (c *Client) authorize(req *http.Request) {
	if c.proto == ProtoAnthropic {
		req.Header.Set("anthropic-version", anthropicVersion)
		if c.key != "" {
			req.Header.Set("x-api-key", c.key)
		}
		return
	}
	if c.key != "" {
		req.Header.Set("Authorization", "Bearer "+c.key)
	}
}

// ---------------------------------------------------------------------------
// 请求体编码
// ---------------------------------------------------------------------------

// readSnippet 读取错误响应摘要并关闭 body。
func readSnippet(r io.Reader) string {
	b, _ := io.ReadAll(io.LimitReader(r, 4<<10))
	return snippet(string(b), 500)
}

// snippet 截断字符串（按 rune，避免切坏 UTF-8）。
func snippet(s string, n int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
