package boot

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/adapter/toolrun"
	"github.com/Tonyjh07/Aquarius/internal/app"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/plugin"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// specTool 只带声明的工具替身。
type specTool struct{ spec tool.Spec }

func (s *specTool) Spec() tool.Spec { return s.spec }
func (s *specTool) Execute(context.Context, tool.Call) (tool.Result, error) {
	return tool.Result{OK: true}, nil
}

// fakePluginSession plugin.Session 替身（刷新逻辑只需 Tools/Prompts）。
type fakePluginSession struct {
	tools      []port.Tool
	prompts    []plugin.PromptInfo
	toolsErr   error
	promptsErr error
	block      chan struct{} // 非 nil 时 Tools 阻塞其上（超时测试）
}

func (f *fakePluginSession) Tools(ctx context.Context) ([]port.Tool, error) {
	if f.block != nil {
		select { // 与真实实现一致：尊重 ctx（超时由调用方注入）
		case <-f.block:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return f.tools, f.toolsErr
}
func (f *fakePluginSession) Memory() port.MemoryStore { return nil }
func (f *fakePluginSession) Prompts(context.Context) ([]plugin.PromptInfo, error) {
	return f.prompts, f.promptsErr
}
func (f *fakePluginSession) RenderPrompt(context.Context, string, []string) (string, error) {
	return "", nil
}
func (f *fakePluginSession) Wait() error  { return nil }
func (f *fakePluginSession) Close() error { return nil }
func (f *fakePluginSession) Stats() plugin.Stats {
	return plugin.Stats{}
}

// TestWithPromptSource MCP prompt 渲染文本的来源标记（contracts §6.3）：渲染结果将
// 作为用户输入走完整 Turn，首行注明「来自外部服务」，防止 prompt 文本冒充用户身份。
func TestWithPromptSource(t *testing.T) {
	got := withPromptSource("web", "search", "BODY")
	if !strings.Contains(got, "web") || !strings.Contains(got, "search") {
		t.Fatalf("标记缺来源信息: %q", got)
	}
	if !strings.HasSuffix(got, "\n\nBODY") {
		t.Fatalf("标记后应跟空行与原文: %q", got)
	}
}

// TestPluginSurfacesRefresh 工具面随就绪集增减（session 尚未建好时只刷工具）：
// 上线注册、下线移除、再上线换新——registered 记录驱动移除。
func TestPluginSurfacesRefresh(t *testing.T) {
	t.Parallel()
	runner := toolrun.New(toolrun.Options{})
	var sess *app.Session // nil：验证 session 未建时安全短路
	ready := map[string]plugin.Session{
		"a": &fakePluginSession{tools: []port.Tool{
			&specTool{spec: tool.Spec{Name: "mcp:a:t1"}},
			&specTool{spec: tool.Spec{Name: "mcp:a:t2"}},
		}},
	}
	s := &pluginSurfaces{
		runner:     runner,
		session:    func() *app.Session { return sess },
		ready:      func() map[string]plugin.Session { return ready },
		callCtx:    context.Background(),
		log:        func(port.LogLevel, string, string, string, ...any) {},
		registered: map[string][]string{},
	}
	ctx := context.Background()

	s.refresh()
	specs, err := runner.Specs(ctx)
	if err != nil || len(specs) != 2 {
		t.Fatalf("specs = %+v, %v, want 2", specs, err)
	}

	// a 下线、b 上线：a 的工具移除，b 的注册。
	ready = map[string]plugin.Session{
		"b": &fakePluginSession{tools: []port.Tool{
			&specTool{spec: tool.Spec{Name: "mcp:b:t1"}},
		}},
	}
	s.refresh()
	specs, _ = runner.Specs(ctx)
	if len(specs) != 1 || specs[0].Name != "t1" {
		t.Fatalf("specs = %+v, want 短名 t1（末段唯一，D358）", specs)
	}

	// Tools 拉取失败：保留上次注册（不误删），只记日志。
	ready = map[string]plugin.Session{
		"b": &fakePluginSession{toolsErr: errTest},
	}
	s.refresh()
	specs, _ = runner.Specs(ctx)
	if len(specs) != 1 || specs[0].Name != "t1" {
		t.Fatalf("拉取失败不应移除既有工具: %+v", specs)
	}
}

// errTest 拉取失败占位错误。
var errTest = &testErr{"list failed"}

type testErr struct{ s string }

func (e *testErr) Error() string { return e.s }

// stubStore port.MemoryStore 简单替身（合并记忆测试用）。
type stubStore struct {
	index   []port.MemoryIndexEntry
	readErr error
	block   chan struct{}
}

func (s *stubStore) Index(ctx context.Context) ([]port.MemoryIndexEntry, error) {
	if s.block != nil {
		select {
		case <-s.block:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return s.index, nil
}

func (s *stubStore) Read(context.Context, string) (port.MemoryDoc, error) {
	if s.readErr != nil {
		return port.MemoryDoc{}, s.readErr
	}
	return port.MemoryDoc{}, port.ErrMemoryNotFound
}
func (s *stubStore) Write(context.Context, port.MemoryDoc) error { return nil }
func (s *stubStore) Remove(context.Context, string) error        { return nil }
func (s *stubStore) Search(context.Context, string) ([]port.MemoryHit, error) {
	return nil, nil
}

// TestMergedMemoryProjectionTimeout 审查修复：插件投影卡死 → 单次调用超时后跳过，
// 主存储索引照常返回（每轮 buildRequest 都取索引，无超时会被插件拖死 Turn）；
// 插件读取的网络错误向上抛，不伪装成 NotFound。
func TestMergedMemoryProjectionTimeout(t *testing.T) {
	t.Parallel()
	primary := &stubStore{index: []port.MemoryIndexEntry{{Name: "memories.md", Summary: "全局"}}}
	blocked := &stubStore{block: make(chan struct{}), readErr: errors.New("连接重置")}
	m := &mergedMemory{
		primary: primary,
		extras:  func() []port.MemoryStore { return []port.MemoryStore{blocked} },
		log:     func(port.LogLevel, string, string, string, ...any) {},
		timeout: 50 * time.Millisecond,
	}
	defer close(blocked.block)

	start := time.Now()
	entries, err := m.Index(context.Background())
	if err != nil {
		t.Fatalf("index: %v", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatal("投影超时未生效（Turn 会被卡死的插件拖住）")
	}
	if len(entries) != 1 || entries[0].Name != "memories.md" {
		t.Fatalf("entries = %+v, want 仅主存储", entries)
	}

	// 主存储 NotFound + 插件读取失败 → 报网络错误而非"没这篇"。
	_, err = m.Read(context.Background(), "demo://x")
	if err == nil || errors.Is(err, port.ErrMemoryNotFound) || !strings.Contains(err.Error(), "连接重置") {
		t.Fatalf("err = %v, want 透传插件读取错误", err)
	}
}

// TestPluginSurfacesToolDiff 审查修复：server 侧缩表/改名 → 旧工具按集合 diff 摘除
// （旧实现只覆盖登记簿，残留名再也摘不掉，disable 也清不干净）；prompts 拉取失败
// 保留上次成功清单，与工具"失败保留旧登记"同语义。
func TestPluginSurfacesToolDiff(t *testing.T) {
	t.Parallel()
	runner := toolrun.New(toolrun.Options{})
	var sess *app.Session // nil：只验工具与簿记
	fake := &fakePluginSession{
		tools: []port.Tool{
			&specTool{spec: tool.Spec{Name: "mcp:a:t1"}},
			&specTool{spec: tool.Spec{Name: "mcp:a:t2"}},
		},
		prompts: []plugin.PromptInfo{{Name: "p1"}},
	}
	ready := map[string]plugin.Session{"a": fake}
	s := &pluginSurfaces{
		runner:     runner,
		session:    func() *app.Session { return sess },
		ready:      func() map[string]plugin.Session { return ready },
		callCtx:    context.Background(),
		log:        func(port.LogLevel, string, string, string, ...any) {},
		registered: map[string][]string{},
		prompts:    map[string][]plugin.PromptInfo{},
	}
	specNames := func() []string {
		specs, err := runner.Specs(context.Background())
		if err != nil {
			t.Fatalf("specs: %v", err)
		}
		var out []string
		for _, sp := range specs {
			out = append(out, sp.Name)
		}
		return out
	}

	s.refresh()
	if got := specNames(); len(got) != 2 {
		t.Fatalf("specs = %v, want 2", got)
	}
	if len(s.prompts["a"]) != 1 {
		t.Fatalf("prompts = %+v", s.prompts["a"])
	}

	// 缩表：t1 必须被 diff 摘除（旧实现残留）。
	fake.tools = fake.tools[1:]
	s.refresh()
	if got := specNames(); len(got) != 1 || got[0] != "t2" {
		t.Fatalf("specs = %v, want 只剩 t2", got)
	}

	// prompts 拉取失败：保留上次成功清单，工具不受影响。
	fake.promptsErr = errTest
	s.refresh()
	if len(s.prompts["a"]) != 1 {
		t.Fatalf("prompts 失败后应保留上次成功: %+v", s.prompts["a"])
	}
	if got := specNames(); len(got) != 1 || got[0] != "t2" {
		t.Fatalf("prompts 失败不应影响工具: %v", got)
	}

	// 整机下线：工具与 prompt 簿一起清。
	ready = map[string]plugin.Session{}
	s.refresh()
	if got := specNames(); len(got) != 0 {
		t.Fatalf("下线后 specs = %v, want 空", got)
	}
	if _, ok := s.prompts["a"]; ok {
		t.Fatal("下线后 prompt 簿应删除")
	}
}

// TestPluginSurfacesFetchTimeout 审查修复：I/O 在锁外且带超时——
// 阻塞的 Tools 在 ioTimeout 内放弃，本轮保留旧登记，刷新不挂起。
func TestPluginSurfacesFetchTimeout(t *testing.T) {
	t.Parallel()
	runner := toolrun.New(toolrun.Options{})
	var sess *app.Session
	fake := &fakePluginSession{
		tools: []port.Tool{&specTool{spec: tool.Spec{Name: "mcp:a:t1"}}},
	}
	ready := map[string]plugin.Session{"a": fake}
	s := &pluginSurfaces{
		runner:     runner,
		session:    func() *app.Session { return sess },
		ready:      func() map[string]plugin.Session { return ready },
		callCtx:    context.Background(),
		ioTimeout:  50 * time.Millisecond,
		log:        func(port.LogLevel, string, string, string, ...any) {},
		registered: map[string][]string{},
		prompts:    map[string][]plugin.PromptInfo{},
	}
	s.refresh() // 首轮成功登记 t1

	fake.block = make(chan struct{})
	fake.tools = []port.Tool{&specTool{spec: tool.Spec{Name: "mcp:a:t2"}}}
	done := make(chan struct{})
	go func() {
		s.refresh()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("阻塞的 Tools 应在 ioTimeout 内放弃（持锁做网络会卡死整个面）")
	}
	close(fake.block) // 释放拉取 goroutine

	// 本轮失败 → 保留旧登记（t1 仍在，未被半截结果清掉）。
	specs, err := runner.Specs(context.Background())
	if err != nil || len(specs) != 1 || specs[0].Name != "t1" {
		t.Fatalf("specs = %+v, %v, want 保留短名 t1", specs, err)
	}
}
