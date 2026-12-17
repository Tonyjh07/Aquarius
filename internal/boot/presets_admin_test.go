package boot

// 提示词预设（PRESET）管理面测试：目录热刷新、/preset save 落盘、删除回落与内置恢复。

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/adapter/storejson"
	"github.com/Tonyjh07/Aquarius/internal/app"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
)

func presetTestWiring(t *testing.T) *wiring {
	t.Helper()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfgPath, []byte(defaultConfig), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	cfg, err := loadConfig(cfgPath)
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	w := &wiring{cfgPath: cfgPath, cfg: cfg, profileDir: dir}
	cat, err := w.presetCatalogFor(cfg)
	if err != nil {
		t.Fatalf("catalog: %v", err)
	}
	w.presetLive = newLivePresets(cat, w.saveSessionPreset)
	return w
}

func readGenericConfig(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	var g map[string]any
	if err := json.Unmarshal(data, &g); err != nil {
		t.Fatalf("parse config: %v", err)
	}
	return g
}

// TestPresetsAdminSaveAndReload 保存/覆盖后目录立即刷新；引用校验按盘上当前配置。
func TestPresetsAdminSaveAndReload(t *testing.T) {
	t.Parallel()
	w := presetTestWiring(t)
	admin := presetsAdmin{w: w}
	snap := admin.Snapshot()
	if len(snap.Presets) != len(app.BuiltinPresets) {
		t.Fatalf("初始预设数 = %d, want %d 个内置", len(snap.Presets), len(app.BuiltinPresets))
	}
	for _, v := range snap.Presets {
		if !v.Builtin {
			t.Fatalf("初始 %q 应为内置只读", v.Name)
		}
	}
	if err := admin.Save("work", "Ming", []string{"@default", "@mode"}); err != nil {
		t.Fatalf("Save work: %v", err)
	}
	names := w.presetLive.Names()
	found := false
	for _, n := range names {
		if n == "work" {
			found = true
		}
	}
	if !found {
		t.Fatalf("保存后目录未热刷新: %v", names)
	}
	text, _, ok := w.presetLive.Compose("work")
	if !ok || text == "" {
		t.Fatalf("新预设展开失败: %q ok=%v", text, ok)
	}
	snap = admin.Snapshot()
	for _, v := range snap.Presets {
		if v.Name == "work" {
			if v.Builtin || v.UserName != "Ming" || strings.Join(v.Persona, ",") != "@default,@mode" {
				t.Fatalf("work 视图 = %+v", v)
			}
		}
	}
	if err := admin.Save("bad", "", []string{"no-such-module"}); err == nil {
		t.Fatal("引用不存在模块应被拒")
	}
	if err := admin.Save("@bad", "", nil); err == nil {
		t.Fatal("@ 开头的名字应被拒")
	}
	// 同名覆盖内置：整条覆盖，Builtin/Overridden 标记翻转；删除即恢复内置。
	if err := admin.Save("direct", "", []string{"@default"}); err != nil {
		t.Fatalf("覆盖 direct: %v", err)
	}
	for _, v := range admin.Snapshot().Presets {
		if v.Name == "direct" && (v.Builtin || !v.Overridden) {
			t.Fatalf("覆盖后 direct 标记 = %+v", v)
		}
	}
	res, err := admin.Delete("direct")
	if err != nil || !res.RestoredBuiltin {
		t.Fatalf("删除内置覆盖 = %+v err=%v", res, err)
	}
	for _, v := range admin.Snapshot().Presets {
		if v.Name == "direct" && !v.Builtin {
			t.Fatalf("删除覆盖后应露回内置: %+v", v)
		}
	}
	if _, err := admin.Delete("direct"); err == nil {
		t.Fatal("纯内置预设不可删除")
	}
}

// TestSessionPresetSaveWritesModule 写侧：文本落 prompts.modules，预设引用该模块，
// 称呼继承基准预设或全局；目录立即看到展开结果；删除时清掉无人引用的生成模块。
func TestSessionPresetSaveWritesModule(t *testing.T) {
	t.Parallel()
	w := presetTestWiring(t)
	admin := presetsAdmin{w: w}
	if err := admin.Save("work", "Ming", []string{"@default"}); err != nil {
		t.Fatalf("Save work: %v", err)
	}
	if err := w.presetLive.SaveSessionPreset("saved", "Hello persona\n[[tail]]\nTail rule", "work"); err != nil {
		t.Fatalf("SaveSessionPreset: %v", err)
	}
	g := readGenericConfig(t, w.cfgPath)
	pSec := g["prompts"].(map[string]any)
	mods := pSec["modules"].(map[string]any)
	mod := mods["preset.saved"].(map[string]any)
	if mod["text"] != "Hello persona\n[[tail]]\nTail rule" {
		t.Fatalf("模块文本 = %v", mod["text"])
	}
	presets := pSec["presets"].(map[string]any)
	entry := presets["saved"].(map[string]any)
	if entry["user_name"] != "Ming" {
		t.Fatalf("user_name 应继承基准预设: %v", entry["user_name"])
	}
	refs, _ := entry["persona"].([]any)
	if len(refs) != 1 || refs[0] != "preset.saved" {
		t.Fatalf("persona 引用 = %v", refs)
	}
	head, tail, ok := w.presetLive.Compose("saved")
	if !ok || !strings.Contains(head, "Hello persona") || strings.Contains(head, "Tail rule") || tail != "Tail rule" {
		t.Fatalf("展开 = head:%q tail:%q ok=%v", head, tail, ok)
	}
	res, err := admin.Delete("saved")
	if err != nil {
		t.Fatalf("Delete saved: %v", err)
	}
	if len(res.Affected) != 0 {
		t.Fatalf("无绑定时不该有受影响会话: %v", res.Affected)
	}
	g = readGenericConfig(t, w.cfgPath)
	pSec = g["prompts"].(map[string]any)
	if mods, ok := pSec["modules"].(map[string]any); ok {
		if _, has := mods["preset.saved"]; has {
			t.Fatal("删除预设后无人引用的生成模块应清掉")
		}
	}
	if _, _, ok := w.presetLive.Compose("saved"); ok {
		t.Fatal("删除后目录仍能展开 saved")
	}
}

// TestPresetsDeleteFallsBackOffline 删除仍被引用的预设：离线会话改写人格回全局、清绑定；
// 未绑定的会话不动；返回受影响会话标题。
func TestPresetsDeleteFallsBackOffline(t *testing.T) {
	t.Parallel()
	w := presetTestWiring(t)
	store, err := storejson.New(t.TempDir())
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	w.store = store
	ctx := context.Background()
	admin := presetsAdmin{w: w}
	if err := admin.Save("work", "", []string{"@default"}); err != nil {
		t.Fatalf("Save work: %v", err)
	}
	bound := conversation.New("conv-a", "Bound A")
	if err := bound.AppendCommitted(conversation.Message{
		ID: conversation.MessageID("p1"), Parent: bound.Head, Role: conversation.RoleSystem,
		Content: []conversation.Part{{Kind: conversation.PartText, Text: "WORK TEXT"}},
	}); err != nil {
		t.Fatalf("append persona: %v", err)
	}
	bound.Settings.Preset = "work"
	bound.PersonaTail = "WORK TAIL"
	if err := store.Save(ctx, bound); err != nil {
		t.Fatalf("save bound: %v", err)
	}
	other := conversation.New("conv-b", "Other B")
	if err := other.AppendCommitted(conversation.Message{
		ID: conversation.MessageID("p1"), Parent: other.Head, Role: conversation.RoleSystem,
		Content: []conversation.Part{{Kind: conversation.PartText, Text: "OTHER"}},
	}); err != nil {
		t.Fatalf("append persona other: %v", err)
	}
	other.Settings.Preset = "direct"
	if err := store.Save(ctx, other); err != nil {
		t.Fatalf("save other: %v", err)
	}

	gHead, gTail, ok := w.presetLive.Compose("")
	if !ok {
		t.Fatal("全局展开失败")
	}
	res, err := admin.Delete("work")
	if err != nil {
		t.Fatalf("Delete work: %v", err)
	}
	if len(res.Affected) != 1 || res.Affected[0] != "Bound A" {
		t.Fatalf("受影响会话 = %v, want [Bound A]", res.Affected)
	}
	got, err := store.Load(ctx, "conv-a")
	if err != nil {
		t.Fatalf("load bound: %v", err)
	}
	if got.Settings.Preset != "" || got.PersonaTail != strings.TrimSpace(gTail) {
		t.Fatalf("回落元数据 = preset:%q tail:%q", got.Settings.Preset, got.PersonaTail)
	}
	path := got.Path()
	if len(path) < 2 || path[1].Role != conversation.RoleSystem {
		t.Fatalf("回落人格节点 = %+v", path)
	}
	if path[1].Content[0].Text != gHead {
		t.Fatalf("回落人格文本未换成全局")
	}
	other2, err := store.Load(ctx, "conv-b")
	if err != nil {
		t.Fatalf("load other: %v", err)
	}
	if other2.Settings.Preset != "direct" {
		t.Fatalf("未绑定 work 的会话被改了: %q", other2.Settings.Preset)
	}
	if _, _, ok := w.presetLive.Compose("work"); ok {
		t.Fatal("删除后目录仍能展开 work")
	}
}
