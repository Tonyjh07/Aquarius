package uigui

// shots_review_test.go 人眼走查用的离屏出图（默认跳过，与 showcase/diagram 同一套开关）：
//
//	AQ_SHOT=/c/Users/me/AppData/Local/Temp/shots go test ./internal/adapter/uigui -run TestReviewShots
//
// 两处本轮改动的界面：图块角上的「让 AI 重画」（画成的图与回落代码卡各一张），以及
// 设置窗「记忆」页（D372 上线后一直没做过人眼验收）。

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"gioui.org/gpu/headless"
	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

func TestReviewShots(t *testing.T) {
	dir := os.Getenv("AQ_SHOT")
	if dir == "" {
		t.Skip("设 AQ_SHOT=<目录> 才出图")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	shotRedraw(t, filepath.Join(dir, "redraw-light.png"), 900, false)
	shotRedraw(t, filepath.Join(dir, "redraw-narrow.png"), 460, false)
	shotRedraw(t, filepath.Join(dir, "redraw-dark.png"), 900, true)
	shotMemoryPage(t, filepath.Join(dir, "settings-memory.png"), []string{"memory-notes"})
	// 插件名很长时分段控件怎么摆，是本页唯一容易放不下的地方。
	shotMemoryPage(t, filepath.Join(dir, "settings-memory-long.png"),
		[]string{"memory-notes-with-a-very-long-plugin-name"})
	// MODE-2：设置窗「系统提示词」页页首的默认档与判据落位两行（浅色/深色）。
	shotPromptModePage(t, filepath.Join(dir, "settings-prompt-mode-light.png"), false)
	shotPromptModePage(t, filepath.Join(dir, "settings-prompt-mode-dark.png"), true)
	// MODE-2：胶囊首格的档位 chip 与点开后的三档列表。
	shotModeChip(t, filepath.Join(dir, "mode-chip-light.png"), 720, false, false)
	shotModeChip(t, filepath.Join(dir, "mode-chip-pick.png"), 720, false, true)
	shotModeChip(t, filepath.Join(dir, "mode-chip-dark.png"), 720, true, true)
	shotModeChipExpanded(t, filepath.Join(dir, "mode-chip-expanded.png"))
	// MODE-3：全放行确认卡（主窗与设置窗各一张，外加矮窗看正文滚动）。
	shotRisk(t, filepath.Join(dir, "risk-light.png"), 720, 460, false)
	shotRisk(t, filepath.Join(dir, "risk-dark.png"), 720, 460, true)
	shotRisk(t, filepath.Join(dir, "risk-narrow.png"), 460, 300, false)
	shotSettingsRisk(t, filepath.Join(dir, "risk-settings.png"))
	// HIST-1：历史窗遮罩的「分片」页签（收起态 / 展开思考与工具 / 深色）。
	shotOverlayParts(t, filepath.Join(dir, "overlay-parts-light.png"), false, false)
	shotOverlayParts(t, filepath.Join(dir, "overlay-parts-open.png"), false, true)
	shotOverlayParts(t, filepath.Join(dir, "overlay-parts-dark.png"), true, true)
}

// shotOverlayParts 历史窗遮罩分片页的出图：expanded = 展开思考片与成功工具片。
func shotOverlayParts(t *testing.T, path string, dark, expanded bool) {
	t.Helper()
	u := newHistUI(ovPartsTree(), fakeLister(nil))
	u.wins = newWinHost(nil)
	if dark {
		u.applyTheme("dark")
	} else {
		u.applyTheme("light")
	}
	st := newHistoryState(u)
	q := new(input.Router)
	histFrameFor(q, u, st)
	st.openOverlay(u, "a1", conversation.Fresh, overlayPageParts)
	if expanded {
		st.ov.folds[0] = true
		st.ov.folds[2] = true
	}
	for i := 0; i < 2; i++ {
		gtx, ops := frameGtxSize(q.Source(), 720, 560)
		historyFrame(gtx, u.th, u, st)
		q.Frame(ops)
		if i == 1 {
			snapOps(t, path, 720, 560, ops)
		}
	}
}

// shotModeChip 输入栏档位 chip 的出图：open = 三档列表展开。
func shotModeChip(t *testing.T, path string, w int, dark, open bool) {
	t.Helper()
	u := newFrameUI()
	u.wins = newWinHost(nil)
	if dark {
		u.applyTheme("dark")
	} else {
		u.applyTheme("light")
	}
	lv := "permissive"
	if dark {
		lv = "full-access" // 深色那张顺带验收最高权限档的警示色
	}
	u.opts.Status = func() Status { return Status{Mode: "B", Effort: "medium", Level: lv} }
	u.pillAlpha = 1 // 无帧循环推进淡入时间线，这里直接给终值
	u.followTail = true
	u.m.addMsg(blockUser, "把这批改动收个尾", "u1")
	u.m.addMsg(blockAssistant, "好，我先看还剩什么。", "a1")
	q := new(input.Router)
	h := 360
	for i := 0; i < 2; i++ {
		gtx, ops := frameGtxSize(q.Source(), w, h)
		u.layout(gtx)
		q.Frame(ops)
	}
	u.modePickOpen = open
	gtx, ops := frameGtxSize(q.Source(), w, h)
	u.layout(gtx)
	q.Frame(ops)
	gtx, ops = frameGtxSize(q.Source(), w, h)
	u.layout(gtx)
	q.Frame(ops)
	gtx, ops = frameGtxSize(q.Source(), w, h)
	u.layout(gtx)
	q.Frame(ops)
	snapOps(t, path, w, h, ops)
}

// shotRisk 危险档确认卡的出图：主窗在卡背后照常摆着，看遮罩与卡片的关系。
func shotRisk(t *testing.T, path string, w, h int, dark bool) {
	t.Helper()
	u := newFrameUI()
	u.wins = newWinHost(nil)
	if dark {
		u.applyTheme("dark")
	} else {
		u.applyTheme("light")
	}
	u.opts.Status = func() Status { return Status{Mode: "B", Effort: "medium", Level: "strict"} }
	u.pillAlpha = 1
	u.followTail = true
	u.m.addMsg(blockUser, "帮我清一下构建缓存", "u1")
	u.m.addMsg(blockAssistant, "这个要动到系统目录，先说一声。", "a1")
	q := new(input.Router)
	for i := 0; i < 2; i++ {
		gtx, ops := frameGtxSize(q.Source(), w, h)
		u.layout(gtx)
		q.Frame(ops)
	}
	u.risk.ask(func(bool) {})
	gtx, ops := frameGtxSize(q.Source(), w, h)
	u.layout(gtx)
	q.Frame(ops)
	gtx, ops = frameGtxSize(q.Source(), w, h)
	u.layout(gtx)
	q.Frame(ops)
	snapOps(t, path, w, h, ops)
}

// redrawReply 一张画得出的图 + 一张渲染层不支持的类型（后者回落代码卡，两处都该有重画钮）。
const redrawReply = `先看这张：

` + "```mermaid\n" + diagramFlow + "\n```" + `

这张渲染不了（回落代码卡 + 说明，按钮照样要有）：

` + "```mermaid\nmindmap\n  root((主题))\n    分支一\n```" + `
`

// shotRedraw 带节点 ID 的对话截图：没有 ID 的草稿不画按钮，走 addMsg 才有。
func shotRedraw(t *testing.T, path string, w int, dark bool) {
	t.Helper()
	u := newFrameUI()
	u.wins = newWinHost(nil)
	if dark {
		u.applyTheme("dark")
	} else {
		u.applyTheme("light")
	}
	u.followTail = false
	u.m.addMsg(blockUser, "画个流程图", "u1")
	u.m.addMsg(blockAssistant, redrawReply, "a1")
	q := new(input.Router)
	h := 1100
	for i := 0; i < 2; i++ {
		gtx, ops := frameGtxSize(q.Source(), w, h)
		u.layout(gtx)
		q.Frame(ops)
	}
	if ch := int(u.contentH) + 180; ch < h {
		h = max(ch, 320)
	}
	gtx, ops := frameGtxSize(q.Source(), w, h)
	u.layout(gtx)
	q.Frame(ops)
	snapOps(t, path, w, h, ops)
}

// shotSettingsRisk 设置窗里的同一枚卡：叠在权限选择器之上（选到全放行时选择器不关）。
func shotSettingsRisk(t *testing.T, path string) {
	t.Helper()
	u := newHeadless(t, Options{
		Settings:      func() SettingsSnapshot { return fillSnapshot() },
		ApplySettings: func(SettingsPatch) ([]port.Command, error) { return nil, nil },
	})
	restoreLight(t)
	f := newSettingsForm(u)
	f.page = 0 // 常规页：权限字段在这里
	f.pick.open = true
	f.pick.title = i18n.T("ui.page.general.perm_label")
	f.pick.field = &f.perm
	f.risk.ask(func(bool) {})
	q := new(input.Router)
	w, h := 860, 620
	for i := 0; i < 2; i++ {
		gtx, ops := frameGtxSize(q.Source(), w, h)
		settingsFrame(frameWith(gtx, ops), testTheme(), u, f)
		q.Frame(ops)
	}
	gtx, ops := frameGtxSize(q.Source(), w, h)
	settingsFrame(frameWith(gtx, ops), testTheme(), u, f)
	q.Frame(ops)
	snapOps(t, path, w, h, ops)
}

// fakeMemAdmin 记忆页的数据面替身：选中内置、给定已启用的插件候选。
type fakeMemAdmin struct {
	set     string
	plugins []string
}

func (f *fakeMemAdmin) MemoryOptions() MemoryOptions {
	return MemoryOptions{Source: "builtin", Active: "builtin", Plugins: f.plugins}
}

func (f *fakeMemAdmin) SetMemorySource(source string) error { f.set = source; return nil }

// shotMemoryPage 设置窗「记忆」页：分段控件在长插件名下的行宽是本轮要走查的点。
func shotMemoryPage(t *testing.T, path string, plugins []string) {
	t.Helper()
	mem := &fakeMemAdmin{plugins: plugins}
	u := newHeadless(t, Options{
		Settings:      func() SettingsSnapshot { return fillSnapshot() },
		ApplySettings: func(SettingsPatch) ([]port.Command, error) { return nil, nil },
		Memory:        mem,
	})
	restoreLight(t)
	f := newSettingsForm(u)
	for i, p := range settingsPages {
		if p.Key() == "memory" {
			f.page = i
		}
	}
	q := new(input.Router)
	w, h := 760, 620
	for i := 0; i < 2; i++ {
		gtx, ops := frameGtxSize(q.Source(), w, h)
		settingsFrame(frameWith(gtx, ops), testTheme(), u, f)
		q.Frame(ops)
	}
	gtx, ops := frameGtxSize(q.Source(), w, h)
	settingsFrame(frameWith(gtx, ops), testTheme(), u, f)
	q.Frame(ops)
	snapOps(t, path, w, h, ops)
}

// shotPromptModePage 「系统提示词」页的出图（MODE-2）：快照取非缺省档（c / inline），
// 才看得出分段控件确实按快照选中；深色那张顺带看说明文字在深底上的对比。
func shotPromptModePage(t *testing.T, path string, dark bool) {
	t.Helper()
	u := newHeadless(t, Options{
		Settings: func() SettingsSnapshot {
			s := fillSnapshot()
			s.PromptMode, s.PromptModeForm = "c", "inline"
			return s
		},
		ApplySettings: func(SettingsPatch) ([]port.Command, error) { return nil, nil },
	})
	if dark {
		u.applyTheme("dark")
	} else {
		restoreLight(t)
	}
	f := newSettingsForm(u)
	for i, p := range settingsPages {
		if p.Key() == "prompt" {
			f.page = i
		}
	}
	q := new(input.Router)
	w, h := 760, 620
	for i := 0; i < 2; i++ {
		gtx, ops := frameGtxSize(q.Source(), w, h)
		settingsFrame(frameWith(gtx, ops), testTheme(), u, f)
		q.Frame(ops)
	}
	gtx, ops := frameGtxSize(q.Source(), w, h)
	settingsFrame(frameWith(gtx, ops), testTheme(), u, f)
	q.Frame(ops)
	snapOps(t, path, w, h, ops)
}

// frameWith 把 ops 绑回 gtx（settingsFrame 的调用方各写一遍，这里收一处）。
func frameWith(gtx layout.Context, ops *op.Ops) layout.Context {
	gtx.Ops = ops
	return gtx
}

// snapOps 离屏光栅一张 PNG。
func snapOps(t *testing.T, path string, w, h int, ops *op.Ops) {
	t.Helper()
	win, err := headless.NewWindow(w, h)
	if err != nil {
		t.Fatalf("headless window: %v", err)
	}
	defer win.Release()
	if err := win.Frame(ops); err != nil {
		t.Fatalf("frame: %v", err)
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	if err := win.Screenshot(img); err != nil {
		t.Fatalf("screenshot: %v", err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatalf("encode: %v", err)
	}
	t.Log("wrote", path)
}

// shotModeChipExpanded 展开态：chip 落在工具行首（附件槽左边），列表锚点跟着走。
func shotModeChipExpanded(t *testing.T, path string) {
	t.Helper()
	u := newFrameUI()
	u.wins = newWinHost(nil)
	u.applyTheme("light")
	u.opts.Status = func() Status { return Status{Mode: "C", Effort: "high", Level: "full-access"} }
	u.pillAlpha = 1
	u.followTail = true
	u.m.addMsg(blockUser, "把这批改动收个尾", "u1")
	u.m.addMsg(blockAssistant, "好，我先看还剩什么。", "a1")
	u.expanded = true
	u.modePickOpen = true
	q := new(input.Router)
	w, h := 720, 360
	for i := 0; i < 3; i++ {
		gtx, ops := frameGtxSize(q.Source(), w, h)
		u.layout(gtx)
		q.Frame(ops)
	}
	gtx, ops := frameGtxSize(q.Source(), w, h)
	u.layout(gtx)
	q.Frame(ops)
	snapOps(t, path, w, h, ops)
}
