//go:build !nogui

package boot

// 装配前向导窗（D141/§15.7）：只有带图形的构建才开窗；无图形产物走
// welcome_setup_nogui.go 的桩。

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/adapter/uigui"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/common/legal"
)

// setupWindowRunner 装配前向导窗宿主：默认 = uigui.RunSetupWindow（真窗）；测试换假实现
// ——首跑/缺密钥路径的测试不得真开窗（仓库既有先例：messageBox / desktopNotifierFrom）。
var setupWindowRunner = uigui.RunSetupWindow

// needsConsent 任一份文档的已同意版本落后于当前正文（旧单版本键按两份同版读取）。
func (w *wiring) needsConsent() bool {
	terms, privacy := w.cfg.UI.consentVersions()
	return terms < legal.TermsVersion || privacy < legal.PrivacyVersion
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
	// 条款改版（D278 决策 4）：已同意的版本低于当前正文时，**只重过第 2 页**。
	// 用「低于」而不是「不等于」：用户从新版本回退到旧二进制时不该又被要求读一遍。
	consentGap := w.needsConsent()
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
		onStore: func() { w.secretsRev.Add(1) }, // D163：明文写进密钥库后递增快照 Revision
	}
	outcome, err := setupWindowRunner(uigui.SetupRequest{
		Theme:       w.cfg.UI.Theme,
		ThemePreset: w.cfg.UI.ThemePreset,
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
	if w.needsConsent() {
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
