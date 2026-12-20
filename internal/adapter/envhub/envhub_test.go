package envhub_test

import (
	"context"
	"encoding/json"
	"fmt"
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

// TestRegisterRequiresPathStyle 注册必须明确远端路径语义，未知样式不接；
// 构建版本漂移只记一条 warn，不拒载。
func TestRegisterRequiresPathStyle(t *testing.T) {
	hub := envhub.New(envhub.Options{Build: "v2"})
	defer hub.Close()
	if _, err := hub.Register(envwire.RegisterRequest{Protocol: envwire.Version, EnvID: "e0"}); err == nil {
		t.Fatal("missing path_style must be rejected")
	}
	if _, err := hub.Register(envwire.RegisterRequest{Protocol: envwire.Version, EnvID: "e0", PathStyle: "plan9"}); err == nil {
		t.Fatal("unknown path_style must be rejected")
	}
	var logs []string
	hub2 := envhub.New(envhub.Options{Build: "v2", Log: func(f string, args ...any) { logs = append(logs, fmt.Sprintf(f, args...)) }})
	defer hub2.Close()
	if _, err := hub2.Register(envwire.RegisterRequest{Protocol: envwire.Version, EnvID: "e1", PathStyle: "WINDOWS", Build: "v1"}); err != nil {
		t.Fatalf("register: %v", err)
	}
	info, ok := hub2.Lookup("e1")
	if !ok || info.PathStyle != "windows" {
		t.Fatalf("registered info = %+v ok=%v, want normalized windows", info, ok)
	}
	if len(logs) == 0 || !strings.Contains(logs[0], "differs from server") {
		t.Fatalf("build mismatch log = %v", logs)
	}
}

type jobProxyOrig struct{}

func (jobProxyOrig) Spec() tool.Spec {
	return tool.Spec{Name: "job_run", Description: "proxy me", Schema: json.RawMessage(`{"type":"object"}`), Risk: tool.Confirm}
}
func (jobProxyOrig) Execute(context.Context, tool.Call) (tool.Result, error) {
	return tool.Result{}, fmt.Errorf("orig job_run must not execute on the server")
}
func (jobProxyOrig) JobRunPolicy() (time.Duration, bool) { return 7 * time.Second, false }
func (jobProxyOrig) PrepareEnvArgs(_ context.Context, raw json.RawMessage, remoteWindows bool) (json.RawMessage, error) {
	return json.RawMessage(fmt.Sprintf(`{"command":"rewritten","rw":%v}`, remoteWindows)), nil
}

type jobRemoteTool struct {
	args atomic.Value
	wait atomic.Int64
	auto atomic.Int32
}

func (j *jobRemoteTool) Spec() tool.Spec {
	return tool.Spec{Name: "job_run", Description: "remote", Schema: json.RawMessage(`{"type":"object"}`), Risk: tool.Safe}
}
func (j *jobRemoteTool) Execute(ctx context.Context, call tool.Call) (tool.Result, error) {
	j.args.Store(string(call.Args))
	if p, ok := port.EnvJobPolicyFrom(ctx); ok {
		j.wait.Store(int64(p.WaitLimit / time.Millisecond))
		if p.AutoBackground != nil && !*p.AutoBackground {
			j.auto.Store(1)
		}
	}
	return tool.Result{CallID: call.ID, OK: true, Output: "ok"}, nil
}

// TestProxyForwardsPolicyAndPreparedArgs 代理把服务器侧 job_run 策略与已解析密钥的参数
// 随调用下发，运行端执行时能从 ctx 读到（不读运行端配置）。
func TestProxyForwardsPolicyAndPreparedArgs(t *testing.T) {
	hub := envhub.New(envhub.Options{Heartbeat: 50 * time.Millisecond, OfflineAfter: 300 * time.Millisecond})
	defer hub.Close()
	mux := http.NewServeMux()
	mux.Handle("/runtime/", http.StripPrefix("/runtime", hub.Handler()))
	srv := httptest.NewServer(mux)
	defer srv.Close()

	remote := &jobRemoteTool{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	client := envclient.New(envclient.Options{
		BaseURL: srv.URL,
		Backoff: 20 * time.Millisecond,
		Info: envwire.RegisterRequest{
			EnvID: "env-1", Name: "box", Platform: "windows", WorkDir: `C:\work`, PathStyle: "windows",
		},
		Tools: []port.Tool{remote},
	})
	go func() { _ = client.Run(ctx) }()
	waitFor(t, "env online", func() bool {
		info, ok := hub.Lookup("env-1")
		return ok && info.Online
	})

	proxy := envhub.NewProxyTool(jobProxyOrig{}, hub)
	bound := port.WithEnvBinding(ctx, port.EnvBinding{
		ID: "env-1", Name: "box", Platform: "windows", WorkDir: `C:\work`, PathStyle: "windows", Online: true,
	})
	res, err := proxy.Execute(bound, tool.Call{ID: "c1", Name: "job_run", Args: json.RawMessage(`{"command":"x"}`)})
	if err != nil || !res.OK {
		t.Fatalf("proxy execute: res=%+v err=%v", res, err)
	}
	if got, _ := remote.args.Load().(string); got != `{"command":"rewritten","rw":true}` {
		t.Fatalf("remote args = %q", got)
	}
	if remote.wait.Load() != 7000 || remote.auto.Load() != 1 {
		t.Fatalf("remote policy wait=%d auto=%d, want 7000/1", remote.wait.Load(), remote.auto.Load())
	}
}
