package uigui

// history_trash_test.go 回收站视图（TRASHUI/D389）：入口与返回、三条动作只投命令、
// 空态、占用阈值。
//
// 坐标一律扫出来（判据 = 点击件 Hovered，真指针驱动），不硬编码排版常数——行内两颗钮
// 的位置随文案与字号变，硬编码的坐标会在换语言或缩放后悄悄点到隔壁。

import (
	"image"
	"testing"
	"time"

	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/widget"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// fakeTrash 回收站只读快照替身。
type fakeTrash []port.TrashEntry

func (f fakeTrash) Trash() []port.TrashEntry { return f }

// newTrashHistUI 历史窗 UI + 回收站数据面。
func newTrashHistUI(entries []port.TrashEntry) (*UI, *historyState) {
	u := newHistUI(fakeRelTree{g: relFixtureGraph()}, fakeLister{
		{ID: "C1", Title: "甲", Messages: 3, Current: true},
	})
	u.opts.Trash = fakeTrash(entries)
	return u, newHistoryState(u)
}

// trashFixture 两条回收站条目（最近删的在前，与 ListTrash 的排序一致）。
func trashFixture() []port.TrashEntry {
	at := time.Date(2026, 12, 11, 15, 42, 0, 0, time.Local)
	return []port.TrashEntry{
		{ID: "T1", Title: "写周报", MessageN: 12, Bytes: 1<<20 + 200<<10, DeletedAt: at},
		{ID: "T2", Title: "调脚本", MessageN: 3, Bytes: 96 << 10, DeletedAt: at.Add(-36 * time.Minute)},
	}
}

// histScanBtns 扫一遍窗口，记下每个点击件首次命中的坐标。一次扫描找多个：步长 6px
// 粗扫（钮最小约 14dp 高，粗扫不会整段跳过），全部找到即停。
func histScanBtns(t *testing.T, q *input.Router, u *UI, st *historyState, probes map[string]*widget.Clickable) map[string][2]int {
	t.Helper()
	found := map[string][2]int{}
	const step = 6
	for y := 1; y < 560; y += step {
		for x := 1; x < 320; x += step {
			q.Queue(ovPointer(pointer.Move, x, y))
			histFrameFor(q, u, st)
			for name, c := range probes {
				if _, ok := found[name]; !ok && c.Hovered() {
					found[name] = [2]int{x, y}
				}
			}
			if len(found) == len(probes) {
				return found
			}
		}
	}
	missing := make([]string, 0, len(probes))
	for name := range probes {
		if _, ok := found[name]; !ok {
			missing = append(missing, name)
		}
	}
	t.Fatalf("扫不到这些钮：%v（窗内已点到 %d 个）", missing, len(found))
	return nil
}

// TestHistoryTrashEnterAndBack 底部「回收站」入口进视图，视图内「返回」回会话列表；
// 进入时顺手退出选择态与搜索（左栏一列只有一种语义）。
func TestHistoryTrashEnterAndBack(t *testing.T) {
	t.Parallel()
	u, st := newTrashHistUI(trashFixture())
	q := new(input.Router)
	histFrameFor(q, u, st)
	pos := histScanBtns(t, q, u, st, map[string]*widget.Clickable{"trash": &st.btnTrash})
	ovClick(q, pos["trash"][0], pos["trash"][1])
	histFrameFor(q, u, st)
	if !st.trashOn {
		t.Fatal("点「回收站」没进视图")
	}

	drainCh(u)
	pos = histScanBtns(t, q, u, st, map[string]*widget.Clickable{"back": &st.btnTrashBack})
	ovClick(q, pos["back"][0], pos["back"][1])
	histFrameFor(q, u, st)
	if st.trashOn {
		t.Fatal("点「返回」没回到会话列表")
	}

	// 进入时顺手清掉别的语义：选择态与搜索都不该留着（左栏一列只有一种语义）。
	st.selMode = true
	st.sel = map[conversation.ID]bool{"C1": true}
	st.filt.SetText("周报")
	st.enterTrash()
	if st.selMode || st.searchActive() {
		t.Fatalf("进回收站应退出选择态与搜索（selMode=%v q=%q）", st.selMode, st.filt.Text())
	}
}

// TestHistoryTrashRowActionsPost 三处动作都只投命令：恢复 / 彻底删除 / 清空，参数带 ID。
func TestHistoryTrashRowActionsPost(t *testing.T) {
	t.Parallel()
	u, st := newTrashHistUI(trashFixture())
	st.enterTrash()
	q := new(input.Router)
	histFrameFor(q, u, st)

	row := st.trashRowAt(0)
	pos := histScanBtns(t, q, u, st, map[string]*widget.Clickable{
		"restore": &row.restore, "purge": &row.purge, "empty": &st.btnTrashEmpty,
	})

	cases := []struct {
		what string
		want []string
	}{
		{"restore", []string{"restore", "T1"}},
		{"purge", []string{"delete", "T1"}},
		{"empty", []string{"empty"}},
	}
	for _, c := range cases {
		drainCh(u)
		p := pos[c.what]
		ovClick(q, p[0], p[1])
		histFrameFor(q, u, st)
		select {
		case in := <-u.inCh:
			if in.Command == nil || in.Command.Name != "trash" {
				t.Fatalf("%s 投出 %+v, want /trash", c.what, in.Command)
			}
			if len(in.Command.Args) != len(c.want) {
				t.Fatalf("%s 参数 = %v, want %v", c.what, in.Command.Args, c.want)
			}
			for i, arg := range c.want {
				if in.Command.Args[i] != arg {
					t.Fatalf("%s 参数 = %v, want %v", c.what, in.Command.Args, c.want)
				}
			}
		default:
			t.Fatalf("%s 未投出任何命令", c.what)
		}
	}
}

// TestHistoryTrashNoPortHidesEntry 没有回收站端口（本存储未接入）时不画入口——点开只会是
// 一列空条目，画出来就是骗一次点击。
func TestHistoryTrashNoPortHidesEntry(t *testing.T) {
	t.Parallel()
	u := newHistUI(fakeRelTree{g: relFixtureGraph()}, fakeLister(nil))
	st := newHistoryState(u)
	q := new(input.Router)
	histFrameFor(q, u, st)
	found := map[string][2]int{}
	const step = 6
	for y := 480; y < 560 && len(found) == 0; y += step {
		for x := 1; x < 260 && len(found) == 0; x += step {
			q.Queue(ovPointer(pointer.Move, x, y))
			histFrameFor(q, u, st)
			if st.btnTrash.Hovered() {
				found["trash"] = [2]int{x, y}
			}
		}
	}
	if len(found) != 0 {
		t.Fatalf("没有回收站端口却画出了入口（命中于 %v）", found["trash"])
	}
}

// TestHistoryTrashFooterNeedsRows 空回收站不画底部占用与「清空」（列表区是一句空态）；
// 有条目才画。
func TestHistoryTrashFooterNeedsRows(t *testing.T) {
	t.Parallel()
	u, st := newTrashHistUI(nil)
	gtx, _ := frameGtxSize(input.Source{}, 260, 200)
	if dims := st.trashFoot(gtx, u.th); dims.Size != (image.Point{}) {
		t.Fatalf("空回收站的底部 = %v, want 零尺寸", dims.Size)
	}
	st.trashRows = trashFixture()
	gtx, _ = frameGtxSize(input.Source{}, 260, 200)
	if dims := st.trashFoot(gtx, u.th); dims.Size.Y == 0 {
		t.Fatal("有条目时底部占用行必须画出来")
	}
}

// TestTrashFullThreshold 阈值只决定「说不说」：条数或字节任一超过就提示。
func TestTrashFullThreshold(t *testing.T) {
	t.Parallel()
	cases := []struct {
		n     int
		bytes int64
		want  bool
	}{
		{0, 0, false},
		{histTrashWarnCount, histTrashWarnBytes, false},
		{histTrashWarnCount + 1, 0, true},
		{1, histTrashWarnBytes + 1, true},
	}
	for _, c := range cases {
		if got := trashFull(c.n, c.bytes); got != c.want {
			t.Fatalf("trashFull(%d, %d) = %v, want %v", c.n, c.bytes, got, c.want)
		}
	}
}
