package jobproc

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/domain/secretref"
	"github.com/Tonyjh07/Aquarius/internal/port"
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

// TestResolveSpecArgv 参数数组里的引用换成真值，原 spec 不动。
func TestResolveSpecArgv(t *testing.T) {
	m := &Manager{secrets: fakeSecrets{"K": "a b;c"}}
	spec := port.JobSpec{Command: "curl", Args: []string{"-H", "X: @@secret:K@@", "url"}}
	got, err := m.resolveSpec(context.Background(), spec)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	// argv 不过 shell：值里的空格与分号原样放，不加引号。
	if got.Args[1] != "X: a b;c" {
		t.Fatalf("Args[1] = %q, want 原样放入真值", got.Args[1])
	}
	if got.Args[0] != "-H" || got.Args[2] != "url" {
		t.Fatalf("其它参数被改：%v", got.Args)
	}
	if spec.Args[1] != "X: @@secret:K@@" {
		t.Fatalf("原 spec 被改了：%v", spec.Args)
	}
	if got.Args[0] == spec.Args[0] && len(spec.Args) > 1 && got.Args[1] == spec.Args[1] {
		t.Fatal("副本站用了原 spec 的底层数组会带改原值")
	}
}

// TestResolveSpecEnv env 里的 secret:NAME 取库值，普通值原样。
func TestResolveSpecEnv(t *testing.T) {
	m := &Manager{secrets: fakeSecrets{"K": "sk-1"}}
	spec := port.JobSpec{Command: "x", Env: map[string]string{"TOKEN": "secret:K", "PLAIN": "hello"}}
	got, err := m.resolveSpec(context.Background(), spec)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if got.Env["TOKEN"] != "sk-1" || got.Env["PLAIN"] != "hello" {
		t.Fatalf("Env = %v", got.Env)
	}
	if spec.Env["TOKEN"] != "secret:K" {
		t.Fatalf("原 spec 被改了：%v", spec.Env)
	}
	if got.Command != "x" {
		t.Fatalf("Command 被改：%q", got.Command)
	}
}

// TestResolveSpecNoRefs 没有引用时逐字节透传，不碰库（nil 库也不报错）。
func TestResolveSpecNoRefs(t *testing.T) {
	m := &Manager{}
	spec := port.JobSpec{Command: "echo", Args: []string{"@@secret"}, Env: map[string]string{"A": "1"}}
	got, err := m.resolveSpec(context.Background(), spec)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if got.Command != "echo" || got.Args[0] != "@@secret" || got.Env["A"] != "1" {
		t.Fatalf("透传被改：%+v", got)
	}
}

// TestResolveSpecErrors 用不了的引用整条报错、点名到具体密钥或变量。
func TestResolveSpecErrors(t *testing.T) {
	cases := []struct {
		name   string
		m      *Manager
		spec   port.JobSpec
		want   string
		notRef bool // 该条不是引用错误（env 名字非法），不该被说成引用用不了
	}{
		{"取不到", &Manager{secrets: fakeSecrets{}},
			port.JobSpec{Command: "curl", Args: []string{"@@secret:NOPE@@"}}, "NOPE", false},
		{"没装库", &Manager{},
			port.JobSpec{Command: "curl", Args: []string{"@@secret:K@@"}}, "not usable", false},
		{"值含换行", &Manager{secrets: fakeSecrets{"K": "a\nb"}},
			port.JobSpec{Command: "curl", Args: []string{"@@secret:K@@"}}, "line break", false},
		{"env 名非法字符", &Manager{secrets: fakeSecrets{"K": "v"}},
			port.JobSpec{Command: "x", Env: map[string]string{"A-B": "v"}}, "environment variable name", true},
		{"env 引空名", &Manager{secrets: fakeSecrets{"K": "v"}},
			port.JobSpec{Command: "x", Env: map[string]string{"T": "secret:"}}, "empty", false},
		{"env 没装库", &Manager{},
			port.JobSpec{Command: "x", Env: map[string]string{"T": "secret:K"}}, "not usable", false},
		{"env 取不到", &Manager{secrets: fakeSecrets{}},
			port.JobSpec{Command: "x", Env: map[string]string{"T": "secret:NOPE"}}, "NOPE", false},
	}
	for _, c := range cases {
		_, err := c.m.resolveSpec(context.Background(), c.spec)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%s: err = %v, want 含 %q", c.name, err, c.want)
		}
		var re *secretref.Error
		if c.notRef && errors.As(err, &re) {
			t.Fatalf("%s: 名字不合法不该被说成引用错误：%v", c.name, err)
		}
	}
}

// TestStartKeepsPlaceholders 任务记录、日志头与台账都只见占位符。
//
// 这条是 SEC-4 的验收点：替换下移到启动路径后，落盘的三处（Job.Spec / 日志头 /
// ledger.json）都还是名字，真值只出现在子进程的 argv 里。
func TestStartKeepsPlaceholders(t *testing.T) {
	dir := t.TempDir()
	m, err := New(dir, Options{Secrets: fakeSecrets{"K": "sk-1"}})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	defer m.Close()
	// fail 模式不看参数，真值不会出现在它自己的输出里。
	spec := helperSpec(t, t.TempDir(), "fail", "x", "@@secret:K@@")
	job, err := m.Start(context.Background(), spec)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	awaitReaper(t, m, job.ID)

	got := job.Spec.Args[len(job.Spec.Args)-1]
	if got != "@@secret:K@@" {
		t.Fatalf("Job.Spec 里的参数 = %q, want 占位符", got)
	}
	log, err := os.ReadFile(filepath.Join(dir, string(job.ID)+".log"))
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	if !strings.Contains(string(log), "@@secret:K@@") {
		t.Fatalf("日志头没有占位符：%q", string(log))
	}
	if strings.Contains(string(log), "sk-1") {
		t.Fatalf("日志里出现了真值：%q", string(log))
	}
	ledger, err := os.ReadFile(filepath.Join(dir, ledgerName))
	if err != nil {
		t.Fatalf("read ledger: %v", err)
	}
	if strings.Contains(string(ledger), "sk-1") {
		t.Fatalf("台账里出现了真值：%s", ledger)
	}
	if !strings.Contains(string(ledger), "@@secret:K@@") {
		t.Fatalf("台账里没有占位符：%s", ledger)
	}
}

// TestStartMissingSecretNoLog 取不到值时连日志文件都不该留下（半截启动不留痕）。
func TestStartMissingSecretNoLog(t *testing.T) {
	dir := t.TempDir()
	m, err := New(dir, Options{Secrets: fakeSecrets{}})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	defer m.Close()
	spec := helperSpec(t, t.TempDir(), "fail", "@@secret:NOPE@@")
	if _, err := m.Start(context.Background(), spec); err == nil {
		t.Fatal("want 报错")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("失败后留下文件：%v", entries)
	}
}

// TestStartSubstitutesValue 统一 Start 路径也走同一份解析：子进程拿到的是真值。
func TestStartSubstitutesValue(t *testing.T) {
	m, err := New(t.TempDir(), Options{Secrets: fakeSecrets{"K": "sk-1"}})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	defer m.Close()
	job, err := m.Start(context.Background(), helperSpec(t, t.TempDir(), "echo", "got", "@@secret:K@@"))
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if _, err := m.Wait(context.Background(), job.ID); err != nil {
		t.Fatalf("wait: %v", err)
	}
	logs, err := m.Logs(context.Background(), job.ID, 0)
	if err != nil {
		t.Fatalf("logs: %v", err)
	}
	if !strings.Contains(logs, "got sk-1") {
		t.Fatalf("输出 = %q, want 真值", logs)
	}
}
