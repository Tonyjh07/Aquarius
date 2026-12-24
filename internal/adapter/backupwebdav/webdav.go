// Package backupwebdav 是备份仓库的 WebDAV 适配器（第一版唯一远程目标）。
package backupwebdav

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/common/backupkey"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// Options WebDAV 适配器选项。
type Options struct {
	URL       string `json:"url"`
	AllowHTTP bool   `json:"allow_http,omitempty"`
	Username  string `json:"username,omitempty"`
	Password  string `json:"password,omitempty"`
	Prefix    string `json:"prefix,omitempty"`
}

// ParseOptions 严格解码并校验结构；password 必须是 secret:<名> 引用。
func ParseOptions(raw json.RawMessage) (Options, error) {
	var o Options
	if len(bytes.TrimSpace(raw)) == 0 {
		return o, fmt.Errorf("%s", i18n.T("backup.webdav.err.options_missing"))
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&o); err != nil {
		return o, fmt.Errorf("%s", i18n.Tf("backup.webdav.err.options", "err", err))
	}
	if err := validate(&o); err != nil {
		return Options{}, err
	}
	return o, nil
}

func validate(o *Options) error {
	raw := strings.TrimSpace(o.URL)
	if raw == "" {
		return fmt.Errorf("%s", i18n.T("backup.webdav.err.url_required"))
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil {
		return fmt.Errorf("%s", i18n.Tf("backup.webdav.err.url", "url", o.URL))
	}
	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "https":
	case "http":
		if !o.AllowHTTP {
			return fmt.Errorf("%s", i18n.T("backup.webdav.err.http_forbidden"))
		}
	default:
		return fmt.Errorf("%s", i18n.Tf("backup.webdav.err.scheme", "url", o.URL))
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("%s", i18n.Tf("backup.webdav.err.url", "url", o.URL))
	}
	if o.Password != "" && o.Username == "" {
		return fmt.Errorf("%s", i18n.T("backup.webdav.err.password_needs_user"))
	}
	if o.Password != "" && !strings.HasPrefix(o.Password, "secret:") {
		return fmt.Errorf("%s", i18n.T("backup.webdav.err.password_ref"))
	}
	if strings.HasPrefix(o.Password, "secret:") && strings.TrimSpace(strings.TrimPrefix(o.Password, "secret:")) == "" {
		return fmt.Errorf("%s", i18n.T("backup.webdav.err.password_ref"))
	}
	p := strings.Trim(o.Prefix, "/")
	if p != "" {
		if strings.Contains(p, "\\") {
			return fmt.Errorf("%s", i18n.Tf("backup.webdav.err.prefix", "prefix", o.Prefix))
		}
		for _, seg := range strings.Split(p, "/") {
			if seg == "" || seg == "." || seg == ".." {
				return fmt.Errorf("%s", i18n.Tf("backup.webdav.err.prefix", "prefix", o.Prefix))
			}
		}
	}
	o.URL = raw
	o.Prefix = p
	return nil
}

// PrefersPlainHTTP 配置是否显式允许明文 HTTP（启动期用于警告一次）。
func PrefersPlainHTTP(o Options) bool {
	return o.AllowHTTP && strings.HasPrefix(strings.ToLower(o.URL), "http://")
}

// Store WebDAV 实现，自身每次操作只发单次逻辑请求（重试由外层装饰器负责）。
type Store struct {
	base     []string // 基础 URL 路径段（已解码）
	repo     []string // 基础路径 + prefix，仓库根路径段
	origin   string   // scheme://host
	username string
	password string
	client   *http.Client
}

var _ port.BackupStore = (*Store)(nil)

// New 用已解析的密码构造存储实例；密码为 secret 引用解析后的真值，不落日志。
func New(opts Options, password string) (*Store, error) {
	if err := validate(&opts); err != nil {
		return nil, err
	}
	u, err := url.Parse(opts.URL)
	if err != nil {
		return nil, fmt.Errorf("%s", i18n.Tf("backup.webdav.err.url", "url", opts.URL))
	}
	base := splitPath(u.Path)
	prefix := splitPath(opts.Prefix)
	repo := append(append([]string(nil), base...), prefix...)
	return &Store{
		base:     base,
		repo:     repo,
		origin:   strings.ToLower(u.Scheme) + "://" + u.Host,
		username: opts.Username,
		password: password,
		client:   &http.Client{Timeout: 60 * time.Second},
	}, nil
}

func splitPath(raw string) []string {
	raw = strings.Trim(raw, "/")
	if raw == "" {
		return nil
	}
	var out []string
	for _, seg := range strings.Split(raw, "/") {
		if seg != "" {
			out = append(out, seg)
		}
	}
	return out
}

// Error WebDAV 请求错误（带状态与可重试判定）。
type Error struct {
	Op         string
	Status     int
	RetryDelay time.Duration
	retry      bool
	cause      error
}

func (e *Error) Error() string {
	if e.Status == 0 {
		return i18n.Tf("backup.webdav.err.network", "op", e.Op, "err", e.cause)
	}
	return i18n.Tf("backup.webdav.err.status", "op", e.Op, "status", e.Status)
}

func (e *Error) Unwrap() error { return e.cause }

func (e *Error) Retryable() bool { return e.retry }

func (e *Error) RetryAfter() time.Duration { return e.RetryDelay }

func (e *Error) Is(target error) bool { return target == port.ErrBackupNotFound && e.Status == 404 }

func parseRetryAfter(v string) time.Duration {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	if n, err := strconv.Atoi(v); err == nil && n > 0 {
		return time.Duration(n) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil {
		if d := time.Until(t); d > 0 {
			return d
		}
	}
	return 0
}

func parseDAVTime(raw string) (time.Time, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, false
	}
	if t, err := http.ParseTime(raw); err == nil {
		return t, true
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t, true
	}
	return time.Time{}, false
}

func statusError(op string, resp *http.Response) error {
	e := &Error{Op: op, Status: resp.StatusCode}
	switch {
	case resp.StatusCode == http.StatusTooManyRequests:
		e.retry = true
		e.RetryDelay = parseRetryAfter(resp.Header.Get("Retry-After"))
	case resp.StatusCode >= 500 || resp.StatusCode == http.StatusRequestTimeout:
		e.retry = true
		e.RetryDelay = parseRetryAfter(resp.Header.Get("Retry-After"))
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusBadRequest:
		e.retry = false
	default:
		e.retry = false
	}
	return e
}

func (s *Store) makeURL(segs []string, dir bool) string {
	var b strings.Builder
	b.WriteString(s.origin)
	b.WriteByte('/')
	for i, seg := range segs {
		if i > 0 {
			b.WriteByte('/')
		}
		b.WriteString(url.PathEscape(seg))
	}
	if dir && len(segs) > 0 {
		b.WriteByte('/')
	}
	return b.String()
}

func (s *Store) keySegs(key string) ([]string, error) {
	if !backupkey.Valid(key) {
		return nil, fmt.Errorf("%s", i18n.Tf("backup.err.invalid_key", "key", key))
	}
	return append(append([]string(nil), s.repo...), strings.Split(key, "/")...), nil
}

func (s *Store) do(ctx context.Context, op, method, target string, body io.Reader, size int64, headers map[string]string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return nil, &Error{Op: op, cause: err}
	}
	if size >= 0 && body != nil {
		req.ContentLength = size
	}
	if s.username != "" {
		req.SetBasicAuth(s.username, s.password)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		// 调用方 ctx 取消/超时不重试；单次 HTTP 客户端超时或网络断连属于可重试瞬时错误。
		if ctx.Err() != nil {
			return nil, err
		}
		return nil, &Error{Op: op, retry: true, cause: err}
	}
	resp.Body = &errorBody{ctx: ctx, rc: resp.Body, op: op}
	return resp, nil
}

// errorBody 把响应体读取阶段的网络错误标成可重试的 *Error（调用方 ctx 取消除外），
// 交给外层重试装饰器决定重发；http 层原始错误本身不带重试标记。
type errorBody struct {
	ctx context.Context
	rc  io.ReadCloser
	op  string
}

func (b *errorBody) Read(p []byte) (int, error) {
	n, err := b.rc.Read(p)
	if err != nil && err != io.EOF && b.ctx.Err() == nil {
		return n, &Error{Op: b.op, retry: true, cause: err}
	}
	return n, err
}

func (b *errorBody) Close() error { return b.rc.Close() }

func (s *Store) ensureParents(ctx context.Context, segs []string) error {
	// 逐级 MKCOL 仓库根与父集合；已存在（405）视为成功。
	for i := 1; i <= len(segs)-1; i++ {
		target := s.makeURL(segs[:i], true)
		resp, err := s.do(ctx, "mkcol", "MKCOL", target, nil, -1, nil)
		if err != nil {
			return err
		}
		_ = resp.Body.Close()
		switch resp.StatusCode {
		case http.StatusCreated, http.StatusOK, http.StatusNoContent, http.StatusMethodNotAllowed:
		default:
			return statusError("mkcol", resp)
		}
	}
	return nil
}

// Put 上传对象；父集合不存在时逐级 MKCOL。
func (s *Store) Put(ctx context.Context, key string, r io.Reader, size int64) error {
	segs, err := s.keySegs(key)
	if err != nil {
		return err
	}
	if err := s.ensureParents(ctx, segs); err != nil {
		return err
	}
	resp, err := s.do(ctx, "put", http.MethodPut, s.makeURL(segs, false), r, size, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK, http.StatusCreated, http.StatusNoContent:
		return nil
	default:
		return statusError("put", resp)
	}
}

// Get 读取对象。
func (s *Store) Get(ctx context.Context, key string) (io.ReadCloser, int64, error) {
	segs, err := s.keySegs(key)
	if err != nil {
		return nil, 0, err
	}
	resp, err := s.do(ctx, "get", http.MethodGet, s.makeURL(segs, false), nil, -1, nil)
	if err != nil {
		return nil, 0, err
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		return nil, 0, statusError("get", resp)
	}
	return resp.Body, resp.ContentLength, nil
}

type multistatus struct {
	Responses []davResponse `xml:"response"`
}

type davResponse struct {
	Href      string `xml:"href"`
	Propstats []struct {
		Prop struct {
			Length     string    `xml:"getcontentlength"`
			LastMod    string    `xml:"getlastmodified"`
			Collection *struct{} `xml:"resourcetype>collection"`
		} `xml:"prop"`
	} `xml:"propstat"`
}

func (s *Store) propfind(ctx context.Context, target, depth string) (*multistatus, error) {
	headers := map[string]string{"Depth": depth, "Content-Type": "application/xml; charset=utf-8"}
	body := strings.NewReader(`<?xml version="1.0" encoding="utf-8"?><propfind xmlns="DAV:"><prop><getcontentlength/><getlastmodified/><resourcetype/></prop></propfind>`)
	resp, err := s.do(ctx, "propfind", "PROPFIND", target, body, int64(body.Len()), headers)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusMultiStatus && resp.StatusCode != http.StatusOK {
		return nil, statusError("propfind", resp)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, err
	}
	var ms multistatus
	if err := xml.Unmarshal(raw, &ms); err != nil {
		return nil, fmt.Errorf("%s", i18n.Tf("backup.webdav.err.xml", "err", err))
	}
	return &ms, nil
}

func (s *Store) relKey(href string) (string, bool, bool) {
	u, err := url.Parse(strings.TrimSpace(href))
	if err != nil {
		return "", false, false
	}
	p := u.Path
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	root := "/"
	if len(s.repo) > 0 {
		root += strings.Join(s.repo, "/")
	}
	p = path.Clean(p)
	root = path.Clean(root)
	if p == root {
		return "", false, true
	}
	if !strings.HasPrefix(p, strings.TrimSuffix(root, "/")+"/") {
		return "", false, false
	}
	rel := strings.TrimPrefix(p, strings.TrimSuffix(root, "/")+"/")
	rel = strings.Trim(rel, "/")
	if rel == "" {
		return "", false, true
	}
	// path.Clean 后的路径可能带着被解码出的特殊段，统一交给逻辑 key 校验。
	if !backupkey.Valid(rel) {
		return "", false, false
	}
	return rel, true, false
}

func (s *Store) Stat(ctx context.Context, key string) (port.BackupObject, error) {
	segs, err := s.keySegs(key)
	if err != nil {
		return port.BackupObject{}, err
	}
	ms, err := s.propfind(ctx, s.makeURL(segs, false), "0")
	if err != nil {
		return port.BackupObject{}, err
	}
	for _, r := range ms.Responses {
		rel, ok, _ := s.relKey(r.Href)
		if !ok || rel != key {
			continue
		}
		obj := port.BackupObject{Key: key}
		for _, ps := range r.Propstats {
			if n, e := strconv.ParseInt(strings.TrimSpace(ps.Prop.Length), 10, 64); e == nil {
				obj.Size = n
			}
			if t, ok := parseDAVTime(ps.Prop.LastMod); ok {
				obj.ModTime = t
			}
		}
		return obj, nil
	}
	return port.BackupObject{}, port.ErrBackupNotFound
}

// List 递归列前缀下的对象：每层只用 Depth:1 的 PROPFIND，不走 Depth:infinity。
func (s *Store) List(ctx context.Context, prefix string) ([]port.BackupObject, error) {
	dir := ""
	if strings.HasSuffix(prefix, "/") {
		dir = strings.TrimSuffix(prefix, "/")
	} else if i := strings.LastIndex(prefix, "/"); i >= 0 {
		dir = prefix[:i]
	}
	var out []port.BackupObject
	visited := map[string]bool{}
	var walk func(dir string) error
	walk = func(dir string) error {
		if visited[dir] {
			return nil
		}
		visited[dir] = true
		segs := append(append([]string(nil), s.repo...), splitPath(dir)...)
		ms, err := s.propfind(ctx, s.makeURL(segs, true), "1")
		if err != nil {
			var de *Error
			if errors.As(err, &de) && de.Status == http.StatusNotFound {
				return nil
			}
			return err
		}
		for _, r := range ms.Responses {
			rel, ok, self := s.relKey(r.Href)
			if self {
				continue
			}
			if !ok {
				continue
			}
			isDir := false
			obj := port.BackupObject{Key: rel}
			for _, ps := range r.Propstats {
				if ps.Prop.Collection != nil {
					isDir = true
				}
				if n, e := strconv.ParseInt(strings.TrimSpace(ps.Prop.Length), 10, 64); e == nil {
					obj.Size = n
				}
				if t, ok := parseDAVTime(ps.Prop.LastMod); ok {
					obj.ModTime = t
				}
			}
			if isDir {
				if !strings.HasPrefix(rel+"/", prefix) && !strings.HasPrefix(prefix, rel+"/") {
					continue
				}
				if err := walk(rel); err != nil {
					return err
				}
				continue
			}
			if prefix != "" && !strings.HasPrefix(rel, prefix) {
				continue
			}
			out = append(out, obj)
		}
		return nil
	}
	if err := walk(dir); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Store) Delete(ctx context.Context, key string) error {
	segs, err := s.keySegs(key)
	if err != nil {
		return err
	}
	resp, err := s.do(ctx, "delete", http.MethodDelete, s.makeURL(segs, false), nil, -1, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK, http.StatusNoContent:
		return nil
	default:
		return statusError("delete", resp)
	}
}

func (s *Store) Check(ctx context.Context) error {
	probe := fmt.Sprintf(".aq-check-%d", time.Now().UnixNano())
	body := []byte("aquarius backup check")
	if err := s.Put(ctx, probe, bytes.NewReader(body), int64(len(body))); err != nil {
		return err
	}
	defer func() {
		_ = s.Delete(context.Background(), probe)
	}()
	rc, _, err := s.Get(ctx, probe)
	if err != nil {
		return err
	}
	got, err := io.ReadAll(rc)
	_ = rc.Close()
	if err != nil {
		return err
	}
	if !bytes.Equal(got, body) {
		return fmt.Errorf("%s", i18n.T("backup.webdav.err.check_mismatch"))
	}
	return s.Delete(ctx, probe)
}
