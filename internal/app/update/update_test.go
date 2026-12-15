package update

// update_test.go 三条不变量：比较不误报、缓存省流量、开发构建不联网。

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

// fakeSource 记下被调了几次，按设定返回。
type fakeSource struct {
	rel   port.Release
	err   error
	calls atomic.Int32
}

func (f *fakeSource) Latest(context.Context) (port.Release, error) {
	f.calls.Add(1)
	return f.rel, f.err
}

func TestIsNewer(t *testing.T) {
	cases := []struct {
		current, latest string
		want            bool
	}{
		{"v1.6.0", "v1.6.1", true},
		{"v1.6.0", "v1.7.0", true},
		{"v1.6.0", "v2.0.0", true},
		{"v1.6.1", "v1.6.0", false},
		{"v1.6.0", "v1.6.0", false},
		{"1.6", "1.6.1", true},
		{"v1.6.0", "v1.6.0-rc.1", false},
		{"v1.6.0-rc.1", "v1.6.0", true},
		{"v1.6.0-rc.1", "v1.6.0-rc.2", true},
		{"v1.6.0", "v1.6.0+build.7", false},
		{"dev", "v1.6.0", false},
		{"", "v1.6.0", false},
		{"v1.6.0", "nightly", false},
		{"v1.6.0", "", false},
	}
	for _, c := range cases {
		if got := IsNewer(c.current, c.latest); got != c.want {
			t.Errorf("IsNewer(%q, %q) = %v, want %v", c.current, c.latest, got, c.want)
		}
	}
}

func TestCheckDevSkipsNetwork(t *testing.T) {
	src := &fakeSource{rel: port.Release{Version: "v9.9.9"}}
	c := New(src, "")
	st, err := c.Check(context.Background(), "dev", false)
	if err != nil {
		t.Fatalf("dev 构建不该报错: %v", err)
	}
	if !st.Dev || st.Available {
		t.Fatalf("状态 = %+v, want Dev 且不提示", st)
	}
	if n := src.calls.Load(); n != 0 {
		t.Fatalf("dev 构建发了 %d 次请求", n)
	}
}

func TestCheckCachesAndForces(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "update.json")
	src := &fakeSource{rel: port.Release{Version: "v1.7.0", Notes: "n", URL: "u"}}
	c := New(src, path)
	ctx := context.Background()

	st, err := c.Check(ctx, "v1.6.0", false)
	if err != nil || !st.Available || st.Latest != "v1.7.0" {
		t.Fatalf("首次检查 = %+v, %v", st, err)
	}
	// 第二次（未过期、未强制）走缓存：不再请求。
	if _, err := c.Check(ctx, "v1.6.0", false); err != nil {
		t.Fatalf("缓存命中报错: %v", err)
	}
	if n := src.calls.Load(); n != 1 {
		t.Fatalf("请求次数 = %d, want 1", n)
	}
	// 强制检查必联网。
	if _, err := c.Check(ctx, "v1.6.0", true); err != nil {
		t.Fatalf("强制检查报错: %v", err)
	}
	if n := src.calls.Load(); n != 2 {
		t.Fatalf("强制检查后请求次数 = %d, want 2", n)
	}
	// 换了构建（版本号变了）等于换了结论：缓存作废，重新查。
	if _, err := c.Check(ctx, "v1.7.0", false); err != nil {
		t.Fatalf("换版本时报错: %v", err)
	}
	if n := src.calls.Load(); n != 3 {
		t.Fatalf("换版本后请求次数 = %d, want 3", n)
	}
}

func TestCheckExpires(t *testing.T) {
	src := &fakeSource{rel: port.Release{Version: "v1.7.0"}}
	c := New(src, filepath.Join(t.TempDir(), "update.json"))
	now := time.Now()
	c.now = func() time.Time { return now }
	ctx := context.Background()
	if _, err := c.Check(ctx, "v1.6.0", false); err != nil {
		t.Fatalf("首次: %v", err)
	}
	now = now.Add(TTL + time.Minute)
	if _, err := c.Check(ctx, "v1.6.0", false); err != nil {
		t.Fatalf("过期后: %v", err)
	}
	if n := src.calls.Load(); n != 2 {
		t.Fatalf("过期后应重新请求，实际 %d 次", n)
	}
}

func TestCheckFailureKeepsLastResult(t *testing.T) {
	src := &fakeSource{rel: port.Release{Version: "v1.7.0"}}
	c := New(src, filepath.Join(t.TempDir(), "update.json"))
	ctx := context.Background()
	if _, err := c.Check(ctx, "v1.6.0", false); err != nil {
		t.Fatalf("首次: %v", err)
	}
	src.err = errors.New("boom")
	st, err := c.Check(ctx, "v1.6.0", true)
	if err == nil {
		t.Fatal("失败时应报错")
	}
	if st.Latest != "v1.7.0" || !st.Available {
		t.Fatalf("失败后丢了上次结果: %+v", st)
	}
}

func TestCheckNilSource(t *testing.T) {
	c := New(nil, "")
	if _, err := c.Check(context.Background(), "v1.6.0", false); err == nil {
		t.Fatal("没有来源时应报错")
	}
}

func TestCacheIgnoresGarbage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "update.json")
	if err := os.WriteFile(path, []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	src := &fakeSource{rel: port.Release{Version: "v1.7.0"}}
	c := New(src, path)
	if _, err := c.Check(context.Background(), "v1.6.0", false); err != nil {
		t.Fatalf("坏缓存应被忽略而不是报错: %v", err)
	}
	if n := src.calls.Load(); n != 1 {
		t.Fatalf("坏缓存后应联网，实际 %d 次", n)
	}
}
