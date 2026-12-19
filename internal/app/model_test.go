package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// TestSessionModelCommand /model（D32）：无参列当前+可用清单（能力/单价标注），
// 有参先写回 config 再热切换；用法与未配置依赖报因。
func TestSessionModelCommand(t *testing.T) {
	store := newMemStore()
	s, _, _ := newTestSession(t, store)
	ctx := context.Background()

	// 未配置模型服务（Models 未接线）。
	if _, err := s.Handle(ctx, port.UserInput{Command: &port.Command{Name: "model"}}); err == nil ||
		!strings.Contains(err.Error(), i18n.T("model.unwired")) {
		t.Fatalf("err = %v, want 未配置模型服务", err)
	}

	cat := &fakeModels{models: []port.ModelInfo{
		{Name: "gpt-a", Caps: port.ModelCaps{Tools: true, Vision: true},
			Cost: port.ModelRate{In: 0.001, Out: 0.002}},
		{Name: "mini"},
	}}
	s.models = cat
	caps := port.ModelCaps{Tools: true, Reasoning: true, Vision: true}
	cat.setCaps(&caps)
	out, err := s.Handle(ctx, port.UserInput{Command: &port.Command{Name: "model"}})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	allMarks := []string{i18n.T("model.mark_tools"), i18n.T("model.mark_reasoning"), i18n.T("model.mark_vision")}
	for _, want := range []string{
		i18n.Tf("model.current", "model", "test-model"),
		i18n.Tf("model.caps", "caps", strings.Join(allMarks, " / ")),
		"gpt-a",
		"[" + strings.Join([]string{i18n.T("model.mark_tools"), i18n.T("model.mark_vision")}, "/") + "]",
		"$0.001/$0.002",
		"mini",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("/model 缺 %q: %s", want, out)
		}
	}
	// 未声明能力：逐项说明缺什么、去哪儿声明（服务端不报模态，用户没有别的途径知道）。
	none := port.ModelCaps{}
	cat.setCaps(&none)
	out, err = s.Handle(ctx, port.UserInput{Command: &port.Command{Name: "model"}})
	if err != nil {
		t.Fatalf("list(no caps): %v", err)
	}
	capsNone := i18n.Tf("model.caps", "caps", i18n.T("model.caps_none"))
	capsOff := "  " + i18n.Tf("model.caps_off",
		"caps", strings.Join([]string{i18n.T("model.cap_tools"), i18n.T("model.cap_reasoning"), i18n.T("model.cap_vision")}, i18n.T("model.list_sep")),
		"cause", "")
	if !strings.Contains(out, capsNone) || !strings.Contains(out, capsOff) {
		t.Fatalf("/model 未说明能力缺失: %s", out)
	} // 列表服务故障上抛。
	cat.listErr = errors.New("404")
	if _, err := s.Handle(ctx, port.UserInput{Command: &port.Command{Name: "model"}}); err == nil ||
		!strings.Contains(err.Error(), "404") {
		t.Fatalf("err = %v, want 404 上抛", err)
	}

	// 未配置写回。
	if _, err := s.Handle(ctx, port.UserInput{Command: &port.Command{Name: "model", Args: []string{"m2"}}}); err == nil ||
		!strings.Contains(err.Error(), i18n.T("model.switch_unwired")) {
		t.Fatalf("err = %v, want 未配置模型写回", err)
	}

	// 切换：先写回、后热切换。
	persist := &fakeModelSwitch{}
	s.modelSwitch = persist
	out, err = s.Handle(ctx, port.UserInput{Command: &port.Command{Name: "model", Args: []string{"gpt-x"}}})
	if err != nil || !strings.Contains(out, i18n.Tf("model.switched", "model", "gpt-x")) {
		t.Fatalf("switch = %q, %v", out, err)
	}
	// 解析两次是正常的：命令先校验，落进会话之后 applyResolved 再解析一次以决定路由。
	if len(persist.resolved) == 0 || persist.resolved[0] != "gpt-x" || s.agent.modelName() != "gpt-x" {
		t.Fatalf("persisted = %v, agent = %q", persist.resolved, s.agent.modelName())
	}

	// 解析失败不动运行态（同 /permission 的「写不进去就不动运行态」）。
	persist.err = errors.New("disk full")
	if _, err := s.Handle(ctx, port.UserInput{Command: &port.Command{Name: "model", Args: []string{"m3"}}}); err == nil ||
		!strings.Contains(err.Error(), "disk full") {
		t.Fatalf("err = %v, want disk full", err)
	}
	if s.agent.modelName() != "gpt-x" {
		t.Fatalf("解析失败不应切换: %s", s.agent.modelName())
	}

	// 用法错误。
	for _, args := range [][]string{{"a", "b"}, {" "}} {
		if _, err := s.Handle(ctx, port.UserInput{Command: &port.Command{Name: "model", Args: args}}); err == nil ||
			!strings.Contains(err.Error(), i18n.T("usage.model")) {
			t.Fatalf("args=%v err=%v, want 用法", args, err)
		}
	}
}

// TestModelCommandChainAnnotation D173：降级链拉低了能力时，/model 要指名是哪一环
// 失去的——否则用户只看到「工具关了」，得一个个去猜配置。
func TestModelCommandChainAnnotation(t *testing.T) {
	s, _, _ := newTestSession(t, newMemStore())
	cat := &fakeModels{
		status: ModelStatus{Provider: "a"},
		models: []port.ModelInfo{{Name: "m1"}},
	}
	s.models = cat
	primary := port.ModelCaps{Tools: true, Reasoning: true, Vision: true}
	weak := port.ModelCaps{Tools: true}
	cat.setCaps(&weak)
	cat.status.Chain = []ModelLink{
		{Provider: "a", Model: "m1", Caps: primary, Primary: true},
		{Provider: "b", Model: "mb", Caps: weak},
	}
	out, err := s.Handle(context.Background(), port.UserInput{Command: &port.Command{Name: "model"}})
	if err != nil {
		t.Fatalf("model: %v", err)
	}
	// 期望句按 formatModels 的组成方式从文案表拼：谁失去了什么、谁拉低整链。
	culprit := i18n.Tf("model.link_narrowed", "provider", "a", "model", "m1",
		"lost", strings.Join([]string{i18n.T("model.mark_reasoning"), i18n.T("model.mark_vision")}, i18n.T("model.list_sep")))
	cause := i18n.Tf("model.culprit", "names", culprit)
	for _, want := range []string{
		i18n.Tf("model.caps", "caps", i18n.T("model.mark_tools")),
		"  " + i18n.Tf("model.caps_off",
			"caps", strings.Join([]string{i18n.T("model.cap_reasoning"), i18n.T("model.cap_vision")}, i18n.T("model.list_sep")),
			"cause", cause),
		cause, // 逐环标注：谁本来有能力、因何没用上
		i18n.T("model.chain"),
		"1. a / m1 [" + strings.Join([]string{i18n.T("model.mark_tools"), i18n.T("model.mark_reasoning"), i18n.T("model.mark_vision")}, " / ") + "]",
		"2. b / mb [" + i18n.T("model.mark_tools") + "]",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("/model 缺 %q:\n%s", want, out)
		}
	}
}

// TestModelCommandBudget D177：/model 要说明上下文预算的生效值，以及该值是被模型窗口
// 还是全局上限压住的——压缩提前触发时用户得能看出原因。
func TestModelCommandBudget(t *testing.T) {
	s, _, _ := newTestSession(t, newMemStore())
	cat := &fakeModels{models: []port.ModelInfo{{Name: "m1"}}}
	s.models = cat
	one := port.ModelCaps{Tools: true}
	cat.setCaps(&one)

	cat.status.Budget = ContextBudget{Effective: 64000, GlobalLimit: 64000}
	out, err := s.Handle(context.Background(), port.UserInput{Command: &port.Command{Name: "model"}})
	if err != nil {
		t.Fatalf("model: %v", err)
	}
	if !strings.Contains(out, i18n.Tf("model.budget_global_only", "effective", humanTokens(64000))) {
		t.Fatalf("/model 未说明预算来源:\n%s", out)
	}

	cat.status.Budget = ContextBudget{Effective: 32000, ModelWindow: 32000, GlobalLimit: 200000}
	out, err = s.Handle(context.Background(), port.UserInput{Command: &port.Command{Name: "model"}})
	if err != nil {
		t.Fatalf("model: %v", err)
	}
	if !strings.Contains(out, i18n.Tf("model.budget_model",
		"effective", humanTokens(32000), "window", humanTokens(32000), "limit", humanTokens(200000))) {
		t.Fatalf("/model 未指出是模型窗口在压:\n%s", out)
	}

	cat.status.Budget = ContextBudget{Effective: 64000, ModelWindow: 128000, GlobalLimit: 64000}
	out, err = s.Handle(context.Background(), port.UserInput{Command: &port.Command{Name: "model"}})
	if err != nil {
		t.Fatalf("model: %v", err)
	}
	if !strings.Contains(out, i18n.Tf("model.budget_global",
		"effective", humanTokens(64000), "window", humanTokens(128000))) {
		t.Fatalf("/model 未指出是全局上限在压:\n%s", out)
	}
}

// TestModelProbeCommand D174 `/model probe`：逐项结论 + 「无结论 = 未改动」必须写清楚；
// 没注入探测能力时报因，且不误把 probe 当模型名切走。
func TestModelProbeCommand(t *testing.T) {
	s, _, _ := newTestSession(t, newMemStore())
	ctx := context.Background()

	if _, err := s.Handle(ctx, port.UserInput{Command: &port.Command{Name: "model", Args: []string{"probe"}}}); err == nil ||
		!strings.Contains(err.Error(), i18n.T("model.probe_unwired")) {
		t.Fatalf("err = %v, want 未配置能力探测", err)
	}

	var asked string
	cat := &fakeModels{report: ProbeReport{
		Provider: "p1", Model: "m1", Written: true,
		Results: []port.ProbeResult{
			{Capability: port.CapTools, Verdict: port.ProbeSupported, Reason: "模型发起了工具调用（probe_ping）",
				Elapsed: 800 * time.Millisecond, Usage: conversation.Usage{InputTokens: 12, OutputTokens: 5}},
			{Capability: port.CapReasoning, Verdict: port.ProbeInconclusive, Reason: "参数被接受，但回复里没有思考内容"},
			{Capability: port.CapVision, Verdict: port.ProbeUnsupported, Reason: "服务端拒绝（400）：image input is not supported"},
		},
	}}
	s.prober = cat
	out, err := s.Handle(ctx, port.UserInput{Command: &port.Command{Name: "model", Args: []string{"probe", "m2"}}})
	if err != nil {
		t.Fatalf("probe: %v", err)
	}
	asked = strings.Join(cat.probed, ",")
	if asked != "m2" {
		t.Fatalf("探测目标 = %q, want m2", asked)
	}
	for _, want := range []string{
		i18n.Tf("model.probe_head", "provider", "p1", "model", "m1"),
		i18n.T("model.cap_tools") + ": " + i18n.T("model.verdict_supported"),
		i18n.T("model.cap_reasoning") + ": " + i18n.T("model.verdict_unknown"),
		i18n.T("model.cap_vision") + ": " + i18n.T("model.verdict_unsupported"),
		"0.8s",
		i18n.Tf("model.probe_usage", "in", 12, "out", 5),
		i18n.T("model.probe_written"),
	} {
		if !strings.Contains(out, want) {
			t.Errorf("探测输出缺 %q:\n%s", want, out)
		}
	}

	// 无明确结论 = 明确告诉用户「没改」，别让人以为探过就生效了。
	cat.report = ProbeReport{Provider: "p1", Model: "m1", Results: []port.ProbeResult{
		{Capability: port.CapTools, Verdict: port.ProbeInconclusive, Reason: "5xx"},
	}}
	out, err = s.Handle(ctx, port.UserInput{Command: &port.Command{Name: "model", Args: []string{"probe"}}})
	if err != nil {
		t.Fatalf("probe: %v", err)
	}
	if !strings.Contains(out, i18n.T("model.probe_unchanged")) {
		t.Fatalf("无结论时应说明未改动:\n%s", out)
	}

	// 探测失败：已得结论照常呈现，错误一并上抛。
	cat.report = ProbeReport{Provider: "p1", Model: "m1", Results: []port.ProbeResult{
		{Capability: port.CapTools, Verdict: port.ProbeSupported},
	}}
	cat.probeErr = errors.New("boom")
	out, err = s.Handle(ctx, port.UserInput{Command: &port.Command{Name: "model", Args: []string{"probe"}}})
	if err == nil || !strings.Contains(err.Error(), "boom") ||
		!strings.Contains(out, i18n.T("model.cap_tools")+": "+i18n.T("model.verdict_supported")) {
		t.Fatalf("out=%q err=%v", out, err)
	}

	// 参数过多 = 用法错误。
	if _, err := s.Handle(ctx, port.UserInput{Command: &port.Command{Name: "model", Args: []string{"probe", "a", "b"}}}); err == nil ||
		!strings.Contains(err.Error(), i18n.T("usage.model_probe")) {
		t.Fatalf("err = %v, want 用法", err)
	}
}

// TestHumanTokens 窗口数值的紧凑写法：整 M / 整 k / 原样三档（1M 写成 1000k 没人看）。
func TestHumanTokens(t *testing.T) {
	for in, want := range map[int]string{
		1000000: "1M", 200000: "200k", 128000: "128k", 64000: "64k", 32000: "32k", 0: "0", 1500: "1500",
	} {
		if got := humanTokens(in); got != want {
			t.Errorf("humanTokens(%d) = %q, want %q", in, got, want)
		}
	}
}

// TestAgentModelHotSwitch /model 热切换后下一次生成请求即用新模型（D32）。
func TestAgentModelHotSwitch(t *testing.T) {
	llm := &scriptLLM{t: t, streams: []*scriptStream{
		textStream("r1"),
		textStream("r2"),
	}}
	rec := &recorder{}
	a := newAgent(t, llm, rec, Deps{}, Config{})
	c := newConv(t)
	ctx := context.Background()

	if err := a.Run(ctx, c); err != nil {
		t.Fatalf("run1: %v", err)
	}
	a.setModel("gpt-switched")
	if _, err := c.Append(conversation.RoleUser, []conversation.Part{
		{Kind: conversation.PartText, Text: "再来一次"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := a.Run(ctx, c); err != nil {
		t.Fatalf("run2: %v", err)
	}
	if got := llm.requests[0].Model; got != "test-model" {
		t.Fatalf("req0 model = %q, want test-model", got)
	}
	if got := llm.requests[1].Model; got != "gpt-switched" {
		t.Fatalf("req1 model = %q, want gpt-switched", got)
	}
	// 提交节点也记新模型。
	path := c.Path()
	last := path[len(path)-1]
	if last.Role == conversation.RoleAssistant && last.Model != "gpt-switched" {
		t.Fatalf("node model = %q, want gpt-switched", last.Model)
	}
}

// TestModelCommandNamespace D382：带 provider 的切换只把**裸名**交给 Agent——前缀归
// 请求层路由；回执写全 `provider/model`，用户一眼看得出请求会发到哪家。斜杠前那段不是
// 已声明的 provider 时（写回方回裸名）补一句说明，不让它静默变成另一个模型名。
func TestModelCommandNamespace(t *testing.T) {
	store := newMemStore()
	s, _, _ := newTestSession(t, store)
	ctx := context.Background()
	s.models = &fakeModels{status: ModelStatus{Provider: "b"}}
	sw := &fakeModelSwitch{ret: port.ModelRef{Provider: "b", Model: "shared"}}
	s.modelSwitch = sw

	out, err := s.Handle(ctx, port.UserInput{Command: &port.Command{Name: "model", Args: []string{"b/shared"}}})
	if err != nil {
		t.Fatalf("switch: %v", err)
	}
	if len(sw.resolved) == 0 || sw.resolved[0] != "b/shared" {
		t.Fatalf("解析的原文 = %v, want [b/shared]（解析归装配根）", sw.resolved)
	}
	if got := s.agent.modelName(); got != "shared" {
		t.Fatalf("Agent 模型名 = %q, want shared（前缀不进请求体）", got)
	}
	if want := i18n.Tf("model.switched", "model", "b/shared"); !strings.Contains(out, want) {
		t.Fatalf("回执 = %q, want 含 %q", out, want)
	}

	// 斜杠前不是 provider：写回方回裸名，回执要说明「整串按模型名处理」。
	s.modelSwitch = &fakeModelSwitch{ret: port.ModelRef{Model: "openrouter/llama-3"}}
	out, err = s.Handle(ctx, port.UserInput{Command: &port.Command{
		Name: "model", Args: []string{"openrouter/llama-3"},
	}})
	if err != nil {
		t.Fatalf("switch(bare slash): %v", err)
	}
	if want := i18n.Tf("model.slash_bare", "name", "openrouter/llama-3"); !strings.Contains(out, want) {
		t.Fatalf("回执 = %q, want 含 %q", out, want)
	}
}

// TestModelListNamespace /model 无参：模型行与清单都按 `provider/model` 展示；运行态与
// 启动快照不一致时补一句「能力位与预算要重启才按新家算」。
func TestModelListNamespace(t *testing.T) {
	store := newMemStore()
	s, _, _ := newTestSession(t, store)
	ctx := context.Background()
	s.models = &fakeModels{
		models: []port.ModelInfo{{Name: "shared", Provider: "b"}, {Name: "plugin-model"}},
		status: ModelStatus{Provider: "b", Pending: true},
	}
	out, err := s.Handle(ctx, port.UserInput{Command: &port.Command{Name: "model"}})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	for _, want := range []string{
		i18n.Tf("model.current", "model", "b/test-model"),
		i18n.T("model.pending_restart"),
		"  b/shared",
		"  plugin-model", // 插件模型不挂 provider：保持裸名
	} {
		if !strings.Contains(out, want) {
			t.Errorf("/model 缺 %q: %s", want, out)
		}
	}
}
