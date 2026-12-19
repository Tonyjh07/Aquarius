package uigui

// history_activity_test.go 历史窗左栏三态行（MA3c）：待确认置顶、标题计数、状态点颜色、
// 点击待查看行清本地标记；搜索/回收站不画三态点。

import (
	"image"
	"testing"

	"gioui.org/gpu/headless"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
)

func setHistoryActivity(u *UI, pending int, states map[conversation.ID]activityState) {
	ss := &statusSnapshot{focus: "C1", sessions: map[conversation.ID]sessionStatus{}, pending: pending}
	for id, st := range states {
		ss.sessions[id] = sessionStatus{state: st}
	}
	u.activityStatus.Store(ss)
}

func histViewIDs(st *historyState) []conversation.ID {
	out := make([]conversation.ID, 0, len(st.view))
	for _, s := range st.view {
		out = append(out, s.ID)
	}
	return out
}

func TestHistoryPendingRowsTopAndFilter(t *testing.T) {
	t.Parallel()
	list := fakeLister{
		{ID: "C1", Title: "甲", Messages: 3, Current: true},
		{ID: "C2", Title: "乙", Messages: 2},
		{ID: "C3", Title: "丙", Messages: 1},
		{ID: "C4", Title: "丁", Messages: 4},
	}
	u := newHistUI(fakeRelTree{g: relFixtureGraph()}, list)
	setHistoryActivity(u, 1, map[conversation.ID]activityState{
		"C1": activityIdle, "C2": activityRunning, "C3": activityPending, "C4": activityUnread,
	})
	st := newHistoryState(u)
	if got := histViewIDs(st); len(got) != 4 || got[0] != "C3" || got[1] != "C1" || got[2] != "C2" || got[3] != "C4" {
		t.Fatalf("待确认置顶后的行序 = %v, want [C3 C1 C2 C4]", got)
	}
	if st.pendingCount() != 1 {
		t.Fatalf("pendingCount = %d, want 1", st.pendingCount())
	}
	if st.activityState("C2") != activityRunning || st.activityState("C3") != activityPending || st.activityState("C4") != activityUnread {
		t.Fatalf("行三态 = running:%v pending:%v unread:%v", st.activityState("C2"), st.activityState("C3"), st.activityState("C4"))
	}
	// 过滤后仍把待确认行置顶，相对顺序不变。
	st.filt.SetText("C")
	st.applyFilter()
	if got := histViewIDs(st); len(got) != 4 || got[0] != "C3" || got[1] != "C1" || got[2] != "C2" || got[3] != "C4" {
		t.Fatalf("过滤后行序 = %v, want [C3 C1 C2 C4]", got)
	}
	st.filt.SetText("4")
	st.applyFilter()
	if got := histViewIDs(st); len(got) != 1 || got[0] != "C4" {
		t.Fatalf("过滤 C4 = %v", got)
	}
}

func TestHistoryRowClickMarksUnreadViewed(t *testing.T) {
	t.Parallel()
	u, st, q := delFixture(t) // C1(current), C2
	setHistoryActivity(u, 0, map[conversation.ID]activityState{"C1": activityIdle, "C2": activityUnread})
	histFrameFor(q, u, st)
	// 清掉夹具首帧可能留下的 inbox 消息。
	for {
		select {
		case <-u.inbox:
		default:
			goto drained
		}
	}
drained:
	y := delRowY(t, q, u, st, 1)
	q.Queue(ovPointer(pointer.Move, 100, y))
	histFrameFor(q, u, st)
	ovClick(q, 100, y)
	histFrameFor(q, u, st)
	histFrameFor(q, u, st)
	select {
	case in := <-u.inCh:
		if in.Command == nil || in.Command.Name != "switch" ||
			len(in.Command.Args) != 1 || in.Command.Args[0] != "C2" {
			t.Fatalf("inCh = %+v, want /switch C2", in)
		}
	default:
		t.Fatal("点行没有投出 /switch")
	}
	gotViewed := false
	for {
		select {
		case msg := <-u.inbox:
			if v, ok := msg.(viewedMsg); ok && v.id == "C2" {
				gotViewed = true
			}
		default:
			goto done
		}
	}
done:
	if !gotViewed {
		t.Fatal("点中待查看行没有投 viewedMsg 清本地待查看标记")
	}
}

func TestHistoryRowClickIdleDoesNotMarkViewed(t *testing.T) {
	t.Parallel()
	u, st, q := delFixture(t)
	setHistoryActivity(u, 0, map[conversation.ID]activityState{"C1": activityIdle, "C2": activityIdle})
	histFrameFor(q, u, st)
	for {
		select {
		case <-u.inbox:
		default:
			goto drained
		}
	}
drained:
	y := delRowY(t, q, u, st, 1)
	q.Queue(ovPointer(pointer.Move, 100, y))
	histFrameFor(q, u, st)
	ovClick(q, 100, y)
	histFrameFor(q, u, st)
	histFrameFor(q, u, st)
	for {
		select {
		case msg := <-u.inbox:
			if v, ok := msg.(viewedMsg); ok {
				t.Fatalf("点空闲行不该投 viewedMsg：%+v", v)
			}
		default:
			return
		}
	}
}

func TestHistoryActivityLabelsAndColors(t *testing.T) {
	t.Parallel()
	pp := paperOf()
	if got := histActivityLabel(activityPending); got != i18n.T("ui.activity.pending") {
		t.Fatalf("pending 标签 = %q", got)
	}
	if got := histActivityLabel(activityRunning); got != i18n.T("ui.activity.running") {
		t.Fatalf("running 标签 = %q", got)
	}
	if got := histActivityLabel(activityUnread); got != i18n.T("ui.activity.unread") {
		t.Fatalf("unread 标签 = %q", got)
	}
	if got := histActivityLabel(activityIdle); got != "" {
		t.Fatalf("idle 标签 = %q, want empty", got)
	}
	if histActivityColor(activityPending) != pp.warn {
		t.Fatal("pending 颜色应为警示色")
	}
	if histActivityColor(activityRunning) != pp.brand || histActivityColor(activityUnread) != pp.brand {
		t.Fatal("running/unread 颜色应为品牌色")
	}
}

// histShot 离屏渲染一帧历史窗（真 GPU/软件后端）；没有离屏后端时跳过。
func histShot(t *testing.T, u *UI, st *historyState) *image.RGBA {
	t.Helper()
	const w, h = 720, 560
	win, err := headless.NewWindow(w, h)
	if err != nil {
		t.Skipf("离屏渲染不可用（无 GPU/软件后端）: %v", err)
	}
	defer win.Release()
	var q input.Router
	gtx := layout.Context{
		Ops:         new(op.Ops),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(w, h)),
		Source:      q.Source(),
	}
	historyFrame(gtx, u.th, u, st)
	q.Frame(gtx.Ops)
	if err := win.Frame(gtx.Ops); err != nil {
		skipNoGL(t, err)
		t.Fatalf("离屏渲染失败: %v", err)
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	if err := win.Screenshot(img); err != nil {
		skipNoGL(t, err)
		t.Fatalf("截图失败: %v", err)
	}
	return img
}

// TestHistoryActivityMarkersPainted 三态点和标题「待确认 N」真的画在左栏里：
// 待确认/待查看带品牌或警示色像素，全空闲时左栏没有这些色相的状态标记。
func TestHistoryActivityMarkersPainted(t *testing.T) {
	t.Parallel()
	list := fakeLister{
		{ID: "C1", Title: "甲", Messages: 3, Current: true},
		{ID: "C2", Title: "乙", Messages: 5},
		{ID: "C3", Title: "丙", Messages: 4},
	}
	u := newHistUI(fakeRelTree{g: relFixtureGraph()}, list)
	setHistoryActivity(u, 1, map[conversation.ID]activityState{
		"C1": activityIdle, "C2": activityRunning, "C3": activityPending,
	})
	st := newHistoryState(u)
	img := histShot(t, u, st)
	var warm, cool int
	warm, cool = histLeftHues(img)
	if warm == 0 {
		t.Fatal("有待确认会话时左栏没有警示色像素（待确认标签/点未画）")
	}
	if cool == 0 {
		t.Fatal("有运行中会话时左栏没有品牌色像素（运行中标签/点未画）")
	}

	u2 := newHistUI(fakeRelTree{g: relFixtureGraph()}, list)
	setHistoryActivity(u2, 0, map[conversation.ID]activityState{})
	st2 := newHistoryState(u2)
	img2 := histShot(t, u2, st2)
	warm2, cool2 := histLeftHues(img2)
	if warm2 > 0 || cool2 > 0 {
		t.Fatalf("全空闲左栏不应出现三态色相像素：warm=%d cool=%d", warm2, cool2)
	}
}

// histLeftHues 统计左栏内容区（避开左侧栏与底部操作区）里警示色相（暖色）与品牌色相（蓝色）像素数。
func histLeftHues(img *image.RGBA) (warm, cool int) {
	b := img.Bounds()
	for y := b.Min.Y + 30; y < b.Min.Y+500; y++ {
		for x := b.Min.X + int(histLeftRailDp); x < b.Min.X+int(histLeftColumnDp); x++ {
			c := img.RGBAAt(x, y)
			r, g, bl := int(c.R), int(c.G), int(c.B)
			switch {
			case r > g+12 && g > bl+12:
				warm++
			case bl > r+30 && bl > g+10:
				cool++
			}
		}
	}
	return warm, cool
}
