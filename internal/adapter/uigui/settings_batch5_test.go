package uigui

import (
	"errors"
	"image"
	"strings"
	"testing"

	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port/wire"
)

// i18nTf 文案表取词（带参数；与界面同源）。
func i18nTf(key string, args ...any) string { return i18n.Tf(key, args...) }

// fakeConnectionAdmin 连接管理面替身：记录调用并把动作反映在快照上。
type fakeConnectionAdmin struct {
	snap     ConnectionSnapshot
	pauses   []bool
	reconns  int
	servers  []string
	serverOK bool // false = SetServer 返回错误
}

func (a *fakeConnectionAdmin) Snapshot() ConnectionSnapshot { return a.snap }

func (a *fakeConnectionAdmin) Reconnect() { a.reconns++ }

func (a *fakeConnectionAdmin) SetPaused(paused bool) {
	a.pauses = append(a.pauses, paused)
	a.snap.Paused = paused
}

func (a *fakeConnectionAdmin) SetServer(url, name, token string) error {
	a.servers = append(a.servers, url+"|"+name+"|"+token)
	if !a.serverOK {
		return errors.New("switch refused")
	}
	norm, err := wire.NormalizeBaseURL(url)
	if err != nil {
		return err
	}
	a.snap.URL = norm
	if name != "" {
		a.snap.Name = name
	}
	if token != "" {
		a.snap.TokenSet = true
	}
	return nil
}

func newTestConnAdmin() *fakeConnectionAdmin {
	return &fakeConnectionAdmin{
		serverOK: true,
		snap: ConnectionSnapshot{
			URL: "http://10.0.0.1:8765", Name: "box", ClientID: "ui-1",
			Connected: true, TokenSet: true,
		},
	}
}

// TestAboutConnectionRows 关于页远程连接区：有管理面才出现；编辑态与反馈行随状态增删。
func TestAboutConnectionRows(t *testing.T) {
	t.Parallel()
	f := newSettingsFormState()
	// 未注入管理面：不出现远程连接区。
	for _, r := range (aboutPage{}).Rows(f) {
		if r.kind == rowConnInfo || r.text == i18nT("ui.page.about.section_conn") {
			t.Fatalf("unconnected about page should not show connection section: %+v", r)
		}
	}
	f.connection = newTestConnAdmin()
	rows := aboutPage{}.Rows(f)
	want := []rowKind{rowAboutHero, rowSection, rowAboutVersion, rowAboutUpdate, rowUpdEnabled, rowUpdRepo,
		rowAboutRuntime, rowSection, rowConnInfo, rowConnActions, rowSection, rowAboutProject,
		rowSection, rowAboutCopyright, rowAboutLicense, rowAboutNote}
	if len(rows) != len(want) {
		t.Fatalf("rows = %d, want %d", len(rows), len(want))
	}
	for i, k := range want {
		if rows[i].kind != k {
			t.Fatalf("row %d = %v, want %v", i, rows[i].kind, k)
		}
	}
	// 展开编辑态：多出三格编辑与按钮行，反馈行只在有文案时出现。
	f.connEdit = true
	rows = aboutPage{}.Rows(f)
	hasURL, hasBtns := false, false
	for _, r := range rows {
		if r.kind == rowConnURL {
			hasURL = true
		}
		if r.kind == rowConnEditBtns {
			hasBtns = true
		}
	}
	if !hasURL || !hasBtns {
		t.Fatalf("edit rows missing: %+v", rows)
	}
	f.connStatus = "x"
	rows = aboutPage{}.Rows(f)
	foundStatus, foundActions := -1, -1
	for i, r := range rows {
		if r.kind == rowConnStatus {
			foundStatus = i
		}
		if r.kind == rowConnActions {
			foundActions = i
		}
	}
	if foundStatus < 0 || foundActions < 0 || foundStatus < foundActions {
		t.Fatalf("status row missing or misplaced: status=%d actions=%d rows=%+v", foundStatus, foundActions, rows)
	}
}

// TestAboutConnectionActions 动作：断开/连接切换、重连、更换服务器（回填、取消、保存、失败）。
func TestAboutConnectionActions(t *testing.T) {
	t.Parallel()
	admin := newTestConnAdmin()
	f := newSettingsFormState()
	f.connection = admin
	gtx := eventsGtx()

	// 断开 → 恢复。
	f.connOpen.Click()
	aboutConnEvents(gtx, f)
	if len(admin.pauses) != 1 || !admin.pauses[0] || !admin.snap.Paused {
		t.Fatalf("disconnect = %v snap=%+v", admin.pauses, admin.snap)
	}
	f.connOpen.Click()
	aboutConnEvents(gtx, f)
	if len(admin.pauses) != 2 || admin.pauses[1] || admin.snap.Paused {
		t.Fatalf("resume = %v snap=%+v", admin.pauses, admin.snap)
	}
	// 重新连接。
	f.connReconn.Click()
	aboutConnEvents(gtx, f)
	if admin.reconns != 1 {
		t.Fatalf("reconnects = %d", admin.reconns)
	}
	// 展开更换表单：回填当前地址与设备名，令牌框留空。
	f.connChange.Click()
	aboutConnEvents(gtx, f)
	if !f.connEdit || f.connURL.Text() != "http://10.0.0.1:8765" || f.connName.Text() != "box" || f.connToken.Text() != "" {
		t.Fatalf("edit state = %v (%q,%q,%q)", f.connEdit, f.connURL.Text(), f.connName.Text(), f.connToken.Text())
	}
	// 取消：收起并清空反馈。
	f.connCancel.Click()
	aboutConnEvents(gtx, f)
	if f.connEdit {
		t.Fatal("cancel should close edit")
	}
	// 失败：留在编辑态并显示错误。
	admin.serverOK = false
	f.connChange.Click()
	aboutConnEvents(gtx, f)
	f.connURL.SetText("http://10.0.0.9:8765")
	f.connApply.Click()
	aboutConnEvents(gtx, f)
	if !f.connEdit || !f.connErr || !strings.Contains(f.connStatus, "switch refused") {
		t.Fatalf("failed apply: edit=%v err=%v status=%q", f.connEdit, f.connErr, f.connStatus)
	}
	// 成功：收起编辑、显示新地址、带上去空白后的值。
	admin.serverOK = true
	f.connURL.SetText(" 10.0.0.9:8765 ")
	f.connName.SetText(" box2 ")
	f.connToken.SetText(" tok ")
	f.connApply.Click()
	aboutConnEvents(gtx, f)
	if f.connEdit || f.connErr {
		t.Fatalf("successful apply: edit=%v err=%v status=%q", f.connEdit, f.connErr, f.connStatus)
	}
	if len(admin.servers) == 0 || admin.servers[len(admin.servers)-1] != "10.0.0.9:8765|box2|tok" {
		t.Fatalf("servers = %v", admin.servers)
	}
	if f.connStatus != i18nTf("ui.page.about.conn_switched", "url", "http://10.0.0.9:8765") {
		t.Fatalf("status = %q", f.connStatus)
	}
}

// TestConnectWindowForm 启动期连接窗表单：空地址与校验失败拦下；通过后规范化并返回。
func TestConnectWindowForm(t *testing.T) {
	t.Parallel()
	var got ConnectOutcome
	calls := 0
	f := newConnectForm(ConnectRequest{
		URL:   "http://",
		Name:  " box ",
		Token: " tok ",
		Check: wire.NormalizeBaseURL,
	}, func(out ConnectOutcome) {
		calls++
		got = out
	})
	if f.url.Text() != "http://" || f.name.Text() != "box" || f.token.Text() != "tok" {
		t.Fatalf("prefill = (%q,%q,%q)", f.url.Text(), f.name.Text(), f.token.Text())
	}
	// "http://" 只有协议没有主机：校验失败，不回调。
	f.submit()
	if calls != 0 || !f.err || f.status == "" {
		t.Fatalf("invalid submit: calls=%d err=%v status=%q", calls, f.err, f.status)
	}
	// 空地址同样拦下。
	f.url.SetText("   ")
	f.submit()
	if calls != 0 || !f.err {
		t.Fatalf("empty submit: calls=%d err=%v", calls, f.err)
	}
	// 合法地址：规范化后回调，设备名与令牌去空白。
	f.url.SetText(" 10.0.0.2:8765 ")
	f.submit()
	if calls != 1 || !got.OK || got.URL != "http://10.0.0.2:8765" || got.Name != "box" || got.Token != "tok" {
		t.Fatalf("outcome = %+v calls=%d", got, calls)
	}

	// 无校验回调时仍要求非空地址。
	f2 := newConnectForm(ConnectRequest{}, func(ConnectOutcome) { t.Fatal("should not submit") })
	f2.submit()
	if !f2.err || f2.status != i18nT("remote.connect.err_empty") {
		t.Fatalf("empty no-check status = %q err=%v", f2.status, f2.err)
	}
}

// TestConnectWindowFrameRenders 连接窗单帧渲染不崩、占据约束尺寸。
func TestConnectWindowFrameRenders(t *testing.T) {
	t.Parallel()
	restoreLight(t)
	f := newConnectForm(ConnectRequest{URL: "http://x"}, func(ConnectOutcome) {})
	var ops op.Ops
	gtx := layout.Context{
		Ops:         &ops,
		Source:      new(input.Router).Source(),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(connectWinW, connectWinH)),
	}
	dims := connectFrame(gtx, testTheme(), f)
	if dims.Size.X != connectWinW || dims.Size.Y != connectWinH {
		t.Fatalf("frame size = %v", dims.Size)
	}
}
