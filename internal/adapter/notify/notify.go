// Package notify 实现系统通知输出器（port.OutputAdapter，§7.2 输出管线）。
//
// 扇出点在装配根的 Presenter 装饰器（D28/D14）：本包只负责「把一条已提交的回答文本
// 整理成单行摘要交出去」。发送经注入的进程内通知口（D415：界面实现 port.Notifier，
// Windows 走托盘气泡/系统 toast，不拉子进程），请求带的会话 ID 用于「点击通知回到该
// 会话」；失败由装饰器记日志、不打断主流程（§5.7 输出器语义）。
package notify

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/adapter/uicommon"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

var _ port.OutputAdapter = (*Adapter)(nil)

// defaultPreview 通知正文预览长度（rune）：通知是摘要，完整回答在对话里。
const defaultPreview = 120

// Sender 进程内发送实现：title/body 已压成单行摘要；session 供点击通知回到该会话。
type Sender func(title, body string, session conversation.ID) error

// Adapter 通知输出器。
type Adapter struct {
	send    Sender
	preview int
}

// New 创建通知输出器（send 为界面注入的进程内发送实现；nil 时 Deliver 报错）。
func New(send Sender) *Adapter {
	return &Adapter{send: send, preview: defaultPreview}
}

// Name 输出器名（装饰器日志与未来配置寻址用）。
func (a *Adapter) Name() string { return "notify" }

// Deliver 交付一条回答：抽取文本 → 截预览 → send。无文本内容不打扰（返回 nil）。
func (a *Adapter) Deliver(ctx context.Context, req port.OutputRequest) error {
	if a.send == nil {
		return errors.New(i18n.T("notify.err.no_sender"))
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	text := Preview(MessageText(req), a.preview)
	if text == "" {
		return nil
	}
	return a.send("Aquarius", text, req.Session)
}

// MessageText 抽取输出请求的文本（优先交付分片，回退消息内容），
// 换行压成空格——通知是单行摘要。
func MessageText(req port.OutputRequest) string {
	parts := req.Parts
	if len(parts) == 0 {
		parts = req.Message.Content
	}
	var b strings.Builder
	for _, p := range parts {
		if p.Kind == conversation.PartText && strings.TrimSpace(p.Text) != "" {
			if b.Len() > 0 {
				b.WriteByte(' ')
			}
			b.WriteString(strings.TrimSpace(p.Text))
		}
	}
	return collapseSpaces(b.String())
}

// Preview 截断到 max 个 rune（超出加省略号）；空文本返回空。
// 先剔除控制字符（§14 M3 遗留：ESC/BEL 等防通知/终端注入——正文是不可信模型输出）。
func Preview(text string, max int) string {
	text = sanitizeControl(collapseSpaces(text))
	if text == "" {
		return ""
	}
	if max <= 0 {
		return text
	}
	r := []rune(text)
	if len(r) <= max {
		return text
	}
	return string(r[:max]) + "…"
}

// sanitizeControl 剔除控制序列与控制字符（§14 M3 遗留）：先吞完整 ANSI 转义序列，
// 再剔除残余 C0 控制符（连空白一并剔除——通知是单行摘要）、DEL 与 C1。
// 正文是不可信模型输出，ESC 剥净即瓦解注入面（§9：只渲染不执行）。
// 实现在 internal/adapter/uicommon，与三个前端共用；差异只在「换行保不保留」。
func sanitizeControl(s string) string {
	return uicommon.SanitizeControl(s, uicommon.DropLayout)
}

// collapseSpaces 压平空白（含换行/制表）为空格。
func collapseSpaces(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// String 便于日志展示。
func (a *Adapter) String() string { return fmt.Sprintf("notify(preview=%d)", a.preview) }
