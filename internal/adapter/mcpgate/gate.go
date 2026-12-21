// Package mcpgate MCP（Tier-2，D4）client → 端口投影（§6.3，D30 go-sdk）：
//
//	tools/list|call     → port.Tool（命名 mcp:<server>:<tool>，失败经 runner 翻译 OK:false）
//	resources/list|read → port.MemoryStore 只读投影（写仍走自有记忆）
//	prompts/list|get    → 纯文本渲染（app 暴露 /mcp:<server>:<prompt> 动态命令）
//	sampling 反向调用    → 不提供能力即拒绝（D5）
//
// 本包实现 plugin.Session（消费方接口）；Secrets 经 NewDialer 由装配根注入（§9）。
package mcpgate

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/plugin"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// clientIdentity 宿主自报的身份（§6.3：协议版本由 sdk 协商，内核不声明版本）。
var clientIdentity = &mcp.Implementation{Name: "aquarius", Version: "0.1.0"}

// clientOptions 连接参数：能力面显式清空。
//
// sdk 为空时默认声明 roots（带 listChanged），那是历史默认值，不是我们提供的东西——
// 本仓没有工作区概念，服务端真要 roots 只能拿到空表或错误。声明一个自己没有的能力，
// 等于请对方发一个注定失败的请求；两边都不体面。清空后只保留「会说 JSON-RPC」这件事，
// sampling 与 elicitation 也不声明，服务端据此不会把交互推回来（判据见 §6.3）。
var clientOptions = &mcp.ClientOptions{
	Capabilities: &mcp.ClientCapabilities{},
	// 旧协议（initialize）下靠定期 ping 感知对端消失；新协议（2026-07-28）SDK 不启动
	// keepalive，那一路由业务调用失败判活（见 observeCallError）。
	KeepAlive: 30 * time.Second,
}

// Server 一个已连接的 MCP server（plugin.Session 实现）。
type Server struct {
	name    string
	risk    tool.Risk
	cli     *mcp.Client
	cs      *mcp.ClientSession
	prompts []*mcp.Prompt // prompts/list 快照（Dial 时拉一次；无独立通知流，变化待重连生效）
	// blobs 附件库（§4.2）：工具返回的图片落这里再回填引用，与内置工具同一条口子。
	// nil = 该构建没有附件库（图片退回一行说明，不阻断调用）。
	blobs port.AttachmentStore

	deadOnce  sync.Once
	dead      chan error
	closeOnce sync.Once
	closeErr  error
	closed    chan struct{}

	mu    sync.Mutex
	stats plugin.Stats
}

var _ plugin.Session = (*Server)(nil)

// NewDialer 产出注入 Secrets 与附件库的连接器（装配根用；Dialer 契约见 plugin.Dialer）。
func NewDialer(secrets port.Secrets, blobs port.AttachmentStore) plugin.Dialer {
	return func(ctx context.Context, d plugin.Decl) (plugin.Session, error) {
		return Dial(ctx, secrets, blobs, d)
	}
}

// Dial 连接声明的 server：stdio 起子进程 / streamable-http 拨端点。
// 握手（新协议先探 server/discover，落不到再退 initialize）与版本协商全在 sdk 里，
// 失败原样报因（拒载）。
func Dial(ctx context.Context, secrets port.Secrets, blobs port.AttachmentStore, d plugin.Decl) (*Server, error) {
	if err := d.MCPConfig.Validate(d.Name); err != nil {
		return nil, err
	}
	t, err := transportFor(ctx, secrets, d)
	if err != nil {
		return nil, err
	}
	cli := mcp.NewClient(clientIdentity, clientOptions)
	cs, err := cli.Connect(ctx, t, nil)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", i18n.Tf("mcp.err.connect", "name", d.Name), err)
	}
	s := &Server{
		name: d.Name, risk: d.ToolRisk(), cli: cli, cs: cs, blobs: blobs,
		dead: make(chan error, 1), closed: make(chan struct{}),
	}
	// prompts 快照：尽力而为（未声明 prompts 能力的 server 合法，留空即可）。
	if list, err := cs.ListPrompts(ctx, nil); err == nil {
		s.prompts = list.Prompts
	}
	return s, nil
}

// transportFor 按声明构造传输（env/headers 的 secret: 引用经 Secrets 解析，§9）。
func transportFor(ctx context.Context, secrets port.Secrets, d plugin.Decl) (mcp.Transport, error) {
	switch d.Transport {
	case plugin.TransportStdio:
		cmd := exec.Command(d.Command, d.Args...)
		env, err := resolveRefs(ctx, secrets, d.Env)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", i18n.Tf("mcp.err.env", "name", d.Name), err)
		}
		// 子进程环境 = 父环境剔除 AQUARIUS_* + 声明项（审查修复：宿主密钥
		//（api_key 等按本项目命名约定存 AQUARIUS_*）不得随继承外泄给插件；
		// PATH/TEMP 等系统变量照常继承，npx/node 才能跑）。
		cmd.Env = childEnv(env)
		hideStdioWindow(cmd) // D118：D114 后父进程无控制台可继承，不为 server 新开可见控制台
		return &mcp.CommandTransport{Command: cmd}, nil
	case plugin.TransportHTTP:
		hdr, err := resolveRefs(ctx, secrets, d.Headers)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", i18n.Tf("mcp.err.headers", "name", d.Name), err)
		}
		return &mcp.StreamableClientTransport{
			Endpoint:   d.URL,
			HTTPClient: &http.Client{Transport: &headerTransport{headers: hdr}},
			// MVP 关闭独立 SSE 流：只做请求-响应（服务端主动通知面 v1 不消费，§6.3）。
			DisableStandaloneSSE: true,
		}, nil
	default:
		return nil, errors.New(i18n.Tf("mcp.err.unknown_transport", "name", d.Name, "transport", d.Transport))
	}
}

// childEnv 构造 stdio 子进程环境：父环境剔除 AQUARIUS_*（本项目密钥命名约定——
// 宿主密钥不随继承外泄给插件，审查修复）后加声明项（secret: 已解析为明文，
// 只在子进程环境出现）。PATH/TEMP 等其余变量照常继承，保证 npx/node 等可运行。
func childEnv(declared map[string]string) []string {
	base := os.Environ()
	out := make([]string, 0, len(base)+len(declared))
	for _, kv := range base {
		if i := strings.IndexByte(kv, '='); i > 0 && strings.HasPrefix(kv[:i], "AQUARIUS_") {
			continue
		}
		out = append(out, kv)
	}
	for k, v := range declared {
		out = append(out, k+"="+v)
	}
	return out
}

// resolveRefs 解析 map 值中的 "secret:<环境变量名>" 引用（§9：真实值只经 port.Secrets
// 按名取用，不落配置/日志）；非引用值原样透传。
func resolveRefs(ctx context.Context, secrets port.Secrets, m map[string]string) (map[string]string, error) {
	if len(m) == 0 {
		return nil, nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		if name, ok := strings.CutPrefix(v, "secret:"); ok {
			if secrets == nil {
				return nil, errors.New(i18n.Tf("mcp.err.secrets_missing", "name", name))
			}
			val, err := secrets.Get(ctx, name)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", i18n.Tf("mcp.err.secret_read", "name", name), err)
			}
			out[k] = val
			continue
		}
		out[k] = v
	}
	return out, nil
}

// headerTransport 在请求上附加声明的 headers（streamable-http 认证等）。
type headerTransport struct {
	headers map[string]string
}

func (t *headerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	clone := r.Clone(r.Context())
	clone.Header = r.Header.Clone()
	for k, v := range t.headers {
		clone.Header.Set(k, v)
	}
	return http.DefaultTransport.RoundTrip(clone)
}

// Wait 阻塞至连接终止（宿主崩溃检测入口）。
//
// 除 sdk 的 Wait（stdio 进程退出 / legacy keepalive 失败）外，还接业务调用判活：
// streamable-http 新协议没有长连接可断，服务端消失时 sdk 的 Wait 不返回，由
// observeCallError → markDead 把连接失败转成这里返回的错误，宿主据此重启重连。
func (s *Server) Wait() error {
	done := make(chan error, 1)
	go func() { done <- s.cs.Wait() }()
	select {
	case err := <-done:
		return err
	case err := <-s.dead:
		return err
	case <-s.closed:
		return errors.New("MCP session closed")
	}
}

// Close 优雅关闭（sdk 终止 stdio 子进程/断开 HTTP）；可重复调用。
func (s *Server) Close() error {
	s.closeOnce.Do(func() {
		close(s.closed)
		s.closeErr = s.cs.Close()
	})
	return s.closeErr
}

// markDead 报告连接已失效（只记第一次失败原因，供 Wait 返回给宿主）。
func (s *Server) markDead(err error) {
	if err == nil {
		err = errors.New("MCP connection lost")
	}
	s.deadOnce.Do(func() { s.dead <- err })
}

// 连接/传输失败的 JSON-RPC 错误码：sdk 内部 jsonrpc2 把连接关闭包成 -32004、
// 把传输层拒绝（HTTP 503/405 之类）包成 -32005。
const (
	codeConnClosing     = -32004
	codeTransportReject = -32005
)

// connectionLost 判一次调用失败是否属于连接/传输层失效（判死依据）。
//
// 只有这几种算：连接关闭与传输拒绝（-32004/-32005）、连接已关闭哨兵、EOF/网络已关、
// 非超时的 net.Error（含 url.Error 包装的拨号失败）。JSON-RPC 业务错（对端还在，只是
// 拒绝了这次请求）、响应解码/本地校验错误与超时不判死——它们不说明连接断了，判死会
// 白白重启插件并消耗重启预算。
func connectionLost(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, mcp.ErrConnectionClosed) || errors.Is(err, io.EOF) ||
		errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, net.ErrClosed) {
		return true
	}
	var wireErr *jsonrpc.Error
	if errors.As(err, &wireErr) {
		return wireErr.Code == codeConnClosing || wireErr.Code == codeTransportReject
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return !netErr.Timeout()
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return !urlErr.Timeout()
	}
	return false
}

// observeCallError 按业务调用失败判活：连接级/传输级失败记死，JSON-RPC 业务错
// （对端还在，只是拒绝了这次请求）、调用方取消、超时与本地/解码错误不判死。
func (s *Server) observeCallError(ctx context.Context, err error) {
	if err == nil {
		return
	}
	if ctx != nil && ctx.Err() != nil {
		return
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return
	}
	if _, ok := inputRequiredError(err); ok {
		return
	}
	if !connectionLost(err) {
		return
	}
	s.markDead(err)
}

// Memory resources 只读投影（§6.3）。
func (s *Server) Memory() port.MemoryStore { return resourceStore{s: s} }

// Stats 调用统计快照（§6.4 #5）。
func (s *Server) Stats() plugin.Stats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stats
}

// recordCall 记一次工具调用（耗时与成败，供 /plugin list）。
func (s *Server) recordCall(d time.Duration, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stats.Calls++
	if !ok {
		s.stats.Errors++
	}
	s.stats.LastMS = d.Milliseconds()
}
