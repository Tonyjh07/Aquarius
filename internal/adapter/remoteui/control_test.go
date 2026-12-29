package remoteui

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/adapter/httplink"
	"github.com/Tonyjh07/Aquarius/internal/port"
	"github.com/Tonyjh07/Aquarius/internal/port/wire"
)

func TestConnectFileRoundTripAndNoToken(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ConnectFileName)

	// 文件不存在：found=false 且不报错。
	if _, found, err := LoadConnect(path); err != nil || found {
		t.Fatalf("missing file: found=%v err=%v", found, err)
	}
	// 保存：地址规范化、设备名去空白；磁盘内容不含令牌字段。
	if err := SaveConnect(path, ConnectConfig{URL: " 192.168.1.10:8765/ ", Name: "  box  "}); err != nil {
		t.Fatalf("SaveConnect: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "token") {
		t.Fatalf("connect file must not store tokens: %s", raw)
	}
	cfg, found, err := LoadConnect(path)
	if err != nil || !found {
		t.Fatalf("LoadConnect: found=%v err=%v", found, err)
	}
	if cfg.URL != "http://192.168.1.10:8765" || cfg.Name != "box" {
		t.Fatalf("loaded = %+v", cfg)
	}
	// 坏地址拒存；坏文件报错。
	if err := SaveConnect(path, ConnectConfig{URL: "ftp://x"}); err == nil {
		t.Fatal("bad URL should be rejected")
	}
	if err := os.WriteFile(path, []byte("{bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadConnect(path); err == nil {
		t.Fatal("corrupt file should fail")
	}
}

// startControlServer 起一台独立后端服务器（第二台服务器用）。
func startControlServer(t *testing.T, be *testBackend) *httplink.Server {
	t.Helper()
	srv, err := httplink.New(httplink.Options{
		Addr:    "127.0.0.1:0",
		UI:      http.NotFoundHandler(),
		Backend: be,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	return srv
}

// TestClientSwitchPauseReconnect 运行期控制：手动断开后不再重连、恢复立即连上；
// Switch 换到另一台服务器并清空旧视图；SetName 更新客户端设备名。
func TestClientSwitchPauseReconnect(t *testing.T) {
	be1 := newTestBackend()
	rc, f, _ := newTestRemote(t, be1)
	waitEvent(t, f, func(ev port.Event) bool { _, ok := ev.(port.ClearEvent); return ok })
	waitFor(t, "connected", rc.Connected)

	// 手动断开：连接状态落下且停在 paused。
	rc.SetPaused(true)
	waitFor(t, "paused", func() bool { return rc.Paused() && !rc.Connected() })
	// 等过一小段退避周期：不应自己连回来。
	time.Sleep(150 * time.Millisecond)
	if rc.Connected() {
		t.Fatal("paused client must not reconnect by itself")
	}
	// 恢复：立刻连上。
	rc.SetPaused(false)
	waitFor(t, "resumed", rc.Connected)

	// 设备名更新。
	rc.SetName("newbox")
	if rc.ClientName() != "newbox" {
		t.Fatalf("name = %q", rc.ClientName())
	}

	// 第二台服务器：切换后当前会话变成 t1 且在流里收到新服务器历史。
	be2 := &testBackend{
		avail:    true,
		sessions: []httplink.SessionInfo{{ID: "t1", Title: "second", Messages: 1}},
		msgs: map[string][]wire.Message{
			"t1": {{ID: "n1", Role: "assistant", Parts: []wire.Part{{Kind: "text", Text: "from second"}}}},
		},
	}
	srv2 := startControlServer(t, be2)
	if err := rc.Switch("http://"+srv2.Addr(), "tok2"); err != nil {
		t.Fatalf("Switch: %v", err)
	}
	if rc.BaseURL() != "http://"+srv2.Addr() || !rc.TokenSet() {
		t.Fatalf("endpoint = %q tokenSet=%v", rc.BaseURL(), rc.TokenSet())
	}
	waitFor(t, "switched session", func() bool { return rc.Connected() && rc.Current() == "t1" })
	hist := waitEvent(t, f, func(ev port.Event) bool {
		h, ok := ev.(port.HistoryEvent)
		return ok && h.Session == "t1"
	}).(port.HistoryEvent)
	if len(hist.Message.Content) != 1 || hist.Message.Content[0].Text != "from second" {
		t.Fatalf("new server history = %+v", hist)
	}
	if err := rc.Switch("ftp://bad", ""); err == nil {
		t.Fatal("bad URL switch should fail")
	}
	// 旧服务器的未切换断言：地址保持不变（坏地址不落盘、不清视图）。
	if rc.BaseURL() != "http://"+srv2.Addr() {
		t.Fatalf("endpoint changed after bad switch: %q", rc.BaseURL())
	}
}
