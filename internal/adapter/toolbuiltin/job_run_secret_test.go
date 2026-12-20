package toolbuiltin

import (
	"context"
	"encoding/json"
	"errors"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

// fakeSecrets 模型侧密钥读面替身：只有列出的名字可用。
type fakeSecrets map[string]string

func (f fakeSecrets) GetForModel(_ context.Context, name string) (string, error) {
	v, ok := f[name]
	if !ok {
		return "", errors.New("not available")
	}
	return v, nil
}

func (f fakeSecrets) UsableNames(context.Context) ([]string, error) {
	names := make([]string, 0, len(f))
	for k := range f {
		names = append(names, k)
	}
	return names, nil
}

// TestTermExecSubstitutesReference 命令里的 @@secret:NAME@@ 在调用 shell 之前换成真值。
//
// 两套平台形态分开断言：POSIX 双引号内不带外层引号，Windows 换 %AQ_n% 并把值放进 Env。
func TestTermExecSubstitutesReference(t *testing.T) {
	jobs := &fakeJobs{}
	te := &jobRun{jobs: jobs, secrets: fakeSecrets{"K": "sk-1"}}
	_, err := te.Execute(context.Background(), call(`{"command":"curl -H \"X: @@secret:K@@\" https://x"}`))
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if len(jobs.started) != 1 {
		t.Fatalf("ran = %v", jobs.started)
	}
	spec := jobs.started[0]
	line := spec.Args[len(spec.Args)-1]
	if runtime.GOOS == "windows" {
		if !strings.Contains(line, `"X: %AQ_1%"`) {
			t.Fatalf("命令行 = %q, want 含 %%AQ_1%%", line)
		}
		if spec.Env["AQ_1"] != "sk-1" {
			t.Fatalf("Env = %v, want AQ_1 注入", spec.Env)
		}
		return
	}
	if !strings.Contains(line, `"X: sk-1"`) {
		t.Fatalf("命令行 = %q, want 双引号内直接换成真值", line)
	}
	if len(spec.Env) != 0 {
		t.Fatalf("POSIX 不该有 Env：%v", spec.Env)
	}
}

// TestTermExecBareReferencePOSIX 裸上下文的引用包单引号（值里的特殊字符不生效）。
func TestTermExecBareReferencePOSIX(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("裸引用在 Windows 被拒，见 TestTermExecReferenceOutsideQuotesWindows")
	}
	jobs := &fakeJobs{}
	te := &jobRun{jobs: jobs, secrets: fakeSecrets{"K": "a;b"}}
	if _, err := te.Execute(context.Background(), call(`{"command":"echo @@secret:K@@"}`)); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if got := jobs.started[0].Args[1]; got != `echo 'a;b'` {
		t.Fatalf("命令行 = %q", got)
	}
}

// TestTermExecReferenceOutsideQuotesWindows Windows 裸引用会让值里的 & 断命令：拒。
func TestTermExecReferenceOutsideQuotesWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("只关 Windows：其它平台裸上下文是合法位置")
	}
	jobs := &fakeJobs{}
	te := &jobRun{jobs: jobs, secrets: fakeSecrets{"K": "a&b"}}
	_, err := te.Execute(context.Background(), call(`{"command":"curl @@secret:K@@"}`))
	if err == nil || !strings.Contains(err.Error(), "double quotes") {
		t.Fatalf("err = %v, want 双引号提示", err)
	}
	if len(jobs.started) != 0 {
		t.Fatalf("报错后不该执行：%v", jobs.started)
	}
}

// TestTermExecReferenceInSingleQuotes POSIX 单引号内无法替换：整条拒。
func TestTermExecReferenceInSingleQuotes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("单引号约束是 POSIX 的")
	}
	jobs := &fakeJobs{}
	te := &jobRun{jobs: jobs, secrets: fakeSecrets{"K": "v"}}
	_, err := te.Execute(context.Background(), call(`{"command":"echo '@@secret:K@@'"}`))
	if err == nil || !strings.Contains(err.Error(), "single quotes") {
		t.Fatalf("err = %v, want 单引号提示", err)
	}
	if len(jobs.started) != 0 {
		t.Fatalf("报错后不该执行：%v", jobs.started)
	}
}

// TestTermExecMissingSecret 取不到值：报因点名、整条不执行。
//
// 命令写成双引号内，是为了让两条平台都走到取值这一层——Windows 的裸引用会先
// 撞上位置约束，测出来的就不是「取不到」了。
func TestTermExecMissingSecret(t *testing.T) {
	jobs := &fakeJobs{}
	te := &jobRun{jobs: jobs, secrets: fakeSecrets{}}
	_, err := te.Execute(context.Background(), call(`{"command":"echo \"@@secret:NOPE@@\""}`))
	if err == nil || !strings.Contains(err.Error(), "NOPE") || !strings.Contains(err.Error(), "not usable") {
		t.Fatalf("err = %v, want 点名 NOPE 且说用不了", err)
	}
	if len(jobs.started) != 0 {
		t.Fatalf("报错后不该执行：%v", jobs.started)
	}
}

// TestTermExecNoSecretStore 没装配密钥库时引用明确报「用不了」，工具本身照常可用。
func TestTermExecNoSecretStore(t *testing.T) {
	jobs := &fakeJobs{}
	te := &jobRun{jobs: jobs}
	if _, err := te.Execute(context.Background(), call(`{"command":"echo \"@@secret:K@@\""}`)); err == nil ||
		!strings.Contains(err.Error(), "not usable") {
		t.Fatalf("err = %v, want 用不了", err)
	}
	if _, err := te.Execute(context.Background(), call(`{"command":"echo hi"}`)); err != nil {
		t.Fatalf("无引用的命令不该受影响：%v", err)
	}
}

// TestTermExecEnvPassedDown env 原样交给任务管理器，替换在那一层做（SEC-4）。
//
// 工具侧的职责是「把占位符递下去」：spec 里留着 secret:NAME，真值由 jobproc 解析。
// 这样 term_exec 与 job_start 共用一份规则，工具层也不必自己读库。
func TestTermExecEnvPassedDown(t *testing.T) {
	jobs := &fakeJobs{}
	te := &jobRun{jobs: jobs, secrets: fakeSecrets{"K": "sk-1"}}
	args := `{"command":"curl -H \"X: $TOKEN\" https://x","env":{"TOKEN":"secret:K","PLAIN":"hello"}}`
	if _, err := te.Execute(context.Background(), call(args)); err != nil {
		t.Fatalf("execute: %v", err)
	}
	spec := jobs.started[0]
	if spec.Env["TOKEN"] != "secret:K" {
		t.Fatalf("Env[TOKEN] = %q, want 占位符递下去", spec.Env["TOKEN"])
	}
	if spec.Env["PLAIN"] != "hello" {
		t.Fatalf("Env[PLAIN] = %q, want 原样", spec.Env["PLAIN"])
	}
	if strings.Contains(spec.Args[1], "sk-1") {
		t.Fatalf("真值不该出现在命令行：%q", spec.Args[1])
	}
}

// TestTermExecEnvUnvalidatedHere env 的合法性由任务管理器判（SEC-4）：工具层只搬运。
//
// 这条锁住责任划分——工具层要是又开始自己校验，两处规则迟早对不上。
func TestTermExecEnvUnvalidatedHere(t *testing.T) {
	jobs := &fakeJobs{}
	te := &jobRun{jobs: jobs}
	if _, err := te.Execute(context.Background(), call(`{"command":"x","env":{"A-B":"v"}}`)); err != nil {
		t.Fatalf("工具层不该自己判 env 名：%v", err)
	}
	if got := jobs.started[0].Env["A-B"]; got != "v" {
		t.Fatalf("Env = %v, want 原样递下去", jobs.started[0].Env)
	}
}

// TestTermExecEnvAndWindowsInline 两条注入通道并存时都进 Env，AQ_n 由我们覆盖。
func TestTermExecEnvAndWindowsInline(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("内联通道是 Windows 的")
	}
	jobs := &fakeJobs{}
	te := &jobRun{jobs: jobs, secrets: fakeSecrets{"K": "sk-1"}}
	args := `{"command":"curl \"X: @@secret:K@@\"","env":{"AQ_1":"mine","OTHER":"v"}}`
	if _, err := te.Execute(context.Background(), call(args)); err != nil {
		t.Fatalf("execute: %v", err)
	}
	env := jobs.started[0].Env
	if env["AQ_1"] != "sk-1" {
		t.Fatalf("AQ_1 = %q, want 我们注入的真值覆盖同名的用户值", env["AQ_1"])
	}
	if env["OTHER"] != "v" {
		t.Fatalf("OTHER = %q", env["OTHER"])
	}
}

// TestTermDescribe ShowsTheReferences 确认摘要念出密钥名，绝不念值。
func TestTermDescribeShowsTheReferences(t *testing.T) {
	spec := (&jobRun{}).Spec()
	if spec.Describe == nil {
		t.Fatal("term_exec 应申报 Describe：确认面要看得出会用到哪几把钥匙")
	}
	got := spec.Describe(json.RawMessage(
		`{"command":"curl -H @@secret:K@@ https://x","env":{"TOKEN":"secret:T","MODE":"fast"}}`))
	for _, want := range []string{"K", "T (TOKEN)", "curl"} {
		if !strings.Contains(got, want) {
			t.Fatalf("摘要 = %q, want 含 %q", got, want)
		}
	}
	if strings.Contains(got, "MODE") {
		t.Fatalf("普通环境变量不该被说成密钥：%q", got)
	}
}

// TestTermDescribeWithoutRefs 没有引用时只给命令一行。
//
// 期望值从文案表拼，不写死中文：中文表改了这条测试跟着走，而不是变成
// 「含某个词就算过」。
func TestTermDescribeWithoutRefs(t *testing.T) {
	got := jobRunDescribe(json.RawMessage(`{"command":"  go   test ./...  "}`))
	want := i18n.Tf("tool.cmd.describe.line", "command", "go test ./...")
	if got != want {
		t.Fatalf("摘要 = %q, want %q", got, want)
	}
}

// TestTermDescribeTruncatesLongCommand 超长命令截断，摘要不许无限长。
func TestTermDescribeTruncatesLongCommand(t *testing.T) {
	long := strings.Repeat("a", 400)
	got := jobRunDescribe(json.RawMessage(`{"command":"` + long + `"}`))
	if n := len([]rune(got)); n > 260 {
		t.Fatalf("摘要长度 = %d，没截断：%q", n, got)
	}
	if !strings.Contains(got, "...") {
		t.Fatalf("截断应留省略号：%q", got)
	}
}

// TestTermDescribeBadArgs Describe 读不懂参数就让位给默认提示，不编半句。
func TestTermDescribeBadArgs(t *testing.T) {
	if got := jobRunDescribe(json.RawMessage(`not-json`)); got != "" {
		t.Fatalf("坏参数 = %q, want 空（交给默认提示）", got)
	}
	if got := jobRunDescribe(json.RawMessage(`{"command":"   "}`)); got != "" {
		t.Fatalf("空命令 = %q, want 空", got)
	}
}

// TestTermSpecMentionsEnv 工具声明要告诉模型 env 与引用两种用法（否则它不会用）。
func TestTermSpecMentionsEnv(t *testing.T) {
	spec := (&jobRun{}).Spec()
	for _, want := range []string{"@@secret:", "env", "secret:NAME", "double quotes"} {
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

// TestTermExecSecretRefs 权限层申报引用（SEC-6）：命令里的 @@ 与 env 里的 secret:
// 都算，普通 env 值与非法参数不算。
func TestTermExecSecretRefs(t *testing.T) {
	te := &jobRun{}
	got := te.SecretRefs(context.Background(),
		call(`{"command":"curl -H \"X: @@secret:A@@\"","env":{"T":"secret:C","P":"plain"}}`))
	if strings.Join(got, ",") != "A,C (T)" {
		t.Fatalf("refs = %v, want [A C (T)]", got)
	}
	if got := te.SecretRefs(context.Background(), call(`not-json`)); got != nil {
		t.Fatalf("坏参数 = %v, want nil", got)
	}
	if got := te.SecretRefs(context.Background(), call(`{"command":"echo hi"}`)); len(got) != 0 {
		t.Fatalf("无引用 = %v, want 空", got)
	}
}

// TestJobRunPolicyExposesServerConfig job_run 把服务器侧有效等待上限与自动转后台策略交给代理层。
func TestJobRunPolicyExposesServerConfig(t *testing.T) {
	auto := false
	te := &jobRun{waitLimit: 7 * time.Second, autoBackground: &auto}
	wait, ab := te.JobRunPolicy()
	if wait != 7*time.Second || ab {
		t.Fatalf("policy = (%v, %v), want (7s, false)", wait, ab)
	}
	te = &jobRun{}
	wait, ab = te.JobRunPolicy()
	if wait != defaultJobWait || !ab {
		t.Fatalf("default policy = (%v, %v), want (%v, true)", wait, ab, defaultJobWait)
	}
}

// TestPrepareEnvArgsRemoteSecretResolution 转发前在服务器侧解析密钥引用：命令按远端 shell
// 方言替换、env 的 secret:NAME 换成真值，其它字段与无引用参数保持原样。
func TestPrepareEnvArgsRemoteSecretResolution(t *testing.T) {
	ctx := context.Background()
	te := &jobRun{secrets: fakeSecrets{"K": "sk-1"}}
	raw := json.RawMessage(`{"command":"curl -H \"X: @@secret:K@@\" https://x","env":{"API":"secret:K","PLAIN":"v"},"background":true}`)

	got, err := te.PrepareEnvArgs(ctx, raw, false)
	if err != nil {
		t.Fatalf("PrepareEnvArgs POSIX: %v", err)
	}
	var top struct {
		Command    string            `json:"command"`
		Env        map[string]string `json:"env"`
		Background bool              `json:"background"`
	}
	if err := json.Unmarshal(got, &top); err != nil {
		t.Fatalf("decode rewritten: %v (%s)", err, got)
	}
	if !strings.Contains(top.Command, `"X: sk-1"`) || top.Env["API"] != "sk-1" || top.Env["PLAIN"] != "v" || !top.Background {
		t.Fatalf("rewritten = %+v", top)
	}

	win, err := te.PrepareEnvArgs(ctx, raw, true)
	if err != nil {
		t.Fatalf("PrepareEnvArgs Windows: %v", err)
	}
	var wtop struct {
		Command string            `json:"command"`
		Env     map[string]string `json:"env"`
	}
	if err := json.Unmarshal(win, &wtop); err != nil {
		t.Fatalf("decode rewritten windows: %v (%s)", err, win)
	}
	if !strings.Contains(wtop.Command, "%AQ_1%") || wtop.Env["AQ_1"] != "sk-1" || wtop.Env["API"] != "sk-1" {
		t.Fatalf("windows rewritten = %+v", wtop)
	}

	// 没有引用：原字节不漏，避免让普通调用多一次 JSON 往返。
	plain := json.RawMessage(`{"command":"echo hi","env":{"A":"b"}}`)
	same, err := te.PrepareEnvArgs(ctx, plain, false)
	if err != nil || string(same) != string(plain) {
		t.Fatalf("no-ref args changed: got=%s err=%v want=%s", same, err, plain)
	}

	// 取不到值：整条报错不发出。
	missing := &jobRun{secrets: fakeSecrets{}}
	if _, err := missing.PrepareEnvArgs(ctx, raw, false); err == nil || !strings.Contains(err.Error(), "K") {
		t.Fatalf("missing secret err = %v, want mentions K", err)
	}
}
