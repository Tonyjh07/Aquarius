package boot

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/app/task"
)

func TestTasksMaxConcurrentConfig(t *testing.T) {
	parse := func(raw string) (*fileConfig, error) {
		dir := t.TempDir()
		path := filepath.Join(dir, "config.json")
		if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		return loadConfig(path)
	}
	cfg, err := parse(`{"tasks":{"notify":true,"auto_background":true}}`)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.tasksMaxConcurrent() != task.DefaultMaxConcurrent {
		t.Fatalf("default concurrent = %d", cfg.tasksMaxConcurrent())
	}
	if err := cfg.normalizeTasks(); err != nil {
		t.Fatalf("normalizeTasks: %v", err)
	}
	cfg, err = parse(`{"tasks":{"max_concurrent":4}}`)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.normalizeTasks(); err != nil || cfg.tasksMaxConcurrent() != 4 {
		t.Fatalf("max_concurrent=4: err=%v get=%d", err, cfg.tasksMaxConcurrent())
	}
	for _, bad := range []string{`{"tasks":{"max_concurrent":0}}`, `{"tasks":{"max_concurrent":-1}}`} {
		cfg, err = parse(bad)
		if err != nil {
			t.Fatal(err)
		}
		if err := cfg.normalizeTasks(); err == nil {
			t.Fatalf("expected error for %s", bad)
		}
	}
}

func TestTaskModelExists(t *testing.T) {
	cfg := &fileConfig{}
	cfg.Model.Providers = []providerConfig{
		{Name: "p1", Models: []modelEntry{{Name: "m1"}, {Name: "m2"}}},
		{Name: "p2", Models: []modelEntry{{Name: "m1"}}},
	}
	w := &wiring{cfg: cfg}
	for _, ok := range []string{"m1", "m2", "p1/m1", "p2/m1", "p1/m2"} {
		if err := w.taskModelExists(ok); err != nil {
			t.Fatalf("model %q should exist: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "nope", "p2/m2", "p3/m1"} {
		if err := w.taskModelExists(bad); err == nil {
			t.Fatalf("model %q should be rejected", bad)
		}
	}
}

func TestTaskResolveScript(t *testing.T) {
	profile := t.TempDir()
	scripts := filepath.Join(profile, "scripts")
	if err := os.MkdirAll(scripts, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(scripts, "demo.aqs")
	if err := os.WriteFile(path, []byte("echo hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	w := &wiring{profileDir: profile}
	got, err := w.taskResolveScript("demo")
	if err != nil {
		t.Fatalf("resolve demo: %v", err)
	}
	if want, _ := filepath.Abs(path); got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	if _, err := w.taskResolveScript("demo.aqs"); err != nil {
		t.Fatalf("resolve with suffix: %v", err)
	}
	if got, err := w.taskResolveScript(path); err != nil || got != path {
		t.Fatalf("resolve absolute: %q, %v", got, err)
	}
	if _, err := w.taskResolveScript("missing"); err == nil {
		t.Fatal("missing script should fail")
	}
	if _, err := w.taskResolveScript("  "); err == nil {
		t.Fatal("empty script should fail")
	}
}

func TestTaskAdminProxy(t *testing.T) {
	w := &wiring{}
	proxy := taskAdminProxy{w: w}
	if _, err := proxy.Exec(context.Background(), []string{"list"}); err == nil {
		t.Fatal("proxy without service should report not started")
	}
	if _, err := (taskAdminProxy{}).Exec(context.Background(), []string{"list"}); err == nil {
		t.Fatal("nil wiring should report not started")
	}

	dir := t.TempDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	raw := "---\naqt: 1\ntz: UTC\naction: prompt\ntriggers:\n  - schedule: daily 09:00\n---\nhello\n"
	if err := os.WriteFile(filepath.Join(dir, "demo.aqt"), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	svc := task.NewService(task.Options{Dir: dir, Profile: "test"})
	svc.Start(context.Background())
	defer svc.Stop()
	w.taskSvc = svc
	out, err := proxy.Exec(context.Background(), []string{"list"})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if !strings.Contains(out, "demo") {
		t.Fatalf("list output = %q", out)
	}
	check, err := proxy.Exec(context.Background(), []string{"check"})
	if err != nil || !strings.Contains(check, "demo") {
		t.Fatalf("check = %q, %v", check, err)
	}
}
