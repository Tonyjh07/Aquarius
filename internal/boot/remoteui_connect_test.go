//go:build !nogui

package boot

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/adapter/remoteui"
	"github.com/Tonyjh07/Aquarius/internal/port/uiapi"
)

// swapConnectWindowRunner 换连接窗宿主并返回还原函数（测试不得真开窗）。
func swapConnectWindowRunner(fake func(uiapi.ConnectRequest) (uiapi.ConnectOutcome, error)) func() {
	prev := connectWindowRunner
	connectWindowRunner = fake
	return func() { connectWindowRunner = prev }
}

func TestResolveUIConnectFlagAndSaved(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("AQUARIUS_TOKEN", "envtok")
	w := &wiring{profileDir: dir, stderr: &bytes.Buffer{}}

	// 1) -connect 优先：裸主机端口补 http://，令牌回落环境变量。
	w.connect = "192.168.1.10:8765"
	w.devName = "laptop"
	got, canceled, err := w.resolveUIConnect()
	if err != nil || canceled {
		t.Fatalf("flag resolve: canceled=%v err=%v", canceled, err)
	}
	if got.URL != "http://192.168.1.10:8765" || got.Token != "envtok" || got.Name != "laptop" {
		t.Fatalf("flag target = %+v", got)
	}
	// 坏地址按参数错返回。
	w.connect = "ftp://bad"
	if _, _, err := w.resolveUIConnect(); err == nil {
		t.Fatal("bad -connect should fail")
	}

	// 2) 无 -connect：读保存的 ui_connect.json（令牌仍不来自磁盘，-name 可覆盖设备名）。
	saved := filepath.Join(dir, remoteui.ConnectFileName)
	if err := remoteui.SaveConnect(saved, remoteui.ConnectConfig{URL: "http://10.0.0.2:8765", Name: "desk"}); err != nil {
		t.Fatal(err)
	}
	w.connect = ""
	w.devName = ""
	got, canceled, err = w.resolveUIConnect()
	if err != nil || canceled {
		t.Fatalf("saved resolve: canceled=%v err=%v", canceled, err)
	}
	if got.URL != "http://10.0.0.2:8765" || got.Name != "desk" || got.Token != "envtok" {
		t.Fatalf("saved target = %+v", got)
	}
	w.devName = "laptop2"
	got, _, _ = w.resolveUIConnect()
	if got.Name != "laptop2" {
		t.Fatalf("-name should override saved name: %+v", got)
	}
}

func TestResolveUIConnectWindow(t *testing.T) {
	dir := t.TempDir()
	w := &wiring{profileDir: dir, stderr: &bytes.Buffer{}}
	var gotReq uiapi.ConnectRequest
	restore := swapConnectWindowRunner(func(req uiapi.ConnectRequest) (uiapi.ConnectOutcome, error) {
		gotReq = req
		return uiapi.ConnectOutcome{OK: true, URL: "10.0.0.9:8765", Name: "box", Token: "once"}, nil
	})
	defer restore()

	got, canceled, err := w.resolveUIConnect()
	if err != nil || canceled {
		t.Fatalf("window resolve: canceled=%v err=%v", canceled, err)
	}
	if got.URL != "http://10.0.0.9:8765" || got.Name != "box" || got.Token != "once" {
		t.Fatalf("window target = %+v", got)
	}
	if gotReq.Check == nil {
		t.Fatal("connect window should receive URL check")
	}
	// 提交后写回 ui_connect.json：只有地址与设备名，没有令牌。
	raw, err := os.ReadFile(filepath.Join(dir, remoteui.ConnectFileName))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "10.0.0.9:8765") || !strings.Contains(string(raw), "box") ||
		strings.Contains(string(raw), "once") {
		t.Fatalf("saved connect file = %s", raw)
	}

	// 取消：不写文件、返回 canceled。
	dir2 := t.TempDir()
	w2 := &wiring{profileDir: dir2, stderr: &bytes.Buffer{}}
	restoreCancel := swapConnectWindowRunner(func(uiapi.ConnectRequest) (uiapi.ConnectOutcome, error) {
		return uiapi.ConnectOutcome{}, nil
	})
	_, canceled, err = w2.resolveUIConnect()
	restoreCancel()
	if err != nil || !canceled {
		t.Fatalf("cancel: canceled=%v err=%v", canceled, err)
	}
	if _, err := os.Stat(filepath.Join(dir2, remoteui.ConnectFileName)); !os.IsNotExist(err) {
		t.Fatalf("canceled window must not save connect file: %v", err)
	}

	// 损坏的保存文件：忽略并回到连接窗，提交后覆盖。
	dir3 := t.TempDir()
	bad := filepath.Join(dir3, remoteui.ConnectFileName)
	if err := os.WriteFile(bad, []byte("{bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	w3 := &wiring{profileDir: dir3, stderr: &bytes.Buffer{}}
	restore3 := swapConnectWindowRunner(func(uiapi.ConnectRequest) (uiapi.ConnectOutcome, error) {
		return uiapi.ConnectOutcome{OK: true, URL: "http://10.0.0.3:8765", Name: "box3"}, nil
	})
	defer restore3()
	got, canceled, err = w3.resolveUIConnect()
	if err != nil || canceled || got.URL != "http://10.0.0.3:8765" {
		t.Fatalf("corrupt saved: target=%+v canceled=%v err=%v", got, canceled, err)
	}
	if _, found, err := remoteui.LoadConnect(bad); err != nil || !found {
		t.Fatalf("corrupt file should be replaced: found=%v err=%v", found, err)
	}
}

func TestRemoteConnAdminActions(t *testing.T) {
	dir := t.TempDir()
	identPath := filepath.Join(dir, "ui_identity.json")
	connectPath := filepath.Join(dir, remoteui.ConnectFileName)
	id0, err := remoteui.EnsureIdentity(identPath, "box", "windows")
	if err != nil {
		t.Fatal(err)
	}
	rc, err := remoteui.New(remoteui.Options{
		BaseURL: "http://127.0.0.1:1", Token: "t0", ClientID: id0.ClientID, Name: "box", Platform: "windows",
	})
	if err != nil {
		t.Fatal(err)
	}
	w := &wiring{profileDir: dir, stderr: &bytes.Buffer{}}
	admin := newRemoteConnAdmin(w, rc, id0.ClientID, identPath, connectPath, "t0")

	snap := admin.Snapshot()
	if snap.URL != "http://127.0.0.1:1" || snap.Name != "box" || snap.ClientID != id0.ClientID || !snap.TokenSet {
		t.Fatalf("initial snapshot = %+v", snap)
	}
	// 断开 / 恢复 / 重连直接落到客户端。
	admin.SetPaused(true)
	if s := admin.Snapshot(); !s.Paused {
		t.Fatalf("paused snapshot = %+v", s)
	}
	admin.Reconnect()
	if s := admin.Snapshot(); s.Paused {
		t.Fatalf("reconnect should resume: %+v", s)
	}
	admin.SetPaused(false)

	// 同址改名且令牌留空：沿用原令牌。
	if err := admin.SetServer("http://127.0.0.1:1", "box2", ""); err != nil {
		t.Fatalf("same-url SetServer: %v", err)
	}
	snap = admin.Snapshot()
	if snap.URL != "http://127.0.0.1:1" || snap.Name != "box2" || !snap.TokenSet {
		t.Fatalf("same-url snapshot = %+v", snap)
	}
	// 换址且显式给令牌：写回 ui_connect.json（不含令牌）、身份文件改名、端点切换。
	t.Setenv("AQUARIUS_TOKEN", "envtok")
	if err := admin.SetServer("10.0.0.5:8765", "box3", "t1"); err != nil {
		t.Fatalf("switch SetServer: %v", err)
	}
	snap = admin.Snapshot()
	if snap.URL != "http://10.0.0.5:8765" || snap.Name != "box3" || !snap.TokenSet {
		t.Fatalf("switched snapshot = %+v", snap)
	}
	cfg, found, err := remoteui.LoadConnect(connectPath)
	if err != nil || !found || cfg.URL != "http://10.0.0.5:8765" || cfg.Name != "box3" {
		t.Fatalf("saved connect = %+v found=%v err=%v", cfg, found, err)
	}
	raw, _ := os.ReadFile(connectPath)
	if strings.Contains(string(raw), "t1") {
		t.Fatalf("connect file leaked token: %s", raw)
	}
	ident, err := remoteui.EnsureIdentity(identPath, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if ident.Name != "box3" || ident.ClientID != id0.ClientID {
		t.Fatalf("identity after switch = %+v", ident)
	}
	// 换址且令牌留空：改读环境变量 AQUARIUS_TOKEN。
	if err := admin.SetServer("http://10.0.0.6:8765", "", ""); err != nil {
		t.Fatalf("env-token SetServer: %v", err)
	}
	if s := admin.Snapshot(); s.URL != "http://10.0.0.6:8765" || !s.TokenSet {
		t.Fatalf("env-token snapshot = %+v", s)
	}
	// 坏地址拒改，已保存的地址不变。
	if err := admin.SetServer("ftp://bad", "x", ""); err == nil {
		t.Fatal("bad URL should fail")
	}
	if s := admin.Snapshot(); s.URL != "http://10.0.0.6:8765" {
		t.Fatalf("endpoint changed after bad switch: %+v", s)
	}
}
