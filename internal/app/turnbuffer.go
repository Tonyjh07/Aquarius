package app

import (
	"context"
	"errors"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// consume 边收边发 DeltaEvent（只进 UI），返回聚合后的工具调用。
// Reasoning 分片同时进 commit buffer 的思考缓冲，随节点提交入树（D42）。
func (a *Agent) consume(ctx context.Context, stream port.Stream, buf *turnBuffer, mid conversation.MessageID) ([]tool.Call, error) {
	defer stream.Close()
	for {
		d, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err // 半截工具调用不带出（未完成调用不能进树）
		}
		buf.add(d) // Reasoning → 思考缓冲（D42），其余 → 当前轮正文/调用（D3）
		_ = a.ui.Emit(ctx, port.DeltaEvent{MessageID: mid, Delta: d, Summary: buf.summary})
	}
	return buf.takeCalls(), nil
}

// turnBuffer 流式缓冲（D95 Turn 粒度）：一次 Turn（可含多轮"生成+工具"循环）只提交
// 一个不可变节点。已定稿段存 content（按到达序交错：思考/正文段与工具分片）；当前轮
// 增量进 text/thinking builder，轮末 sealRound 定稿；usage 逐轮累计（roundUsage 供校准）。
// injects 与 content 里的 PartInject 一一对应（同序），用于段提交后确认回执/失败退回。
type turnBuffer struct {
	id       conversation.MessageID
	content  []conversation.Part
	injects  []pendingInjection
	text     strings.Builder    // 当前轮正文
	thinking strings.Builder    // 当前轮思考
	thinkSig string             // 当前轮思考块签名（D175；空 = 无）
	calls    callAssembler      // 当前轮调用聚合（takeCalls 后复位，轮界隔离）
	usage    conversation.Usage // Turn 累计（各轮流末 usage 求和）
	round    conversation.Usage // 当前轮流末 usage（校准用，sealRound 并入 usage）
	// title 服务端顺带生成的会话标题（D309）。一次给全、后到的覆盖先到的；
	// 不进 content（标题不是这条消息的内容），Turn 收场后交给 Session 写回会话元数据。
	title string
	// server 本轮收到的服务端工具块（D310），按到达序；sealRound 定稿成 PartServer。
	server []conversation.ServerPart
	// retryURLs 建议改走服务端阅读的地址（D310）：web_fetch 只抓到壳子时由工具填进来，
	// 下一次请求构造时消费一次即清——不留在缓冲里，否则每轮都会把请求切成服务端形态。
	retryURLs []string
	// summary 该缓冲的流是压缩/摘要生成（非回答）：Emit 时带给 DeltaEvent.Summary，
	// 前端标注「正在生成摘要」。只有 generateSummary 置位。
	summary bool
	// turnStart 本 Turn 的起点（D317）：时钟段的「已跑多久」从它起算；cutSegment 换缓冲时
	// 由调用方重置（新段 = 新的一段计时）。
	turnStart time.Time
	// lastBatch 上一批工具的耗时（D316→D317 口径：模型要的是「刚才那步等了多久」）；
	// runTools 收批时写入，时钟段第二轮起带上。零值 = 还没跑过工具。
	lastBatch []toolDur
}

// toolDur 一个工具的耗时（时钟段用，D317）。
type toolDur struct {
	name string
	d    time.Duration
}

// newTurnBuffer 以 Turn 预分配的关联 ID 建缓冲。
func newTurnBuffer(id conversation.MessageID) *turnBuffer { return &turnBuffer{id: id} }

// add 累积一个增量（按 Reasoning 分流当前轮思考/正文；usage 记当前轮流末值）。
// 工具调用与文本来源无关，恒聚合——推理分片上若捎带调用分片同样不得丢（审查修复）。
func (b *turnBuffer) add(d port.Delta) {
	if d.Reasoning {
		b.thinking.WriteString(d.Text)
	} else {
		b.text.WriteString(d.Text)
	}
	if d.ReasoningSignature != "" {
		b.thinkSig = d.ReasoningSignature // D175：整块签名一次给出，后到的覆盖先到的（同一轮只有一个思考块）
	}
	b.calls.add(d.ToolCalls)
	if d.Usage != nil {
		b.round = *d.Usage
	}
	if d.Title != "" {
		b.title = d.Title // D309：整串给全，后到的覆盖先到的
	}
	if d.Server != nil {
		b.server = append(b.server, conversation.ServerPart{
			Tool: d.Server.Tool, Kind: d.Server.Kind,
			URL: d.Server.URL, Title: d.Server.Title, Raw: d.Server.Raw,
		}) // D310：整块原样留，回传只认 Raw
	}
}

// takeCalls 返回当前轮聚合的调用并复位聚合器（轮界隔离：下一轮分片不得混入）。
func (b *turnBuffer) takeCalls() []tool.Call {
	c := b.calls.finalize()
	b.calls = callAssembler{}
	return c
}

// sealRound 把当前轮的思考/正文定稿进 content（幂等：builder 空时 no-op），
// 并把本轮 usage 并入 Turn 累计。思考段在前、正文段在后（D42 段内序）。
// 思考块签名（D175）随思考分片一并定稿；只带签名不带文本（Anthropic 的 signature_delta
// 可能先于/后于文本落定）也要留片——否则回传时签名没了，续跑会被服务端拒。
func (b *turnBuffer) sealRound() {
	if b.thinking.Len() > 0 || b.thinkSig != "" {
		b.content = append(b.content, conversation.Part{
			Kind: conversation.PartThinking, Text: b.thinking.String(), Signature: b.thinkSig,
		})
		b.thinking.Reset()
		b.thinkSig = ""
	}
	// 服务端工具块（D310）排在思考之后、正文之前：协议里这两段也在思考与正文之间到达，
	// 回传时服务端靠这个相对位置认出「这一轮的思考是基于读过的网页做的」。
	for i := range b.server {
		b.content = append(b.content, conversation.Part{Kind: conversation.PartServer, Server: &b.server[i]})
	}
	b.server = nil
	if b.text.Len() > 0 {
		b.content = append(b.content, conversation.Part{Kind: conversation.PartText, Text: b.text.String()})
		b.text.Reset()
	}
	b.usage = b.usage.Add(b.round)
	b.round = conversation.Usage{}
}

// addToolPart 把一个"调用+结果"作为工具分片按到达序追加进 content（D95 同片写进密钥库）。
func (b *turnBuffer) addToolPart(call tool.Call, res *tool.Result) {
	b.content = append(b.content, conversation.Part{Kind: conversation.PartTool, Tool: &conversation.ToolPart{
		CallID: string(call.ID),
		Name:   call.Name,
		Args:   call.Args,
		Result: res,
		JobID:  jobIDOf(res),
	}})
}

// jobIDOf 结果携带的任务 ID（没有则空串）。
func jobIDOf(res *tool.Result) string {
	if res == nil {
		return ""
	}
	return res.JobID
}

// addInjects 在请求边界把取到的 steer 注入追加进当前缓冲（INJECT）：每个 pendingInjection
// 写成一枚 PartInject，一并记进 injects 以便段提交后确认回执/失败退回。
func (b *turnBuffer) addInjects(items []pendingInjection) {
	for _, it := range items {
		parts := append([]conversation.Part(nil), it.parts...)
		b.content = append(b.content, conversation.Part{
			Kind: conversation.PartInject,
			Inject: &conversation.InjectPart{
				Source: it.source,
				Trust:  it.trust,
				Parts:  parts,
			},
		})
		b.injects = append(b.injects, it)
	}
}

// dropLastInjects 撤回最近追加的 n 枚注入分片（请求未发出/失败时退回队列用）：
// 返回被撤回的 pendingInjection（保持到达序）；分片应位于 content 尾部，仍按序安全移除。
func (b *turnBuffer) dropLastInjects(n int) []pendingInjection {
	if n <= 0 || len(b.injects) == 0 {
		return nil
	}
	if n > len(b.injects) {
		n = len(b.injects)
	}
	start := len(b.injects) - n
	dropped := append([]pendingInjection(nil), b.injects[start:]...)
	b.injects = b.injects[:start]
	removed := 0
	for i := len(b.content) - 1; i >= 0 && removed < n; i-- {
		if b.content[i].Kind == conversation.PartInject {
			b.content = append(b.content[:i], b.content[i+1:]...)
			removed++
		}
	}
	return dropped
}

// onlyInjects 缓冲是否只有注入分片、没有任何模型产出（段不提交，注入退回队列）。
func (b *turnBuffer) onlyInjects() bool {
	if len(b.injects) == 0 {
		return false
	}
	if b.text.Len() > 0 || b.thinking.Len() > 0 || b.thinkSig != "" || len(b.server) > 0 {
		return false
	}
	for _, p := range b.content {
		if p.Kind != conversation.PartInject {
			return false
		}
	}
	return true
}

// empty 缓冲是否没有任何可提交内容。
func (b *turnBuffer) empty() bool {
	return len(b.content) == 0 && len(b.server) == 0 && b.text.Len() == 0 &&
		b.thinking.Len() == 0 && b.thinkSig == ""
}

// inFlight 未提交缓冲的只读投影（轮间 buildRequest 用）：合成 assistant 节点，
// 不进树、仅本次请求可见；已定稿段 + 当前轮 builder（防御性并入，正常轮界为空）。
func (b *turnBuffer) inFlight() conversation.Message {
	parts := make([]conversation.Part, len(b.content), len(b.content)+2+len(b.server))
	copy(parts, b.content)
	if b.thinking.Len() > 0 || b.thinkSig != "" {
		parts = append(parts, conversation.Part{
			Kind: conversation.PartThinking, Text: b.thinking.String(), Signature: b.thinkSig,
		})
	}
	for i := range b.server {
		parts = append(parts, conversation.Part{Kind: conversation.PartServer, Server: &b.server[i]})
	}
	if b.text.Len() > 0 {
		parts = append(parts, conversation.Part{Kind: conversation.PartText, Text: b.text.String()})
	}
	return conversation.Message{ID: b.id, Role: conversation.RoleAssistant, Content: parts}
}

// commit 组装 Turn 终态节点（每 Turn 恰一次）：parent 取提交时的 Head——mid-turn 的
// compact 摘要会前移 Head，节点挂到最新 Head 之下保持路径线性。收场轮的半截思考/正文
// 经 sealRound 幂等定稿；半截工具调用从未进缓冲（非 done 终态不执行工具，§10）。
func (b *turnBuffer) commit(parent conversation.MessageID, now time.Time, outcome conversation.Outcome, model string) conversation.Message {
	b.sealRound()
	return conversation.Message{
		ID:        b.id,
		Parent:    parent,
		Role:      conversation.RoleAssistant,
		Content:   b.content,
		Outcome:   outcome,
		Model:     model,
		Usage:     b.usage,
		CreatedAt: now,
	}
}

// callAssembler 按 Index 聚合流式工具调用分片（port.ToolCallDelta → tool.Call）。
type callAssembler struct {
	order   []int
	byIndex map[int]*tool.Call
}

// add 累积一批分片。
func (a *callAssembler) add(deltas []port.ToolCallDelta) {
	if len(deltas) == 0 {
		return
	}
	if a.byIndex == nil {
		a.byIndex = map[int]*tool.Call{}
	}
	for _, d := range deltas {
		c, ok := a.byIndex[d.Index]
		if !ok {
			c = &tool.Call{}
			a.byIndex[d.Index] = c
			a.order = append(a.order, d.Index)
		}
		if d.ID != "" {
			c.ID = tool.CallID(d.ID)
		}
		if d.Name != "" {
			c.Name = d.Name
		}
		if d.ArgsDelta != "" {
			c.Args = append(c.Args, d.ArgsDelta...)
		}
	}
}

// finalize 按 Index 升序返回聚合结果。
func (a *callAssembler) finalize() []tool.Call {
	if len(a.order) == 0 {
		return nil
	}
	idx := append([]int(nil), a.order...)
	sort.Ints(idx)
	out := make([]tool.Call, 0, len(idx))
	for _, i := range idx {
		out = append(out, *a.byIndex[i])
	}
	return out
}
