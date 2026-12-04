package llm

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

type chatRequest struct {
	Model         string             `json:"model"`
	Messages      []chatMessage      `json:"messages"`
	Stream        bool               `json:"stream"`
	StreamOptions *chatStreamOptions `json:"stream_options,omitempty"`
	Tools         []chatTool         `json:"tools,omitempty"`
	Temperature   *float64           `json:"temperature,omitempty"` // nil = 不发送（0 会照发，D204）
	TopP          *float64           `json:"top_p,omitempty"`       // nil = 不发送（D204）
	MaxTokens     int                `json:"max_tokens,omitempty"`  // 0 = 不发送
	Stop          []string           `json:"stop,omitempty"`
	// ReasoningEffort 推理档位（D34；空 = 不发送）。
	ReasoningEffort string `json:"reasoning_effort,omitempty"`
	// EnableThinking 思考开关（D34；dashscope 系）；nil = 不发送。
	EnableThinking *bool `json:"enable_thinking,omitempty"`
	// Title 会话标题开关（D309）；nil = 不发送。
	Title *capToggle `json:"title,omitempty"`
}

// capToggle 服务端能力开关的统一形状（D309）：`{"enabled": true}`。
type capToggle struct {
	Enabled bool `json:"enabled"`
}

type chatStreamOptions struct {
	IncludeUsage bool `json:"include_usage"`
}

type chatMessage struct {
	Role       string         `json:"role"`
	Content    any            `json:"content,omitempty"` // string 或 []chatContentPart；nil 时省略
	ToolCalls  []chatToolCall `json:"tool_calls,omitempty"`
	ToolCallID string         `json:"tool_call_id,omitempty"`
	// ReasoningContent role=assistant 的思维链回传（D42，生态事实标准字段名；
	// DeepSeek 带 tools 时强制回传）。端点不认时经 omit 剥离（unsupported_params 记录）。
	ReasoningContent string `json:"reasoning_content,omitempty"`
	// Reasoning 同一个值的另一个键名：vLLM / GPT-OSS 一侧读 `reasoning`，发
	// `reasoning_content` 会被判未知字段。两个键只会出现一个——端点先拒前者，
	// 剥离重试时改用它（见 toChatMessage）。
	Reasoning string `json:"reasoning,omitempty"`
}

type chatContentPart struct {
	Type     string        `json:"type"` // "text" | "image_url" | "file"（D315）
	Text     string        `json:"text,omitempty"`
	ImageURL *chatImageURL `json:"image_url,omitempty"`
	// FileID 服务端文件引用（D315，DeepSeek Files API）：上传时解析好的 file_id 原样带上。
	FileID string `json:"file_id,omitempty"`
}

type chatImageURL struct {
	URL string `json:"url"` // data:<mime>;base64,<...>
}

type chatToolCall struct {
	ID       string       `json:"id"`
	Type     string       `json:"type"` // 恒为 "function"
	Function chatFuncCall `json:"function"`
}

type chatFuncCall struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"` // 原始 JSON 字符串（模型产出）
}

type chatTool struct {
	Type     string       `json:"type"` // 恒为 "function"
	Function chatToolFunc `json:"function"`
}

type chatToolFunc struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
}

// encodeChatRequest 把 GenerateRequest 编码为 SSE 流式请求体。
// includeUsage=false 时省略 stream_options（兼容性回退用）；omit 命中的参数一律不发
// （D34：服务端已知不认的字段，启动注入或本次 400 记录）。nil omit 不省略。
func encodeChatRequest(req port.GenerateRequest, includeUsage bool, omit map[string]bool) ([]byte, error) {
	wn := newWireNames(req.Tools)
	out := chatRequest{
		Model:    req.Model,
		Stream:   true,
		Messages: make([]chatMessage, 0, len(req.Messages)),
	}
	if includeUsage && !omit["stream_options"] {
		out.StreamOptions = &chatStreamOptions{IncludeUsage: true}
	}
	for _, m := range req.Messages {
		cm, err := toChatMessage(m, omit, wn)
		if err != nil {
			return nil, err
		}
		if cm.Role == "" {
			continue // toChatMessage 对"空内容且无思考/无调用"的消息返回零值表示跳过
		}
		out.Messages = append(out.Messages, cm)
	}
	if len(req.Tools) > 0 {
		out.Tools = toChatTools(req.Tools, wn)
	}
	out.Temperature = req.Params.Temperature
	out.TopP = req.Params.TopP
	out.Stop = req.Params.Stop
	if req.Params.ReasoningEffort != "" && !omit["reasoning_effort"] {
		out.ReasoningEffort = req.Params.ReasoningEffort
	}
	if req.Params.Thinking != nil && !omit["enable_thinking"] {
		out.EnableThinking = req.Params.Thinking
	}
	// 本轮生成预算优先于采样参数（§5.1 Budget）。
	out.MaxTokens = req.Budget.MaxOutputTokens
	if out.MaxTokens == 0 {
		out.MaxTokens = req.Params.MaxTokens
	}
	if req.Title && !omit["title"] {
		out.Title = &capToggle{Enabled: true} // D309：只在装配层开的那一轮出现
	}
	data, err := json.Marshal(out)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", i18n.T("llm.err.encode_body"), err)
	}
	return data, nil
}

// toChatMessage 转换单条消息。思维链的键名按 omit 决定（D42 / 键名映射）：默认
// `reasoning_content`；端点拒过它，就改用 `reasoning`；两个键都被拒才彻底不发。
// 历史里的工具调用名同样换算成端点别名（D195）：端点看到的名字必须与声明一致。
func toChatMessage(m port.PromptMessage, omit map[string]bool, wn *wireNames) (chatMessage, error) {
	cm := chatMessage{Role: string(m.Role)}
	switch m.Role {
	case port.PromptTool:
		cm.ToolCallID = m.CallID
		cm.Content = flattenText(m.Content)
		return cm, nil
	case port.PromptAssistant:
		if m.Reasoning != "" {
			switch {
			case !omit["reasoning_content"]:
				cm.ReasoningContent = m.Reasoning // D42：思维链以消息级字段回传
			case !omit["reasoning"]:
				// 端点不认生态事实标准名，但认 vLLM/GPT-OSS 那个：同一份内容换个键，
				// 回传不断（断掉的代价是下一轮失忆，比多试一次贵得多）。
				cm.Reasoning = m.Reasoning
			}
		}
		if len(m.ToolCalls) > 0 {
			for _, call := range m.ToolCalls {
				args := strings.TrimSpace(string(call.Args))
				if args == "" {
					args = "{}"
				}
				cm.ToolCalls = append(cm.ToolCalls, chatToolCall{
					ID:       string(call.ID),
					Type:     "function",
					Function: chatFuncCall{Name: wn.Wire(call.Name), Arguments: args},
				})
			}
			if text := flattenText(m.Content); text != "" {
				cm.Content = text
			}
			return cm, nil
		}
	}
	content, err := buildContent(m.Content)
	if err != nil {
		return chatMessage{}, err
	}
	if s, ok := content.(string); ok && s == "" && m.Role != port.PromptTool {
		// 真·空消息（无正文、无思考、无调用）：不发（encodeChatRequest 据 Role 空跳过）。
		// 只带思考的 assistant 保留（D42：纯思考节点的回传），content 字段省略。
		if cm.ReasoningContent == "" {
			return chatMessage{}, nil
		}
		return cm, nil
	}
	cm.Content = content
	return cm, nil
}

// buildContent 全文本 → 纯字符串（最大兼容）；含图片或服务端文件引用 → content 分片数组
// （图片 data URL 内联，文件引用带 file_id，D315）。能力门控在装配层（opt.files），
// wire 只按分片种类忠实映射。
func buildContent(parts []port.PromptPart) (any, error) {
	hasImage, hasFile := false, false
	for _, p := range parts {
		switch p.Kind {
		case port.PromptImage:
			hasImage = true
		case port.PromptFile:
			hasFile = true
		}
	}
	if !hasImage && !hasFile {
		return flattenText(parts), nil
	}
	out := make([]chatContentPart, 0, len(parts))
	for _, p := range parts {
		if p.Kind == port.PromptFile {
			out = append(out, chatContentPart{Type: "file", FileID: p.FileID})
			continue
		}
		if p.Kind == port.PromptImage {
			if len(p.Data) == 0 {
				return nil, errors.New(i18n.T("llm.err.image_no_data"))
			}
			mime := p.MIME
			if mime == "" {
				mime = "image/png"
			}
			out = append(out, chatContentPart{
				Type:     "image_url",
				ImageURL: &chatImageURL{URL: "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(p.Data)},
			})
			continue
		}
		out = append(out, chatContentPart{Type: "text", Text: p.Text})
	}
	return out, nil
}

// flattenText 拼接文本片段。
func flattenText(parts []port.PromptPart) string {
	var b strings.Builder
	for _, p := range parts {
		if p.Kind == port.PromptImage || p.Text == "" {
			continue
		}
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(p.Text)
	}
	return b.String()
}

// toChatTools 工具声明转换；空 Schema 补默认对象结构（部分服务强制要求 parameters）。
// 名字经 wireNames 换成端点安全别名（D195）。
func toChatTools(specs []tool.Spec, wn *wireNames) []chatTool {
	out := make([]chatTool, 0, len(specs))
	for _, s := range specs {
		params := s.Schema
		if len(params) == 0 {
			params = tool.NoArgsSchema
		}
		out = append(out, chatTool{
			Type: "function",
			Function: chatToolFunc{
				Name:        wn.Wire(s.Name),
				Description: s.Description,
				Parameters:  params,
			},
		})
	}
	return out
}

// ---------------------------------------------------------------------------
// 流式解析
// ---------------------------------------------------------------------------
