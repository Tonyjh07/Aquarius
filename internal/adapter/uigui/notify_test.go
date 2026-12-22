package uigui

import (
	"errors"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

// TestUINotifyForwardsSession 前端通知口：能力透传平台、标题/正文/会话 ID 原样交给
// 平台气泡（会话 ID 作为点击标记），平台错误原样返回。
func TestUINotifyForwardsSession(t *testing.T) {
	t.Parallel()
	u := newFrameUI()
	fp := fakeOf(u)
	if !u.CanNotify() {
		t.Fatal("假平台缺省应具备进程内通知能力")
	}
	if err := u.Notify("Aquarius", "answer done", "C7"); err != nil {
		t.Fatalf("Notify: %v", err)
	}
	if len(fp.Notifies) != 1 || fp.Notifies[0].Title != "Aquarius" ||
		fp.Notifies[0].Body != "answer done" || fp.Notifies[0].Tag != "C7" {
		t.Fatalf("平台收到 %+v", fp.Notifies)
	}
	fp.NotifyErr = errors.New("tray not ready")
	if err := u.Notify("Aquarius", "another", "C8"); err == nil || err.Error() != "tray not ready" {
		t.Fatalf("err = %v, want tray not ready", err)
	}
	fp.NotifySupportedNow = false
	if u.CanNotify() {
		t.Fatal("平台不支持时 CanNotify 应为 false")
	}
}

// TestNotificationClickShowsAndSwitches 点击气泡：呼出主窗并经 /switch 切回通知所属
// 会话（与会话行点击同一通道）；标记为空只呼出不切会话。
func TestNotificationClickShowsAndSwitches(t *testing.T) {
	t.Parallel()
	u := newFrameUI()
	fp := fakeOf(u)
	fp.Main = 0x10
	u.inCh = make(chan port.UserInput, 4)
	u.inbox = make(chan uiMsg, 8)
	h := &platHost{u: u}

	h.NotificationClicked("C7")
	if fp.Reveals != 1 {
		t.Fatalf("Reveals = %d, want 1（点击应呼出主窗）", fp.Reveals)
	}
	select {
	case in := <-u.inCh:
		if in.Command == nil || in.Command.Name != uiCmdSwitch ||
			len(in.Command.Args) != 1 || in.Command.Args[0] != "C7" {
			t.Fatalf("in = %+v, want /switch C7", in)
		}
	default:
		t.Fatal("点击气泡未投 /switch")
	}

	h.NotificationClicked("")
	if fp.Reveals != 2 {
		t.Fatalf("空标记点击也应呼出窗口: Reveals=%d", fp.Reveals)
	}
	select {
	case in := <-u.inCh:
		t.Fatalf("空标记不应投命令: %+v", in)
	default:
	}
}
