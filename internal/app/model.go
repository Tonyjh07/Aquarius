package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// ModelLink 降级链上的一环（D173：`/model` 逐项标注用）。
type ModelLink struct {
	Provider, Model string
	Caps            port.ModelCaps
	Primary         bool
}

// ModelStatus 当前模型服务的静态规则快照（D173/D177：`/model` 与 `/think` 的展示依据）。
// 四项都是**启动期确定、运行态不热切**的事实（切换模型 = 重启生效），所以一次取回，
// 而不是拆成四个回调各问一次。
type ModelStatus struct {
	// Provider 当前生效的 provider 名；空 = 未声明（省略该行）。
	Provider string
	// Caps 整条降级链的生效能力（整链取与）。nil = 装配根未声明能力——
	// 这时展示面改从 Chain 推导，与「服务端不报模态、能力只来自配置」同一套规则。
	Caps *port.ModelCaps
	// Chain 降级链逐环快照；空 = 未声明（省略降级链与「谁拉低了整链」两段）。
	Chain []ModelLink
	// Budget 上下文预算规则；零值 = 未声明（Effective 为 0 时该行不显示）。
	Budget ContextBudget
	// Pending 运行态已经切到与启动快照不同的位置（D382）：请求按新位置发，但能力位、
	// 上下文预算、压缩阈值仍是启动那套，重启之后才按新家重算。为真时展示面补一句，
	// 否则用户会以为切完就全生效了。
	Pending bool
}

// ModelCatalog 模型服务面（`/model` 的读侧）：可用清单 + 静态规则快照。
// 装配根把配置与 LLM 适配器适配到此接口；nil 时 `/model` 报「未配置模型服务」。
type ModelCatalog interface {
	// Models 服务端可用模型列表（经配置补能力位与单价）。
	Models(ctx context.Context) ([]port.ModelInfo, error)
	// Current 当前生效 provider/能力/降级链/预算的静态快照。
	Current() ModelStatus
}

// ModelProbe 能力探测面（`/model probe`，D174）：真请求、真花钱，故只由显式命令触发。
// 与 ModelCatalog 分开：读侧是纯查询，探测是带副作用的用户动作（同 Skills / SkillAdmin 的分法）。
type ModelProbe interface {
	// Probe 探测指定模型的能力（model 空 = 当前模型），判定明确的位写回配置。
	Probe(ctx context.Context, model string) (ProbeReport, error)
}

// ModelSwitcher 模型切换写回（`/model <name>`，D32 / D382）：把新模型写进 config，
// 带 `provider/model` 的写法同时换主家（一次写盘、一起生效）。成功后由命令面热切换
// Agent。与 ModelCatalog 分开的理由同上——写回是副作用，读侧是查询；与 ModelProbe
// 分开是因为两者出错时用户看到的命令不同。
type ModelSwitcher interface {
	// PersistModel 把切换后的模型写回 config；失败时命令面不动运行态。
	// 返回的引用里 Provider 空 = 这次只给了裸名（仍指当前那家），调用方据此提示。
	PersistModel(name string) (port.ModelRef, error)
}

// ContextBudget 上下文预算的可读规则（D177：`/model` 展示用）。三处消费者（压缩阈值、
// /usage 占用、硬保底截断）用的是同一个 Effective，这里只解释 Effective 从哪儿来。
type ContextBudget struct {
	// Effective 实际生效的预算 tokens。
	Effective int
	// ModelWindow 当前模型声明的窗口；0 = 未声明（预算完全来自全局上限）。
	ModelWindow int
	// GlobalLimit 全局上限（limits.max_context_tokens）。
	GlobalLimit int
}

// ProbeReport 一次能力探测的结果（D174）：逐项结论 + 是否写回了配置。
// 探测请求的构造与判定在适配器（协议相关），这里只负责定位目标与呈现。
type ProbeReport struct {
	Provider string
	Model    string
	Results  []port.ProbeResult
	// Written 本次是否把判定明确的几位写回了配置（true = 重启后生效）。
	Written bool
}

// status 当前模型服务的静态规则快照；模型服务未接线时返回零值（各项都不显示，
// 与「未声明就省略该行」同一套规则）。
func (s *Session) status() ModelStatus {
	if s.models == nil {
		return ModelStatus{}
	}
	return s.models.Current()
}

// execModel /model [name] | /model probe [name]（§7.3，D32/D174）：
// 无参 = 当前 provider（D173）+ 当前模型 + 生效能力 + 上下文窗口（D177）+
// LLM.Models() 可用列表（能力/单价标注）；
// 有参 = 先写回 config（同 /permission 的原子写回模式）再 Agent 内热切换；
// probe 子命令 = 实测能力并写回判定明确的结果（D174）。
func (s *Session) execModel(ctx context.Context, args []string) (string, error) {
	if len(args) > 0 && strings.EqualFold(strings.TrimSpace(args[0]), "probe") {
		return s.execProbe(ctx, args[1:])
	}
	if len(args) == 0 {
		if s.models == nil {
			return "", errors.New("session: " + i18n.T("model.unwired"))
		}
		models, err := s.models.Models(ctx)
		if err != nil {
			return "", wrapSession("model.err_list", err)
		}
		return formatModels(s.agent.modelName(), s.models.Current(), models), nil
	}
	if len(args) != 1 || strings.TrimSpace(args[0]) == "" {
		return "", errors.New(i18n.T("usage.model"))
	}
	name := strings.TrimSpace(args[0])
	if s.modelSwitch == nil {
		return "", errors.New("session: " + i18n.T("model.switch_unwired"))
	}
	// 先持久化再热切换（同 /permission 规则：写回失败不动运行态）。带 provider 的写法
	// 由装配根一次写回 primary 与 name，Agent 只认模型名——路由在请求层按前缀选家。
	ref, err := s.modelSwitch.PersistModel(name)
	if err != nil {
		return "", wrapSession("agent.err_persist", err)
	}
	s.agent.setModel(ref.Model)
	shown := ref
	if shown.Provider == "" {
		shown.Provider = s.status().Provider
	}
	msg := i18n.Tf("model.switched", "model", shown.String())
	if ref.Provider == "" && strings.Contains(name, "/") {
		// 斜杠前那段不是已声明的 provider：整串按模型名处理。这句话必须说——静默下去，
		// 用户会以为自己切到了那一家，实际请求还发在当前这家的端点上。
		msg += "\n" + i18n.Tf("model.slash_bare", "name", name)
	}
	return msg, nil
}

// formatModels /model 无参输出：provider 行（D173，未声明时省略）+ 当前模型行 +
// 上下文预算行（D177）+ 生效能力行（D173 整链取与）+ 降级链逐环标注（哪一环拉低了
// 能力）+ 可用清单（能力/单价标注）。
func formatModels(current string, st ModelStatus, models []port.ModelInfo) string {
	var b strings.Builder
	if st.Provider != "" {
		b.WriteString(i18n.Tf("model.current_provider", "provider", st.Provider) + "\n")
	}
	// 模型行写成 `provider/model`（D382）：这个形态能直接抄回去当参数，也能一眼看出
	// 请求发的是哪家——填了别家的模型名却没换端点，正是这次要消掉的那个坑。
	b.WriteString(i18n.Tf("model.current", "model",
		port.ModelRef{Provider: st.Provider, Model: current}.String()) + "\n")
	if st.Pending {
		// 请求已经按新位置发，但能力位/预算/压缩阈值还是启动那套（会话构造时就定了）。
		b.WriteString(i18n.T("model.pending_restart") + "\n")
	}
	// 上下文窗口（D177）：预算 = min(模型窗口, 全局上限)。不显示的话，用户看到压缩
	// 提前触发只会以为是 bug——窗口比全局小时必须说明是模型侧在压。
	if line := formatBudget(st.Budget); line != "" {
		b.WriteString(line + "\n")
	}
	// 服务端不报模态，能力只来自配置；不显示的话，用户只能靠"发张图试试"来发现该能力关着。
	var effective port.ModelCaps
	haveCaps := false
	if st.Caps != nil {
		effective = *st.Caps
		haveCaps = true
		b.WriteString(i18n.Tf("model.caps", "caps", formatCaps(effective)) + "\n")
	}
	links := st.Chain
	// 逐环标注（D173）：链上任一模型缺某项，整链就按缺该项处理；不指出是哪一环，
	// 用户只能一个个去猜（「加一条弱模型」的代价必须是可见的）。
	if !haveCaps && len(links) > 0 {
		effective = links[0].Caps
		for _, l := range links[1:] {
			effective.Tools = effective.Tools && l.Caps.Tools
			effective.Reasoning = effective.Reasoning && l.Caps.Reasoning
			effective.Vision = effective.Vision && l.Caps.Vision
		}
		haveCaps = true
	}
	if haveCaps {
		var off []string
		if !effective.Tools {
			off = append(off, i18n.T("model.cap_tools"))
		}
		if !effective.Reasoning {
			off = append(off, i18n.T("model.cap_reasoning"))
		}
		if !effective.Vision {
			off = append(off, i18n.T("model.cap_vision"))
		}
		if len(off) > 0 {
			cause := ""
			if culprits := narrowLinks(links, effective); len(culprits) > 0 {
				cause = i18n.Tf("model.culprit", "names", strings.Join(culprits, i18n.T("model.list_sep")))
			}
			b.WriteString("  " + i18n.Tf("model.caps_off",
				"caps", strings.Join(off, i18n.T("model.list_sep")), "cause", cause) + "\n")
		}
	}
	if len(links) > 1 {
		b.WriteString(i18n.T("model.chain") + "\n")
		for i, l := range links {
			fmt.Fprintf(&b, "  %d. %s / %s [%s]\n", i+1, l.Provider, l.Model, formatCaps(l.Caps))
		}
	}
	if len(models) == 0 {
		return b.String() + i18n.T("model.no_list")
	}
	b.WriteString(i18n.Tf("model.list_head", "n", len(models)) + "\n")
	for _, m := range models {
		b.WriteString("  " + port.ModelRef{Provider: m.Provider, Model: m.Name}.String())
		// 服务端列表不带能力位（零值 = 未知），只在确实声明了才标注。
		if marks := capsMarks(m.Caps); len(marks) > 0 {
			fmt.Fprintf(&b, " [%s]", strings.Join(marks, "/"))
		}
		// 单价（D205/D392）：符号按**这条模型自己的币种**取——同一份清单里可以既有按
		// 美元报价的、也有按人民币报价的，写死一个 $ 就把后者的数读大了七倍多。
		if m.Cost.Declared() {
			sym := port.CurrencySymbol(m.Cost.Currency)
			b.WriteString(" " + i18n.Tf("model.cost",
				"in", sym+fmt.Sprintf("%g", m.Cost.In),
				"out", sym+fmt.Sprintf("%g", m.Cost.Out)))
		}
		b.WriteByte('\n')
	}
	return strings.TrimRight(b.String(), "\n")
}

// execProbe /model probe [name]（D174 规则三）：手动发起的能力探测。
// 探测是真请求、真花钱，所以绝不自动跑；结果只写回「判定明确」的位。
func (s *Session) execProbe(ctx context.Context, args []string) (string, error) {
	if s.prober == nil {
		return "", errors.New("session: " + i18n.T("model.probe_unwired"))
	}
	if len(args) > 1 {
		return "", errors.New(i18n.T("usage.model_probe"))
	}
	name := ""
	if len(args) == 1 {
		name = strings.TrimSpace(args[0])
	}
	report, err := s.prober.Probe(ctx, name)
	out := formatProbe(report)
	if err != nil {
		if out != "" {
			return out, wrapSession("model.err_probe", err)
		}
		return "", wrapSession("model.err_probe", err)
	}
	return out, nil
}

// formatProbe 探测结果（D174）：三项一行一项，写清判定与依据；没结论的要说明「未改动」，
// 否则用户会以为「探测过了 = 支持」。
func formatProbe(r ProbeReport) string {
	if r.Model == "" && len(r.Results) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(i18n.Tf("model.probe_head", "provider", r.Provider, "model", r.Model) + "\n")
	for _, res := range r.Results {
		label := probeLabel(res.Capability)
		b.WriteString("  " + label + ": " + probeVerdictLabel(res.Verdict))
		if res.Reason != "" {
			b.WriteString(i18n.Tf("model.probe_reason", "reason", res.Reason))
		}
		b.WriteString(" · " + shortDuration(res.Elapsed) + "\n")
		if res.Verdict == port.ProbeSupported && res.Usage.OutputTokens > 0 {
			// 探测会花真钱，用量要让人看得到。
			b.WriteString("      " + i18n.Tf("model.probe_usage",
				"in", res.Usage.InputTokens, "out", res.Usage.OutputTokens) + "\n")
		}
	}
	if r.Written {
		b.WriteString(i18n.T("model.probe_written"))
	} else {
		b.WriteString(i18n.T("model.probe_unchanged"))
	}
	return b.String()
}

// probeLabel 能力名 → 界面用词（与 /model 的能力行同规则）。
func probeLabel(capability string) string {
	switch capability {
	case port.CapTools:
		return i18n.T("model.cap_tools")
	case port.CapReasoning:
		return i18n.T("model.cap_reasoning")
	case port.CapVision:
		return i18n.T("model.cap_vision")
	}
	return capability
}

// probeVerdictLabel 三态判定 → 界面用词。
func probeVerdictLabel(v port.ProbeVerdict) string {
	switch v {
	case port.ProbeSupported:
		return i18n.T("model.verdict_supported")
	case port.ProbeUnsupported:
		return i18n.T("model.verdict_unsupported")
	default:
		return i18n.T("model.verdict_unknown")
	}
}

// shortDuration 耗时（探测是人工操作，秒级足够；零值不显示）。
func shortDuration(d time.Duration) string {
	if d <= 0 {
		return i18n.T("model.elapsed_unknown")
	}
	return fmt.Sprintf("%.1fs", d.Seconds())
}

// narrowLinks 链上哪些环节比整链生效能力更宽（即这些环节自己有能力、被别的环节拖下来
// 才没用上）。空 = 没有环被拉低。
func narrowLinks(links []ModelLink, effective port.ModelCaps) []string {
	var out []string
	for _, l := range links {
		var lost []string
		if l.Caps.Tools && !effective.Tools {
			lost = append(lost, i18n.T("model.mark_tools"))
		}
		if l.Caps.Reasoning && !effective.Reasoning {
			lost = append(lost, i18n.T("model.mark_reasoning"))
		}
		if l.Caps.Vision && !effective.Vision {
			lost = append(lost, i18n.T("model.mark_vision"))
		}
		if len(lost) > 0 {
			out = append(out, i18n.Tf("model.link_narrowed", "provider", l.Provider, "model", l.Model,
				"lost", strings.Join(lost, i18n.T("model.list_sep"))))
		}
	}
	return out
}

// formatBudget 上下文预算行（D177）：写清生效值，以及是谁决定的。
func formatBudget(cb ContextBudget) string {
	if cb.Effective <= 0 {
		return ""
	}
	switch {
	case cb.ModelWindow <= 0:
		return i18n.Tf("model.budget_global_only", "effective", humanTokens(cb.Effective))
	case cb.ModelWindow <= cb.GlobalLimit || cb.GlobalLimit <= 0:
		return i18n.Tf("model.budget_model",
			"effective", humanTokens(cb.Effective),
			"window", humanTokens(cb.ModelWindow),
			"limit", humanTokens(cb.GlobalLimit))
	default:
		return i18n.Tf("model.budget_global",
			"effective", humanTokens(cb.Effective),
			"window", humanTokens(cb.ModelWindow))
	}
}

// humanTokens token 数 → 「1M / 256k」这类紧凑写法（整除才缩，否则原样）。
func humanTokens(n int) string {
	if n >= 1000000 && n%1000000 == 0 {
		return fmt.Sprintf("%dM", n/1000000)
	}
	if n >= 1000 && n%1000 == 0 {
		return fmt.Sprintf("%dk", n/1000)
	}
	return fmt.Sprint(n)
}

// formatCaps 能力位 → 「工具/思考/图片」或「（三项均未声明）」。
func formatCaps(c port.ModelCaps) string {
	marks := capsMarks(c)
	if len(marks) == 0 {
		return i18n.T("model.caps_none")
	}
	return strings.Join(marks, " / ")
}

// capsMarks 能力位 → 短标记列表（顺序固定：工具、思考、图片）。
func capsMarks(c port.ModelCaps) []string {
	var marks []string
	if c.Tools {
		marks = append(marks, i18n.T("model.mark_tools"))
	}
	if c.Reasoning {
		marks = append(marks, i18n.T("model.mark_reasoning"))
	}
	if c.Vision {
		marks = append(marks, i18n.T("model.mark_vision"))
	}
	return marks
}
