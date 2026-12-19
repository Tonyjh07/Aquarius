package boot

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/adapter/toolrun"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/plugin/tierone"
	"github.com/Tonyjh07/Aquarius/internal/port"
	v1 "github.com/Tonyjh07/Aquarius/pluginapi"
)

// memInstance 记忆插件的替身；回填文本带上插件名，便于断言「谁在回答」。
type memInstance struct{ name string }

func (memInstance) Start() error                   { return nil }
func (memInstance) Shutdown(context.Context) error { return nil }

func (m memInstance) Recall(context.Context, v1.MemoryRequest) (v1.MemoryContext, error) {
	return v1.MemoryContext{Text: "## memory\n- " + m.name}, nil
}

func (memInstance) Tools(context.Context) []v1.ToolSpec {
	return []v1.ToolSpec{{Name: "memory_list", Description: "记忆目录"}}
}

func (memInstance) Execute(context.Context, v1.ToolCall) (v1.ToolResult, error) {
	return v1.ToolResult{}, nil
}

// namedMemFactory 让替身知道自己叫什么（断言「谁回答」用）。
type namedMemFactory struct{ name string }

func (f namedMemFactory) Manifest() v1.Manifest {
	return v1.Manifest{Name: f.name, API: v1.APIVersion, Provides: []string{"memory", "tool"}}
}

func (f namedMemFactory) Create(v1.Host) (v1.Instance, error) { return memInstance{name: f.name}, nil }

// brokenMemFactory 声明记忆但造不出来：用来验证失败路径不带走内置记忆面。
type brokenMemFactory struct{}

func (brokenMemFactory) Manifest() v1.Manifest {
	return v1.Manifest{Name: "badmem", API: v1.APIVersion, Provides: []string{"memory"}}
}

func (brokenMemFactory) Create(v1.Host) (v1.Instance, error) {
	return nil, errors.New("cannot open the store")
}

// fixedTool 一件静态内置工具（占住名字，验证非内置回答时被撤掉）。
type fixedTool struct{ name string }

func (t fixedTool) Spec() tool.Spec { return tool.Spec{Name: t.name, Description: "builtin"} }

func (t fixedTool) Execute(context.Context, tool.Call) (tool.Result, error) {
	return tool.Result{}, nil
}

// fakeBuiltin 内置记忆面的替身：内置回答时问得到，被选中插件顶替时问不到。
type fakeBuiltin struct{}

func (fakeBuiltin) Recall(context.Context, conversation.ID, port.MemoryQuery) (port.MemoryBlock, error) {
	return port.MemoryBlock{Text: "builtin-memory", Detail: "index"}, nil
}

// newMemoryWiring 带四件内置记忆工具、禁用集持有与记忆路由的 wiring。
func newMemoryWiring(t *testing.T, factories ...v1.Factory) *wiring {
	t.Helper()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfgPath, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := toolrun.New(toolrun.Options{})
	for _, n := range memoryToolNames {
		runner.Add(fixedTool{name: n})
	}
	w := &wiring{
		profileDir:    dir,
		lang:          i18n.LangZh,
		cfg:           &fileConfig{},
		runner:        runner,
		persist:       &cfgWriter{path: cfgPath},
		disabledTools: newDisabledHolder(map[string]bool{}),
		memRoute:      newMemoryRoute(fakeBuiltin{}, nil),
	}
	w.plugins1 = tierone.New(tierone.Options{
		Factories: factories,
		NewHost:   w.pluginHostFor(nil),
		Log:       w.logFrom,
	})
	return w
}

// TestMemorySelectedPluginAnswers 选中一个记忆插件：注入改问插件，内置四工具撤下，
// 插件的同名工具顶上；停用后选择写回内置，内置面原样回来（D372 决策 2/3/5）。
func TestMemorySelectedPluginAnswers(t *testing.T) {
	w := newMemoryWiring(t, namedMemFactory{name: "memplug"})
	admin := tierOneAdmin{w: w}
	ctx := context.Background()
	w.memRoute.SetSource("plugin:memplug")

	if err := admin.Enable(ctx, "memplug"); err != nil {
		t.Fatalf("启用失败：%v", err)
	}
	if got := w.memRoute.Selected(); got != "plugin:memplug" {
		t.Fatalf("选中 = %q", got)
	}
	blk, err := w.memRoute.Recall(ctx, "conv", port.MemoryQuery{})
	if err != nil || !strings.Contains(blk.Text, "- memplug") {
		t.Fatalf("选中后应问插件：%+v / %v", blk, err)
	}
	if blk.Detail != "plugin:memplug" {
		t.Fatalf("段细目 = %q", blk.Detail)
	}
	specs, err := w.runner.Specs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !hasSpec(t, specs, "memory_list") {
		t.Fatal("插件的同名工具应出现在列表里")
	}
	for _, n := range []string{"memory_read", "memory_search", "memory_write"} {
		if hasSpec(t, specs, n) {
			t.Fatalf("内置 %s 应已退出模型面", n)
		}
	}
	if w.disabledTools.snapshot()["memory_write"] {
		t.Fatal("接管集不该写进用户的禁用集")
	}

	if err := admin.Disable("memplug"); err != nil {
		t.Fatalf("停用失败：%v", err)
	}
	if got := w.memRoute.Selected(); got != memorySourceBuiltin {
		t.Fatalf("停用当前选中的插件后应写回内置，实际 %q", got)
	}
	if blk, _ := w.memRoute.Recall(ctx, "conv", port.MemoryQuery{}); !strings.Contains(blk.Text, "builtin-memory") {
		t.Fatalf("写回后应问内置：%+v", blk)
	}
	specs, err = w.runner.Specs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range memoryToolNames {
		if !hasSpec(t, specs, n) {
			t.Fatalf("写回后内置 %s 应回来", n)
		}
	}
}

// TestMemoryNonSelectedPluginToolsFiltered 两个记忆插件同时启用、只选中一个：只出现选中者
// 的 `memory_*`，另一个按前缀过滤（D372 决策 3）。这正是旧行为里「先到者静默赢」的修法。
func TestMemoryNonSelectedPluginToolsFiltered(t *testing.T) {
	w := newMemoryWiring(t, namedMemFactory{name: "mem1"}, namedMemFactory{name: "mem2"})
	ctx := context.Background()
	w.memRoute.SetSource("plugin:mem1")
	for _, n := range []string{"mem1", "mem2"} {
		if err := w.setTierOne(ctx, n, true, false); err != nil {
			t.Fatalf("启用 %s 失败：%v", n, err)
		}
	}
	if got := w.memRoute.Plugins(); len(got) != 2 {
		t.Fatalf("两个插件都应进选择器：%v", got)
	}
	specs, err := w.runner.Specs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// 内置四工具已撤下，所以选中者的 memory_list 拿到短名（唯一个末段）。
	if !hasSpec(t, specs, "memory_list") && !hasSpec(t, specs, "plugin:mem1:memory_list") {
		t.Fatalf("选中者的工具应可见：%v", specNames(specs))
	}
	for _, s := range specs {
		if strings.HasPrefix(s.Name, "plugin:mem2:") {
			t.Fatalf("未选中插件的工具不该出现：%s", s.Name)
		}
	}
	if blk, _ := w.memRoute.Recall(ctx, "conv", port.MemoryQuery{}); !strings.Contains(blk.Text, "- mem1") {
		t.Fatalf("应由选中者回答：%+v", blk)
	}
}

// TestMemorySelectionFallsBack 选中的插件不在位：回退内置且标出来（D372 决策 5）。
func TestMemorySelectionFallsBack(t *testing.T) {
	w := newMemoryWiring(t)
	ctx := context.Background()
	w.memRoute.SetSource("plugin:gone")
	blk, err := w.memRoute.Recall(ctx, "conv", port.MemoryQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(blk.Text, "builtin-memory") {
		t.Fatalf("应回退内置：%+v", blk)
	}
	if blk.Detail != "fallback:builtin" {
		t.Fatalf("段细目应标回退，实际 %q", blk.Detail)
	}
	st := w.memRoute.State()
	if !st.Fallback || st.Source != "plugin:gone" || st.Active != memorySourceBuiltin {
		t.Fatalf("状态 = %+v", st)
	}
	// 回退不写配置：插件稍后可能恢复，写回等于把用户的选择抹了。
	if got := w.memRoute.Selected(); got != "plugin:gone" {
		t.Fatalf("选中值不该被改写：%q", got)
	}
}

// TestMemoryOffNoInjection 关闭注入：不产生记忆块，内置四工具撤下，但编辑器不隐藏
// ——关的是模型面，不是用户的整理入口（D372 决策 4）。
func TestMemoryOffNoInjection(t *testing.T) {
	w := newMemoryWiring(t)
	ctx := context.Background()
	w.memRoute.SetSource(memorySourceOff)
	blk, err := w.memRoute.Recall(ctx, "conv", port.MemoryQuery{})
	if err != nil || strings.TrimSpace(blk.Text) != "" {
		t.Fatalf("关闭后不该有注入块：%+v / %v", blk, err)
	}
	w.applyDisabled()
	specs, err := w.runner.Specs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range memoryToolNames {
		if hasSpec(t, specs, n) {
			t.Fatalf("关闭后内置 %s 应退出模型面", n)
		}
	}
	if w.memRoute.EditorHidden() {
		t.Fatal("关闭注入不该隐藏 /memory 编辑器")
	}
}

// TestMemoryEnableFailureKeepsBuiltin 启用失败不得带走内置记忆面：一次失败的用户操作
// 不该让记忆从此消失。
func TestMemoryEnableFailureKeepsBuiltin(t *testing.T) {
	w := newMemoryWiring(t, brokenMemFactory{})
	ctx := context.Background()
	if err := w.setTierOne(ctx, "badmem", true, false); err == nil {
		t.Fatal("造不出来的插件应启用失败")
	}
	if got := w.memRoute.Selected(); got != memorySourceBuiltin {
		t.Fatalf("失败后选择应仍是内置，实际 %q", got)
	}
	if blk, _ := w.memRoute.Recall(ctx, "conv", port.MemoryQuery{}); !strings.Contains(blk.Text, "builtin-memory") {
		t.Fatalf("失败后应仍问内置：%+v", blk)
	}
	specs, err := w.runner.Specs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range memoryToolNames {
		if !hasSpec(t, specs, n) {
			t.Fatalf("失败后内置 %s 应仍在", n)
		}
	}
}

// specNames 断言失败信息用（只列名字，避免把结构体打成一屏）。
func specNames(specs []tool.Spec) []string {
	out := make([]string, 0, len(specs))
	for _, s := range specs {
		out = append(out, s.Name)
	}
	return out
}
