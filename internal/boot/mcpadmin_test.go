package boot

// MCP 声明管理面装配根侧测试（v1.2.0）：写盘往返、名字查重、改描述重连、删除清状态、
// 探针不登记。宿主用假拨号器（不起进程、不发网络）。

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/adapter/uigui"
	"github.com/Tonyjh07/Aquarius/internal/plugin"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// fakeDialSession 假会话：Tools 回固定清单，Wait 阻塞到 Close。
type fakeDialSession struct {
	tools  []port.Tool
	closed chan struct{}
	once   sync.Once
}

func newFakeDialSession(tools []port.Tool) *fakeDialSession {
	return &fakeDialSession{tools: tools, closed: make(chan struct{})}
}

func (s *fakeDialSession) Tools(context.Context) ([]port.Tool, error) { return s.tools, nil }
func (s *fakeDialSession) Memory() port.MemoryStore                   { return nil }
func (s *fakeDialSession) Prompts(context.Context) ([]plugin.PromptInfo, error) {
	return []plugin.PromptInfo{{Name: "greet"}}, nil
}
func (s *fakeDialSession) RenderPrompt(context.Context, string, []string) (string, error) {
	return "", nil
}
func (s *fakeDialSession) Wait() error { <-s.closed; return errors.New("closed") }
func (s *fakeDialSession) Close() error {
	s.once.Do(func() { close(s.closed) })
	return nil
}
func (s *fakeDialSession) Stats() plugin.Stats { return plugin.Stats{} }

// fakeMCPDial 记录拨号次数与最近一次声明。
type fakeMCPDial struct {
	mu    sync.Mutex
	calls int
	last  plugin.Decl
	tools []port.Tool
	err   error
}

func (d *fakeMCPDial) dialer() plugin.Dialer {
	return func(_ context.Context, decl plugin.Decl) (plugin.Session, error) {
		d.mu.Lock()
		defer d.mu.Unlock()
		d.calls++
		d.last = decl
		if d.err != nil {
			return nil, d.err
		}
		return newFakeDialSession(d.tools), nil
	}
}

func (d *fakeMCPDial) callCount() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.calls
}

// mcpTestHost 造一套「配置 + 宿主 + 管理面」：配置文件先落一个空 mcpServers。
func mcpTestHost(t *testing.T) (*wiring, *fakeMCPDial, string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(`{"mcpServers":{}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	dial := &fakeMCPDial{tools: []port.Tool{thinkStub()}}
	h := plugin.New(plugin.Deps{Dial: dial.dialer()})
	h.Start(context.Background())
	w := &wiring{cfg: &fileConfig{MCPServers: map[string]plugin.MCPServer{}}, host: h, persist: &cfgWriter{path: path}}
	return w, dial, path
}

// mcpServersOf 读回配置文件里的 mcpServers 段。
func mcpServersOf(t *testing.T, path string) map[string]map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Servers map[string]map[string]any `json:"mcpServers"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("config 解析: %v\n%s", err, data)
	}
	return doc.Servers
}

// TestMCPAdminAdd 新增：整行命令按配置规则拆开 → 写盘 → 宿主登记并连接。
func TestMCPAdminAdd(t *testing.T) {
	w, dial, path := mcpTestHost(t)
	a := &mcpAdmin{w: w}

	err := a.Add(uigui.ServerDraft{
		Name: "web", Transport: "stdio", Launch: `npx -y srv --root "C:\Program Files\x"`,
	})
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	decl, ok := w.host.Decl("web")
	if !ok {
		t.Fatal("宿主没有登记 web")
	}
	if decl.Command != "npx" || len(decl.Args) != 4 || decl.Args[3] != `C:\Program Files\x` {
		t.Fatalf("命令行拆得不对：%q %v", decl.Command, decl.Args)
	}
	if dial.callCount() != 1 {
		t.Fatalf("拨号 %d 次，期望 1（新增即连接）", dial.callCount())
	}
	if st, ok := w.host.Decl("web"); !ok || st.Source != plugin.SourceConfig {
		t.Fatalf("来源应为 config：%+v", st)
	}
	servers := mcpServersOf(t, path)
	if servers["web"]["command"] != "npx" {
		t.Fatalf("配置没写对：%+v", servers)
	}
}

// TestMCPAdminAddDuplicate 名字重复当场报错，且不动磁盘。
func TestMCPAdminAddDuplicate(t *testing.T) {
	w, _, path := mcpTestHost(t)
	a := &mcpAdmin{w: w}

	if err := a.Add(uigui.ServerDraft{Name: "web", Transport: "stdio", Launch: "srv"}); err != nil {
		t.Fatalf("首次 Add: %v", err)
	}
	err := a.Add(uigui.ServerDraft{Name: "web", Transport: "stdio", Launch: "srv2"})
	if err == nil || !strings.Contains(err.Error(), "web") {
		t.Fatalf("重名应报错：%v", err)
	}
	if servers := mcpServersOf(t, path); servers["web"]["command"] != "srv" {
		t.Fatalf("重名被拒却改了配置：%+v", servers)
	}
}

// TestMCPAdminAddValidates 空命令在入口拦下：不写盘、不登记、不拨号。
func TestMCPAdminAddValidates(t *testing.T) {
	w, dial, path := mcpTestHost(t)
	a := &mcpAdmin{w: w}

	if err := a.Add(uigui.ServerDraft{Name: "bad", Transport: "stdio"}); err == nil {
		t.Fatal("空命令应报错")
	}
	if _, ok := w.host.Decl("bad"); ok {
		t.Fatal("校验失败不应登记")
	}
	if dial.callCount() != 0 {
		t.Fatalf("校验失败仍拨号：%d 次", dial.callCount())
	}
	if len(mcpServersOf(t, path)) != 0 {
		t.Fatal("校验失败不应写盘")
	}
}

// TestMCPAdminUpdate 改描述：写盘 + 重连，且方向不被旧值覆盖。
func TestMCPAdminUpdate(t *testing.T) {
	w, dial, path := mcpTestHost(t)
	a := &mcpAdmin{w: w}

	if err := a.Add(uigui.ServerDraft{Name: "web", Transport: "stdio", Launch: "srv"}); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if err := a.Update("web", uigui.ServerDraft{
		Transport: "stdio", Command: "srv2", Args: []string{"--x"}, Env: map[string]string{"K": "secret:K"}, Risk: "confirm",
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	decl, _ := w.host.Decl("web")
	if decl.Command != "srv2" || len(decl.Args) != 1 || decl.Risk != "confirm" {
		t.Fatalf("声明没换掉：%+v", decl)
	}
	if dial.callCount() != 2 {
		t.Fatalf("拨号 %d 次，期望 2（改描述必须重连）", dial.callCount())
	}
	servers := mcpServersOf(t, path)
	if servers["web"]["command"] != "srv2" || servers["web"]["risk"] != "confirm" {
		t.Fatalf("配置没写对：%+v", servers)
	}
}

// TestMCPAdminUpdateRefusesPluginsSource plugins 目录来源不允许经界面改（那是文件的事）。
func TestMCPAdminUpdateRefusesPluginsSource(t *testing.T) {
	w, _, _ := mcpTestHost(t)
	a := &mcpAdmin{w: w}
	if err := w.host.AddDecl(context.Background(), plugin.Decl{
		Name: "ext", MCPConfig: plugin.MCPConfig{Transport: "stdio", Command: "srv"}, Source: plugin.SourcePlugins,
	}); err != nil {
		t.Fatalf("造假声明: %v", err)
	}
	if err := a.Update("ext", uigui.ServerDraft{Transport: "stdio", Command: "x"}); err == nil {
		t.Fatal("plugins 来源应拒绝编辑")
	}
}

// TestMCPAdminRemove 删除：声明与状态一起从配置里消失，工具面随之清掉。
func TestMCPAdminRemove(t *testing.T) {
	w, _, path := mcpTestHost(t)
	a := &mcpAdmin{w: w}

	if err := a.Add(uigui.ServerDraft{Name: "web", Transport: "stdio", Launch: "srv"}); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if err := a.Remove("web"); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if _, ok := w.host.Decl("web"); ok {
		t.Fatal("删除后声明仍在")
	}
	if len(mcpServersOf(t, path)) != 0 {
		t.Fatalf("配置里还有：%+v", mcpServersOf(t, path))
	}
	for _, info := range w.host.List() {
		if info.Name == "web" {
			t.Fatalf("清单里还有：%+v", info)
		}
	}
	if err := a.Remove("web"); err == nil {
		t.Fatal("重复删除应报错")
	}
}

// TestMCPAdminProbe 探针用草稿、不登记；拨号失败原样报因。
func TestMCPAdminProbe(t *testing.T) {
	w, dial, _ := mcpTestHost(t)
	a := &mcpAdmin{w: w}

	res, err := a.Probe(uigui.ServerDraft{Name: "draft", Transport: "stdio", Launch: "srv --a"})
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if len(res.Tools) != 1 || res.Tools[0] != "think" {
		t.Fatalf("工具清单 = %v", res.Tools)
	}
	if res.Prompts != 1 {
		t.Fatalf("prompt 数 = %d，期望 1", res.Prompts)
	}
	if _, ok := w.host.Decl("draft"); ok {
		t.Fatal("探针不该登记声明")
	}

	dial.err = errors.New("srv not found")
	if _, err := a.Probe(uigui.ServerDraft{Name: "draft", Transport: "stdio", Launch: "nope"}); err == nil {
		t.Fatal("拨号失败应报错")
	} else if !strings.Contains(err.Error(), "srv not found") {
		t.Fatalf("报因丢了：%v", err)
	}
}
