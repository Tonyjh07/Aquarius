package uigui

// overlay_parts_test.go 遮罩「分片」页签（D378，HIST-1）：页签出现条件、无正文节点的
// 默认落页、逐片开合按节点缓存、分片页只读（不参与提交与方式选择）。

import (
	"testing"

	"gioui.org/io/input"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// ovPartsTree 带分片的遮罩夹具：a1 有思考+正文+两条工具（成功/失败）；u1 只有一段正文；
// a2 只有思考与工具、没有正文（呈现页会是空卡的那种节点）。
func ovPartsTree() fakeRelTree {
	g := relFixtureGraph()
	texts := map[conversation.MessageID]string{
		"u1": "问题一条",
		"a1": "正文一段",
	}
	parts := map[conversation.MessageID][]port.PartView{
		"a1": {
			{Kind: conversation.PartThinking, Text: "先看一遍再回答"},
			{Kind: conversation.PartText, Text: "正文一段"},
			{Kind: conversation.PartTool, Tool: &port.ToolPartView{
				Name: "read_file", Args: `{"path":"a.txt"}`, Done: true, OK: true, Result: "文件内容",
			}},
			{Kind: conversation.PartTool, Tool: &port.ToolPartView{
				Name: "shell", Args: `{"cmd":"ls"}`, Done: true, OK: false, Result: "权限不足",
			}},
		},
		"u1": {{Kind: conversation.PartText, Text: "问题一条"}},
		"a2": {
			{Kind: conversation.PartThinking, Text: "只在想"},
			{Kind: conversation.PartTool, Tool: &port.ToolPartView{Name: "think", Args: `{}`}},
		},
	}
	return fakeRelTree{g: g, texts: texts, parts: parts}
}

// TestOverlayPartsTabVisibility 一条正文分片不亮分片页签（与「呈现」同一份内容）；
// 有任何别的分片才亮。
func TestOverlayPartsTabVisibility(t *testing.T) {
	t.Parallel()
	u := newHistUI(ovPartsTree(), fakeLister(nil))
	st := newHistoryState(u)

	histOpenOverlay(t, u, st, "a1", conversation.Fresh, overlayPageRendered)
	if !st.ov.hasPartsTab() {
		t.Fatal("a1 有思考与工具分片，分片页签应出现")
	}
	if st.ov.page != overlayPageRendered {
		t.Fatalf("有正文时应停在呈现页, page=%v", st.ov.page)
	}
	st.closeOverlay()

	histOpenOverlay(t, u, st, "u1", conversation.Fresh, overlayPageRendered)
	if st.ov.hasPartsTab() {
		t.Fatal("u1 只有一段正文，分片页签不该出现")
	}
}

// TestOverlayPartsDefaultsWhenNoBody 没有正文、只有分片的节点（纯工具轮）：呈现页是空
// 卡，开卡直接落在分片页；源码页按调用方预选时不被改写。
func TestOverlayPartsDefaultsWhenNoBody(t *testing.T) {
	t.Parallel()
	u := newHistUI(ovPartsTree(), fakeLister(nil))
	st := newHistoryState(u)

	histOpenOverlay(t, u, st, "a2", conversation.Fresh, overlayPageRendered)
	if st.ov.page != overlayPageParts {
		t.Fatalf("无正文节点应默认落分片页, page=%v", st.ov.page)
	}
	if st.ov.canSave() {
		t.Fatal("分片页不该有可保存的草稿")
	}
	st.closeOverlay()

	// 预选源码页时不因「无正文」被抢走——那是一次显式选择。
	histOpenOverlay(t, u, st, "a2", conversation.Fresh, overlayPageSource)
	if st.ov.page != overlayPageSource {
		t.Fatalf("预选源码页被改写为 %v", st.ov.page)
	}
}

// TestOverlayPartsFoldCachedByNode 逐片开合按节点缓存：关掉遮罩再开同一节点仍保持，
// 不同节点互不影响（展开是视图选择，不是节点属性）。
func TestOverlayPartsFoldCachedByNode(t *testing.T) {
	t.Parallel()
	u := newHistUI(ovPartsTree(), fakeLister(nil))
	st := newHistoryState(u)

	histOpenOverlay(t, u, st, "a1", conversation.Fresh, overlayPageParts)
	if st.ov.folds[0] {
		t.Fatal("思考片默认应收起")
	}
	st.ov.folds[0] = true
	st.ov.folds[3] = true // 失败工具的结果
	st.closeOverlay()

	histOpenOverlay(t, u, st, "a1", conversation.Fresh, overlayPageParts)
	if !st.ov.folds[0] || !st.ov.folds[3] {
		t.Fatalf("重开同一节点应保持开合, folds=%v", st.ov.folds)
	}
	st.closeOverlay()

	histOpenOverlay(t, u, st, "a2", conversation.Fresh, overlayPageParts)
	if st.ov.folds[0] || st.ov.folds[3] {
		t.Fatalf("另一个节点的开合不该继承过来, folds=%v", st.ov.folds)
	}
}

// TestPartFoldable 哪些片有可收的详情：正文与纯附件行没有；文档提取文本、音频转写、
// 思考、工具、服务端块有。
func TestPartFoldable(t *testing.T) {
	t.Parallel()
	img := &port.AttachmentPartView{Kind: conversation.PartImage, Name: "a.png"}
	doc := &port.AttachmentPartView{Kind: conversation.PartDoc, Name: "b.pdf"}
	audio := &port.AttachmentPartView{Kind: conversation.PartAudio, Name: "c.wav"}
	cases := []struct {
		name string
		p    port.PartView
		want bool
	}{
		{"正文", port.PartView{Kind: conversation.PartText, Text: "x"}, false},
		{"思考", port.PartView{Kind: conversation.PartThinking, Text: "x"}, true},
		{"工具", port.PartView{Kind: conversation.PartTool, Tool: &port.ToolPartView{}}, true},
		{"服务端", port.PartView{Kind: conversation.PartServer, Server: &port.ServerPartView{}}, true},
		{"图片（无附带文本）", port.PartView{Kind: conversation.PartImage, Att: img}, false},
		{"文档（提取文本）", port.PartView{Kind: conversation.PartDoc, Att: doc, Text: "正文"}, true},
		{"音频（转写）", port.PartView{Kind: conversation.PartAudio, Att: audio, Text: "转写"}, true},
	}
	for _, tc := range cases {
		if got := partFoldable(tc.p); got != tc.want {
			t.Errorf("%s: partFoldable = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestOverlayPartsRenders 整窗一帧能把分片页铺出来（不 panic、卡片盒有尺寸）。
func TestOverlayPartsRenders(t *testing.T) {
	t.Parallel()
	u := newHistUI(ovPartsTree(), fakeLister(nil))
	st := newHistoryState(u)
	q := new(input.Router)
	histFrameFor(q, u, st)
	st.openOverlay(u, "a1", conversation.Fresh, overlayPageParts)
	st.ov.folds[0] = true
	st.ov.folds[2] = true
	histFrameFor(q, u, st)
	if st.ov == nil {
		t.Fatal("渲染后遮罩不应消失")
	}
	if st.ov.card.Dx() == 0 || st.ov.card.Dy() == 0 {
		t.Fatalf("卡片盒未记录: %v", st.ov.card)
	}
}
