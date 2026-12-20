package envhub_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/adapter/envclient"
	"github.com/Tonyjh07/Aquarius/internal/adapter/envhub"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
	"github.com/Tonyjh07/Aquarius/internal/port/envwire"
)

// echoTool 运行端本机工具替身：回显工具名与最后一次调用的参数。
type echoTool struct {
	calls atomic.Int64
	last  atomic.Value
}

func (e *echoTool) Spec() tool.Spec {
	return tool.Spec{
		Name:        "file_read",
		Description: "read a file",
		Schema:      json.RawMessage(`{"type":"object"}`),
		Risk:        tool.Safe,
	}
}

func (e *echoTool) Execute(_ context.Context, call tool.Call) (tool.Result, error) {
	e.calls.Add(1)
	e.last.Store(string(call.Args))
	return tool.Result{CallID: call.ID, OK: true, Output: "ran:" + call.Name + ":" + string(call.Args)}, nil
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for %s", what)
}

// TestRuntimeRoundTripAndProxy 全链路：运行端登记 → SSE 收调用 → POST 结果 → ProxyTool 回填；
// 随后运行端断开，代理工具明确报 env_offline（不挂死、不回落本机）。
func TestRuntimeRoundTripAndProxy(t *testing.T) {
	hub := envhub.New(envhub.Options{Heartbeat: 50 * time.Millisecond, OfflineAfter: 300 * time.Millisecond})
	defer hub.Close()
	mux := http.NewServeMux()
	mux.Handle("/runtime/", http.StripPrefix("/runtime", hub.Handler()))
	srv := httptest.NewServer(mux)
	defer srv.Close()

	local := &echoTool{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	client := envclient.New(envclient.Options{
		BaseURL: srv.URL,
		Info: envwire.RegisterRequest{
			EnvID: "env-1", Name: "build-box", Platform: "windows", WorkDir: `C:\work`, PathStyle: "windows",
		},
		Tools: []port.Tool{local},
		Log:   func(format string, args ...any) { t.Logf(format, args...) },
	})
	done := make(chan error, 1)
	go func() { done <- client.Run(ctx) }()

	waitFor(t, "env online", func() bool {
		info, ok := hub.Lookup("env-1")
		return ok && info.Online
	})
	info, _ := hub.Lookup("env-1")
	if info.Name != "build-box" || info.Platform != "windows" || info.WorkDir != `C:\work` {
		t.Fatalf("registered info = %+v", info)
	}
	if len(info.Tools) != 1 || info.Tools[0] != "file_read" {
		t.Fatalf("registered tools = %v", info.Tools)
	}
	if def, ok := hub.Default(); !ok || def.ID != "env-1" {
		t.Fatalf("default env = %+v ok=%v", def, ok)
	}

	proxy := envhub.NewProxyTool(local, hub)
	if got := proxy.Spec(); got.Name != "file_read" || string(got.Schema) != `{"type":"object"}` {
		t.Fatalf("proxy spec changed: %+v", got)
	}
	if proxy.Available(context.Background()) {
		t.Fatal("no binding: env tool must be hidden")
	}
	bound := port.WithEnvBinding(context.Background(), port.EnvBinding{
		ID: "env-1", Name: "build-box", Platform: "windows", WorkDir: `C:\work`, Online: true,
	})
	if !proxy.Available(bound) {
		t.Fatal("bound online env: tool should be available")
	}
	res, err := proxy.Execute(bound, tool.Call{ID: "c1", Name: "file_read", Args: json.RawMessage(`{"path":"a.txt"}`)})
	if err != nil {
		t.Fatalf("proxy execute: %v", err)
	}
	if !res.OK || res.Output != `ran:file_read:{"path":"a.txt"}` || res.CallID != "c1" {
		t.Fatalf("proxy result = %+v", res)
	}
	if local.calls.Load() != 1 {
		t.Fatalf("local tool calls = %d", local.calls.Load())
	}

	// 运行端退出：SSE 断流立即离线，之后调用返回 env_offline 的 OK=false 结果。
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("runtime client did not stop")
	}
	waitFor(t, "env offline", func() bool {
		info, ok := hub.Lookup("env-1")
		return ok && !info.Online
	})
	res, err = proxy.Execute(bound, tool.Call{ID: "c2", Name: "file_read", Args: json.RawMessage(`{}`)})
	if err != nil {
		t.Fatalf("offline execute returned infra error: %v", err)
	}
	if res.OK || !strings.Contains(res.Err, port.EnvOfflineCode) || !strings.Contains(res.Err, "build-box") {
		t.Fatalf("offline result = %+v", res)
	}
	if local.calls.Load() != 1 {
		t.Fatalf("offline call must not execute locally again: calls=%d", local.calls.Load())
	}

	// 没有绑定的代理调用也是明确 OK=false，而不是 unknown tool。
	res, err = proxy.Execute(context.Background(), tool.Call{ID: "c3", Name: "file_read"})
	if err != nil || res.OK || !strings.Contains(res.Err, "no runtime environment") {
		t.Fatalf("unbound result = %+v err=%v", res, err)
	}
}
