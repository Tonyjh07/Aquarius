package envclient

// client_test.go SRV4b：身份持久化、重连退避封顶、远程 job_run 策略随 ctx 传给工具。

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
	"github.com/Tonyjh07/Aquarius/internal/port/envwire"
)

// TestEnsureIdentityPersists 环境 ID 跨启动沿用；-name 覆盖只改名字，不全换身份。
func TestEnsureIdentityPersists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "runtime_identity.json")
	first, err := EnsureIdentity(path, "win-box", "windows")
	if err != nil {
		t.Fatalf("first: %v", err)
	}
	if first.EnvID == "" || first.Name != "win-box" || first.Platform != "windows" {
		t.Fatalf("first identity = %+v", first)
	}
	second, err := EnsureIdentity(path, "renamed", "windows")
	if err != nil {
		t.Fatalf("second: %v", err)
	}
	if second.EnvID != first.EnvID || second.Name != "renamed" || second.Platform != "windows" {
		t.Fatalf("second identity = %+v, want same env_id %q with new name", second, first.EnvID)
	}
	third, err := EnsureIdentity(path, "", "windows")
	if err != nil {
		t.Fatalf("third: %v", err)
	}
	if third != second {
		t.Fatalf("empty name changed identity: %+v -> %+v", second, third)
	}
}

// TestNextBackoffDoublesAndCaps 短命失败退避逐次翻倍，封顶 30s。
func TestNextBackoffDoublesAndCaps(t *testing.T) {
	if got := nextBackoff(time.Second); got != 2*time.Second {
		t.Fatalf("nextBackoff(1s) = %v", got)
	}
	if got := nextBackoff(20 * time.Second); got != maxBackoff {
		t.Fatalf("nextBackoff(20s) = %v, want %v", got, maxBackoff)
	}
	if got := nextBackoff(0); got != 2*time.Second {
		t.Fatalf("nextBackoff(0) = %v", got)
	}
}

type policyProbe struct {
	wait time.Duration
	auto *bool
}

func (p *policyProbe) Spec() tool.Spec {
	return tool.Spec{Name: "job_run", Description: "probe", Schema: json.RawMessage(`{"type":"object"}`), Risk: tool.Safe}
}

func (p *policyProbe) Execute(ctx context.Context, call tool.Call) (tool.Result, error) {
	if pol, ok := port.EnvJobPolicyFrom(ctx); ok {
		p.wait, p.auto = pol.WaitLimit, pol.AutoBackground
	}
	return tool.Result{CallID: call.ID, OK: true}, nil
}

// TestExecuteAppliesJobPolicy 服务器下发的等待上限与自动转后台策略进入工具 ctx。
func TestExecuteAppliesJobPolicy(t *testing.T) {
	probe := &policyProbe{}
	c := New(Options{Tools: []port.Tool{probe}})
	auto := false
	res := c.execute(context.Background(), envwire.Call{
		CallID: "c1", Tool: "job_run",
		Args: json.RawMessage(`{"command":"echo hi"}`), WaitMS: 7000, AutoBackground: &auto,
	})
	if !res.OK || res.CallID != "c1" {
		t.Fatalf("execute result = %+v", res)
	}
	if probe.wait != 7*time.Second || probe.auto == nil || *probe.auto {
		t.Fatalf("policy seen = wait %v auto %v, want 7s/false", probe.wait, probe.auto)
	}
}
