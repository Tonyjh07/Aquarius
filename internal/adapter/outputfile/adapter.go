// Package outputfile 实现输出文件镜像（port.OutputAdapter）：每条已提交且完成的
// assistant 回答只取正文分片追加到指定文件。它是旁路输出器：打开/切换/停写由装配根
// 驱动，写失败只返回错误交扇出装饰器记日志，不打断对话主流程。
package outputfile

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

var _ port.OutputAdapter = (*Adapter)(nil)

// Adapter 文件镜像输出器；空路径 = 停写（Deliver 直接返回 nil）。
type Adapter struct {
	mu         sync.Mutex
	profileDir string
	path       string
	now        func() time.Time
}

// New 创建输出器；path 为绝对路径或相对 profileDir 解析，空白 = 关闭。
func New(profileDir, path string) *Adapter {
	return &Adapter{profileDir: profileDir, path: resolve(profileDir, path), now: time.Now}
}

// Name 输出器名（扇出去重与日志用）。
func (a *Adapter) Name() string { return "file" }

// SetPath 切换目标文件；空白 = 停写。后续投递立即按新路径走，进行中的投递持锁完成。
func (a *Adapter) SetPath(path string) {
	p := resolve(a.profileDir, path)
	a.mu.Lock()
	a.path = p
	a.mu.Unlock()
}

// Deliver 把一条回答的正文块追加到镜像文件。
//
// 每次投递现开现关（O_APPEND）：不持有长句柄，外部轮转或删文件后下一次自然落到新路径；
// 持锁覆盖整块写入，避免并发会话把两块交错写。目录不存在时自动创建。
func (a *Adapter) Deliver(ctx context.Context, req port.OutputRequest) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.path == "" {
		return nil
	}
	text := bodyText(req)
	if text == "" {
		return nil
	}
	block := formatBlock(a.now(), req.Session, text)
	if err := appendFile(a.path, block); err != nil {
		return err
	}
	return nil
}

// bodyText 只取正文分片（PartText）；思考、工具调用/结果、附件与注入都不进文件。
func bodyText(req port.OutputRequest) string {
	parts := req.Parts
	if len(parts) == 0 {
		parts = req.Message.Content
	}
	var b strings.Builder
	for _, p := range parts {
		if p.Kind != conversation.PartText {
			continue
		}
		t := strings.TrimSpace(p.Text)
		if t == "" {
			continue
		}
		if b.Len() > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString(t)
	}
	return b.String()
}

// formatBlock 单条回答的落盘块：时间 + 会话 id 的头行、正文、空行分隔。
func formatBlock(now time.Time, session conversation.ID, text string) string {
	header := "## " + now.Format("2006-01-02 15:04:05 -07:00")
	if session != "" {
		header += " · " + string(session)
	}
	return header + "\n" + text + "\n\n"
}

// appendFile 自动建父目录后整块追加；失败的文本带路径，便于日志定位。
func appendFile(path, block string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return errors.New(i18n.Tf("file.err.write", "path", path, "err", err))
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return errors.New(i18n.Tf("file.err.write", "path", path, "err", err))
	}
	_, werr := f.WriteString(block)
	cerr := f.Close()
	if werr != nil {
		return errors.New(i18n.Tf("file.err.write", "path", path, "err", werr))
	}
	if cerr != nil {
		return errors.New(i18n.Tf("file.err.write", "path", path, "err", cerr))
	}
	return nil
}

// resolve 路径解析：空白 = 关；绝对路径原样归一；相对路径按 profileDir 解析。
func resolve(profileDir, raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if filepath.IsAbs(raw) {
		return filepath.Clean(raw)
	}
	if profileDir == "" {
		return filepath.Clean(raw)
	}
	return filepath.Join(profileDir, raw)
}
