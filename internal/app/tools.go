package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// convKey 当前会话对象的私有 ctx 键（app 内部；工具执行期随 ctx 传递）。
// 只给 app 自己的 context_compact 用——会话树对象不出 app（插件/适配器只见
// port.SessionIDFrom 的 ID 值拷贝，硬性规则 6）。
type convKey struct{}

// withConversation 注入当前会话（Agent.Run 执行工具前调用）。
func withConversation(ctx context.Context, c *conversation.Conversation) context.Context {
	return context.WithValue(ctx, convKey{}, c)
}

// conversationFrom 取出当前会话；不在工具执行上下文中时 ok=false。
func conversationFrom(ctx context.Context) (*conversation.Conversation, bool) {
	c, ok := ctx.Value(convKey{}).(*conversation.Conversation)
	return c, ok && c != nil
}

// ContextCompactTool 返回 context_compact 工具（§4.3，D21 轨3）：
// 模型自我管理上下文，等价 /compact——经 Run 注入的会话对象触发 Compact，
// 摘要以 system 水位节点入树，同轮后续装配即用新水位。
// 实现放在 app：该实现编排的是 app 自己的 Compact（经 port.Tool 契约接入 runner，D13 不破）。
func (a *Agent) ContextCompactTool() port.Tool { return &contextCompactTool{a: a} }

// CompactTool 工具面里那**一份** context_compact 注册（多实例装配用）：真正干活的
// Agent 由这一轮的会话决定。
//
// 为什么不按会话各注册一份：工具表按名字索引，后注册的覆盖先注册的。多实例并存时那
// 意味着「B 建好之后，A 调 compact 压的是 B 的树」——而且不报错。
func CompactTool(agentOf func(conversation.ID) *Agent) port.Tool {
	return &routedCompactTool{of: agentOf}
}

// routedCompactTool 按 ctx 里的会话找回那一份 Agent 的压缩工具。
type routedCompactTool struct{ of func(conversation.ID) *Agent }

var (
	_ port.Tool = (*contextCompactTool)(nil)
	_ port.Tool = (*routedCompactTool)(nil)
)

// contextCompactTool 触发上下文压缩的内置工具（单实例形态：绑死一份 Agent）。
type contextCompactTool struct{ a *Agent }

func contextCompactSpec() tool.Spec {
	return tool.Spec{
		Name: "context_compact",
		Description: "Compact this conversation's history into a single summary node; turns above that point are no longer sent back. " +
			"Call it when the context grows too long or you want to deliberately drop mid-conversation details.",
		Schema: jsonSchemaEmptyObject(),
		Risk:   tool.Safe,
	}
}

func (t *contextCompactTool) Spec() tool.Spec { return contextCompactSpec() }

func (t *contextCompactTool) Execute(ctx context.Context, _ tool.Call) (tool.Result, error) {
	c, ok := conversationFrom(ctx)
	if !ok {
		return errNoConversationCtx()
	}
	return compactInto(ctx, t.a, c)
}

func (t *routedCompactTool) Spec() tool.Spec { return contextCompactSpec() }

func (t *routedCompactTool) Execute(ctx context.Context, _ tool.Call) (tool.Result, error) {
	c, ok := conversationFrom(ctx)
	if !ok {
		return errNoConversationCtx()
	}
	a := t.of(c.ID)
	if a == nil {
		// 会话在跑（工具是她调的），但宿主手里没有它的运行态：说明装配漏了一处。
		// 报出来而不是静默压别人的树。
		return tool.Result{OK: false, Err: "context_compact: no live runtime for this conversation"}, nil
	}
	return compactInto(ctx, a, c)
}

// errNoConversationCtx 工具被放在会话之外执行（不该发生，但返回值的措辞要一致）。
func errNoConversationCtx() (tool.Result, error) {
	return tool.Result{OK: false, Err: "no current conversation context (context_compact only runs inside a conversation turn)"}, nil
}

// compactInto 压一次并把结果说成人话（两条注册路径共用，免得回执措辞漂移）。
func compactInto(ctx context.Context, a *Agent, c *conversation.Conversation) (tool.Result, error) {
	node, absorbed, err := a.Compact(ctx, c)
	if errors.Is(err, ErrNothingToCompact) {
		return tool.Result{OK: true, Output: "nothing to compact (no new content above the summary)"}, nil
	}
	if err != nil {
		return tool.Result{}, err
	}
	return tool.Result{
		OK: true,
		Output: fmt.Sprintf("compacted %d history messages into 1 summary (in=%d out=%d tokens)",
			absorbed, node.Usage.InputTokens, node.Usage.OutputTokens),
	}, nil
}

// jsonSchemaEmptyObject 无参工具的空参数 Schema（单一事实源在领域层）。
func jsonSchemaEmptyObject() []byte { return tool.NoArgsSchema }
