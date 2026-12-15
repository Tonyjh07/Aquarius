package upgrade

// upgrade_test.go 四条边界：平台选择、下载校验、暂存不动 exe、换文件可回滚。

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

// serve 起一个只返回 payload 的 server。
func serve(t *testing.T, payload []byte) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func shaOf(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func TestPickPlatform(t *testing.T) {
	rel := port.Release{Version: "v1.7.0", Assets: []port.Asset{
		{OS: "linux", Arch: "amd64", URL: "http://x/l", SHA256: "aa"},
		{OS: "windows", Arch: "amd64", URL: "http://x/w", SHA256: "bb"},
	}}
	a, err := Pick(rel, "windows", "amd64")
	if err != nil || a.URL != "http://x/w" {
		t.Fatalf("pick = %+v, %v", a, err)
	}
	if _, err := Pick(rel, "darwin", "arm64"); err == nil {
		t.Fatal("没有该平台产物时应报错")
	}
	// 缺哈希的条目不参与（清单解析已经滤过，这里再挡一次）。
	rel.Assets = []port.Asset{{OS: "windows", Arch: "amd64", URL: "http://x/w"}}
	if _, err := Pick(rel, "windows", "amd64"); err == nil {
		t.Fatal("缺哈希的产物不应被选中")
	}
}

func TestDownloadVerify(t *testing.T) {
	payload := []byte("binary-content")
	srv := serve(t, payload)
	dir := t.TempDir()
	inst := New(dir)
	asset := port.Asset{OS: "windows", Arch: "amd64", URL: srv.URL, SHA256: shaOf(payload)}

	ready, err := inst.Download(context.Background(), asset, "v1.7.0")
	if err != nil {
		t.Fatalf("download: %v", err)
	}
	got, err := os.ReadFile(ready)
	if err != nil || string(got) != string(payload) {
		t.Fatalf("ready 内容 = %q, %v", got, err)
	}
	if !strings.Contains(filepath.Base(ready), "v1.7.0-windows-amd64") {
		t.Fatalf("暂存文件名 = %q", filepath.Base(ready))
	}
	// 没有 .part 残留。
	if m, _ := filepath.Glob(filepath.Join(dir, "*.part")); len(m) != 0 {
		t.Fatalf("残留 .part: %v", m)
	}
}

func TestDownloadChecksumMismatch(t *testing.T) {
	srv := serve(t, []byte("tampered"))
	dir := t.TempDir()
	_, err := New(dir).Download(context.Background(),
		port.Asset{OS: "windows", Arch: "amd64", URL: srv.URL, SHA256: shaOf([]byte("expected"))}, "v1.7.0")
	if err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("err = %v, want 校验失败", err)
	}
	if m, _ := filepath.Glob(filepath.Join(dir, "*")); len(m) != 0 {
		t.Fatalf("校验失败不应留下文件: %v", m)
	}
}

func TestDownloadNoHash(t *testing.T) {
	dir := t.TempDir()
	if _, err := New(dir).Download(context.Background(), port.Asset{URL: "http://x"}, "v1"); err == nil {
		t.Fatal("缺哈希应直接拒绝（不发请求）")
	}
}

// fakeExe 在临时目录造一个「正在运行的程序文件」。
func fakeExe(t *testing.T, dir, content string) string {
	t.Helper()
	exe := filepath.Join(dir, "aquarius.exe")
	if err := os.WriteFile(exe, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	return exe
}

func TestStageThenApply(t *testing.T) {
	exe := fakeExe(t, t.TempDir(), "old-binary")
	payload := []byte("new-binary")
	ready := filepath.Join(t.TempDir(), "ready")
	if err := os.WriteFile(ready, payload, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Stage(exe, ready, "v1.7.0", shaOf(payload)); err != nil {
		t.Fatalf("stage: %v", err)
	}
	// Stage 不动 exe，只放 .new 与元数据。
	if cur, _ := os.ReadFile(exe); string(cur) != "old-binary" {
		t.Fatalf("Stage 改动了 exe: %q", cur)
	}
	if _, err := os.Stat(exe + newSuffix); err != nil {
		t.Fatalf("缺 .new: %v", err)
	}

	res, err := Apply(exe)
	if err != nil || !res.Applied || res.Version != "v1.7.0" {
		t.Fatalf("apply = %+v, %v", res, err)
	}
	if cur, _ := os.ReadFile(exe); string(cur) != "new-binary" {
		t.Fatalf("exe 内容 = %q, want 新版本", cur)
	}
	for _, suffix := range []string{newSuffix, metaSuffix, oldSuffix} {
		if _, err := os.Stat(exe + suffix); err == nil {
			t.Fatalf("%s 应已清理", suffix)
		}
	}
	// 没有待换文件时再启动一次是 no-op。
	if res, err := Apply(exe); err != nil || res.Applied {
		t.Fatalf("二次 apply = %+v, %v", res, err)
	}
}

func TestApplyTampered(t *testing.T) {
	dir := t.TempDir()
	exe := fakeExe(t, dir, "old-binary")
	// 手工造一份哈希对不上的待换文件。
	if err := os.WriteFile(exe+newSuffix, []byte("tampered"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe+metaSuffix, []byte(`{"version":"v9","sha256":"`+shaOf([]byte("other"))+`"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(exe); err == nil {
		t.Fatal("哈希不对应报错")
	}
	if cur, _ := os.ReadFile(exe); string(cur) != "old-binary" {
		t.Fatalf("exe 被改动了: %q", cur)
	}
	if _, err := os.Stat(exe + newSuffix); err == nil {
		t.Fatal("坏文件应被删掉")
	}
}

func TestApplyWithoutMeta(t *testing.T) {
	dir := t.TempDir()
	exe := fakeExe(t, dir, "old-binary")
	if err := os.WriteFile(exe+newSuffix, []byte("who-knows"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(exe); err == nil {
		t.Fatal("没有元数据应报错")
	}
	if _, err := os.Stat(exe + newSuffix); err == nil {
		t.Fatal("来历不明的 .new 应被删掉")
	}
	if cur, _ := os.ReadFile(exe); string(cur) != "old-binary" {
		t.Fatalf("exe 被改动了: %q", cur)
	}
}
