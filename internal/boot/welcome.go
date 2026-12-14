package boot

// 欢迎 / 首次运行引导的装配根侧（D141/§15.7）：三步向导的数据面
// （uigui.WelcomeManager 实现）+ 「配置不完整」的装配前判定 + 向导窗宿主（可注入，
// 测试不真开窗）。
//
// 判定规则（D141）：**阻断启动** = primary 或任一 fallback 的 api_key 经
// port.Secrets 取不到；**不阻断** = 密钥可用、只是 `ui.welcomed` 缺失（正常启动、
// 启动后自动开一次欢迎窗，见 assemble_ui.go）。探测走端口、不直读 os.Getenv，且
// **不打印明文警告**——警告只在 resolveAPIKey 的真实构造路径发一次（D35）。

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/adapter/llm"
	"github.com/Tonyjh07/Aquarius/internal/adapter/secretbin"
	"github.com/Tonyjh07/Aquarius/internal/adapter/uigui"
	"github.com/Tonyjh07/Aquarius/internal/i18n"
	"github.com/Tonyjh07/Aquarius/internal/legal"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// setupWindowRunner 装配前向导窗宿主：默认 = uigui.RunSetupWindow（真窗）；测试换假实现
// ——首跑/缺密钥路径的测试不得真开窗（仓库既有先例：messageBox / notifySenderImpl）。
var setupWindowRunner = uigui.RunSetupWindow

// welcomeManager uigui.WelcomeManager 的装配根实现（D141）。
type welcomeManager struct {
	cfgPath string
	secrets port.Secrets     // D151/D161：读链（库 → 同名环境变量）
	bin     *secretbin.Store // D161：界面明文密钥的写入口（nil = 未接线）
	stderr  io.Writer        // D35 明文警告出口（os.Stderr；测试可注入）
	hotkey  string           // ui.hotkey（教程页展示用；空 = Alt+A）
	// onStore 明文真的写进密钥库后的回调（S9-6b/D163）：递增密钥库快照 Revision，
	// 让别处（设置窗「密钥库」页）也能看见新条目。
	onStore func()
}

// Issues 末页「启动前检查」（D278）：按此刻的配置重跑装配前那段探测，一句一条。
//
// 与开窗前的 missingKeys 是同一个判据，区别只在**什么时候问**：开窗前那次只用来决定
// 「要不要开窗」（以及取消时报因），句子会随那时的语言定死；末页这次由窗体在进页时
// 现问，于是语言是用户在第 1 页选过的那一种，「还缺什么」也出现在该出现的位置。
func (m *welcomeManager) Issues() []string {
	cfg, err := loadConfig(m.cfgPath)
	if err != nil {
		return nil // 读不了配置不是「缺密钥」，装配期会以读配置的错误报因
	}
	return missingKeys(context.Background(), &cfg.Model, m.secrets)
}

// Snapshot 欢迎窗快照（开窗现取；**密钥不回显**）：primary provider 三项 + 标记。
// 读失败/无 provider 返回零值（不阻断开窗，Q10 同规则）。
func (m *welcomeManager) Snapshot() uigui.WelcomeSnapshot {
	snap := uigui.WelcomeSnapshot{Hotkey: m.hotkey}
	cfg, err := loadConfig(m.cfgPath)
	if err != nil {
		return snap
	}
	snap.Lang = cfg.UI.Lang              // D278 第 1 页：空 = auto
	snap.Consent = cfg.UI.ConsentVersion // D278 决策 4：0 = 从未同意
	p := cfg.Model.primaryProvider()
	if p == nil {
		snap.Welcomed = cfg.UI.Welcomed
		return snap // 空态（D278 决策 3）：没有 provider 可填，页 3 从空白开始
	}
	snap.KeyReady = apiKeyGap(context.Background(), *p, m.secrets) == ""
	snap.Provider = p.Name
	snap.BaseURL = p.BaseURL
	names := make([]string, 0, len(p.Models))
	for _, e := range p.Models {
		names = append(names, e.Name)
	}
	snap.Models = joinCSV(names)
	snap.Welcomed = cfg.UI.Welcomed
	return snap
}

// Apply 写回（D141）：覆盖 `model.providers[0]`（无关键保留，规则同
// providerManager.Apply）+ primary + `ui.welcomed`。两处一致性补丁：
//   - primary 改名 → 清理该名在 fallback 内的悬挂引用（否则下次启动 normalize fail-fast）；
//   - `model.name` 不在新 models 内（含空）→ 改写为 models[0]（否则旧模型名会被发给新
//     端点，向导「首个 = 缺省请求模型」的名分失约）。
func (m *welcomeManager) Apply(p uigui.WelcomePatch) error {
	name := strings.TrimSpace(p.Provider)
	baseURL := strings.TrimSpace(p.BaseURL)
	models := splitCSV(p.Models)
	switch {
	case name == "":
		return errors.New(i18n.T("cmd.welcome.err.provider_required"))
	case baseURL == "":
		return errors.New(i18n.T("cmd.welcome.err.base_url_required"))
	case len(models) == 0:
		return errors.New(i18n.T("cmd.welcome.err.models_required"))
	}
	// 密钥先写进密钥库（config 写回之前，D151/D161）：填的是明文写进本机库、config 只留引用；
	// 填的是引用则照写。写库失败整体放弃，不留「config 已是引用、库里没有值」的半个状态。
	keyRef, err := welcomeKeyRef(m, name, p.APIKey)
	if err != nil {
		return err
	}
	return persistConfig(m.cfgPath, func(generic map[string]any) {
		model := modelSection(generic)
		old, _ := model["providers"].([]any)
		entry := map[string]any{}
		if len(old) > 0 {
			if first, ok := old[0].(map[string]any); ok {
				for k, v := range first {
					entry[k] = v // 无关键保留（Q10 规则：tokenizer / unsupported_params / 未知键不丢）
				}
			}
		}
		entry["name"] = name
		entry["base_url"] = baseURL
		base, _ := old[0].(map[string]any)
		entry["keys"] = welcomeKeys(base, keyRef) // 空 = 保持原值（D35 只写不回显）
		entry["models"] = welcomeModels(base, models)
		// 首条 = 本次填写；其余条目原样保留（只覆盖 providers[0]）。
		names := map[string]bool{name: true}
		rest := make([]any, 0, len(old))
		for _, pv := range old[min(1, len(old)):] {
			rest = append(rest, pv)
			if pm, ok := pv.(map[string]any); ok {
				if n, _ := pm["name"].(string); n != "" {
					names[n] = true
				}
			}
		}
		model["providers"] = append([]any{entry}, rest...)
		model["primary"] = name
		if fbs, ok := model["fallback"].([]any); ok {
			kept := make([]any, 0, len(fbs))
			for _, fb := range fbs {
				pm, ok := fb.(map[string]any)
				if !ok {
					continue
				}
				prov, _ := pm["provider"].(string)
				if names[prov] && !(prov == name && pm["model"] == model["name"]) {
					kept = append(kept, fb) // 悬挂引用（改名/删除）清理
				}
			}
			model["fallback"] = kept
		}
		if cur, _ := model["name"].(string); cur == "" || !slices.Contains(models, cur) {
			model["name"] = models[0]
		}
		uiSec, _ := generic["ui"].(map[string]any)
		if uiSec == nil {
			uiSec = map[string]any{}
			generic["ui"] = uiSec
		}
		uiSec["welcomed"] = true
		// 同意是随这次保存留痕的（D278 决策 4）：勾选 + 保存 = 同意这一版正文。
		if p.ConsentVersion > 0 {
			uiSec["consent_version"] = p.ConsentVersion
		}
	})
}

// welcomeKeyRef 欢迎窗密钥写入规则（D161 落点①）：明文 → 写进本机密钥库、返回
// `secret:<名>` 引用；引用 → 原样保留；空 → 返回 ""（保持原值）。
// 键名沿用 providers[0] 现有引用名（改名不 churn），否则按 provider 名生成。
// 明文真的写进密钥库时回调 onStore（S9-6b/D163：递增密钥库快照 Revision）。
func welcomeKeyRef(m *welcomeManager, name, typed string) (string, error) {
	if strings.TrimSpace(typed) == "" {
		return "", nil
	}
	origRef := ""
	if cfg, err := loadConfig(m.cfgPath); err == nil && len(cfg.Model.Providers) > 0 {
		origRef = cfg.Model.Providers[0].keyRefs()[0]
	}
	ref, err := storePlaintextKey(context.Background(), m.bin, name, origRef, typed)
	if err != nil {
		return "", err
	}
	if m.onStore != nil && !strings.HasPrefix(strings.TrimSpace(typed), "secret:") {
		m.onStore()
	}
	return ref, nil
}

// welcomeKeys 欢迎窗密钥写回（规则同 writeKeys，但欢迎窗只编辑第一把）：原条目的
// 密钥池原样保留（label / 后续槽位记忆不丢），keyRef 非空时覆盖**第一把**的 api_key。
// 空 = 保持原值（D35 只写不回显）。
func welcomeKeys(base map[string]any, keyRef string) []any {
	var keys []any
	if base != nil {
		if old, ok := base["keys"].([]any); ok {
			keys = append(keys, old...)
		}
	}
	if keyRef != "" {
		if len(keys) == 0 {
			keys = []any{map[string]any{"api_key": keyRef}}
		} else if pm, ok := keys[0].(map[string]any); ok {
			pm["api_key"] = keyRef
		}
	}
	if keys == nil {
		keys = []any{} // 空数组而非 null：键存在但为空 = 一条缺省引用（读侧同一套规则）
	}
	return keys
}

// welcomeModels 欢迎窗模型条目写回（规则同 writeModels，但欢迎窗只给名字表）：按名字
// 继承原条目的能力位与上下文窗口（欢迎窗不编辑这些）；新增的名字从空起步。顺序以本次
// 编辑为准。
func welcomeModels(base map[string]any, names []string) []any {
	byName := map[string]map[string]any{}
	if base != nil {
		if old, ok := base["models"].([]any); ok {
			for _, mv := range old {
				if pm, ok := mv.(map[string]any); ok {
					if n, _ := pm["name"].(string); n != "" {
						byName[n] = pm
					}
				}
			}
		}
	}
	out := make([]any, 0, len(names))
	for _, n := range names {
		if pm, ok := byName[n]; ok {
			out = append(out, pm)
			continue
		}
		out = append(out, map[string]any{"name": n})
	}
	return out
}

// Test 连通性测试（规则同 providerManager.Test）：以 patch 构造一次性 client（8s 超时）
// 拉 /models。APIKey 空 = 取 config 内 providers[0] 原值，再走 D35 解析。
func (m *welcomeManager) Test(p uigui.WelcomePatch) error {
	_, err := m.Models(p)
	return err
}

// Models 拉取模型列表（欢迎窗「获取模型」按钮，D153）：去重保序，只读。
func (m *welcomeManager) Models(p uigui.WelcomePatch) ([]string, error) {
	ref := p.APIKey
	if ref == "" {
		if cfg, err := loadConfig(m.cfgPath); err == nil && len(cfg.Model.Providers) > 0 {
			ref = cfg.Model.Providers[0].keyRefs()[0]
		}
	}
	key, err := resolvePatchKey(context.Background(), strings.TrimSpace(p.Provider), ref, m.secrets)
	if err != nil {
		return nil, err
	}
	client, err := llm.New(llm.Config{
		BaseURL:    strings.TrimSpace(p.BaseURL),
		APIKey:     key,
		HTTPClient: &http.Client{Timeout: 8 * time.Second},
	})
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	infos, err := client.Models(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(infos))
	seen := make(map[string]bool, len(infos))
	for _, mi := range infos {
		name := strings.TrimSpace(mi.Name)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out, nil
}

// SetConsent 仅写回 `ui.consent_version`（D278 决策 4：条款改版后只重过第 2 页）。
// 不动 provider、不动 welcomed——这次只补一条同意记录。
func (m *welcomeManager) SetConsent(version int) error {
	if version <= 0 {
		return errors.New(i18n.T("cmd.welcome.err.consent_version"))
	}
	return persistConfig(m.cfgPath, func(generic map[string]any) {
		uiSec, _ := generic["ui"].(map[string]any)
		if uiSec == nil {
			uiSec = map[string]any{}
			generic["ui"] = uiSec
		}
		uiSec["consent_version"] = version
	})
}

// MarkWelcomed 仅置 `ui.welcomed`（用户显式关闭 = 已看，不再自动弹，D141）。
func (m *welcomeManager) MarkWelcomed() error {
	return persistConfig(m.cfgPath, func(generic map[string]any) {
		uiSec, _ := generic["ui"].(map[string]any)
		if uiSec == nil {
			uiSec = map[string]any{}
			generic["ui"] = uiSec
		}
		uiSec["welcomed"] = true
	})
}

// SetLang 写回 `ui.lang`（D278 第 1 页，向导内当场生效、写入磁盘供下次启动）。
// 归一与启动期 i18n.Parse 同一个解析器：存得进去的值必定过得了下次启动的校验，
// 而空串一律写成 "auto"（与设置窗那条写回同规则，不留「键不存在」的第三种写法）。
func (m *welcomeManager) SetLang(lang string) error {
	sel, err := i18n.Parse(lang)
	if err != nil {
		return err
	}
	return persistConfig(m.cfgPath, func(generic map[string]any) {
		uiSec, _ := generic["ui"].(map[string]any)
		if uiSec == nil {
			uiSec = map[string]any{}
			generic["ui"] = uiSec
		}
		uiSec["lang"] = string(sel)
	})
}

// apiKeyGap 密钥可解析性探测（D141，装配前）：空值回落默认引用与 resolveAPIKey 同规则；
// 明文恒可解析（**不打警告**——警告只在真实构造路径发一次，D35）；引用型经 port.Secrets
// 按名取用（先本机密钥库、再同名环境变量；不直读 os.Getenv，端口契约优先，D151/D161）。
// D173 密钥池：**任一把**能取到就算可用（轮换本来就是为「某把用完」准备的），
// 全取不到才报因，报第一把的错。
// 返回 "" = 可用。
func apiKeyGap(ctx context.Context, p providerConfig, sec port.Secrets) string {
	var first string
	for _, ref := range p.keyRefs() {
		ref = strings.TrimSpace(ref)
		if ref == "" {
			// 与 resolveAPIKey 共用同一个常量：两处手写默认引用，换默认 provider 时必漏一处。
			ref = defaultSecretRef
		}
		if !strings.HasPrefix(ref, "secret:") {
			return ""
		}
		name, err := secretName(ref)
		if err != nil {
			if first == "" {
				first = i18n.Tf("cmd.welcome.key.ref_invalid", "provider", strconv.Quote(p.Name), "err", err)
			}
			continue
		}
		if _, err := sec.Get(ctx, name); err != nil {
			if first == "" {
				first = i18n.Tf("cmd.welcome.key.fetch_failed", "provider", strconv.Quote(p.Name), "err", err)
			}
			continue
		}
		return ""
	}
	return first
}

// missingKeys 装配前「配置不完整」判定（D141）：primary 与 fallback[] 逐条探测密钥。
// 非空即阻断启动（gui 走向导窗，其余形态 fatal 报因）。
func missingKeys(ctx context.Context, m *modelConfig, sec port.Secrets) []string {
	var out []string
	seen := map[string]bool{}
	check := func(p *providerConfig) {
		if p == nil || seen[p.Name] {
			return
		}
		seen[p.Name] = true
		if gap := apiKeyGap(ctx, *p, sec); gap != "" {
			out = append(out, gap)
		}
	}
	if len(m.Providers) > 0 {
		check(m.primaryProvider())
	}
	for _, fb := range m.Fallback {
		check(m.byName(fb.Provider))
	}
	return out
}

// setupWizard 装配前向导窗（D141/§15.7）：gui 且「需要引导」时，**先于内核装配**开独立向导窗
// ——保存 → 重新读配置（重跑 bootstrap 的读配置段）→ 同进程继续启动。只尝试一次：向导后仍
// 不完整即 fatal 报因，不循环弹窗。
// tui/repl 不走窗（首跑已在 bootstrap 打指引退出；密钥缺失仍走 buildLLMs 的 fatal 报因）。
//
// 「需要引导」= **缺密钥 或 `ui.welcomed` 未置位**（D263，扩自 D210 的「首跑」）。welcomed 是
// 「引导完成」的持久标记，firstRun 只说明「配置文件刚生成」：跳过过的后续启动（标记仍缺位）
// 若不接管，主窗起来又会自动弹应用内欢迎窗，两窗同屏。
//
// 跳过（取消）按密钥两分（D263）：密钥可用 = 置位标记（用户显式关闭 = 已看，与应用内跳过
// 同规则）后照常启动；密钥取不到 = 程序起不来，可见报因（双击启动时 stderr 不可达，D114，
// 经系统消息框呈现）后退出 0——不再静默消失。
//
// 返回 (退出码, 是否结束 run)。
func (w *wiring) setupWizard(ctx context.Context, dataDir, profileFlag, modelName, baseURL string) (int, bool) {
	if w.role != RoleFull || w.cfg.UI.Kind != "gui" || w.setupTried {
		return 0, false
	}
	issues := missingKeys(ctx, &w.cfg.Model, w.secrets)
	// 条款改版（D278 决策 4）：已同意的版本低于当前正文版本时，**只重过第 2 页**。
	// 用「低于」而不是「不等于」：用户从新版本回退到旧二进制时不该又被要求读一遍。
	consentGap := w.cfg.UI.ConsentVersion < legal.Version
	// 只为同意而来：引导早已走完、配置也齐全（首跑或缺密钥时走的是完整五页）。
	consentOnly := consentGap && len(issues) == 0 && w.cfg.UI.Welcomed
	// 空态（D278 决策 3）：一条 provider 都没有时 issues 也是空的——没有「缺什么」可报。
	// 这时**不**强开向导：跳过（welcomed）就是已看，用户随时能在设置窗补上；每次启动都
	// 弹一次向导不叫「不阻断」，叫唠叨。首跑仍会被 welcomed 缺位带进来。
	if len(issues) == 0 && w.cfg.UI.Welcomed && !consentGap {
		return 0, false
	}
	w.setupTried = true
	mgr := &welcomeManager{
		cfgPath: w.cfgPath, secrets: w.secrets, bin: w.secretsBin,
		stderr: w.stderr, hotkey: w.cfg.UI.Hotkey,
		onStore: func() { w.secretsRev.Add(1) }, // S9-6b/D163：明文写进密钥库后递增快照 Revision
	}
	outcome, err := setupWindowRunner(uigui.SetupRequest{
		Theme:       w.cfg.UI.Theme,
		Mgr:         mgr,
		NeedKey:     len(issues) > 0,
		ConsentOnly: consentOnly,
	})
	if err != nil {
		return fatal(w.stderr, "%s", i18n.Tf("cmd.welcome.err.wizard", "err", err)), true
	}
	if outcome != uigui.SetupDone {
		if consentOnly {
			// 不同意新版条款 = 不能用：这不是「配置不全」，没有「下次再说」这条路。
			msg := i18n.T("cmd.welcome.consent_declined")
			fmt.Fprintf(w.stderr, "%s\n", msg)
			notifyFatal(msg) // 双击启动时 stderr 不可达（D114）
			return 0, true
		}
		if len(issues) == 0 {
			// 密钥可用：跳过 = 已看。置位失败不阻断启动——下次启动再引导一次。
			if err := mgr.MarkWelcomed(); err == nil {
				w.cfg.UI.Welcomed = true
			}
			return 0, false
		}
		// 现探一次再成句：用户在窗里切过语言（`i18n.Use` 是进程级的，关窗后仍然生效），
		// 开窗前拼好的那几句是旧语言；这里重新问一遍，报因与用户刚看的界面同一种语言。
		if got := mgr.Issues(); len(got) > 0 {
			issues = got
		}
		msg := i18n.Tf("cmd.welcome.cancelled",
			"issues", strings.Join(issues, i18n.T("cmd.welcome.issues_sep")))
		fmt.Fprintf(w.stderr, "%s\n", msg)
		notifyFatal(msg) // 双击启动时 stderr 不可达（D114），经系统消息框呈现
		return 0, true
	}
	if err := w.bootstrap(dataDir, profileFlag, modelName, baseURL); err != nil {
		if errors.Is(err, errFirstRun) {
			return 0, true
		}
		return fatal(w.stderr, "%v", err), true
	}
	// 同意是使用的先决条件（D278 决策 2）：窗里已经把「以后再说」拦回条款页，这里再
	// 兜一道——交回 Done 却没有留下同意记录，就按未同意处理，而不是默默放行。
	if w.cfg.UI.ConsentVersion < legal.Version {
		msg := i18n.T("cmd.welcome.consent_declined")
		fmt.Fprintf(w.stderr, "%s\n", msg)
		notifyFatal(msg)
		return 0, true
	}
	// Done 的不变量是「已引导」（D263）：真实宿主由 Apply / 跳过置位，这里收口兜底——
	// 标记缺位就补上，不让双窗问题从「交回 Done 却没置位」这个口子回来。
	if !w.cfg.UI.Welcomed {
		if err := mgr.MarkWelcomed(); err == nil {
			w.cfg.UI.Welcomed = true
		}
	}
	// 这里**不再**拦「配完仍不完整」（D278 决策 3，改判 D141）：第 3 页的「稍后配置」就是
	// 交回 Done 而不写 provider，跳过不该在最后一步被另一句报错挡住。真缺东西时启动后的
	// 第一条消息会说清楚（空态 → `cmd.asm.err.no_provider`；有 provider 缺密钥 → 装配期的
	// `cmd.asm.err.no_key`）。
	return 0, false
}

// 编译期接口核对。
var _ uigui.WelcomeManager = (*welcomeManager)(nil)
