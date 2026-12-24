package plugintest_test

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/pluginapi"
	"github.com/Tonyjh07/Aquarius/pluginapi/plugintest"
)

func TestHostRecordsAndServices(t *testing.T) {
	h := plugintest.NewHost("demo")
	h.DataDirPath, h.WorkDirPath = "/data/demo", "/work/demo"
	h.SecretsMap = map[string]string{"token": "s3cret"}
	h.ConfirmAnswer = pluginapi.ConfirmAnswer{Allow: true}

	if h.Locale() != "en" || h.DataDir() != "/data/demo" || h.WorkDir() != "/work/demo" {
		t.Fatalf("base fields = %q %q %q", h.Locale(), h.DataDir(), h.WorkDir())
	}

	h.Logger().Log(pluginapi.LogWarn, "trade.failed", "skipped", "id", 7)
	logs := h.Logs()
	if len(logs) != 1 || logs[0].Context != "plugin:demo" || logs[0].Level != pluginapi.LogWarn ||
		logs[0].Event != "trade.failed" || logs[0].Act != "skipped" || len(logs[0].KV) != 2 {
		t.Fatalf("log records = %+v", logs)
	}

	v, err := h.Secrets().Resolve(context.Background(), "token")
	if err != nil || v != "s3cret" {
		t.Fatalf("Resolve = %q, %v", v, err)
	}
	if _, err := h.Secrets().Resolve(context.Background(), "missing"); err == nil {
		t.Fatal("missing secret should fail")
	}

	// In-memory blob store: content-addressed dedupe, Get returns bytes, Stat false when missing.
	ref1, err := h.Blobs().Put(context.Background(), bytes.NewReader([]byte("hello")), "text/plain", "a.txt")
	if err != nil {
		t.Fatal(err)
	}
	ref2, err := h.Blobs().Put(context.Background(), bytes.NewReader([]byte("hello")), "text/plain", "b.txt")
	if err != nil {
		t.Fatal(err)
	}
	if ref1.Hash == "" || ref1.Hash != ref2.Hash || ref1.Size != 5 {
		t.Fatalf("content addressing mismatch: %+v / %+v", ref1, ref2)
	}
	if h.BlobCount() != 1 {
		t.Fatalf("same content should dedupe, got %d entries", h.BlobCount())
	}
	rc, err := h.Blobs().Get(context.Background(), ref1)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(got) != "hello" {
		t.Fatalf("Get = %q", got)
	}
	if ok, err := h.Blobs().Stat(context.Background(), ref1); err != nil || !ok {
		t.Fatalf("Stat = %v, %v", ok, err)
	}
	if ok, _ := h.Blobs().Stat(context.Background(), pluginapi.BlobRef{Hash: "nope"}); ok {
		t.Fatal("missing ref Stat should be false")
	}
	if b, ok := h.BlobBytes(ref1); !ok || string(b) != "hello" {
		t.Fatalf("BlobBytes = %q, %v", b, ok)
	}

	ans, err := h.Confirm(context.Background(), pluginapi.ConfirmRequest{Tool: "t", Op: pluginapi.OpWrite})
	if err != nil || !ans.Allow {
		t.Fatalf("Confirm = %+v, %v", ans, err)
	}
	if len(h.Confirms()) != 1 || h.Confirms()[0].Tool != "t" {
		t.Fatalf("confirm not recorded: %+v", h.Confirms())
	}

	h.Notify("warn", "job done")
	h.PostNotice("info", "legacy note")
	h.PostNoticeContext(plugintest.SessionCtx("s-1"), "info", "context note")
	h.RefreshView("main")
	if got := h.Notifications(); len(got) != 1 || got[0].Level != "warn" || got[0].Text != "job done" {
		t.Fatalf("notification records = %+v", got)
	}
	notices := h.Notices()
	if len(notices) != 2 || notices[0].WithContext || notices[1].Session != "s-1" || !notices[1].WithContext {
		t.Fatalf("notice records = %+v", notices)
	}
	if got := h.Refreshes(); len(got) != 1 || got[0] != "main" {
		t.Fatalf("refresh records = %v", got)
	}

	// Optional extensions must be discoverable.
	var host pluginapi.Host = h
	if _, ok := host.(pluginapi.NoticePoster); !ok {
		t.Fatal("should implement NoticePoster")
	}
	if _, ok := host.(pluginapi.ContextNoticePoster); !ok {
		t.Fatal("should implement ContextNoticePoster")
	}
	if _, ok := host.(pluginapi.ViewRefresher); !ok {
		t.Fatal("should implement ViewRefresher")
	}
}

func TestCheckManifest(t *testing.T) {
	ok := pluginapi.Manifest{
		Name: "demo", API: pluginapi.APIVersion, Version: "1.2.3",
		Provides: []string{"tool", "input", "prompt"},
		Inbound:  []string{"inject", "signal"},
		Depends:  []pluginapi.Dependency{{Name: "base", MinVersion: "1.0.0", Optional: true}},
	}
	if err := plugintest.CheckManifest(ok); err != nil {
		t.Fatalf("valid manifest rejected: %v", err)
	}

	bad := pluginapi.Manifest{
		Name: "a:b", API: 99, Version: "1.2", Provides: []string{"tool", "slider", "tool"},
		Inbound: []string{"bogus"},
		Depends: []pluginapi.Dependency{
			{Name: "a:b", MinVersion: "x.y.z"},
			{Name: "base"}, {Name: "base"},
		},
	}
	err := plugintest.CheckManifest(bad)
	if err == nil {
		t.Fatal("invalid manifest should fail")
	}
	for _, want := range []string{"whitespace", "API=99", "slider", "duplicate", "bogus", "semver"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("report missing %q: %v", want, err)
		}
	}
	self := pluginapi.Manifest{Name: "demo", API: pluginapi.APIVersion, Depends: []pluginapi.Dependency{{Name: "demo"}}}
	if err := plugintest.CheckManifest(self); err == nil || !strings.Contains(err.Error(), "itself") {
		t.Fatalf("self dependency should fail: %v", err)
	}
}

// faceInst 同时实现 Instance 与 ToolProvider 的最小实例。
type faceInst struct{}

func (faceInst) Start() error                   { return nil }
func (faceInst) Shutdown(context.Context) error { return nil }
func (faceInst) Tools(context.Context) []pluginapi.ToolSpec {
	return nil
}
func (faceInst) Execute(context.Context, pluginapi.ToolCall) (pluginapi.ToolResult, error) {
	return pluginapi.ToolResult{}, nil
}

func TestCheckProvides(t *testing.T) {
	m := pluginapi.Manifest{Name: "demo", API: pluginapi.APIVersion, Provides: []string{"tool"}}
	if err := plugintest.CheckProvides(m, faceInst{}); err != nil {
		t.Fatalf("matching instance rejected: %v", err)
	}
	// Declared input but not implemented.
	m2 := pluginapi.Manifest{Name: "demo", API: pluginapi.APIVersion, Provides: []string{"tool", "input"}}
	if err := plugintest.CheckProvides(m2, faceInst{}); err == nil || !strings.Contains(err.Error(), "input") {
		t.Fatalf("missing implementation should fail: %v", err)
	}
	// Implements tool but does not declare it.
	m3 := pluginapi.Manifest{Name: "demo", API: pluginapi.APIVersion}
	if err := plugintest.CheckProvides(m3, faceInst{}); err == nil || !strings.Contains(err.Error(), "tool") {
		t.Fatalf("undeclared face should fail: %v", err)
	}
}

func TestHostSecretStoreIsolatedFromSecretsMap(t *testing.T) {
	h := plugintest.NewHost("demo")
	h.SecretsMap = map[string]string{"kernel_only": "k"}
	ctx := context.Background()
	if _, err := h.Get(ctx, "kernel_only"); err == nil {
		t.Fatal("plugin namespace must not read SecretsMap")
	}
	if err := h.Put(ctx, "token", "v"); err != nil {
		t.Fatalf("Put: %v", err)
	}
	if got, err := h.Get(ctx, "token"); err != nil || got != "v" {
		t.Fatalf("Get = %q, %v", got, err)
	}
	if _, err := h.Secrets().Resolve(ctx, "token"); err == nil {
		t.Fatal("SecretsResolver must not read plugin namespace")
	}
	if err := h.Put(ctx, "empty", ""); err == nil {
		t.Fatal("empty value should fail")
	}
	if err := h.Delete(ctx, "token"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if err := h.Delete(ctx, "token"); err == nil {
		t.Fatal("deleting missing key should fail")
	}
}

func TestCheckFaces(t *testing.T) {
	fs := pluginapi.FaceSet{Instance: faceInst{}, Tool: faceInst{}}
	m := pluginapi.Manifest{Name: "demo", API: pluginapi.APIVersion, Provides: []string{"tool"}}
	if err := plugintest.CheckFaces(m, fs); err != nil {
		t.Fatalf("matching FaceSet rejected: %v", err)
	}
	// Declared face but field is nil.
	m2 := pluginapi.Manifest{Name: "demo", API: pluginapi.APIVersion, Provides: []string{"tool", "input"}}
	if err := plugintest.CheckFaces(m2, fs); err == nil || !strings.Contains(err.Error(), "input") {
		t.Fatalf("nil face field should fail: %v", err)
	}
	// Assigned face without declaring it.
	m3 := pluginapi.Manifest{Name: "demo", API: pluginapi.APIVersion}
	if err := plugintest.CheckFaces(m3, fs); err == nil || !strings.Contains(err.Error(), "tool") {
		t.Fatalf("undeclared face field should fail: %v", err)
	}
}
