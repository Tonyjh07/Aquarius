package boot

// 按 provider 路由（D382）：请求模型名里带 provider 前缀时，这次请求归那一家。
//
// 位置在**降级装饰器外面**：每家 provider 有自己的内链（单价、tokenizer、审计、重试），
// 路由只回答「这次归哪家」，不改链里任何一条规则。链头可以热切（`/model provider/model`
// 与设置窗「设为主」都落到同一处写回），切换只换一个原子指针，装饰链不重建——重建会把
// 正在跑的请求连同它们已经打开的流一起换掉。

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"

	"github.com/Tonyjh07/Aquarius/internal/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// providerRouter port.LLM 的路由层：`provider/model` 走该 provider 当链头的链，
// 裸名走当前链头。链头之外的 provider 一律按名字判——前缀是不是 provider 由配置决定，
// 不认识的词就是模型名的一部分（见 splitRef）。
type providerRouter struct {
	chains  map[string]port.LLM // provider 名 → 以它为链头的链（自己 + 配置里的降级项）
	known   map[string]bool
	primary string
	head    atomic.Pointer[string]
}

var _ port.LLM = (*providerRouter)(nil)

// newProviderRouter 组装路由表；chains 至少要含 primary（装配根保证：缺密钥的主家
// 也装一条占位链，否则启动期就没有「当前链」可指）。
func newProviderRouter(chains map[string]port.LLM, primary string) *providerRouter {
	r := &providerRouter{chains: chains, known: make(map[string]bool, len(chains)), primary: primary}
	for name := range chains {
		r.known[name] = true
	}
	cur := primary
	r.head.Store(&cur)
	return r
}

// setHead 热切链头（`/model provider/model` 成功后调用）。名字必须是已装配的 provider；
// 调用方先校验过配置里确实有它，这里再挡一次「有声明但客户端没建起来」的情况。
func (r *providerRouter) setHead(name string) error {
	if name == "" {
		return nil // 裸名切换不动链头
	}
	if r.chains[name] == nil {
		return errors.New(i18n.Tf("model.err_provider_unavailable", "provider", name))
	}
	cur := name
	r.head.Store(&cur)
	return nil
}

// headName 当前链头（运行态）。
func (r *providerRouter) headName() string {
	if p := r.head.Load(); p != nil {
		return *p
	}
	return r.primary
}

// chain 当前链头那条链；链头意外缺席时回落到 primary（装配期已经保证它在）。
func (r *providerRouter) chain() port.LLM {
	if c := r.chains[r.headName()]; c != nil {
		return c
	}
	return r.chains[r.primary]
}

// Generate 解析请求里的 provider 前缀 → 选链 → 把裸模型名交给该链。
// 前缀点名了一家但这家没有可用链（密钥缺失、客户端没建起来）时明确报因，不回落到
// 别家：发到另一个端点只会得到一个看不懂的 400。
func (r *providerRouter) Generate(ctx context.Context, req port.GenerateRequest) (port.Stream, error) {
	provider, model := splitRef(req.Model, r.known)
	if provider == "" {
		provider = r.headName()
	}
	chain := r.chains[provider]
	if chain == nil {
		return nil, errors.New(i18n.Tf("model.err_provider_unavailable", "provider", provider))
	}
	req.Model = model
	return chain.Generate(ctx, req)
}

// Models 当前链头的可用清单（`/model` 无参展示；链头换了，清单跟着换）。
func (r *providerRouter) Models(ctx context.Context) ([]port.ModelInfo, error) {
	if c := r.chain(); c != nil {
		return c.Models(ctx)
	}
	return nil, errors.New(i18n.T("model.unwired"))
}

// CountTokens 计数转发到当前链头（三级计数链②，D26）：不实现的话 app 会静默回落到
// 通用估算，长会话的体积估算与截断水位都跟着变粗。
func (r *providerRouter) CountTokens(ctx context.Context, text string) (int, error) {
	c, ok := r.chain().(port.TokenCounter)
	if !ok {
		return 0, errors.New(i18n.T("tool.err.no_counter"))
	}
	return c.CountTokens(ctx, text)
}

// providerTag 给清单里的模型打上 provider 标（D382）：`/model` 与设置窗要按// `provider/model` 展示，用户抄下来的名字能直接喂回命令。只改 Models 的返回，
// 生成路径原样透传。
type providerTag struct {
	name  string
	inner port.LLM
}

var _ port.LLM = providerTag{}

func newProviderTag(name string, inner port.LLM) providerTag {
	return providerTag{name: name, inner: inner}
}

func (t providerTag) Generate(ctx context.Context, req port.GenerateRequest) (port.Stream, error) {
	return t.inner.Generate(ctx, req)
}

// Models 服务端清单只报名字（`/models` 不带归属），归属由装配根补——一家一条链，
// 这一层天然知道自己是哪家。插件模型不经过这一层，所以 Provider 留空。
func (t providerTag) Models(ctx context.Context) ([]port.ModelInfo, error) {
	infos, err := t.inner.Models(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]port.ModelInfo, len(infos))
	copy(out, infos)
	for i := range out {
		if out[i].Provider == "" {
			out[i].Provider = t.name
		}
	}
	return out, nil
}

// ---------- 运行态模型位置 ----------

// modelRun 运行态模型位置（D382）：请求此刻发往哪家、用哪个模型名。启动时取自配置；
// `/model provider/model` 与设置窗切换之后只改这里——w.cfg.Model 是启动快照，下次启动
// 才轮到它（能力位、上下文预算、压缩阈值都按它算，所以切换后提示「重启按新家重算」）。
type modelRun struct {
	Provider, Model string
}

// currentRun 取运行态位置；原子槽未初始化（早于 bootstrap 的测试路径）时回落到配置。
func (w *wiring) currentRun() modelRun {
	if p := w.runModel.Load(); p != nil {
		return *p
	}
	return modelRun{Provider: w.cfg.Model.primaryName(), Model: w.cfg.Model.Name}
}

// switchModel 模型切换的唯一写回点：解析引用 → 校验 → 写盘 → 切运行态。
//
// 顺序是有意的：先写盘再切运行态，写失败时请求还发在老地方（与 /permission 同一套
// 「写回失败不动运行态」）。一次 persistConfig 同时写 primary 与 name，不会留下
// 「主家换了、模型名还指着旧家」的半个状态。
//
// 返回的引用里 Provider 空 = 这次只给了裸名（调用方据此提示「斜杠没被当成 provider」）。
func (w *wiring) switchModel(raw string) (port.ModelRef, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return port.ModelRef{}, errors.New(i18n.T("usage.model"))
	}
	provider, model := w.cfg.Model.splitModelRef(raw)
	if provider != "" && w.router != nil && w.router.chains[provider] == nil {
		// 配置里有这一家，但它的客户端没建起来（缺密钥、端点写错）：明确报因，别让
		// 请求带着这家的模型名发到当前那家去。
		return port.ModelRef{}, errors.New(i18n.Tf("model.err_provider_unavailable", "provider", provider))
	}
	if err := w.persist.persistModelRef(provider, model); err != nil {
		return port.ModelRef{}, err
	}
	w.setRunModel(provider, model)
	return ref(provider, model), nil
}

// setRunModel 切运行态位置（写盘成功之后才调）。provider 空 = 只换模型名，链头不动。
func (w *wiring) setRunModel(provider, model string) {
	if provider == "" {
		provider = w.currentRun().Provider
	}
	w.runModel.Store(&modelRun{Provider: provider, Model: model})
	if w.router != nil {
		_ = w.router.setHead(provider) // 上面已校验过链存在；这里只换指针
	}
}
