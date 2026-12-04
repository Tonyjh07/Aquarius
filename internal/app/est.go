package app

import (
	"context"
	"math"
	"strings"
	"unicode"

	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// 三级 token 计数链（§7.1 轨2 / D26）：
//   ① 已发生的 → 服务端实测 usage（节点已记，/usage 直接汇总，不经本估算器）
//   ② 未发送的 → 适配器精确计数 port.TokenCounter（本地 tokenizer / count API），
//      实现即覆盖③；失败自然回落
//   ③ 通用估算（本文件）+ 服务端实测 usage 自校准（Calibrate 修正比值）
//
// 结构开销（消息角色分隔、模板定界符）按每条消息常数计入——业界通行做法
// （OpenAI cookbook 同法）；不实现 chat_template 渲染（D26 否决项）。

// 结构与估算常数：每条消息的固定开销与校准系数取这几档。
const (
	perMessageOverhead = 4 // 每条消息的结构开销（角色/模板定界符，token）
	calMin, calMax     = 0.5, 2.0
)

// DefaultCompactThreshold / DefaultMaxContextTokens Config 零值时的默认
// （§8 limits.compact_threshold=0.7、max_context_tokens=256000）。
// 两者都导出：装配根解析 context.manage 时要与 app 用同一个默认值，不能各写一遍。
const (
	DefaultCompactThreshold = 0.7
	// DefaultMaxContextTokens 上下文预算默认值（见上注）。取 256k 是注意力、成本与长程
	// 任务三者的平衡点：再小，一轮读几个文件就撞压缩；再大，长会话里早期的低相关历史
	// 会持续占着注意力与费用。这只是「想用多少」的上限，模型声明的窗口比该上限小时按窗口走
	// （装配预算 = min(两者)，见配置文档「上下文窗口」）。
	DefaultMaxContextTokens = 256000
)

// estimator 三级计数链的②③两层（①在树上，不经这里）。
type estimator struct {
	counter port.TokenCounter // ② 可选：适配器精确计数（覆盖估算）
	ratio   float64           // ③ 实测/估算 校准比值（仅作用于通用估算），clamp [0.5, 2]
}

// newEstimator 构造估算器；counter 可为 nil（纯估算）。
func newEstimator(counter port.TokenCounter) *estimator {
	return &estimator{counter: counter, ratio: 1.0}
}

// Estimate 估算一次请求的 token 占用，返回 (tokens, 是否精确计数②)。
// ②报错时静默回落③（计数失败不阻断对话）。
func (e *estimator) Estimate(ctx context.Context, req port.GenerateRequest) (int, bool) {
	payload, overhead := payloadOf(req)
	if e.counter != nil {
		if n, err := e.counter.CountTokens(ctx, payload); err == nil {
			return n + overhead, true
		}
	}
	n := estimateTokens(payload) + overhead
	return int(math.Ceil(float64(n) * e.ratio)), false
}

// Calibrate 用服务端实测 prompt tokens 校准③的估算比值（raw = 发送该请求时的原始估算）。
// raw<=0 或异常比值越界时收敛到 clamp 边界，保证估算始终落在合理带内。
func (e *estimator) Calibrate(raw, actual int) {
	if raw <= 0 || actual <= 0 {
		return
	}
	r := float64(actual) / float64(raw)
	switch {
	case r < calMin:
		r = calMin
	case r > calMax:
		r = calMax
	}
	e.ratio = r
}

// payloadOf 拼接请求的可计数文本（思考回传 + 思考块签名 + 消息内容 + 工具调用参数 + 工具声明），
// 返回文本与结构开销（每消息常数；图片字节不计入——按占位粗估已含在常数里）。
// 签名按整串计入（D175）：签名确实随请求发出去，只是模型侧不解析明文——估算规则要与发送
// 规则一致，否则 /usage 与压缩阈值会系统性低估。
func payloadOf(req port.GenerateRequest) (string, int) {
	var b strings.Builder
	for _, m := range req.Messages {
		if m.Reasoning != "" {
			b.WriteString(m.Reasoning)
			b.WriteByte('\n')
		}
		if m.ReasoningSignature != "" {
			b.WriteString(m.ReasoningSignature)
			b.WriteByte('\n')
		}
		for _, p := range m.Content {
			b.WriteString(p.Text)
			b.WriteByte('\n')
		}
		for _, call := range m.ToolCalls {
			b.Write(call.Args)
			b.WriteByte('\n')
		}
	}
	for _, s := range req.Tools {
		b.WriteString(s.Name)
		b.WriteByte('\n')
		b.WriteString(s.Description)
		b.WriteByte('\n')
		b.Write(s.Schema)
		b.WriteByte('\n')
	}
	return b.String(), perMessageOverhead * len(req.Messages)
}

// estimateTokens 通用字符估算（D26 ③）：ASCII ≈4 字符/token（OpenAI 官方规则）、
// CJK ≈1.5 字符/token、其余非 ASCII ≈2 字符/token。中文语料偏保守（宁早压缩勿撞上限）。
func estimateTokens(text string) int {
	var ascii, cjk, other int
	for _, r := range text {
		switch {
		case r < unicode.MaxASCII:
			ascii++
		case isCJK(r):
			cjk++
		default:
			other++
		}
	}
	f := float64(ascii)/4 + float64(cjk)/1.5 + float64(other)/2
	return int(math.Ceil(f))
}

// isCJK 汉字/假名/谚文判定（估算分语种用）。
func isCJK(r rune) bool {
	return unicode.Is(unicode.Han, r) ||
		unicode.Is(unicode.Hiragana, r) ||
		unicode.Is(unicode.Katakana, r) ||
		unicode.Is(unicode.Hangul, r)
}

// TrimOldest 硬保底截断的导出入口（D14/§7.1）：装配根的截断装饰器经闭包注入本函数，
// 装饰器（adapter 侧）不反向依赖 app。counter 可为 nil（纯通用估算③）；
// 超 target 从最旧处裁剪，约束与调用时机同 trimOldest（保 leading system 与最近、
// 不留前导孤儿 tool）。tools 变参随估算计入（§14 遗留：工具声明 1–2k tokens 不得漏算，
// 否则 trim 恰在带工具的请求上裁不足）。返回 (保留消息, 省略条数)。
func TrimOldest(ctx context.Context, counter port.TokenCounter, msgs []port.PromptMessage, target int, tools ...tool.Spec) ([]port.PromptMessage, int) {
	return newEstimator(counter).trimOldest(ctx, msgs, target, tools...)
}

// trimOldest 从最旧处裁剪消息直到估算低于 target（D21：压缩失败回退最旧裁剪——
// 保 leading system（persona/摘要）与最近消息、丢中间）。tools 变参随每次估算计入
// （工具声明是请求体积的一部分：只按消息文本估会在带工具的请求上裁不足，§14 遗留）。
// 约束：
//   - 至少保留 1 条非 system（保最近），例外是仅剩者为孤儿 tool——发不出去，继续裁；
//   - 不得留下"声明 assistant 已被裁掉"的前导孤儿 tool 结果（role=tool 打头的请求
//     必被服务端 400，兜底反而打断 Turn），允许最终裁到 0 条非 system（system-only
//     请求可发送，属极端兜底）。
//
// 返回 (保留序列, 省略条数)。
func (e *estimator) trimOldest(ctx context.Context, msgs []port.PromptMessage, target int, tools ...tool.Spec) ([]port.PromptMessage, int) {
	lead := 0
	for lead < len(msgs) && msgs[lead].Role == port.PromptSystem {
		lead++
	}
	if lead >= len(msgs) { // 全是 system：无可裁
		return msgs, 0
	}
	kept := append([]port.PromptMessage(nil), msgs...)
	omitted := 0
	nonSystem := func(ks []port.PromptMessage) int {
		n := 0
		for _, m := range ks[lead:] {
			if m.Role != port.PromptSystem {
				n++
			}
		}
		return n
	}
	isOrphanLead := func() bool { return lead < len(kept) && kept[lead].Role == port.PromptTool }
	for {
		est, _ := e.Estimate(ctx, port.GenerateRequest{Messages: kept, Tools: tools})
		if est < target {
			break
		}
		if nonSystem(kept) <= 1 && !isOrphanLead() {
			break // 保至少 1 条非 system；孤儿 tool 不算有效保留
		}
		kept = append(kept[:lead:lead], kept[lead+1:]...)
		omitted++
	}
	// 无条件清理前导孤儿 tool：其声明 assistant 已被裁掉（或本就在水位之上）。
	for isOrphanLead() {
		kept = append(kept[:lead:lead], kept[lead+1:]...)
		omitted++
	}
	return kept, omitted
}

// trimWithFloor 与 trimOldest 同一套裁剪规则，但 floor 及其之后的消息受保护，不参与裁剪。
// floor<=lead 时退化为 trimOldest（`keep_recent_turns=0`）；floor>=len(msgs) 时一条不裁。
// 保护区起点随删除平移，因此「最近 N 轮」始终指裁剪后的最近 N 轮。
func (e *estimator) trimWithFloor(ctx context.Context, msgs []port.PromptMessage, target, floor int, tools ...tool.Spec) ([]port.PromptMessage, int) {
	lead := 0
	for lead < len(msgs) && msgs[lead].Role == port.PromptSystem {
		lead++
	}
	if lead >= len(msgs) {
		return msgs, 0
	}
	if floor <= lead {
		return e.trimOldest(ctx, msgs, target, tools...)
	}
	kept := append([]port.PromptMessage(nil), msgs...)
	omitted := 0
	prot := floor // 保护区起点（随裁剪前的下标平移）
	nonSystem := func(ks []port.PromptMessage) int {
		n := 0
		for _, m := range ks[lead:] {
			if m.Role != port.PromptSystem {
				n++
			}
		}
		return n
	}
	isOrphanLead := func() bool { return lead < len(kept) && kept[lead].Role == port.PromptTool }
	for {
		est, _ := e.Estimate(ctx, port.GenerateRequest{Messages: kept, Tools: tools})
		if est < target || lead >= prot {
			break
		}
		if nonSystem(kept) <= 1 && !isOrphanLead() {
			break
		}
		kept = append(kept[:lead:lead], kept[lead+1:]...)
		omitted++
		prot--
	}
	for isOrphanLead() && lead < prot {
		kept = append(kept[:lead:lead], kept[lead+1:]...)
		omitted++
		prot--
	}
	return kept, omitted
}
