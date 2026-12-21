package mcpgate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/plugin"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

type timeoutTestErr struct{}

func (timeoutTestErr) Error() string   { return "i/o timeout" }
func (timeoutTestErr) Timeout() bool   { return true }
func (timeoutTestErr) Temporary() bool { return true }

func boolPtr(v bool) *bool { return &v }

func okText() *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}
}

// newHTTPDecl 起一个自定义假 server 并返回可拨的 HTTP 声明。
func newHTTPDecl(t *testing.T, srvImpl *mcp.Server, risk string) plugin.Decl {
	t.Helper()
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srvImpl }, nil)
	ts := httptest.NewServer(h)
	t.Cleanup(ts.Close)
	return plugin.Decl{
		Name:      "custom",
		Risk:      risk,
		MCPConfig: plugin.MCPConfig{Transport: plugin.TransportHTTP, URL: ts.URL},
		Source:    plugin.SourceConfig,
	}
}

// TestToolsPaginationAndAnnotations CONNFIX 验收：tools/list 翻页取全（页大小 2、
// 共 5 个工具时 5 个都在）；注解比服务端声明更严（声明 safe 但 destructiveHint=true
// 投影为 Confirm；缺注解 fail-closed）；声明 Confirm 不因只读注解放宽。
func TestToolsPaginationAndAnnotations(t *testing.T) {
	srv := mcp.NewServer(&mcp.Implementation{Name: "paged", Version: "0.1.0"}, &mcp.ServerOptions{PageSize: 2})
	schema := json.RawMessage(`{"type":"object"}`)
	tools := []*mcp.Tool{
		{Name: "ro", Description: "readonly", InputSchema: schema, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}},
		{Name: "destruct", Description: "safe decl but destructive", InputSchema: schema, Annotations: &mcp.ToolAnnotations{DestructiveHint: boolPtr(true)}},
		{Name: "plain", Description: "no annotations", InputSchema: schema},
		{Name: "ro_destruct", Description: "contradictory hints", InputSchema: schema, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: boolPtr(true)}},
		{Name: "ro_additive", Description: "readonly explicit non-destructive", InputSchema: schema, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: boolPtr(false)}},
	}
	for _, mt := range tools {
		srv.AddTool(mt, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return okText(), nil
		})
	}

	for _, tc := range []struct {
		declRisk string
		roRisk   tool.Risk
		destruct tool.Risk
	}{
		{plugin.RiskSafe, tool.Safe, tool.Confirm},
		{plugin.RiskConfirm, tool.Confirm, tool.Confirm}, // 声明 Confirm 不被只读注解放宽
	} {
		d := newHTTPDecl(t, srv, tc.declRisk)
		s, err := Dial(context.Background(), nil, nil, d)
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		got, err := s.Tools(context.Background())
		if err != nil {
			_ = s.Close()
			t.Fatalf("tools: %v", err)
		}
		if len(got) != 5 {
			_ = s.Close()
			t.Fatalf("tools = %d, want 5（翻页取全）", len(got))
		}
		byName := map[string]tool.Spec{}
		for _, tl := range got {
			byName[tl.Spec().Name] = tl.Spec()
		}
		for _, name := range []string{"mcp:custom:plain", "mcp:custom:destruct", "mcp:custom:ro_destruct"} {
			if byName[name].Risk != tool.Confirm {
				t.Errorf("decl=%v %s risk = %v, want Confirm", tc.declRisk, name, byName[name].Risk)
			}
		}
		if byName["mcp:custom:ro"].Risk != tc.roRisk {
			t.Errorf("decl=%v ro risk = %v, want %v", tc.declRisk, byName["mcp:custom:ro"].Risk, tc.roRisk)
		}
		if byName["mcp:custom:ro_additive"].Risk != tc.roRisk {
			t.Errorf("decl=%v ro_additive risk = %v, want %v", tc.declRisk, byName["mcp:custom:ro_additive"].Risk, tc.roRisk)
		}
		_ = s.Close()
	}

	// 注解更严：声明 Safe 而注解要求破坏性 → Confirm；只读+显式非破坏 → Safe。
	if r := effectiveRisk(tool.Safe, &mcp.ToolAnnotations{DestructiveHint: boolPtr(true)}); r != tool.Confirm {
		t.Fatalf("safe decl + destructive annotation = %v, want Confirm", r)
	}
	if r := effectiveRisk(tool.Safe, &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: boolPtr(false)}); r != tool.Safe {
		t.Fatalf("safe decl + readonly annotation = %v, want Safe", r)
	}
	if r := effectiveRisk(tool.Confirm, &mcp.ToolAnnotations{ReadOnlyHint: true}); r != tool.Confirm {
		t.Fatalf("confirm decl + readonly annotation = %v, want Confirm", r)
	}
	if r := effectiveRisk(tool.Safe, nil); r != tool.Confirm {
		t.Fatalf("safe decl + nil annotations = %v, want Confirm (fail-closed)", r)
	}
}

// TestStructuredContentOnly 只给 StructuredContent 不填 Content 时，调用结果仍有正文；
// IsError 的结构化错误同样回填成可读错误文本。
func TestStructuredContentOnly(t *testing.T) {
	srv := mcp.NewServer(&mcp.Implementation{Name: "struct", Version: "0.1.0"}, nil)
	srv.AddTool(&mcp.Tool{Name: "only_struct", InputSchema: json.RawMessage(`{"type":"object"}`)},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{StructuredContent: map[string]any{"answer": 42}}, nil
		})
	srv.AddTool(&mcp.Tool{Name: "struct_err", InputSchema: json.RawMessage(`{"type":"object"}`)},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{IsError: true, StructuredContent: map[string]any{"detail": "bad"}}, nil
		})
	s, err := Dial(context.Background(), nil, nil, newHTTPDecl(t, srv, plugin.RiskSafe))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer s.Close()
	tools, err := s.Tools(context.Background())
	if err != nil {
		t.Fatalf("tools: %v", err)
	}
	byName := map[string]port.Tool{}
	for _, tl := range tools {
		byName[tl.Spec().Name] = tl
	}
	res, err := byName["mcp:custom:only_struct"].Execute(context.Background(),
		tool.Call{ID: "c1", Name: "mcp:custom:only_struct"})
	if err != nil || !res.OK || res.Output != `{"answer":42}` {
		t.Fatalf("only_struct = %+v, %v; want output {\"answer\":42}", res, err)
	}
	_, err = byName["mcp:custom:struct_err"].Execute(context.Background(),
		tool.Call{ID: "c2", Name: "mcp:custom:struct_err"})
	if err == nil || !strings.Contains(err.Error(), "bad") {
		t.Fatalf("struct_err err = %v, want 含结构化错误正文 bad", err)
	}
}

// TestHostReconnectsAfterHTTPPeerGone 端到端：HTTP 对端一度返回 503 → 工具调用失败
// 判活让 Wait 返回 → 宿主退避重启并重新拨号 → 新会话工具可用（restarts=1）。
func TestHostReconnectsAfterHTTPPeerGone(t *testing.T) {
	srvImpl := newTestServer()
	var down atomic.Bool
	inner := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srvImpl }, nil)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if down.Load() {
			http.Error(w, "gone", http.StatusServiceUnavailable)
			return
		}
		inner.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	d := plugin.Decl{
		Name:      "fake",
		MCPConfig: plugin.MCPConfig{Transport: plugin.TransportHTTP, URL: ts.URL},
		Source:    plugin.SourceConfig,
	}
	host := plugin.New(plugin.Deps{
		Dial: func(ctx context.Context, decl plugin.Decl) (plugin.Session, error) {
			return Dial(ctx, nil, nil, decl)
		},
		ConfigServers: map[string]plugin.MCPServer{"fake": {MCPConfig: d.MCPConfig}},
	})
	host.Start(context.Background())
	defer host.Close()

	waitUntil := func(cond func() bool, msg string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if cond() {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("超时等待: %s", msg)
	}
	ready := func() plugin.Session {
		waitUntil(func() bool {
			for _, info := range host.List() {
				if info.Name == "fake" && info.Status == plugin.StatusReady {
					_, ok := host.Ready()["fake"]
					return ok
				}
			}
			return false
		}, "fake 就绪")
		return host.Ready()["fake"]
	}
	first := ready()
	tools, err := first.Tools(context.Background())
	if err != nil {
		t.Fatalf("tools: %v", err)
	}
	var echo port.Tool
	for _, tl := range tools {
		if tl.Spec().Name == "mcp:fake:echo" {
			echo = tl
		}
	}
	args, _ := json.Marshal(map[string]any{"text": "before"})
	if res, err := echo.Execute(context.Background(), tool.Call{ID: "c1", Name: "mcp:fake:echo", Args: args}); err != nil || !res.OK {
		t.Fatalf("before = %+v, %v", res, err)
	}

	down.Store(true)
	if _, err := echo.Execute(context.Background(), tool.Call{ID: "c2", Name: "mcp:fake:echo", Args: args}); err == nil {
		t.Fatal("对端消失后的调用应报错")
	}
	down.Store(false)
	var second plugin.Session
	waitUntil(func() bool {
		s, ok := host.Ready()["fake"]
		if ok && s != first {
			second = s
			return true
		}
		return false
	}, "宿主换新会话")
	if second == nil {
		t.Fatal("未重连：仍是旧会话")
	}
	tools, err = second.Tools(context.Background())
	if err != nil {
		t.Fatalf("reconnected tools: %v", err)
	}
	for _, tl := range tools {
		if tl.Spec().Name == "mcp:fake:echo" {
			echo = tl
		}
	}
	if res, err := echo.Execute(context.Background(), tool.Call{ID: "c3", Name: "mcp:fake:echo", Args: args}); err != nil || !res.OK {
		t.Fatalf("after reconnect = %+v, %v", res, err)
	}
	for _, info := range host.List() {
		if info.Name == "fake" && (info.Status != plugin.StatusReady || info.Restarts != 1) {
			t.Fatalf("info = %+v, want ready + restarts=1", info)
		}
	}
}

// TestBusinessFailureMarksDead 对端消失后业务调用失败判活：CallTool 连接级失败让
// Wait 返回（宿主据此重连）；协议级/业务级错误与调用方取消不判死。
func TestBusinessFailureMarksDead(t *testing.T) {
	srvImpl := newTestServer()
	var down atomic.Bool
	inner := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srvImpl }, nil)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if down.Load() {
			http.Error(w, "gone", http.StatusServiceUnavailable)
			return
		}
		inner.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	d := plugin.Decl{
		Name:      "fake",
		MCPConfig: plugin.MCPConfig{Transport: plugin.TransportHTTP, URL: ts.URL},
		Source:    plugin.SourceConfig,
	}

	// 不判死：JSON-RPC 业务错（未知工具）与调用方 ctx 取消。
	s, err := Dial(context.Background(), nil, nil, d)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	wait1 := make(chan error, 1)
	go func() { wait1 <- s.Wait() }()
	bad := &Tool{
		server: s, orig: "no-such-tool",
		spec: tool.Spec{Name: "mcp:fake:no-such-tool", Risk: tool.Confirm},
	}
	if _, err := bad.Execute(context.Background(), tool.Call{ID: "c1"}); err == nil {
		t.Fatal("未知工具应报错")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := bad.Execute(ctx, tool.Call{ID: "c2"}); err == nil {
		t.Fatal("已取消 ctx 应报错")
	}
	select {
	case err := <-wait1:
		t.Fatalf("业务错误/取消不应判死，但 Wait 返回: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	_ = s.Close()

	// 判死：对端返回 503（连接级/传输级失败）→ CallTool 报错且 Wait 返回。
	s2, err := Dial(context.Background(), nil, nil, d)
	if err != nil {
		t.Fatalf("dial2: %v", err)
	}
	defer s2.Close()
	tools, err := s2.Tools(context.Background())
	if err != nil {
		t.Fatalf("tools2: %v", err)
	}
	var echo port.Tool
	for _, tl := range tools {
		if tl.Spec().Name == "mcp:fake:echo" {
			echo = tl
		}
	}
	wait2 := make(chan error, 1)
	go func() { wait2 <- s2.Wait() }()
	down.Store(true)
	args, _ := json.Marshal(map[string]any{"text": "ping"})
	if _, err := echo.Execute(context.Background(), tool.Call{ID: "c3", Name: "mcp:fake:echo", Args: args}); err == nil {
		t.Fatal("对端消失后的调用应报错")
	}
	select {
	case err := <-wait2:
		if err == nil {
			t.Fatal("判死时 Wait 应带错误原因")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("连接级调用失败后 Wait 未返回（判活未生效）")
	}
}

// TestConnectionLostClassification 只有连接/传输层失效才判死：JSON-RPC 业务错、
// 解码/本地错误与超时不判死（不白白消耗重启预算）。
func TestConnectionLostClassification(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"plain decode error", errors.New("json: cannot unmarshal string into Go value"), false},
		{"wrapped EOF", fmt.Errorf("read response: %w", io.EOF), true},
		{"connection closed sentinel", mcp.ErrConnectionClosed, true},
		{"transport rejected", &jsonrpc.Error{Code: -32005}, true},
		{"connection closing", &jsonrpc.Error{Code: -32004}, true},
		{"business error", &jsonrpc.Error{Code: -32602}, false},
		{"timeout", timeoutTestErr{}, false},
		{"url timeout", &url.Error{Op: "Get", URL: "http://x", Err: context.DeadlineExceeded}, false},
		{"url refused", &url.Error{Op: "Get", URL: "http://x", Err: errors.New("connection refused")}, true},
	}
	for _, tc := range cases {
		if got := connectionLost(tc.err); got != tc.want {
			t.Errorf("%s: connectionLost = %v, want %v", tc.name, got, tc.want)
		}
	}
}
