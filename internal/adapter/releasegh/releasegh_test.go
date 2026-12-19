package releasegh

// releasegh_test.go 只测两件事：仓库地址的形状，和一份 API 响应怎么翻成端口类型。
// 都走 httptest，不出网。

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/common/releaseasset"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

const goodSHA = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// TestParseRepo 只认 GitHub 的两段式地址，容忍尾部斜杠与 `.git`。
func TestParseRepo(t *testing.T) {
	ok := []string{
		"https://github.com/Tonyjh07/Aquarius",
		"https://github.com/Tonyjh07/Aquarius/",
		"https://github.com/Tonyjh07/Aquarius.git",
		" https://GitHub.com/Tonyjh07/Aquarius ",
	}
	for _, s := range ok {
		owner, repo, err := ParseRepo(s)
		if err != nil || owner != "Tonyjh07" || repo != "Aquarius" {
			t.Errorf("ParseRepo(%q) = (%q, %q, %v)", s, owner, repo, err)
		}
	}
	bad := []string{
		"", "http://github.com/o/r", "https://gitlab.com/o/r",
		"https://github.com/o", "https://github.com/o/r/tree/main",
	}
	for _, s := range bad {
		if _, _, err := ParseRepo(s); err == nil {
			t.Errorf("ParseRepo(%q) 应当报错", s)
		}
	}
}

// TestLatestParsesAssets 一次响应里能拿到版本、说明与各平台产物；缺哈希、名字不守约定、
// 版本号与 tag 对不上的附件都被丢掉。
func TestLatestParsesAssets(t *testing.T) {
	body := map[string]any{
		"tag_name":     "v1.6.0",
		"body":         "notes",
		"html_url":     "https://github.com/o/r/releases/tag/v1.6.0",
		"published_at": "2026-12-15T10:00:00Z",
		"assets": []map[string]any{
			{"name": "Aquarius-v1.6.0-windows-amd64.zip", "browser_download_url": "https://x/a.zip", "size": 100, "digest": "sha256:" + goodSHA},
			{"name": "Aquarius-v1.6.0-windows-amd64.exe", "browser_download_url": "https://x/a.exe", "size": 200, "digest": "sha256:" + goodSHA},
			{"name": "Aquarius-server-v1.6.0-linux-amd64.zip", "browser_download_url": "https://x/b.zip", "size": 300, "digest": "sha256:" + goodSHA},
			// 以下是该被丢掉的
			{"name": "Aquarius-v1.6.0-darwin-arm64.zip", "browser_download_url": "https://x/c.zip", "size": 400},
			{"name": "Aquarius-v1.5.0-windows-amd64.zip", "browser_download_url": "https://x/d.zip", "digest": "sha256:" + goodSHA},
			{"name": "notes.txt", "browser_download_url": "https://x/e.txt", "digest": "sha256:" + goodSHA},
		},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("User-Agent"); got == "" {
			t.Error("User-Agent 不能为空（GitHub 会回 403）")
		}
		if want := "/repos/o/r/releases/latest"; r.URL.Path != want {
			t.Errorf("请求路径 = %q, want %q", r.URL.Path, want)
		}
		_ = json.NewEncoder(w).Encode(body)
	}))
	defer srv.Close()

	src, err := New("https://github.com/o/r", nil)
	if err != nil {
		t.Fatal(err)
	}
	// 测试里换掉出口：httptest 是 http，而 Latest 拼的是写死的 api.github.com。
	src.hc = &rewriteClient{base: srv.URL, c: srv.Client()}

	rel, err := src.Latest(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if rel.Version != "v1.6.0" || rel.Notes != "notes" || rel.URL == "" {
		t.Fatalf("版本/说明/链接 = %q / %q / %q", rel.Version, rel.Notes, rel.URL)
	}
	if !rel.Published.Equal(time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("发布时间 = %v", rel.Published)
	}
	if len(rel.Assets) != 3 {
		t.Fatalf("产物数 = %d, want 3（%+v）", len(rel.Assets), rel.Assets)
	}
	want := []struct{ role, osName, arch string }{{"", "windows", "amd64"}, {"", "windows", "amd64"}, {"server", "linux", "amd64"}}
	for i, w := range want {
		a := rel.Assets[i]
		if a.Role != w.role || a.OS != w.osName || a.Arch != w.arch {
			t.Errorf("产物 %d = %+v, want %+v", i, a, w)
		}
		if a.SHA256 != goodSHA {
			t.Errorf("产物 %d 哈希 = %q", i, a.SHA256)
		}
	}
}

// TestLatestRejectsBadStatus 非 200 一律报错（调用方把它当「这次没查到」）。
func TestLatestRejectsBadStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	src := &Source{owner: "o", repo: "r", hc: &rewriteClient{base: srv.URL, c: srv.Client()}}
	if _, err := src.Latest(context.Background()); err == nil {
		t.Fatal("404 应当报错")
	}
}

// TestDigestSHA 只接受 `sha256:` 前缀加 64 位十六进制。
func TestDigestSHA(t *testing.T) {
	if got := digestSHA("sha256:" + goodSHA); got != goodSHA {
		t.Fatalf("digestSHA = %q", got)
	}
	if got := digestSHA("SHA256:" + goodSHA); got != goodSHA {
		t.Fatalf("大写前缀应接受：%q", got)
	}
	for _, s := range []string{"", "sha512:" + goodSHA, "sha256:abc", goodSHA} {
		if got := digestSHA(s); got != "" {
			t.Errorf("digestSHA(%q) = %q, want 空", s, got)
		}
	}
}

// TestSplitNameShared 命名解析在两处消费（本包与更新器）都指向同一份实现。
func TestSplitNameShared(t *testing.T) {
	n, ok := releaseasset.Split("Aquarius-server-v1.6.0-linux-amd64.zip")
	if !ok || n.Role != "server" || n.OS != "linux" || n.Arch != "amd64" || !n.Packed {
		t.Fatalf("Split = %+v, %v", n, ok)
	}
}

// rewriteClient 把 api.github.com 的请求改写到 httptest 上（Latest 里地址是写死的）。
type rewriteClient struct {
	base string
	c    *http.Client
}

func (r *rewriteClient) Do(req *http.Request) (*http.Response, error) {
	u := r.base + req.URL.Path
	clone, err := http.NewRequestWithContext(req.Context(), req.Method, u, req.Body)
	if err != nil {
		return nil, err
	}
	clone.Header = req.Header
	return r.c.Do(clone)
}

// assertPort 确认 releasegh 产出的是端口类型（编译期契约）。
var _ port.ReleaseSource = (*Source)(nil)
