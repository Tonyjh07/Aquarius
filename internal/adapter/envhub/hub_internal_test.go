package envhub

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/domain/perm"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
	"github.com/Tonyjh07/Aquarius/internal/port/envwire"
)

// TestDeliverRejectsWrongConnectionKeepingWaiter 别的运行端连接冒领 call_id 时既不能成功，
// 也不能把真正的等待者删掉。
func TestDeliverRejectsWrongConnectionKeepingWaiter(t *testing.T) {
	h := New(Options{})
	defer h.Close()
	ch := make(chan envwire.Result, 1)
	h.waits["call-1"] = &callWaiter{connID: "conn-a", ch: ch}

	if h.Deliver(envwire.Result{ConnID: "conn-b", CallID: "call-1", OK: true}) {
		t.Fatal("wrong connection delivered result")
	}
	if _, ok := h.waits["call-1"]; !ok {
		t.Fatal("wrong connection removed the waiter")
	}
	if !h.Deliver(envwire.Result{ConnID: "conn-a", CallID: "call-1", OK: true}) {
		t.Fatal("right connection could not deliver after wrong one")
	}
	select {
	case res := <-ch:
		if !res.OK || res.CallID != "call-1" {
			t.Fatalf("delivered = %+v", res)
		}
	default:
		t.Fatal("waiter channel got no result")
	}
}

type hostFileTool struct{ name string }

func (h hostFileTool) Spec() tool.Spec { return tool.Spec{Name: h.name} }

func (h hostFileTool) Execute(context.Context, tool.Call) (tool.Result, error) {
	return tool.Result{OK: true}, nil
}

// Target 故意返回一个宿主结果，用来证明不知道 PathStyle 时才会走这条兜底。
func (h hostFileTool) Target(context.Context, tool.Call) (string, perm.Op, bool) {
	return "host:" + h.name, perm.OpWrite, true
}

func pathArgs(t *testing.T, p string) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(map[string]string{"path": p})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// TestProxyTargetUsesRemotePathStyle 跨端文件目标按运行端路径语义判定与规整，
// 不被服务器宿主 OS 的 filepath 规则误判；已知样式下相对路径直接不申报。
func TestProxyTargetUsesRemotePathStyle(t *testing.T) {
	cases := []struct {
		name     string
		toolName string
		style    string
		path     string
		wantPath string
		wantOp   perm.Op
		wantOK   bool
	}{
		{"windows read clean", "file_read", "windows", `C:\work\sub\..\a.txt`, "C:/work/a.txt", perm.OpRead, true},
		{"windows write clean", "file_write", "windows", `C:\work\b.txt`, "C:/work/b.txt", perm.OpWrite, true},
		{"windows unc", "file_read", "windows", `\\server\share\dir\..\f.txt`, "//server/share/f.txt", perm.OpRead, true},
		{"windows relative rejected", "file_read", "windows", `a.txt`, "", 0, false},
		{"posix clean", "file_read", "posix", "/srv/a/../b.txt", "/srv/b.txt", perm.OpRead, true},
		{"posix write", "file_delete", "posix", "/tmp/x", "/tmp/x", perm.OpWrite, true},
		{"posix relative rejected", "file_read", "posix", "a.txt", "", 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			proxy := NewProxyTool(hostFileTool{name: tc.toolName}, nil)
			ctx := port.WithEnvBinding(context.Background(), port.EnvBinding{ID: "env-1", PathStyle: tc.style})
			got, op, ok := proxy.Target(ctx, tool.Call{Name: tc.toolName, Args: pathArgs(t, tc.path)})
			if ok != tc.wantOK || got != tc.wantPath || op != tc.wantOp {
				t.Fatalf("Target = (%q, %v, %v), want (%q, %v, %v)", got, op, ok, tc.wantPath, tc.wantOp, tc.wantOK)
			}
		})
	}

	// 未知 PathStyle：保留旧的委托行为，不凭空猜宿主之外的语义。
	proxy := NewProxyTool(hostFileTool{name: "file_read"}, nil)
	ctx := port.WithEnvBinding(context.Background(), port.EnvBinding{ID: "env-1"})
	got, op, ok := proxy.Target(ctx, tool.Call{Name: "file_read", Args: pathArgs(t, "C:\\x")})
	if !ok || got != "host:file_read" || op != perm.OpWrite {
		t.Fatalf("fallback Target = (%q, %v, %v)", got, op, ok)
	}
}
