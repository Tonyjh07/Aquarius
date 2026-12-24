// Package plugintest 给插件作者的最小测试替身与清单/面自检（PLGDX，设计 §16.2）。
//
// 只依赖标准库与 pluginapi，不引入宿主内部包：插件在自己的测试里构造一个假 Host，
// 用内存附件库、会话 ctx 与日志记录把插件逻辑跑起来；清单与供给面的自检 helper 让
// 「声明了面但没实现」「赋了未声明的面」在启用之前就能被发现。
package plugintest

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"sync"

	"github.com/Tonyjh07/Aquarius/pluginapi"
)

// Host 假 Host：实现完整 Host 接口与通知/重绘/插件密钥可选扩展，并记录调用供断言。
//
// 零值可用（字段都可直接改）；NewHost 只是把常用字段填上（Plugin 名、locale "en"）。
// 字段请在调用插件之前改；记录读方法并发安全。
type Host struct {
	// Plugin 插件名（日志上下文段 plugin:<name> 的来源，与真宿主一致）。
	Plugin string
	// LocaleName Host.Locale 的返回值；空串按 "en"。
	LocaleName string
	// DataDirPath / WorkDirPath 两个目录的返回值（插件不可写真实路径时可给假路径）。
	DataDirPath string
	WorkDirPath string
	// SecretsMap 内存密钥表：Secrets().Resolve 按键查询；nil 视为空表。
	// 与 PluginSecretsMap 分开：内核密钥引用与插件自己命名空间的密钥互不可见。
	SecretsMap map[string]string
	// PluginSecretsMap 插件自己命名空间的内存密钥表（SecretStore.Get/Put/Delete）；
	// nil 视为空表，写入时自动建表。它模拟本插件命名空间，不含内核密钥。
	PluginSecretsMap map[string]string
	// ConfirmAnswer / ConfirmErr 控制 Host.Confirm 的应答与错误。
	ConfirmAnswer pluginapi.ConfirmAnswer
	ConfirmErr    error

	mu            sync.Mutex
	blobs         map[string][]byte
	logs          []LogEntry
	notifications []Notification
	notices       []Notice
	refreshes     []string
	confirms      []pluginapi.ConfirmRequest
}

// NewHost 构造假 Host：名字与 "en" 语言，其余字段可继续改。
func NewHost(name string) *Host {
	return &Host{Plugin: name, LocaleName: "en"}
}

// LogEntry 一条插件日志记录。
type LogEntry struct {
	Level   pluginapi.LogLevel
	Context string
	Event   string
	Act     string
	KV      []any
}

// Notification 一条系统通知记录（Host.Notify）。
type Notification struct {
	Level string
	Text  string
}

// Notice 一条消息流内联提示记录（NoticePoster / ContextNoticePoster）。
type Notice struct {
	Level string
	Text  string
	// Session 经带 ctx 的 PostNoticeContext 调用时从 ctx 读到的会话身份；无会话为空。
	Session string
	// WithContext 标记来自 PostNoticeContext（带 ctx 的重载）而不是旧 PostNotice。
	WithContext bool
}

// Logger 实现 pluginapi.Host：返回记录器。
func (h *Host) Logger() pluginapi.Logger { return hostLogger{h: h} }

// Secrets 实现 pluginapi.Host：返回内存密钥解析器。
func (h *Host) Secrets() pluginapi.SecretResolver { return hostSecrets{h: h} }

// Blobs 实现 pluginapi.Host：返回内存附件库。
func (h *Host) Blobs() pluginapi.BlobStore { return hostBlobs{h: h} }

// DataDir 实现 pluginapi.Host。
func (h *Host) DataDir() string { return h.DataDirPath }

// WorkDir 实现 pluginapi.Host。
func (h *Host) WorkDir() string { return h.WorkDirPath }

// Locale 实现 pluginapi.Host（空串按 "en"）。
func (h *Host) Locale() string {
	if h.LocaleName == "" {
		return "en"
	}
	return h.LocaleName
}

// Confirm 实现 pluginapi.Host：记录请求并按配置应答；缺省零值 = 拒绝。
func (h *Host) Confirm(_ context.Context, req pluginapi.ConfirmRequest) (pluginapi.ConfirmAnswer, error) {
	h.mu.Lock()
	h.confirms = append(h.confirms, req)
	h.mu.Unlock()
	if h.ConfirmErr != nil {
		return pluginapi.ConfirmAnswer{}, h.ConfirmErr
	}
	return h.ConfirmAnswer, nil
}

// Notify 实现 pluginapi.Host：记录系统通知（失败只由宿主侧处理，这里不返回错误）。
func (h *Host) Notify(level, text string) {
	h.mu.Lock()
	h.notifications = append(h.notifications, Notification{Level: level, Text: text})
	h.mu.Unlock()
}

// PostNotice 实现 pluginapi.NoticePoster（无会话上下文）。
func (h *Host) PostNotice(level, text string) {
	h.mu.Lock()
	h.notices = append(h.notices, Notice{Level: level, Text: text})
	h.mu.Unlock()
}

// PostNoticeContext 实现 pluginapi.ContextNoticePoster：从 ctx 取会话身份。
func (h *Host) PostNoticeContext(ctx context.Context, level, text string) {
	id := ""
	if ctx != nil {
		id, _ = pluginapi.SessionFrom(ctx)
	}
	h.mu.Lock()
	h.notices = append(h.notices, Notice{Level: level, Text: text, Session: id, WithContext: true})
	h.mu.Unlock()
}

// RefreshView 实现 pluginapi.ViewRefresher：记录请求的视图 ID。
func (h *Host) RefreshView(viewID string) {
	h.mu.Lock()
	h.refreshes = append(h.refreshes, viewID)
	h.mu.Unlock()
}

// Get 实现 pluginapi.SecretStore：读 PluginSecretsMap；找不到返回错误而不是空串。
func (h *Host) Get(_ context.Context, key string) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	v, ok := h.PluginSecretsMap[key]
	if !ok {
		return "", errors.New("plugintest: plugin secret not found: " + key)
	}
	return v, nil
}

// Put 实现 pluginapi.SecretStore：写 PluginSecretsMap；空值拒绝，与真宿主同口径。
func (h *Host) Put(_ context.Context, key, value string) error {
	if value == "" {
		return errors.New("plugintest: plugin secret value is empty: " + key)
	}
	h.mu.Lock()
	if h.PluginSecretsMap == nil {
		h.PluginSecretsMap = map[string]string{}
	}
	h.PluginSecretsMap[key] = value
	h.mu.Unlock()
	return nil
}

// Delete 实现 pluginapi.SecretStore：删 PluginSecretsMap；找不到返回错误。
func (h *Host) Delete(_ context.Context, key string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.PluginSecretsMap[key]; !ok {
		return errors.New("plugintest: plugin secret not found: " + key)
	}
	delete(h.PluginSecretsMap, key)
	return nil
}

// Logs 已记录的插件日志（副本）。
func (h *Host) Logs() []LogEntry {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]LogEntry, len(h.logs))
	for i, e := range h.logs {
		cp := e
		cp.KV = append([]any(nil), e.KV...)
		out[i] = cp
	}
	return out
}

// Notifications 已记录的系统通知（副本）。
func (h *Host) Notifications() []Notification {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]Notification(nil), h.notifications...)
}

// Notices 已记录的消息流内联提示（副本）。
func (h *Host) Notices() []Notice {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]Notice(nil), h.notices...)
}

// Refreshes 已请求重绘的视图 ID（副本）。
func (h *Host) Refreshes() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.refreshes...)
}

// Confirms 已发出的确认请求（副本）。
func (h *Host) Confirms() []pluginapi.ConfirmRequest {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]pluginapi.ConfirmRequest(nil), h.confirms...)
}

// BlobBytes 取内存附件库里某个引用的字节（副本）；不存在返回 false。
func (h *Host) BlobBytes(ref pluginapi.BlobRef) ([]byte, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	b, ok := h.blobs[ref.Hash]
	if !ok {
		return nil, false
	}
	return append([]byte(nil), b...), true
}

// BlobCount 内存附件库里的内容条目数（同内容重复 Put 只算一条）。
func (h *Host) BlobCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.blobs)
}

// SessionCtx 构造带会话身份的 context，等价宿主在每个插件入口做的注入。
func SessionCtx(id string) context.Context {
	return pluginapi.WithSession(context.Background(), id)
}

var (
	_ pluginapi.Host                = (*Host)(nil)
	_ pluginapi.NoticePoster        = (*Host)(nil)
	_ pluginapi.ContextNoticePoster = (*Host)(nil)
	_ pluginapi.ViewRefresher       = (*Host)(nil)
	_ pluginapi.SecretStore         = (*Host)(nil)
)

// ---------- Logger ----------

type hostLogger struct{ h *Host }

func (l hostLogger) Log(level pluginapi.LogLevel, event, act string, kv ...any) {
	l.h.mu.Lock()
	l.h.logs = append(l.h.logs, LogEntry{
		Level:   level,
		Context: "plugin:" + l.h.Plugin,
		Event:   event,
		Act:     act,
		KV:      append([]any(nil), kv...),
	})
	l.h.mu.Unlock()
}

// ---------- Secrets ----------

type hostSecrets struct{ h *Host }

func (s hostSecrets) Resolve(ctx context.Context, name string) (string, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return "", err
		}
	}
	s.h.mu.Lock()
	v, ok := s.h.SecretsMap[name]
	s.h.mu.Unlock()
	if !ok {
		return "", errors.New("plugintest: secret not found: " + name)
	}
	return v, nil
}

// ---------- Blobs ----------

type hostBlobs struct{ h *Host }

func (b hostBlobs) Put(ctx context.Context, r io.Reader, mime, name string) (pluginapi.BlobRef, error) {
	if r == nil {
		return pluginapi.BlobRef{}, errors.New("plugintest: nil blob reader")
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return pluginapi.BlobRef{}, err
		}
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return pluginapi.BlobRef{}, err
	}
	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])
	b.h.mu.Lock()
	if b.h.blobs == nil {
		b.h.blobs = make(map[string][]byte)
	}
	if _, ok := b.h.blobs[hash]; !ok {
		b.h.blobs[hash] = append([]byte(nil), data...)
	}
	b.h.mu.Unlock()
	return pluginapi.BlobRef{Hash: hash, MIME: mime, Name: name, Size: int64(len(data))}, nil
}

func (b hostBlobs) Get(ctx context.Context, ref pluginapi.BlobRef) (io.ReadCloser, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	b.h.mu.Lock()
	data, ok := b.h.blobs[ref.Hash]
	var cp []byte
	if ok {
		cp = append([]byte(nil), data...)
	}
	b.h.mu.Unlock()
	if !ok {
		return nil, errors.New("plugintest: blob not found: " + ref.Hash)
	}
	return io.NopCloser(bytes.NewReader(cp)), nil
}

func (b hostBlobs) Stat(ctx context.Context, ref pluginapi.BlobRef) (bool, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return false, err
		}
	}
	b.h.mu.Lock()
	_, ok := b.h.blobs[ref.Hash]
	b.h.mu.Unlock()
	return ok, nil
}
