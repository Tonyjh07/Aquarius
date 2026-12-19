package boot

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/adapter/draftfs"
	"github.com/Tonyjh07/Aquarius/internal/adapter/httplink"
	"github.com/Tonyjh07/Aquarius/internal/adapter/repl"
	"github.com/Tonyjh07/Aquarius/internal/adapter/uitui"
	"github.com/Tonyjh07/Aquarius/internal/adapter/uiweb"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/i18n"
	"github.com/Tonyjh07/Aquarius/internal/inhistory"
	"github.com/Tonyjh07/Aquarius/internal/logging"
	"github.com/Tonyjh07/Aquarius/internal/port"
	"github.com/Tonyjh07/Aquarius/internal/uiapi"
)

// voiceInput 界面语音键（D179/D295）：录一段 → 按说话分段逐段转写 → 拼成一段文本回填。
//
// 界面的回填口只有一个文本框，而分段产出的是一组文本，所以这里按说话的段序用换行
// 接起来：用户在输入框里看到的仍是「刚才说的那段话」，只是自然分了段。不自动发送
// （识别有误差，直接发送等于替用户按回车）。
func (w *wiring) voiceInput(ctx context.Context) (string, error) {
	if w.mic == nil {
		return "", errors.New(i18n.T("cmd.asm.err.voice_input_unwired"))
	}
	texts, _, err := w.mic.Listen(ctx, 0)
	if err != nil {
		return "", err
	}
	return strings.Join(texts, "\n"), nil
}

// voiceSlot 界面语音键槽（D179）：语音识别没装配就给 nil。
//
// 摄取器本身总会建出来（`/mic` 靠摄取器报因，入口不该静默消失），所以「可有语音键」
// 不能拿摄取器是否为空来判——那样麦克风键会在一台根本没配语音的机器上照样亮着，
// 按下去只会得到「语音识别未配置」。界面据此保持发送键。
func (w *wiring) voiceSlot() func(context.Context) (string, error) {
	if w.asr == nil {
		return nil
	}
	return w.voiceInput
}

// previewVoice 设置窗「语音」页试听（D179）：用表单草稿的音色/描述/风格合成一句并
// 播放；服务与模型来自启动装配（这两项保存后重启才生效，与「模型服务」页同规则）。
func (w *wiring) previewVoice(req port.SpeechRequest) error {
	if w.ttsSynth == nil {
		return errors.New(i18n.T("cmd.asm.err.voice_preview_unconfigured"))
	}
	if w.blobs == nil || w.player == nil {
		return errors.New(i18n.T("cmd.asm.err.voice_player_unwired"))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	ref, err := w.ttsSynth.Synthesize(ctx, req)
	if err != nil {
		return err
	}
	rc, err := w.blobs.Get(ctx, ref)
	if err != nil {
		return fmt.Errorf("%s: %w", i18n.T("cmd.asm.err.read_synth_audio"), err)
	}
	defer rc.Close()
	return w.player.Play(ctx, ref, rc)
}

// settingsSnapshot 设置窗快照（§15.7/D60-D61）：config 文本键（文件即事实源）+
// 运行态（等级活槽与 Agent 访问器，同状态行规则）。
func (w *wiring) settingsSnapshot() uiapi.SettingsSnapshot {
	s := readTextSettings(w.cfgPath)
	s.Permission = w.focusLevel().String()
	s.Unattended = w.focusUnattended()
	if agent := w.agentPtr.Load(); agent != nil {
		s.Model = agent.CurrentModel()
		s.Think = agent.ThinkOn()
		s.Effort = agent.CurrentEffort()
	}
	// S11-7①/D176 规则三：降级链取**启动时载入的** config（链改动与 provider 变更同
	// 规则——重启生效），并现算链窄于当前模型的警示。
	s.Fallback = fallbackLinksOf(w.cfg.Model.Fallback)
	s.FallbackNote = w.cfg.Model.narrowNote()
	return s
}

// applySettings 设置窗写回：单一 patch 回调——文本键泛键改写 + 内核命令计划
// （设置窗经输入通道与键入同路径串行执行，壳内不旁路）。
func (w *wiring) applySettings(p uiapi.SettingsPatch) ([]port.Command, error) {
	// 联网与语音页填的明文密钥先转入密钥库、patch 里的 Key 换成引用（与 provider 页同一
	// 规则），再写入磁盘——否则同一次「填明文」在设置窗不同页面会得到不同结果。
	if err := w.storeWebKeys(&p); err != nil {
		return nil, err
	}
	if err := w.storeAudioKeys(&p); err != nil {
		return nil, err
	}
	if err := persistSettingsTextKeys(w.cfgPath, p); err != nil {
		return nil, fmt.Errorf("%s: %w", i18n.T("cmd.asm.err.write_back_config"), err)
	}
	// D204：采样参数热生效——从刚写回的 config 现算一份快照换上去，下一次请求就用新值
	// （逐模型覆盖也跟着刷新；降级目标那份在装配时定，随重启生效）。
	if p.SamplingSet {
		w.refreshSampling()
	}
	// D279：占位文字热生效——输入栏每帧取词，换槽即下一帧换字（不需要重启，与 ui.lang 相反）。
	w.setPlaceholder(p.Placeholder)
	// D179：音色与风格对此后的播报立即生效（服务与模型仍在启动装配时定，改动重启生效）。
	if w.ttsOut != nil {
		w.ttsOut.SetStyle(p.TTSVoice, p.TTSDesign, p.TTSStyle, p.TTSTags)
	}
	return settingsCommands(w.settingsSnapshot(), p), nil
}

// refreshSampling 重读 config 的 model 段、换掉采样快照（D204）。读失败/解析失败 = 保留
// 上一份——配置刚刚写成功，读不回来多半是外部并发改坏，不该让下一次请求发不出参数。
func (w *wiring) refreshSampling() {
	cfg, err := loadConfig(w.cfgPath)
	if err != nil {
		return
	}
	if err := cfg.Model.normalize(); err != nil {
		return
	}
	w.sampling.Store(cfg.Model.samplingTables())
}

// samplingFor Agent 每轮取采样参数的回调（D204）：按当前模型名在快照里查。
func (w *wiring) samplingFor(model string) port.Sampling {
	if t := w.sampling.Load(); t != nil {
		return t.For(model)
	}
	return w.cfg.Model.currentSampling()
}

// pendingInput 待发清单数据源（D272）：会话就绪前为 nil，界面按 nil 处理（照旧走输入
// 通道）。会话在 UI 构造之后才建，所以这里给的是回调而不是值。
func (w *wiring) pendingInput() port.Pending {
	if s := w.sessPtr.Load(); s != nil {
		return s.Pending()
	}
	return nil
}

// newUI 装配 UI 前端（D33/D43/D51）：Gio GUI（默认，§15）、bubbletea TUI
// （ui.kind=tui）或 repl（行式，测试/e2e 后端）——同权实现 uiFrontend，换壳不换核
// （D28 输出器装饰器自动继承）。TUI/GUI 状态行回调经 atomic 读 Agent（构造晚于
// UI 创建，事件循环并发读 → -race 必须）。
// uiStatus 底栏与输入栏读的状态快照（每帧现取）。抽成方法是为了让 newUI 的体积守住
// 函数体上限；语义上它就是 Options 里那个回调。
func (w *wiring) uiStatus() uiapi.Status {
	agent := w.agentPtr.Load()
	if agent == nil {
		return uiapi.Status{}
	}
	st := uiapi.Status{
		Model:      agent.CurrentModel(),
		Level:      w.focusLevel().String(),
		Effort:     agent.CurrentEffort(), // D34：effort 档位（off 时为空）
		Unattended: w.focusUnattended(),   // D185：状态行常驻标记 + 菜单勾选源
		// D82：logo 事实卡（§15.1/S1-1g）——D110 起为真实 profile 名，
		// 会话事实取 app 侧发布快照（无锁原子读，§15.5 同规则）。
		Profile: w.profileName,
	}
	if sess := w.sessPtr.Load(); sess != nil {
		st.Facts = sess.Facts()
		st.Mode = sess.ModeTier()           // MODE-2：输入栏 chip 的当前档
		st.ModeEnabled = sess.ModeEnabled() // 未启用工作档位的会话不画模式行/段
	}
	return st
}

func (w *wiring) newUI(stdin io.Reader, stdout io.Writer) error {
	// 服务器角色：界面在浏览器里，进程只起 HTTP + SSE 端点（协议 v1）。不开窗口、
	// 不依赖显示，`CGO_ENABLED=0` 的产物照样能跑。
	if w.role == RoleServer {
		return w.newServerUI()
	}
	kind := uiKindDefault(w.cfg.UI.Kind)
	// 服务器与其余固定角色不开图形界面：没有可依赖的显示，界面端要等远程协议。
	// 行式前端给出「能跑一轮」的最小入口，日志照常落盘。
	if w.role != RoleFull {
		kind = "repl"
	}
	switch kind {
	case "gui":
		w.ui = w.newGUIUI(stdin, stdout)
	case "tui":
		w.ui = uitui.New(uitui.Options{
			In:  stdin,
			Out: stdout,
			Status: func() uitui.Status {
				if agent := w.agentPtr.Load(); agent != nil {
					return uitui.Status{
						Model:      agent.CurrentModel(),
						Level:      w.focusLevel().String(),
						Effort:     agent.CurrentEffort(), // D34：effort 档位（off 时为空）
						Unattended: w.focusUnattended(),   // D185：状态行常驻标记
					}
				}
				return uitui.Status{}
			},
			Pending:      w.pendingInput,                     // D272：生成中键入的行停在清单里
			HistoryStore: w.inputHistory(),                   // 输入历史写入磁盘（与 GUI 同一份文件）
			Views:        pluginViews{reg: w.pluginRegistry}, // D346：/plugin view 打开的面板（行式界面渲染成文本）
			Keys:         w.keys,                             // §5.19：三键（启动时已校验；TUI 引导键回落 Alt+Enter）
		})
	default:
		w.ui = repl.New(stdin, stdout)
	}
	return nil
}

// newServerUI 服务器角色的界面端：起 HTTP + SSE 端点（协议 v1），界面在浏览器里。
//
// 监听地址来自命令行（-listen / -token）；非回环监听缺令牌由适配器直接拒绝启动——
// 这个进程能读写文件、起子进程，不能靠「忘了配」放行。
func (w *wiring) newServerUI() error {
	srv, err := httplink.New(httplink.Options{
		Addr:  w.listenAddr,
		Token: w.token,
		UI:    uiweb.Handler(),
		Session: func() conversation.ID {
			if s := w.sessPtr.Load(); s != nil {
				return s.LiveID()
			}
			return ""
		},
		Tree:     sessionTree{p: &w.sessPtr},
		Sessions: sessionList{p: &w.sessPtr},
		Status:   w.uiStatus,
		Busy: func() map[conversation.ID]bool {
			out := map[conversation.ID]bool{}
			if h := w.sessHostPtr.Load(); h != nil {
				for _, r := range h.snapshot() {
					if id := r.sess.LiveID(); id != "" {
						out[id] = r.busy()
					}
				}
			}
			return out
		},
		Settings: func() *httplink.SessionSettings {
			s := w.sessPtr.Load()
			if s == nil {
				return nil
			}
			e := s.EffectiveSettings()
			var think *bool
			if e.Think != nil {
				v := *e.Think
				think = &v
			}
			return &httplink.SessionSettings{
				Model: e.Model, ModelFrom: string(e.ModelFrom),
				Think: think, ThinkFrom: string(e.ThinkFrom),
				Effort: e.Effort, EffortFrom: string(e.EffortFrom),
				Permission: e.Permission.String(), PermFrom: string(e.PermFrom),
				PermCeiling: e.PermCeiling.String(),
				Unattended:  e.Unattended, UnattFrom: string(e.UnattFrom),
				MaxCtxTokens: e.MaxCtxTokens, MaxCtxFrom: string(e.MaxCtxFrom),
				Threshold: e.Threshold, ThresholdFrom: string(e.ThresholdFrom),
				Preset: e.Preset, PresetFrom: string(e.PresetFrom),
			}
		},
		LogTail: func(lines int) (string, error) {
			dir := logging.Dir(w.profileDir)
			files, err := logging.List(dir)
			if err != nil {
				return "", err
			}
			if len(files) == 0 {
				return "", nil
			}
			return logging.Tail(filepath.Join(dir, files[0].Name), lines)
		},
	})
	if err != nil {
		return err
	}
	w.ui = srv
	// 起来这件事要留一行日志：部署脚本与服务管理器据此判断「已经在听」。
	w.note(logging.LevelInfo, logging.Boot, "log.boot.listening", "log.act.start", "addr", srv.Addr())
	return nil
}

// draftStore 输入草稿的磁盘存储（`<profile>/drafts/`，D397）。惰性建：newUI 之后只有
// 界面这一个读写者，Store 自己带锁。
func (w *wiring) draftStore() *draftfs.Store {
	if w.drafts == nil {
		w.drafts = draftfs.Open(filepath.Join(w.profileDir, "drafts"))
	}
	return w.drafts
}

// inputHistory 输入历史的磁盘存储（`<profile>/input_history.jsonl`，D300）。
//
// 惰性建：newUI 只在 profile 就位之后调用一次，之后 GUI 与 TUI 拿的是同一个指针。
// 进程内只有这一个写者（提交发生在各自的事件循环），Store 自己带锁。
func (w *wiring) inputHistory() *inhistory.Store {
	if w.inputHist == nil {
		w.inputHist = inhistory.Open(filepath.Join(w.profileDir, "input_history.jsonl"))
	}
	return w.inputHist
}
