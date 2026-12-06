package toolbuiltin

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/i18n"
)

// TestJobStartEnvPassedDown env 原样进 spec：替换在任务管理器那一层做（SEC-4）。
func TestJobStartEnvPassedDown(t *testing.T) {
	jobs := &fakeJobs{}
	js := &jobStart{jobs: jobs}
	args := `{"command":"srv","args":["--key","@@secret:K@@"],"env":{"TOKEN":"secret:K","MODE":"fast"}}`
	if _, err := js.Execute(context.Background(), call(args)); err != nil {
		t.Fatalf("execute: %v", err)
	}
	spec := jobs.started[0]
	if spec.Env["TOKEN"] != "secret:K" || spec.Env["MODE"] != "fast" {
		t.Fatalf("Env = %v, want 原样递下去", spec.Env)
	}
	if spec.Args[1] != "@@secret:K@@" {
		t.Fatalf("Args = %v, want 占位符", spec.Args)
	}
}

// TestJobDescribe 确认摘要念出命令与密钥名，从不念值；普通环境变量不算密钥。
func TestJobDescribe(t *testing.T) {
	got := jobDescribe(json.RawMessage(
		`{"command":"srv","args":["--key","@@secret:K@@"],"env":{"TOKEN":"secret:T","MODE":"fast"}}`))
	for _, want := range []string{"srv --key", "K", "T (TOKEN)"} {
		if !strings.Contains(got, want) {
			t.Fatalf("摘要 = %q, want 含 %q", got, want)
		}
	}
	if strings.Contains(got, "MODE") || strings.Contains(got, "fast") {
		t.Fatalf("普通环境变量不该被说成密钥：%q", got)
	}
}

// TestJobDescribeWithoutRefs 没有引用时只给命令行一行。
func TestJobDescribeWithoutRefs(t *testing.T) {
	got := jobDescribe(json.RawMessage(`{"command":"srv","args":["-v"]}`))
	want := i18n.Tf("tool.cmd.describe.line", "command", "srv -v")
	if got != want {
		t.Fatalf("摘要 = %q, want %q", got, want)
	}
}

// TestJobDescribeBadArgs 读不懂参数就让位给默认提示。
func TestJobDescribeBadArgs(t *testing.T) {
	if got := jobDescribe(json.RawMessage(`not-json`)); got != "" {
		t.Fatalf("坏参数 = %q, want 空", got)
	}
	if got := jobDescribe(json.RawMessage(`{"command":"  "}`)); got != "" {
		t.Fatalf("空命令 = %q, want 空", got)
	}
}

// TestJobStartSpecMentionsEnv 声明要告诉模型 env 与引用两种用法，并申报确认摘要。
func TestJobStartSpecMentionsEnv(t *testing.T) {
	spec := (&jobStart{}).Spec()
	if spec.Describe == nil {
		t.Fatal("job_start 应申报 Describe：确认面要看得出会用到哪几把钥匙")
	}
	for _, want := range []string{"@@secret:", "env", "secret:NAME"} {
		if !strings.Contains(spec.Description, want) {
			t.Fatalf("描述缺 %q：%s", want, spec.Description)
		}
	}
	var sch struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal(spec.Schema, &sch); err != nil {
		t.Fatalf("schema 坏了：%v", err)
	}
	if _, ok := sch.Properties["env"]; !ok {
		t.Fatalf("schema 缺 env：%s", spec.Schema)
	}
}

// TestJobStartSecretRefs 权限层申报引用（SEC-6）：command、args 与 env 三处的名字
// 都要收齐——漏一处就等于那处的引用免确认。
func TestJobStartSecretRefs(t *testing.T) {
	js := &jobStart{}
	got := js.SecretRefs(context.Background(), call(
		`{"command":"srv","args":["--key","@@secret:A@@"],"env":{"T":"secret:C","P":"plain"}}`))
	if strings.Join(got, ",") != "A,C (T)" {
		t.Fatalf("refs = %v, want [A C (T)]", got)
	}
	if got := js.SecretRefs(context.Background(), call(`not-json`)); got != nil {
		t.Fatalf("坏参数 = %v, want nil", got)
	}
}
