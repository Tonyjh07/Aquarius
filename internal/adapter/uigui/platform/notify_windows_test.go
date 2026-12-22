//go:build windows

package platform

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf16"
)

// clickHost 托盘回调宿主替身：只关心点击/显隐，其余方法用嵌入接口占位（测试不调到）。
type clickHost struct {
	Host
	clicked []string
	shown   int
}

func (h *clickHost) NotificationClicked(tag string) { h.clicked = append(h.clicked, tag) }
func (h *clickHost) ToggleShow()                    { h.shown++ }

// TestBalloonNID 气泡数据结构：NIM_MODIFY + NIF_INFO 的字段、UTF-16 上限截断与 NUL 剔除。
func TestBalloonNID(t *testing.T) {
	t.Parallel()
	nid := balloonNID(0x1234, "Aquarius", "answer ready")
	if nid.cbSize == 0 || nid.hWnd != 0x1234 || nid.uID != 1 {
		t.Fatalf("字段不对: %+v", nid)
	}
	if nid.uFlags != nifInfo || nid.dwInfoFlags != niifInfo {
		t.Fatalf("flags = %#x infoFlags = %#x", nid.uFlags, nid.dwInfoFlags)
	}
	if got := utf16ToString(nid.szInfoTitle[:]); got != "Aquarius" {
		t.Fatalf("title = %q", got)
	}
	if got := utf16ToString(nid.szInfo[:]); got != "answer ready" {
		t.Fatalf("body = %q", got)
	}

	// 内嵌 NUL 剔除；超长按 63/255 码元截断（各留一个 NUL 位）。
	nid = balloonNID(1, "A\x00B", "x\x00y")
	if got := utf16ToString(nid.szInfoTitle[:]); got != "AB" {
		t.Fatalf("NUL 未剔除: title = %q", got)
	}
	if got := utf16ToString(nid.szInfo[:]); got != "xy" {
		t.Fatalf("NUL 未剔除: body = %q", got)
	}
	nid = balloonNID(1, strings.Repeat("字", 100), strings.Repeat("句", 300))
	if n := utf16ToString(nid.szInfoTitle[:]); len([]rune(n)) != len(nid.szInfoTitle)-1 {
		t.Fatalf("title 截断长度 = %d, want %d", len([]rune(n)), len(nid.szInfoTitle)-1)
	}
	if n := utf16ToString(nid.szInfo[:]); len([]rune(n)) != len(nid.szInfo)-1 {
		t.Fatalf("body 截断长度 = %d, want %d", len([]rune(n)), len(nid.szInfo)-1)
	}

	// 截点落在代理对中间：只保留完整字符，不留孤立高半代理。
	nid = balloonNID(1, strings.Repeat("a", 62)+"😀", "ok")
	if got := utf16ToString(nid.szInfoTitle[:]); got != strings.Repeat("a", 62) {
		t.Fatalf("代理对被劈开: %q", got)
	}
}

// utf16ToString 取数组到第一个 NUL 为止（Win32 串语义）。
func utf16ToString(u []uint16) string {
	for i, c := range u {
		if c == 0 {
			return string(utf16.Decode(u[:i]))
		}
	}
	return string(utf16.Decode(u))
}

// TestTrayEventBalloonClick 点击托盘气泡经 Host 回传最近一条通知的标记；标记为空
// 也回传（宿主只呼出窗口）；左键仍走显隐切换。
func TestTrayEventBalloonClick(t *testing.T) {
	t.Parallel()
	h := &clickHost{}
	p := &Plat{host: h}
	p.notifyTag = "C9"
	p.trayEvent(0, ninBalloonUserClick)
	p.notifyTag = ""
	p.trayEvent(0, ninBalloonUserClick)
	p.trayEvent(0, wmLButtonUp)
	if len(h.clicked) != 2 || h.clicked[0] != "C9" || h.clicked[1] != "" {
		t.Fatalf("clicked = %#v, want [C9 \"\"]", h.clicked)
	}
	if h.shown != 1 {
		t.Fatalf("shown = %d, want 1（左键仍切显隐）", h.shown)
	}
}

// TestNotifyWithoutTray 托盘未就绪时报 ErrNotifyUnavailable；空正文不发也不报错。
func TestNotifyWithoutTray(t *testing.T) {
	p := New(Config{})
	old := shellHWND.Swap(0)
	t.Cleanup(func() { shellHWND.Store(old) })
	if !p.NotifySupported() {
		t.Fatal("Windows 应报告支持进程内通知")
	}
	if err := p.Notify("Aquarius", "   ", "C1"); err != nil {
		t.Fatalf("空正文应静默成功: %v", err)
	}
	if err := p.Notify("Aquarius", "正文", "C1"); !errors.Is(err, ErrNotifyUnavailable) {
		t.Fatalf("err = %v, want ErrNotifyUnavailable", err)
	}
}
