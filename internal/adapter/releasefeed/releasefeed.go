package releasefeed

// releasefeed.go 发布源适配器（UPDATE）：GET 一份 JSON 清单，解出一条版本记录。
//
// 清单形状（一个静态文件即可，发布流程生成）：
//
//	{"version":"v1.6.0","published":"2026-12-15T10:00:00Z","notes":"…","url":"…"}
//
// 为什么是「一份清单」而不是「调 API」：静态文件可以放在任何地方——GitHub Releases 的
// 附件、对象存储、内网静态站点，换地址就换源，不必改代码。也因此这里只用 net/http，
// 没有厂商客户端。
//
// 三条边界：只认 200；响应截到 64 KiB（清单是几条字段，超了就是打错了地址）；version 空
// 视为无效响应——一个没有版本号的清单没法比较，静默当成「已是最新」比报错更糟。

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

// maxBody 响应上限：清单只有几条字段，超过这个量级说明地址指错了地方。
const maxBody = 64 << 10

// defaultTimeout 单次取清单的上限。查版本是背景动作，不该等太久。
const defaultTimeout = 5 * time.Second

// Feed 静态 JSON 清单来源。
type Feed struct {
	url string
	hc  *http.Client
}

// New 造一个来源。hc 为 nil 时用带 defaultTimeout 的默认客户端（测试可注入假 server 的
// 客户端或直接换 url）。
func New(url string, hc *http.Client) *Feed {
	if hc == nil {
		hc = &http.Client{Timeout: defaultTimeout}
	}
	return &Feed{url: url, hc: hc}
}

// manifest 清单的线上形状。字段名是发布源的契约，改这里等于改发布流程。
//
// assets 是可选的：只有它齐全的平台才能一键更新，缺了就是「只提示、自己下」。多出来的
// 字段（老客户端不认识的）一律忽略——协议只增不改。
type manifest struct {
	Version   string `json:"version"`
	Published string `json:"published"`
	Notes     string `json:"notes"`
	URL       string `json:"url"`
	Assets    []struct {
		OS     string `json:"os"`
		Arch   string `json:"arch"`
		URL    string `json:"url"`
		SHA256 string `json:"sha256"`
		Size   int64  `json:"size"`
	} `json:"assets"`
}

// Latest 取最新一条记录。非 200、超限、解法失败、版本号为空都报错。
func (f *Feed) Latest(ctx context.Context) (port.Release, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.url, nil)
	if err != nil {
		return port.Release{}, fmt.Errorf("release feed: %w", err)
	}
	// 只取一个小文件：不接受压缩协商，免得解压后再限体积。
	req.Header.Set("Accept", "application/json")
	resp, err := f.hc.Do(req)
	if err != nil {
		return port.Release{}, fmt.Errorf("release feed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return port.Release{}, fmt.Errorf("release feed: unexpected status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return port.Release{}, fmt.Errorf("release feed: %w", err)
	}
	var m manifest
	if err := json.Unmarshal(body, &m); err != nil {
		return port.Release{}, fmt.Errorf("release feed: %w", err)
	}
	rel := port.Release{
		Version: strings.TrimSpace(m.Version),
		Notes:   strings.TrimSpace(m.Notes),
		URL:     strings.TrimSpace(m.URL),
	}
	if rel.Version == "" {
		return port.Release{}, fmt.Errorf("release feed: manifest has no version")
	}
	for _, a := range m.Assets {
		asset := port.Asset{
			OS:     strings.TrimSpace(a.OS),
			Arch:   strings.TrimSpace(a.Arch),
			URL:    strings.TrimSpace(a.URL),
			SHA256: strings.ToLower(strings.TrimSpace(a.SHA256)),
			Size:   a.Size,
		}
		// 缺平台、缺地址、缺哈希的条目直接丢掉：留着只会在下载那一刻才失败。
		if asset.OS == "" || asset.Arch == "" || asset.URL == "" || asset.SHA256 == "" {
			continue
		}
		rel.Assets = append(rel.Assets, asset)
	}
	if m.Published != "" {
		if at, err := time.Parse(time.RFC3339, m.Published); err == nil {
			rel.Published = at
		}
	}
	return rel, nil
}
