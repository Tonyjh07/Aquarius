package releasegh

// releasegh.go 版本来源：直接读 GitHub 的 releases API（UPDATE，1.6）。
//
// 一份 GET 就够：
//
//	GET https://api.github.com/repos/<owner>/<repo>/releases/latest
//
// 里面同时有三件事——`tag_name` 是最新版本号，`assets[]` 是各平台的产物，每个附件的
// `digest` 就是它的 sha256。发布侧因此不需要再造一份清单文件：附件命名守约定
// （`Aquarius[-<role>]-v<ver>-<os>-<arch>[.zip|.exe]`，见 docs/releases/README.md），
// 其余信息 API 都给。
//
// 三条边界：
//   - **只认 200**：404 是「还没有发布」还是「仓库写错」分不清，一律当这次没查到；
//   - **截断响应**：`assets[]` 的说明可能很长，整份响应按 512 KiB 截断；
//   - **缺 digest 的附件直接丢**：没有可校对的哈希，就不该被一键更新挑中。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/common/releaseasset"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

const (
	// maxBody 单次响应上限。一份 releases 响应通常几十 KiB。
	maxBody = 512 << 10
	// timeout 单次请求的总时限。
	timeout = 15 * time.Second
)

// ErrBadRepo 仓库地址不是 `https://github.com/<owner>/<repo>` 的形状。
var ErrBadRepo = errors.New("releasegh: repository must be https://github.com/<owner>/<repo>")

// doer 一次 HTTP 往返。抽成接口只为让测试能换掉基地址（`Latest` 里地址是拼好的）。
type doer interface {
	Do(req *http.Request) (*http.Response, error)
}

// Source 读 GitHub 的 releases API。
type Source struct {
	owner string
	repo  string
	hc    doer
	// token 可选：私有仓库或撞上未认证限额时才有用。空 = 匿名。
	token string
}

// New 用仓库地址造一份来源。接受尾部 `/` 与 `.git`，不接受别的托管站。
func New(repoURL string, hc *http.Client) (*Source, error) {
	owner, repo, err := ParseRepo(repoURL)
	if err != nil {
		return nil, err
	}
	if hc == nil {
		hc = &http.Client{Timeout: timeout}
	}
	return &Source{owner: owner, repo: repo, hc: hc}, nil
}

// SetToken 设访问令牌（空 = 匿名）。
func (s *Source) SetToken(t string) { s.token = strings.TrimSpace(t) }

// ParseRepo 把 `https://github.com/<owner>/<repo>` 切成两段。
//
// 单独抽出来是为了让装配根能在启动时就把「地址写错了」报出来，而不是等到第一次检查。
func ParseRepo(raw string) (owner, repo string, err error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", "", ErrBadRepo
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || !strings.EqualFold(u.Host, "github.com") {
		return "", "", ErrBadRepo
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) != 2 {
		return "", "", ErrBadRepo
	}
	owner = strings.TrimSpace(parts[0])
	repo = strings.TrimSuffix(strings.TrimSpace(parts[1]), ".git")
	if owner == "" || repo == "" {
		return "", "", ErrBadRepo
	}
	return owner, repo, nil
}

// Latest 取最新一条发布。
func (s *Source) Latest(ctx context.Context) (port.Release, error) {
	u := fmt.Sprintf("https://api.github.com/repos/%s/%s/releases/latest", s.owner, s.repo)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return port.Release{}, fmt.Errorf("releasegh: %w", err)
	}
	if s.token != "" {
		req.Header.Set("Authorization", "Bearer "+s.token)
	}
	return s.do(req)
}

// do 发请求并解析。抽出来便于用假 client 测（httptest 走的是同一条路）。
func (s *Source) do(req *http.Request) (port.Release, error) {
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	// GitHub 对没有 User-Agent 的请求直接回 403。
	req.Header.Set("User-Agent", "Aquarius-update")
	resp, err := s.hc.Do(req)
	if err != nil {
		return port.Release{}, fmt.Errorf("releasegh: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return port.Release{}, fmt.Errorf("releasegh: unexpected status %d", resp.StatusCode)
	}
	var body payload
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(&body); err != nil {
		return port.Release{}, fmt.Errorf("releasegh: %w", err)
	}
	return body.toRelease()
}

// payload 只声明用得上的字段：多出来的字段不进内存，也不跟上游一起变。
type payload struct {
	TagName     string    `json:"tag_name"`
	Body        string    `json:"body"`
	HTMLURL     string    `json:"html_url"`
	PublishedAt time.Time `json:"published_at"`
	Assets      []asset   `json:"assets"`
}

type asset struct {
	Name string `json:"name"`
	URL  string `json:"browser_download_url"`
	Size int64  `json:"size"`
	// Digest 形如 `sha256:ab12…`；老附件可能为空。
	Digest string `json:"digest"`
}

// toRelease 把 API 响应翻成端口类型。
//
// 版本号取 `tag_name`；文件名里的版本号必须与它一致（不一致说明上传时配错了产物，
// 这种附件不参与一键更新）。
func (p payload) toRelease() (port.Release, error) {
	version := strings.TrimSpace(p.TagName)
	if version == "" {
		return port.Release{}, errors.New("releasegh: release has no tag")
	}
	out := port.Release{
		Version:   version,
		Notes:     p.Body,
		URL:       p.HTMLURL,
		Published: p.PublishedAt,
	}
	for _, a := range p.Assets {
		parseAsset(a, version, &out)
	}
	return out, nil
}

// parseAsset 解析一条附件；不认识的、缺哈希的、版本对不上的都不进结果。
func parseAsset(a asset, version string, out *port.Release) {
	sha := digestSHA(a.Digest)
	if sha == "" || a.URL == "" {
		return
	}
	n, ok := releaseasset.Split(a.Name)
	if !ok || !sameVersion(n.Version, version) {
		return
	}
	out.Assets = append(out.Assets, port.Asset{
		Name:   a.Name,
		Role:   n.Role,
		OS:     n.OS,
		Arch:   n.Arch,
		URL:    a.URL,
		SHA256: sha,
		Size:   a.Size,
	})
}

// digestSHA 剥掉 `sha256:` 前缀并转小写；别的算法（`sha512:`）与空值都当没有。
func digestSHA(d string) string {
	s := strings.TrimSpace(d)
	lower := strings.ToLower(s)
	rest, ok := strings.CutPrefix(lower, "sha256:")
	if !ok {
		return ""
	}
	rest = strings.TrimSpace(rest)
	if len(rest) != 64 {
		return ""
	}
	return rest
}

// sameVersion 比较文件名里的版本与 tag（允许 `v` 前缀与大小写差异）。
func sameVersion(a, b string) bool {
	norm := func(s string) string {
		s = strings.ToLower(strings.TrimSpace(s))
		return strings.TrimPrefix(s, "v")
	}
	return norm(a) == norm(b) && norm(a) != ""
}
