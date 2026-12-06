package toolbuiltin

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

// fakeWatches 脚本化观察器端口：记录声明、返回自增 ID。
type fakeWatches struct {
	started  []port.WatchSpec
	starts   int
	list     []port.WatchState
	stopped  []port.WatchID
	startErr error
}

func (f *fakeWatches) Start(_ context.Context, spec port.WatchSpec) (port.WatchState, error) {
	if f.startErr != nil {
		return port.WatchState{}, f.startErr
	}
	f.started = append(f.started, spec)
	f.starts++
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	return port.WatchState{
		ID:        port.WatchID("w" + string(rune('0'+f.starts))),
		Spec:      spec,
		StartedAt: now,
		EndsAt:    now.Add(spec.Deadline),
	}, nil
}

func (f *fakeWatches) List(context.Context) ([]port.WatchState, error) { return f.list, nil }

func (f *fakeWatches) Stop(_ context.Context, id port.WatchID) error {
	f.stopped = append(f.stopped, id)
	return nil
}

// TestWatchStartDefaults 缺省值：30s 间隔、120 次、1h、match、match 判据为变化。
func TestWatchStartDefaults(t *testing.T) {
	w := &fakeWatches{}
	ws := &watchStart{watches: w}
	res, err := ws.Execute(context.Background(), call(`{"kind":"file","target":"/tmp/state"}`))
	if err != nil || !res.OK {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
	spec := w.started[0]
	if spec.Kind != port.WatchFile || spec.Interval != 30*time.Second ||
		spec.MaxChecks != 120 || spec.Deadline != time.Hour || spec.Notify != port.WatchNotifyOnce {
		t.Fatalf("spec = %+v", spec)
	}
	for _, want := range []string{"w1 watching file", "output changes", "report once and stop"} {
		if !strings.Contains(res.Output, want) {
			t.Fatalf("output = %q, want 含 %q", res.Output, want)
		}
	}
}

// TestWatchStartExplicitArgs 显式参数透传，workdir 只对 command 有效。
func TestWatchStartExplicitArgs(t *testing.T) {
	w := &fakeWatches{}
	ws := &watchStart{watches: w}
	args := `{"kind":"command","target":"gh run view","match":"success","notify":"change",
		"interval_sec":15,"max_checks":20,"deadline_sec":600,"workdir":"/repo"}`
	res, err := ws.Execute(context.Background(), call(args))
	if err != nil || !res.OK {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
	spec := w.started[0]
	if spec.Match != "success" || spec.Notify != port.WatchNotifyChange ||
		spec.Interval != 15*time.Second || spec.MaxChecks != 20 || spec.Deadline != 10*time.Minute ||
		spec.WorkDir != "/repo" {
		t.Fatalf("spec = %+v", spec)
	}
	// 非命令类型带 workdir：拒收（避免「设了却没生效」）。
	if _, err := ws.Execute(context.Background(), call(`{"kind":"file","target":"x","workdir":"/repo"}`)); err == nil ||
		!strings.Contains(err.Error(), "only applies to kind=command") {
		t.Fatalf("err = %v", err)
	}
}

// TestWatchStartValidation 参数校验：各字段越界与缺参都明确报错。
func TestWatchStartValidation(t *testing.T) {
	ws := &watchStart{watches: &fakeWatches{}}
	cases := []struct{ name, args, want string }{
		{"kind", `{"kind":"db","target":"x"}`, "kind must be"},
		{"target", `{"kind":"file"}`, "missing target"},
		{"notify", `{"kind":"file","target":"x","notify":"always"}`, "notify must be"},
		{"interval-low", `{"kind":"file","target":"x","interval_sec":1}`, "interval_sec must be"},
		{"interval-high", `{"kind":"file","target":"x","interval_sec":99999}`, "interval_sec must be"},
		{"checks", `{"kind":"file","target":"x","max_checks":-1}`, "max_checks must be"},
		{"checks-high", `{"kind":"file","target":"x","max_checks":999999}`, "max_checks must be"},
		{"deadline", `{"kind":"file","target":"x","deadline_sec":-3}`, "deadline_sec must be"},
	}
	for _, c := range cases {
		if _, err := ws.Execute(context.Background(), call(c.args)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%s: err = %v, want 含 %q", c.name, err, c.want)
		}
	}
	// 端口未装配 / 端口报错都要明确。
	if _, err := (&watchStart{}).Execute(context.Background(), call(`{"kind":"file","target":"x"}`)); err == nil ||
		!strings.Contains(err.Error(), "not available in this build") {
		t.Fatalf("err = %v", err)
	}
	bad := &fakeWatches{startErr: errors.New("watcher: shutting down")}
	if _, err := (&watchStart{watches: bad}).Execute(context.Background(), call(`{"kind":"file","target":"x"}`)); err == nil ||
		!strings.Contains(err.Error(), "watch_start") {
		t.Fatalf("err = %v", err)
	}
}

// TestWatchListAndStop 列表格式、空表提示、ID 前缀解析与缺参。
func TestWatchListAndStop(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	w := &fakeWatches{list: []port.WatchState{{
		ID: "w7", Checks: 3, StartedAt: now, EndsAt: now.Add(time.Hour),
		Spec: port.WatchSpec{Kind: port.WatchHTTP, Target: "https://ci.example/x", Match: "green", Interval: 30 * time.Second},
	}}}
	res, err := (&watchList{watches: w}).Execute(context.Background(), call(`{}`))
	if err != nil || !res.OK {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
	for _, want := range []string{"w7", "http", "https://ci.example/x", "matches /green/", "checks=3"} {
		if !strings.Contains(res.Output, want) {
			t.Fatalf("output = %q, want 含 %q", res.Output, want)
		}
	}
	empty, err := (&watchList{watches: &fakeWatches{}}).Execute(context.Background(), call(`{}`))
	if err != nil || empty.Output != "no observations running" {
		t.Fatalf("空表 = %q, err = %v", empty.Output, err)
	}

	stop := &watchStop{watches: w}
	res, err = stop.Execute(context.Background(), call(`{"id":"w7"}`))
	if err != nil || !res.OK || len(w.stopped) != 1 || w.stopped[0] != "w7" {
		t.Fatalf("stop res = %+v, stopped = %v, err = %v", res, w.stopped, err)
	}
	if _, err := stop.Execute(context.Background(), call(`{"id":"w99"}`)); err == nil ||
		!strings.Contains(err.Error(), "no watch") {
		t.Fatalf("err = %v", err)
	}
	if _, err := stop.Execute(context.Background(), call(`{}`)); err == nil {
		t.Fatal("缺 id 应报错")
	}
}

// TestWatchStartKeepsSecretPlaceholder 引用在探针层才展开（SEC-5）。
//
// watch_start 原样把命令行交给观察器，所以 WatchSpec、watch_list 与命中报告
// 看到的都是占位符；真值只在取样那一刻进子进程。
func TestWatchStartKeepsSecretPlaceholder(t *testing.T) {
	const line = `curl -H "Authorization: Bearer @@secret:CI_TOKEN@@" https://ci.example`
	w := &fakeWatches{}
	ws := &watchStart{watches: w}
	args := `{"kind":"command","target":"curl -H \"Authorization: Bearer @@secret:CI_TOKEN@@\" https://ci.example"}`
	if _, err := ws.Execute(context.Background(), call(args)); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if w.started[0].Target != line {
		t.Fatalf("Target = %q, want 原样占位符", w.started[0].Target)
	}
	w.list = []port.WatchState{{
		ID: "w1", Spec: w.started[0], StartedAt: time.Now(), EndsAt: time.Now().Add(time.Hour),
	}}
	res, err := (&watchList{watches: w}).Execute(context.Background(), call(`{}`))
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if !strings.Contains(res.Output, "@@secret:CI_TOKEN@@") {
		t.Fatalf("watch_list 里没有占位符：%q", res.Output)
	}
}

// TestWatchStartDescriptionMentionsSecrets 模型要知道命令行能写引用——描述里不写，
// 这个能力等于没有。
func TestWatchStartDescriptionMentionsSecrets(t *testing.T) {
	d := (&watchStart{}).Spec().Description
	for _, want := range []string{"@@secret:NAME@@", "every probe"} {
		if !strings.Contains(d, want) {
			t.Fatalf("描述缺 %q：\n%s", want, d)
		}
	}
}

// TestWatchDescribeNamesSecrets 确认摘要念出看什么与引用名；非命令类型不念密钥。
func TestWatchDescribeNamesSecrets(t *testing.T) {
	got := watchDescribe(json.RawMessage(
		`{"kind":"command","target":"curl -H \"X: @@secret:K@@\" https://ci.example"}`))
	for _, want := range []string{"command", "ci.example", "K"} {
		if !strings.Contains(got, want) {
			t.Fatalf("摘要 = %q, want 含 %q", got, want)
		}
	}
	// 文件观察里的 @@ 是普通文本，不念成密钥。
	file := watchDescribe(json.RawMessage(`{"kind":"file","target":"/tmp/@@secret:K@@"}`))
	if strings.Contains(file, "inject") {
		t.Fatalf("文件观察不该说注入密钥：%q", file)
	}
	if watchDescribe(json.RawMessage(`not-json`)) != "" {
		t.Fatal("坏参数应交给默认提示")
	}
}

// TestWatchSecretRefs 权限层申报引用（SEC-6）：只有 kind=command 会带引用。
func TestWatchSecretRefs(t *testing.T) {
	ws := &watchStart{}
	got := ws.SecretRefs(context.Background(),
		call(`{"kind":"command","target":"curl -H \"X: @@secret:K@@\" https://x"}`))
	if strings.Join(got, ",") != "K" {
		t.Fatalf("refs = %v, want [K]", got)
	}
	for _, args := range []string{
		`{"kind":"file","target":"/tmp/@@secret:K@@"}`,
		`{"kind":"http","target":"https://x/@@secret:K@@"}`,
		`{"kind":"command","target":"curl https://x"}`,
		`not-json`,
	} {
		if got := ws.SecretRefs(context.Background(), call(args)); len(got) != 0 {
			t.Fatalf("%s: refs = %v, want 空", args, got)
		}
	}
}

// TestWatchToolsNotAvailable 端口未装配时三个工具都明确报因（不 panic）。
func TestWatchToolsNotAvailable(t *testing.T) {
	ctx := context.Background()
	if _, err := (&watchList{}).Execute(ctx, call(`{}`)); err == nil ||
		!strings.Contains(err.Error(), "not available in this build") {
		t.Fatalf("list err = %v", err)
	}
	if _, err := (&watchStop{}).Execute(ctx, call(`{"id":"w1"}`)); err == nil ||
		!strings.Contains(err.Error(), "not available in this build") {
		t.Fatalf("stop err = %v", err)
	}
}
