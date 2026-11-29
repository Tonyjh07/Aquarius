package boot

// pluginhost_dynamic_test.go Tier-3 动态插件在装配根的接线（D357 / T4）：目录扫描 →
// 运行期注册进 Tier-1 注册表 → /plugin reload 的换装/摘除/恢复编排。tierone 的语义
// 测试在 registry_test.go，这里锁装配根侧的接法。

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/plugin"
	"github.com/Tonyjh07/Aquarius/internal/plugin/tierone"
	v1 "github.com/Tonyjh07/Aquarius/pluginapi"
)

// dynPluginHost 装载器测试用的最小 Host（与 yaeplug 的 fakeHost 同款）。
type dynPluginHost struct{}

func (dynPluginHost) Logger() v1.Logger          { return nil }
func (dynPluginHost) Secrets() v1.SecretResolver { return nil }
func (dynPluginHost) Blobs() v1.BlobStore        { return nil }
func (dynPluginHost) DataDir() string            { return "" }
func (dynPluginHost) WorkDir() string            { return "" }
func (dynPluginHost) Locale() string             { return "zh" }
func (dynPluginHost) Notify(string, string)      {}
func (dynPluginHost) Confirm(context.Context, v1.ConfirmRequest) (v1.ConfirmAnswer, error) {
	return v1.ConfirmAnswer{}, nil
}

// writeDynPlugin 在 profile 的 plugins 目录下写一个最小工具插件（FaceSet 契约）。
func writeDynPlugin(t *testing.T, profileDir, name string) {
	t.Helper()
	dir := filepath.Join(profileDir, "plugins", name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"plugin.json": `{"name": "` + name + `", "entry": {"pkg": "plugin", "func": "New"}, "provides": ["tool", "command"], "risk": "safe"}`,
		"plugin.go": `package plugin

import (
	"context"
	"fmt"

	v1 "github.com/Tonyjh07/Aquarius/pluginapi"
)

func New(cfg *v1.Host) (v1.FaceSet, error) {
	if cfg == nil {
		return v1.FaceSet{}, fmt.Errorf("no host")
	}
	i := &inst{}
	var fs v1.FaceSet
	fs.Instance = i
	fs.Tool = i
	fs.Command = i
	return fs, nil
}

type inst struct{}

func (i *inst) Start() error                       { return nil }
func (i *inst) Shutdown(ctx context.Context) error { return nil }
func (i *inst) Tools(ctx context.Context) []v1.ToolSpec {
	return []v1.ToolSpec{{Name: "ping", Risk: v1.RiskSafe}}
}
func (i *inst) Execute(ctx context.Context, call v1.ToolCall) (v1.ToolResult, error) {
	return v1.ToolResult{OK: true, Output: "pong"}, nil
}
func (i *inst) Commands() []v1.CommandSpec {
	return []v1.CommandSpec{{Names: []string{"hello"}, Desc: "say hello"}}
}
func (i *inst) Run(ctx context.Context, name string, args []string) (string, error) {
	return "hello from " + name, nil
}
`,
	}
	for fn, src := range files {
		if err := os.WriteFile(filepath.Join(dir, fn), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// newDynWiring 最小接线：注册表 + profile 目录。不接 runner/记忆路由——那些路径
// 由启停编排走，这里的用例只到「注册表里有条目」与 reload 的换装/摘除。
func newDynWiring(t *testing.T, profileDir string) *wiring {
	t.Helper()
	w := &wiring{profileDir: profileDir}
	w.plugins1 = tierone.New(tierone.Options{
		NewHost: func(v1.Manifest) v1.Host { return dynPluginHost{} },
	})
	w.cfg = &fileConfig{Plugins: map[string]plugin.State{}}
	return w
}

// TestRegisterDynamicPlugins 目录里的插件注册进注册表并带动态标记；目录不存在 = 空表。
func TestRegisterDynamicPlugins(t *testing.T) {
	dir := t.TempDir()
	writeDynPlugin(t, dir, "dynplug")
	w := newDynWiring(t, dir)
	w.registerDynamicPlugins()
	rec, ok := w.plugins1.Record("dynplug")
	if !ok {
		t.Fatal("动态插件没注册进注册表")
	}
	if !rec.Dynamic || rec.State != tierone.StateStopped {
		t.Fatalf("rec: dynamic=%v state=%v", rec.Dynamic, rec.State)
	}

	empty := newDynWiring(t, t.TempDir())
	empty.registerDynamicPlugins()
	if got := len(empty.plugins1.List()); got != 0 {
		t.Fatalf("无插件目录应得空表，实际 %d 条", got)
	}
}

// TestReloadTierOneSwapsAndUnregisters reload 编排：目录还在 → 换装并按 config 恢复；
// 目录删了 → 摘条目。恢复启停只对 config 启用的条目发生（本用例全关，避免拉起启停
// 编排依赖的 runner/记忆路由——那条链由 T5 实机验收覆盖）。
func TestReloadTierOneSwapsAndUnregisters(t *testing.T) {
	dir := t.TempDir()
	writeDynPlugin(t, dir, "keep")
	writeDynPlugin(t, dir, "gone")
	w := newDynWiring(t, dir)
	w.registerDynamicPlugins()
	if _, ok := w.plugins1.Record("gone"); !ok {
		t.Fatal("测试前提不成立：gone 没注册上")
	}
	// 两个插件都在 config 里关掉：reload 不做启停恢复，只换装/摘除。
	off := false
	w.cfg.Plugins["keep"] = plugin.State{Enabled: &off}
	w.cfg.Plugins["gone"] = plugin.State{Enabled: &off}
	if err := os.RemoveAll(filepath.Join(dir, "plugins", "gone")); err != nil {
		t.Fatal(err)
	}

	summary, err := w.reloadTierOne(context.Background())
	if err != nil {
		t.Fatalf("reload 失败：%v", err)
	}
	if !strings.Contains(summary, "1") {
		t.Fatalf("摘要应含计数：%q", summary)
	}
	if _, ok := w.plugins1.Record("gone"); ok {
		t.Fatal("目录删了的插件没被摘除")
	}
	rec, ok := w.plugins1.Record("keep")
	if !ok || !rec.Dynamic {
		t.Fatalf("keep 条目丢了：ok=%v dynamic=%v", ok, rec.Dynamic)
	}
	if rec.State != tierone.StateStopped {
		t.Fatalf("换装后应停在 stopped，实际 %v", rec.State)
	}
}

// TestReloadTierOneRefusesStatic 编译期插件不参与重扫：静态条目在 reload 后原样保留。
func TestReloadTierOneRefusesStatic(t *testing.T) {
	dir := t.TempDir()
	w := newDynWiring(t, dir)
	static := &staticFakeFactory{name: "compiled"}
	w.plugins1 = tierone.New(tierone.Options{
		Factories: []v1.Factory{static},
		NewHost:   func(v1.Manifest) v1.Host { return dynPluginHost{} },
	})
	w.cfg = &fileConfig{Plugins: map[string]plugin.State{}}
	if _, err := w.reloadTierOne(context.Background()); err != nil {
		t.Fatalf("reload 失败：%v", err)
	}
	if _, ok := w.plugins1.Record("compiled"); !ok {
		t.Fatal("编译期条目被重扫摘掉了")
	}
}

// staticFakeFactory 编译期插件的最小替身。
type staticFakeFactory struct{ name string }

func (f *staticFakeFactory) Manifest() v1.Manifest {
	return v1.Manifest{Name: f.name, API: v1.APIVersion}
}
func (f *staticFakeFactory) Create(v1.Host) (v1.Instance, error) { return nil, nil }
