package uigui

// shots_review_test.go 人眼走查用的离屏出图（默认跳过，与 showcase/diagram 同一套开关）：
//
//	AQ_SHOT=/c/Users/me/AppData/Local/Temp/shots go test ./internal/adapter/uigui -run TestReviewShots
//
// 两处本轮改动的界面：图块角上的「让 AI 重画」（画成的图与回落代码卡各一张），以及
// 设置窗「记忆」页（D372 上线后一直没做过人眼验收）。

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gioui.org/gpu/headless"
	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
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
	// HIST-2：分片页里的图（附件图 + 工具产出的两张图），以及预览窗的「另存为」。
	shotOverlayPartsImages(t, filepath.Join(dir, "overlay-parts-images.png"), false)
	shotImageViewSave(t, filepath.Join(dir, "image-save-light.png"), false)
	shotImageViewSave(t, filepath.Join(dir, "image-save-dark.png"), true)
	// TRASHUI：左栏底部的回收站入口、回收站视图（浅/深）、空态、超过占用阈值时的提示。
	shotHistTrashEntry(t, filepath.Join(dir, "trash-entry.png"), false)
	shotHistTrash(t, filepath.Join(dir, "trash-light.png"), false, trashFixture())
	shotHistTrash(t, filepath.Join(dir, "trash-dark.png"), true, trashFixture())
	shotHistTrash(t, filepath.Join(dir, "trash-empty.png"), false, nil)
	shotHistTrash(t, filepath.Join(dir, "trash-full.png"), false, trashManyFixture())
}

// p45Hist 回收站视图出图用的历史窗：会话列表照常 + 回收站数据面。
func p45Hist(t *testing.T, dark bool, entries []port.TrashEntry) (*UI, *historyState) {
	t.Helper()
	u, st := p44Hist(t, dark, nil)
	u.opts.Trash = fakeTrash(entries)
	st.sync(u)
	return u, st
}

// shotHistTrashEntry 会话列表态的左栏底部（「选择」在左、「回收站」在右的新入口）。
func shotHistTrashEntry(t *testing.T, path string, dark bool) {
	t.Helper()
	u, st := p45Hist(t, dark, trashFixture())
	shotHistFrames(t, path, u, st, func(i int) bool { return i >= 2 })
}

// shotHistTrash 回收站视图整列出图（真实条目 / 空态 / 超过阈值）。
func shotHistTrash(t *testing.T, path string, dark bool, entries []port.TrashEntry) {
	t.Helper()
	u, st := p45Hist(t, dark, entries)
	st.enterTrash()
	shotHistFrames(t, path, u, st, func(i int) bool { return i >= 2 })
}

// trashManyFixture 超过占用阈值的一列（21 条 = 条数阈值之上）：看底部那句清理提示。
func trashManyFixture() []port.TrashEntry {
	out := make([]port.TrashEntry, 0, histTrashWarnCount+1)
	for i := 0; i < histTrashWarnCount+1; i++ {
		out = append(out, port.TrashEntry{
			ID:        conversation.ID("T" + string(rune('A'+i%26))),
			Title:     "第 " + string(rune('1'+i%9)) + " 次试跑的会话",
			MessageN:  2 + i,
			Bytes:     int64(180+i) << 10,
			DeletedAt: time.Date(2026, 12, 11, 15, i%60, 0, 0, time.Local),
		})
	}
	return out
}

// shotImageViewSave 图片预览窗带「另存为」与结果行的出图（浅色/深色）。
func shotImageViewSave(t *testing.T, path string, dark bool) {
	t.Helper()
	u := newFrameUI()
	u.wins = newWinHost(nil)
	if dark {
		u.applyTheme("dark")
	} else {
		u.applyTheme("light")
	}
	u.opts.Blobs = shotBlobs{"h1": pngBytes(t, 240, 160, color.NRGBA{R: 0x4c, G: 0x8d, B: 0xf6, A: 0xff})}
	u.imageView.Store(&imageContent{
		title: "screen.png",
		ref: imgRef{blob: &conversation.BlobRef{Hash: "h1", MIME: "image/png", Name: "screen.png"},
			name: "screen.png"},
	})
	st := newImageViewState(nil, nil)
	st.status = i18n.Tf("ui.img.save_ok", "path", "D:/图片/screen.png")
	q := new(input.Router)
	for i := 0; i < 20; i++ {
		gtx, ops := frameGtxSize(q.Source(), 700, 480)
		imgViewFrame(gtx, u.th, u, st)
		q.Frame(ops)
		time.Sleep(10 * time.Millisecond) // 等预览解码回投（inval 在测试里为 nil）
		if i == 19 {
			snapOps(t, path, 700, 480, ops)
		}
	}
}

// shotOverlayPartsImages 分片页图片的出图：附件图与工具图都要出缩略图（解码先经后台
// goroutine，循环渲几帧等它落地）。
func shotOverlayPartsImages(t *testing.T, path string, dark bool) {
	t.Helper()
	g := relFixtureGraph()
	parts := map[conversation.MessageID][]port.PartView{
		"a1": {
			{Kind: conversation.PartText, Text: "先看这张图："},
			{Kind: conversation.PartImage, Att: &port.AttachmentPartView{
				Kind: conversation.PartImage, Hash: "h1", MIME: "image/png",
				Name: "screen.png", Size: 4096,
			}},
			{Kind: conversation.PartTool, Tool: &port.ToolPartView{
				Name: "screenshot", Args: `{"window":"main"}`, Done: true, OK: true, Result: "已截图",
				Images: []port.ImageRefView{
					{Hash: "h2", MIME: "image/png", Name: "shot-1.png", Size: 4096},
					{Hash: "h3", MIME: "image/png", Name: "shot-2.png", Size: 4096},
				},
			}},
		},
	}
	tree := fakeRelTree{g: g, texts: map[conversation.MessageID]string{"a1": "先看这张图："}, parts: parts}
	u := newHistUI(tree, fakeLister(nil))
	u.wins = newWinHost(nil)
	if dark {
		u.applyTheme("dark")
	} else {
		u.applyTheme("light")
	}
	u.opts.Blobs = shotBlobs{
		"h1": pngBytes(t, 240, 160, color.NRGBA{R: 0x4c, G: 0x8d, B: 0xf6, A: 0xff}),
		"h2": pngBytes(t, 200, 200, color.NRGBA{R: 0xe8, G: 0x8a, B: 0x3c, A: 0xff}),
		"h3": pngBytes(t, 160, 240, color.NRGBA{R: 0x5a, G: 0xb8, B: 0x7a, A: 0xff}),
	}
	st := newHistoryState(u)
	q := new(input.Router)
	histFrameFor(q, u, st)
	st.openOverlay(u, "a1", conversation.Fresh, overlayPageParts)
	st.ov.folds[2] = true // 展开工具，露出结果里的两张图
	for i := 0; i < 30; i++ {
		gtx, ops := frameGtxSize(q.Source(), 720, 560)
		historyFrame(gtx, u.th, u, st)
		q.Frame(ops)
		time.Sleep(10 * time.Millisecond) // 等后台解码回投（本窗 inval 在测试里为 nil）
		if i == 29 {
			snapOps(t, path, 720, 560, ops)
		}
	}
}

// shotBlobs 出图用的附件库：按哈希给一张现成的 PNG。
type shotBlobs map[string][]byte

func (b shotBlobs) Put(context.Context, io.Reader, string, string) (conversation.BlobRef, error) {
	return conversation.BlobRef{}, nil
}
func (b shotBlobs) Get(_ context.Context, ref conversation.BlobRef) (io.ReadCloser, error) {
	data, ok := b[ref.Hash]
	if !ok {
		return nil, os.ErrNotExist
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}
func (b shotBlobs) Stat(context.Context, conversation.BlobRef) (bool, error) { return true, nil }
func (b shotBlobs) GC(context.Context, map[string]bool) error                { return nil }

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
	u.opts.Status = func() Status { return Status{ModeEnabled: true, Mode: "B", Effort: "medium", Level: lv} }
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
	u.opts.Status = func() Status { return Status{ModeEnabled: true, Mode: "B", Effort: "medium", Level: "strict"} }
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

// TestReviewShotsP4 1.4 前三件的离屏走查（默认跳过，AQ_SHOT=<目录> 时出图）：
//
//	AQ_SHOT=/c/Users/me/AppData/Local/Temp/shots go test ./internal/adapter/uigui -run TestReviewShotsP4
//
// 三件都是纯界面改动，验收依据只有断言——排版塌了测试照样绿。走查点：模型页与 provider
// 行上「选…」的落位、分组选择器的组标题与行宽、左栏搜索态两种形态（结果列表 / 跳转后
// 高亮）、`/model` 浮层的分组标题在窄窗里折不折。
func TestReviewShotsP4(t *testing.T) {
	dir := os.Getenv("AQ_SHOT")
	if dir == "" {
		t.Skip("设 AQ_SHOT=<目录> 才出图")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	shotModelPage(t, filepath.Join(dir, "p4-model-page.png"), false)
	shotModelPage(t, filepath.Join(dir, "p4-model-page-dark.png"), true)
	shotModelPick(t, filepath.Join(dir, "p4-model-pick.png"))
	shotModelPickFolded(t, filepath.Join(dir, "p4-model-pick-folded.png"))
	shotModelPickSearch(t, filepath.Join(dir, "p4-model-pick-search.png"))
	shotProvidersPage(t, filepath.Join(dir, "p4-providers.png"))
	shotSearchList(t, filepath.Join(dir, "p4-search-list.png"))
	shotSearchJump(t, filepath.Join(dir, "p4-search-jump.png"))
	shotComplP4(t, filepath.Join(dir, "p4-compl.png"), 760, 460, "/model ")
	shotComplP4(t, filepath.Join(dir, "p4-compl-filter.png"), 760, 460, "/model gpt")
	shotComplP4(t, filepath.Join(dir, "p4-compl-narrow.png"), 460, 460, "/model ")
}

// shotScale 出图倍率：1x 的中文正文在走查时偏细，放大到 2x 才看得清字距与描边。
const shotScale = 2

// shotGtx 出图用的布局上下文：像素尺寸 = dp × shotScale，与窗口同一套度量。
func shotGtx(src input.Source, wDp, hDp int) (layout.Context, *op.Ops) {
	ops := new(op.Ops)
	return layout.Context{
		Ops:         ops,
		Metric:      unit.Metric{PxPerDp: shotScale, PxPerSp: shotScale},
		Constraints: layout.Exact(image.Pt(wDp*shotScale, hDp*shotScale)),
		Source:      src,
		Now:         time.Now(),
	}, ops
}

// p4Cands 走查用的候选：两家真名，其中一家四个模型（看组内换行与卡片高度）。
func p4Cands() *fakeCands {
	return &fakeCands{groups: []port.ModelGroup{
		{Provider: "deepseek", Models: []string{"deepseek-chat", "deepseek-reasoner"}},
		{Provider: "openai-compatible", Models: []string{"gpt-4o", "gpt-4o-mini", "gpt-4.1", "o3-mini"}},
	}}
}

// p4Snapshot 模型页与搜索页共用的快照：当前模型 + 两项降级链。
func p4Snapshot() SettingsSnapshot {
	s := fillSnapshot()
	s.Model = "deepseek-chat"
	s.Fallback = []FallbackLink{
		{Provider: "deepseek", Model: "deepseek-reasoner"},
		{Provider: "openai-compatible", Model: "gpt-4o"},
	}
	return s
}

// p4Providers 两家 provider（主家 + 网关）：provider 卡片展开后模型行才有「选…」。
func p4Providers() []ProviderSnapshot {
	return []ProviderSnapshot{
		{Name: "deepseek", Kind: "openai-chat", BaseURL: "https://api.deepseek.com/v1", Primary: true,
			Models: []ProviderModelSnapshot{
				{Name: "deepseek-chat", Enabled: true},
				{Name: "deepseek-reasoner", Enabled: true, Caps: []string{"tools", "reasoning"}},
			}},
		{Name: "openai-compatible", Kind: "openai-chat", BaseURL: "https://gw.example.com/v1",
			Models: []ProviderModelSnapshot{{Name: "gpt-4o", Enabled: true}}},
	}
}

// p4Form 出图夹具：设置窗表单，页面由 key 选（找不到就留在首页）。
func p4Form(t *testing.T, dark bool, page string) (*UI, *settingsForm) {
	t.Helper()
	u := newHeadless(t, Options{
		Settings:      func() SettingsSnapshot { return p4Snapshot() },
		ApplySettings: func(SettingsPatch) ([]port.Command, error) { return nil, nil },
		ProviderMgr:   &fakeProviderMgr{snap: p4Providers(), models: []string{"deepseek-chat", "deepseek-reasoner"}},
		ModelCands:    p4Cands(),
	})
	if dark {
		u.applyTheme("dark")
	} else {
		restoreLight(t)
		u.applyTheme("light")
	}
	f := newSettingsForm(u)
	for i, p := range settingsPages {
		if p.Key() == page {
			f.page = i
		}
	}
	return u, f
}

// renderForm 连渲 frames 帧设置窗并落一张 PNG（each 在第 i 帧排版前调用）。
func renderForm(t *testing.T, path string, u *UI, f *settingsForm, wDp, hDp, frames int, each func(i int)) {
	t.Helper()
	q := new(input.Router)
	var ops *op.Ops
	for i := 0; i < frames; i++ {
		if each != nil {
			each(i)
		}
		gtx, o := shotGtx(q.Source(), wDp, hDp)
		settingsFrame(gtx, testTheme(), u, f)
		q.Frame(o)
		ops = o
	}
	snapOps(t, path, wDp*shotScale, hDp*shotScale, ops)
}

// shotModelPage 模型页：当前模型名与降级链每项都带「选…」，看它有没有挤压编辑档。
func shotModelPage(t *testing.T, path string, dark bool) {
	t.Helper()
	u, f := p4Form(t, dark, "model")
	renderForm(t, path, u, f, 860, 760, 3, nil)
}

// shotModelPick 模型页点开分组选择器：当前模型名那一栏（full 形态，填 provider/model）。
func shotModelPick(t *testing.T, path string) {
	t.Helper()
	u, f := p4Form(t, false, "model")
	renderForm(t, path, u, f, 860, 760, 3, func(i int) {
		if i == 1 {
			f.openModelPick(i18n.T("ui.page.model.model_name_label"), &f.model, "", true)
		}
	})
}

// shotModelPickFolded 收起一组：标题带箭头与模型数，组内模型不占高度。
func shotModelPickFolded(t *testing.T, path string) {
	t.Helper()
	u, f := p4Form(t, false, "model")
	renderForm(t, path, u, f, 860, 760, 3, func(i int) {
		switch i {
		case 1:
			f.openModelPick(i18n.T("ui.page.model.model_name_label"), &f.model, "", true)
		case 2:
			f.toggleModelPickGroup("openai-compatible")
		}
	})
}

// shotModelPickSearch 查询态：只留命中的组并忽略折叠（用户在找某一条，不是逛清单）。
func shotModelPickSearch(t *testing.T, path string) {
	t.Helper()
	u, f := p4Form(t, false, "model")
	renderForm(t, path, u, f, 860, 760, 3, func(i int) {
		switch i {
		case 1:
			f.openModelPick(i18n.T("ui.page.model.model_name_label"), &f.model, "", true)
			f.toggleModelPickGroup("openai-compatible") // 先收着，搜索必须重新摊开
		case 2:
			f.mp.query.SetText("gpt")
		}
	})
}

// shotProvidersPage provider 卡片展开：模型行第二行的「选…」是本页最容易挤坏的地方。
func shotProvidersPage(t *testing.T, path string) {
	t.Helper()
	u, f := p4Form(t, false, "providers")
	renderForm(t, path, u, f, 860, 980, 3, func(i int) {
		if i == 0 {
			f.provOpen = 0
		}
	})
}

// shotSearchList 左栏搜索态：查询非空时导航项换成「页名 + 设置项」结果列表。
func shotSearchList(t *testing.T, path string) {
	t.Helper()
	u, f := p4Form(t, false, "model")
	renderForm(t, path, u, f, 860, 720, 3, func(i int) {
		if i == 0 {
			f.search.ed.SetText("接口")
		}
	})
}

// shotSearchJump 跳转后：页已切到 provider 卡、卡片展开、目标行软底高亮、查询已清空。
func shotSearchJump(t *testing.T, path string) {
	t.Helper()
	u, f := p4Form(t, false, "model")
	renderForm(t, path, u, f, 860, 720, 4, func(i int) {
		switch i {
		case 0:
			f.search.ed.SetText("接口")
		case 2:
			f.searchJump(0)
		}
	})
}

// shotComplP4 主窗 `/model` 补全浮层：分组标题不可填，条目是 provider/model。
func shotComplP4(t *testing.T, path string, wDp, hDp int, text string) {
	t.Helper()
	u := newFrameUI()
	u.wins = newWinHost(nil)
	restoreLight(t)
	u.applyTheme("light")
	u.opts.Status = func() Status { return Status{ModeEnabled: true, Mode: "B", Effort: "medium", Level: "permissive"} }
	u.pillAlpha = 1 // 无帧循环推进淡入时间线，直接给终值
	u.followTail = true
	u.m.addMsg(blockUser, "换个便宜点的模型试试", "u1")
	u.m.addMsg(blockAssistant, "现在是 deepseek-chat；要挑别的，打 `/model` 空格就有清单。", "a1")
	src := p4Cands()
	u.opts.ModelCands = src
	u.cands.src = src
	u.opts.Commands = fakeCatalog{list: []port.CommandInfo{{
		Names: []string{"model"}, Usage: "[name] | probe [name]", Desc: "切换或试模型",
		Params: []port.CommandParam{
			{Name: "模型名", Kind: port.ParamModel, Values: []string{"probe"}, Desc: "可带 provider 前缀"},
			{Name: "模型名", Kind: port.ParamModel, Desc: "probe 要试的模型"},
		},
	}}}
	u.focusPending = true
	q := new(input.Router)
	for i := 0; i < 3; i++ {
		gtx, ops := shotGtx(q.Source(), wDp, hDp)
		u.layout(gtx)
		q.Frame(ops)
	}
	u.editor.SetText(text)
	var ops *op.Ops
	for i := 0; i < 2; i++ {
		gtx, o := shotGtx(q.Source(), wDp, hDp)
		u.layout(gtx)
		q.Frame(o)
		ops = o
	}
	snapOps(t, path, wDp*shotScale, hDp*shotScale, ops)
}

// shotModeChipExpanded 展开态：chip 落在工具行首（附件槽左边），列表锚点跟着走。
func shotModeChipExpanded(t *testing.T, path string) {
	t.Helper()
	u := newFrameUI()
	u.wins = newWinHost(nil)
	u.applyTheme("light")
	u.opts.Status = func() Status { return Status{ModeEnabled: true, Mode: "C", Effort: "high", Level: "full-access"} }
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

// TestReviewShotsSearchUI P4-4 走查（默认跳过，AQ_SHOT=<目录> 时出图）：
//
//	AQ_SHOT=/c/Users/me/AppData/Local/Temp/shots go test ./internal/adapter/uigui -run TestReviewShotsSearchUI
//
// 左栏从「会话列表」整列换成「搜索结果」是本轮唯一的版面新增，断言只管行表与跳转对不对，
// 排版塌了照样绿。走查点：260dp 里片段折不折、组头与命中行的层级差、范围两颗钮的落位、
// 扫描中与空态各占一行还是多行、跳转后关系图取景的松紧与 1.8s 软环的可见度（浅色/深色）。
func TestReviewShotsSearchUI(t *testing.T) {
	dir := os.Getenv("AQ_SHOT")
	if dir == "" {
		t.Skip("设 AQ_SHOT=<目录> 才出图")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	shotHistSearch(t, filepath.Join(dir, "p44-search-light.png"), false, p44HitSearcher())
	shotHistSearch(t, filepath.Join(dir, "p44-search-dark.png"), true, p44HitSearcher())
	shotHistSearch(t, filepath.Join(dir, "p44-search-none.png"), false, &fakeSearcher{})
	shotHistScanning(t, filepath.Join(dir, "p44-search-scanning.png"))
	shotHistJump(t, filepath.Join(dir, "p44-search-jump.png"))
}

// p44GatedSearcher 永不返回的搜索端口：扫描态（状态行「正在扫描」）只在这一瞬存在，
// 用即时返回的替身截不到那一帧。
type p44GatedSearcher struct{ gate chan struct{} }

func (s *p44GatedSearcher) SearchConversations(ctx context.Context, _ port.SearchQuery) (port.SearchReport, error) {
	select {
	case <-s.gate:
	case <-ctx.Done():
	}
	return port.SearchReport{}, nil
}

// p44HitSearcher 走查用的报告：乙组两条正文命中（一条几分钟前、一条昨天），甲只命中标题。
func p44HitSearcher() port.SessionSearcher {
	now := time.Now()
	return &fakeSearcher{rep: port.SearchReport{Hits: []port.SearchHit{
		{Conversation: "C2", Title: "周末排期", Message: "a1", Role: conversation.RoleAssistant,
			Snippet: "…那家咖啡店下周涨价，周五之前把会员卡里的额度用完…", At: now.Add(-4 * time.Minute)},
		{Conversation: "C2", Title: "周末排期", Message: "a2", Role: conversation.RoleAssistant,
			Snippet: "…咖啡豆换成浅烘那款，水粉比按 1:15 调，别再用深烘…", At: now.Add(-26 * time.Hour)},
		{Conversation: "C1", Title: "部署脚本的端口占用", Snippet: "部署脚本的端口占用",
			At: now.Add(-3 * time.Second)},
	}}}
}

// p44Hist 出图夹具：两条会话（当前 = 甲），关系图用 7 节点固定快照，搜索端口可替换。
func p44Hist(t *testing.T, dark bool, search port.SessionSearcher) (*UI, *historyState) {
	t.Helper()
	list := fakeLister{
		{ID: "C1", Title: "部署脚本的端口占用", Messages: 6, Current: true},
		{ID: "C2", Title: "周末排期", Messages: 9},
	}
	u := newHistUI(fakeRelTree{g: relFixtureGraph()}, list)
	u.wins = newWinHost(nil)
	if dark {
		u.applyTheme("dark")
	} else {
		restoreLight(t)
		u.applyTheme("light")
	}
	u.opts.Search = search
	return u, newHistoryState(u)
}

// shotHistFrames 出图帧循环（900×620dp @2x）：prep 在每帧排版前调用，返回 true 表示
// 这一帧就是落盘的那张。
func shotHistFrames(t *testing.T, path string, u *UI, st *historyState, prep func(i int) bool) {
	t.Helper()
	q := new(input.Router)
	var ops *op.Ops
	for i := 0; ; i++ {
		last := prep != nil && prep(i)
		gtx, o := shotGtx(q.Source(), 900, 620)
		historyFrame(gtx, u.th, u, st)
		q.Frame(o)
		ops = o
		if last {
			break
		}
		if i > 600 {
			t.Fatal("出图帧循环没有收敛")
		}
	}
	snapOps(t, path, 900*shotScale, 620*shotScale, ops)
}

// shotHistSearch 搜索结果整列出图：查询「咖啡」→ 后台扫描回投 → 结果按会话分组。
func shotHistSearch(t *testing.T, path string, dark bool, search port.SessionSearcher) {
	t.Helper()
	u, st := p44Hist(t, dark, search)
	st.filt.SetText("咖啡")
	shotHistFrames(t, path, u, st, func(int) bool {
		if !st.search.running && len(st.search.rows) > 0 {
			return true // 结果已经摊在行表上，这一帧就是要看的样子
		}
		if !st.search.running && st.search.seq > 1 {
			return true // 扫完了、一条没中 → 空态
		}
		st.search.editAt = time.Now().Add(-time.Second) // 把去抖拨到已到期
		return false
	})
}

// shotHistScanning 扫描态出图：端口卡住不回，状态行停在「正在扫描」。
func shotHistScanning(t *testing.T, path string) {
	t.Helper()
	gate := make(chan struct{})
	u, st := p44Hist(t, false, &p44GatedSearcher{gate: gate})
	st.filt.SetText("咖啡")
	shotHistFrames(t, path, u, st, func(int) bool {
		if st.search.running {
			return true
		}
		st.search.editAt = time.Now().Add(-time.Second)
		return false
	})
	close(gate) // 放走卡住的协程
}

// shotHistJump 跳转后出图：左栏回到会话列表，右图取景到命中节点并带 1.8s 软环。
func shotHistJump(t *testing.T, path string) {
	t.Helper()
	u, st := p44Hist(t, false, p44HitSearcher())
	st.filt.SetText("咖啡")
	shotHistFrames(t, path, u, st, func(int) bool {
		if !st.search.running && len(st.search.rows) > 0 {
			return true
		}
		// 与 shotHistSearch 同一手法：把去抖拨到已到期。不靠「帧耗时累积刚好过 280ms」
		// ——那件事在快机器上不成立（每帧几毫秒、600 帧也到不了 280ms），出图会随机不收敛。
		st.search.editAt = time.Now().Add(-time.Second)
		return false
	})
	st.search.rowClick(1).Click() // 乙组头之后的第一条命中
	shotHistFrames(t, path, u, st, func(i int) bool {
		if i == 1 { // 首帧投 /switch 并清空查询，次帧起按新快照定位
			u.opts.Lister = fakeLister{
				{ID: "C1", Title: "部署脚本的端口占用", Messages: 6},
				{ID: "C2", Title: "周末排期", Messages: 9, Current: true},
			}
		}
		return i >= 3
	})
}
