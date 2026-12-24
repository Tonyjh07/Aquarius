package app

import (
	"context"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/common/modeltext"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// plugin_prompt.go 插件入站贡献的装配（PLGIN）：静态 system 段并入前缀区，
// 每请求尾注排在缓存断点之后；两者都按插件名标注，供 `/context` 显示归属。
//
// 开关：`context.disabled` 含 `plugin_prompt` 时整条插件提示词通道不调用（请求体与
// 关闭前逐字节相同）；逐插件静音由装配根在路由层过滤，同时在本文件记下被静音的名字。

const (
	labelPluginPrompt = "plugin_prompt"
	labelPluginNote   = "plugin_note"

	pluginSectionMaxBytes = 4 << 10
	pluginSectionsTotal   = 16 << 10
	pluginNoteMaxBytes    = 2 << 10
	pluginNotesTotal      = 8 << 10
)

type promptInfoKey struct{}

// withPromptInfo 把本轮请求的最小上下文放进 ctx（Agent.Run 每轮回填）。
func withPromptInfo(ctx context.Context, info port.InboundPromptInfo) context.Context {
	return context.WithValue(ctx, promptInfoKey{}, info)
}

// promptInfoFrom 取本轮请求上下文；无则零值。
func promptInfoFrom(ctx context.Context) port.InboundPromptInfo {
	if v, ok := ctx.Value(promptInfoKey{}).(port.InboundPromptInfo); ok {
		return v
	}
	return port.InboundPromptInfo{}
}

// lastUserText 本轮最近一条用户输入（不含助手输出与历史注入）。
func lastUserText(path []conversation.Message) string {
	for i := len(path) - 1; i >= 0; i-- {
		m := path[i]
		if m.Role != conversation.RoleUser {
			continue
		}
		var b strings.Builder
		for _, p := range m.Content {
			if p.Kind == conversation.PartText {
				b.WriteString(p.Text)
			}
		}
		if s := strings.TrimSpace(b.String()); s != "" {
			return s
		}
	}
	return ""
}

// truncateBytes 按 UTF-8 边界截到上限字节。
func truncateBytes(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && cut < len(s) && (s[cut]&0xC0) == 0x80 {
		cut--
	}
	return s[:cut]
}

// attachPluginSections 把插件的静态 system 段并入首条 system（persona 之后、历史之前）。
// 未接入 inbound 或全局关了 plugin_prompt 时原样返回，不加任何 mark。
func (a *Agent) attachPluginSections(ctx context.Context, msgs []port.PromptMessage, marks []sectionMark) ([]port.PromptMessage, []sectionMark) {
	if a.inbound == nil || a.cfg.ContextOff.PluginPrompt {
		return msgs, marks
	}
	if len(msgs) == 0 || msgs[0].Role != port.PromptSystem {
		return msgs, marks
	}
	total := 0
	for _, c := range a.inbound.Prompts() {
		if c.Fn == nil {
			continue
		}
		secs := c.Fn.PromptSections(ctx)
		if len(secs) == 0 {
			continue
		}
		var b strings.Builder
		for _, s := range secs {
			text := strings.TrimSpace(s.Text)
			if text == "" {
				continue
			}
			if title := strings.TrimSpace(s.Title); title != "" {
				text = title + "\n" + text
			}
			text = truncateBytes(text, pluginSectionMaxBytes)
			if total+len(text) > pluginSectionsTotal {
				break
			}
			total += len(text)
			b.WriteString("\n\n")
			b.WriteString(text)
		}
		if b.Len() == 0 {
			continue
		}
		marks = append(marks, sectionMark{
			Msg: 0, Part: len(msgs[0].Content), Kind: labelPluginPrompt, Detail: c.Plugin,
		})
		msgs[0].Content = append(msgs[0].Content, port.PromptPart{Kind: port.PromptText, Text: b.String()})
	}
	return msgs, marks
}

// appendPluginNotes 追加每请求尾注：临时 user 消息、排在缓存断点之后；按条声明 Trust，
// 缺省 external 套数据围栏，显式 host 不套。全局关了 plugin_prompt 时完全不调用。
func (a *Agent) appendPluginNotes(ctx context.Context, req port.GenerateRequest, msgs []port.PromptMessage, marks []sectionMark) ([]port.PromptMessage, []sectionMark) {
	if a.inbound == nil || a.cfg.ContextOff.PluginPrompt {
		return msgs, marks
	}
	info := promptInfoFrom(ctx)
	info.Tools = info.Tools && len(req.ServerTools) == 0
	total := 0
	for _, c := range a.inbound.Prompts() {
		if c.Fn == nil {
			continue
		}
		notes := c.Fn.PromptNotes(ctx, info)
		for _, n := range notes {
			text := strings.TrimSpace(n.Text)
			if text == "" {
				continue
			}
			text = truncateBytes(text, pluginNoteMaxBytes)
			if total+len(text) > pluginNotesTotal {
				break
			}
			total += len(text)
			src := "plugin:" + c.Plugin
			msg := port.PromptMessage{Role: port.PromptUser, Ephemeral: true}
			if n.Trust == port.TrustHost {
				msg.Content = []port.PromptPart{{Kind: port.PromptText, Text: text}}
			} else {
				msg.Content = []port.PromptPart{
					{Kind: port.PromptText, Text: modeltext.InjectFenceNote},
					{Kind: port.PromptText, Text: modeltext.InjectFenceOpen(modeltext.EscapeFenceAttr(src))},
					{Kind: port.PromptText, Text: modeltext.NeutralizeFence(text)},
					{Kind: port.PromptText, Text: modeltext.InjectFenceClose},
				}
			}
			msgs = append(msgs, msg)
			marks = append(marks, sectionMark{
				Msg: len(msgs) - 1, Part: 0, Kind: labelPluginNote, Detail: c.Plugin,
			})
		}
	}
	return msgs, marks
}
