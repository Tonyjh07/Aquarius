package boot

// perm_test.go 部署级权限上限（PERM）的装配根验收台：运行期热更、磁盘扫描、
// config.changed 注入、审计与设置窗/高级页写回。

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/adapter/decorate"
	"github.com/Tonyjh07/Aquarius/internal/common/modeltext"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/perm"
	"github.com/Tonyjh07/Aquarius/internal/port/uiapi"
)

// readAuditLines 读审计 JSONL 每行成 map（顺序即写入顺序）。
func readAuditLines(t *testing.T, path string) []map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读审计: %v", err)
	}
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("审计行不是 JSON: %v\n%s", err, line)
		}
		out = append(out, m)
	}
	return out
}

// TestChangePermCeilingDowngradesLiveAndInjects 运行期收紧上限：在跑会话立即降档、存储
// 写成新上限、审计留痕、收到不唤醒的 config.changed 注入；放宽不自动变宽。
func TestChangePermCeilingDowngradesLiveAndInjects(t *testing.T) {
	t.Parallel()
	rig := newHostRig(t)
	rig.w.defLevel = newLevelHolder(perm.Permissive)
	rig.w.settingsDefault = conversation.Settings{Model: "test-model", Permission: string(perm.Permissive)}
	rig.w.permCeiling = newLevelHolder("")
	auditPath := filepath.Join(t.TempDir(), "audit.log")
	a, err := decorate.NewAudit(auditPath, 0)
	if err != nil {
		t.Fatalf("audit: %v", err)
	}
	defer a.Close()
	rig.w.audit = a

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := rig.open(t, ctx)
	id := r.sess.LiveID()
	rig.run(t, ctx, r, "permission", "full-access")
	if got := r.sess.LevelNow(); got != perm.FullAccess {
		t.Fatalf("前提：活档位 = %q, want full-access", got)
	}

	rig.w.changePermCeiling(ctx, perm.Strict)
	if got := r.sess.LevelNow(); got != perm.Strict {
		t.Fatalf("收紧后活档位 = %q, want strict", got)
	}
	if got := r.sess.SettingsNow().Permission; got != "strict" {
		t.Fatalf("收紧后存储 = %q, want strict", got)
	}
	if got := r.sess.EffectiveSettings().PermCeiling; got != perm.Strict {
		t.Fatalf("会话上限镜像 = %q, want strict", got)
	}

	// 下一条输入到来时 drainBeforeInput 把注入落成 RoleInject 节点（只入树不唤醒）。
	rig.run(t, ctx, r, "help")
	c := rig.load(t, id)
	if c.Settings.Permission != "strict" {
		t.Fatalf("落盘的会话设置 permission = %q, want strict", c.Settings.Permission)
	}
	found := false
	for _, m := range c.Messages() {
		if m.Role != conversation.RoleInject || m.Source != "config.changed" {
			continue
		}
		found = true
		if m.Trigger {
			t.Fatal("config.changed 注入不该触发新轮（Trigger 应为 false）")
		}
		if m.Trust != conversation.TrustHost {
			t.Fatalf("注入信任级 = %q, want host", m.Trust)
		}
		if got := msgText(m); got != modeltext.ConfigChangedNote {
			t.Fatalf("注入正文 = %q", got)
		}
	}
	if !found {
		t.Fatalf("会话里没找到 config.changed 注入节点：%+v", c.Messages())
	}

	lines := readAuditLines(t, auditPath)
	var sawConfig, sawSession bool
	for _, ln := range lines {
		switch ln["kind"] {
		case "config":
			ca, _ := ln["config"].(map[string]any)
			if ln["name"] != "permissions.max" || ca["old"] != "none" || ca["new"] != "strict" {
				t.Fatalf("config 审计 = %v", ln)
			}
			sawConfig = true
		case "session":
			sa, _ := ln["session"].(map[string]any)
			if sa["field"] == "permission" && sa["old"] == "full-access" && sa["new"] == "strict" &&
				sa["actor"] == "system" && sa["client"] == "permissions.max" {
				sawSession = true
			}
		}
	}
	if !sawConfig || !sawSession {
		t.Fatalf("审计缺行：config=%v session=%v\n%v", sawConfig, sawSession, lines)
	}

	// 放宽：只换上限，不把会话调宽。
	rig.w.changePermCeiling(ctx, "")
	if got := r.sess.LevelNow(); got != perm.Strict {
		t.Fatalf("放宽后活档位 = %q, want strict（不自动放宽）", got)
	}
	if got := r.sess.SettingsNow().Permission; got != "strict" {
		t.Fatalf("放宽后存储 = %q, want strict", got)
	}
}

// msgText 拼接一条消息全部文本 part。
func msgText(m conversation.Message) string {
	var b strings.Builder
	for _, p := range m.Content {
		b.WriteString(p.Text)
	}
	return b.String()
}

// TestChangePermCeilingScansOffline 离线会话同样收口：存了越档档位与跟随默认越档的
// 会话都写成显式上限；放宽时被旧上限压住的宽存储值钉回旧生效档。
func TestChangePermCeilingScansOffline(t *testing.T) {
	t.Parallel()
	rig := newHostRig(t)
	rig.w.defLevel = newLevelHolder(perm.Permissive)
	rig.w.permCeiling = newLevelHolder("")
	ctx := context.Background()

	wide := conversation.New(conversation.NewID(), "wide")
	wide.Settings.Permission = string(perm.FullAccess)
	follow := conversation.New(conversation.NewID(), "follow")
	follow.Settings.Permission = ""
	for _, c := range []*conversation.Conversation{wide, follow} {
		if err := rig.w.store.Save(ctx, c); err != nil {
			t.Fatalf("seed save: %v", err)
		}
	}

	rig.w.changePermCeiling(ctx, perm.Strict)
	if got := rig.load(t, wide.ID).Settings.Permission; got != "strict" {
		t.Fatalf("离线越档会话存储 = %q, want strict", got)
	}
	if got := rig.load(t, follow.ID).Settings.Permission; got != "strict" {
		t.Fatalf("离线跟随默认越档会话存储 = %q, want strict（写成显式上限）", got)
	}

	// 模拟历史数据：存储 full-access，但当前上限 strict 压着它生效。
	rig.w.setPermCeiling(perm.Strict)
	legacy := conversation.New(conversation.NewID(), "legacy")
	legacy.Settings.Permission = string(perm.FullAccess)
	if err := rig.w.store.Save(ctx, legacy); err != nil {
		t.Fatal(err)
	}
	// 放宽到 permissive：旧存储会随放宽自动生效，必须钉回旧生效档 strict。
	rig.w.changePermCeiling(ctx, perm.Permissive)
	if got := rig.load(t, legacy.ID).Settings.Permission; got != "strict" {
		t.Fatalf("放宽后被压住的存储 = %q, want strict（钉回旧生效档）", got)
	}
}

// TestChangePermCeilingDeferredScansOffline 界面保存路径：活值同步换，离线会话扫描
// 在后台收口；连续变更只按最后一次口径写盘（旧目标的后台扫描自动跳过）。
func TestChangePermCeilingDeferredScansOffline(t *testing.T) {
	t.Parallel()
	rig := newHostRig(t)
	rig.w.defLevel = newLevelHolder(perm.Permissive)
	rig.w.permCeiling = newLevelHolder("")
	ctx := context.Background()

	wide := conversation.New(conversation.NewID(), "wide")
	wide.Settings.Permission = string(perm.FullAccess)
	if err := rig.w.store.Save(ctx, wide); err != nil {
		t.Fatalf("seed save: %v", err)
	}
	rig.w.changePermCeilingDeferred(ctx, perm.Strict)
	if got := rig.w.permCeilingNow(); got != perm.Strict {
		t.Fatalf("活值 = %q, want strict（活值应同步生效）", got)
	}
	// 后台写盘与读取可能撞上 Windows 的文件占用，读失败视为本次未就绪继续轮询。
	waitPerm := func(id conversation.ID, want string) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for {
			if c, err := rig.w.store.Load(ctx, id); err == nil && c.Settings.Permission == want {
				return
			}
			if time.Now().After(deadline) {
				c, err := rig.w.store.Load(ctx, id)
				t.Fatalf("离线会话未收口到 %q：got=%+v err=%v", want, c, err)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	waitPerm(wide.ID, "strict")

	// 连续两次放宽：strict → permissive → 不设上限。存量 full-access 会话在收紧期内被
	// 压到 strict/permissive，放宽不自动变宽，最终应停在 permissive（第二次的旧生效档）。
	legacy := conversation.New(conversation.NewID(), "legacy")
	legacy.Settings.Permission = string(perm.FullAccess)
	if err := rig.w.store.Save(ctx, legacy); err != nil {
		t.Fatal(err)
	}
	rig.w.changePermCeilingDeferred(ctx, perm.Permissive)
	rig.w.changePermCeilingDeferred(ctx, "")
	waitPerm(legacy.ID, "permissive")
}

// newCeilingSettingsRig 最小设置窗装配：真 config 文件 + 文本键写回所需字段。
func newCeilingSettingsRig(t *testing.T) (*wiring, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(defaultConfig), 0o644); err != nil {
		t.Fatalf("写模板: %v", err)
	}
	cfg, err := loadConfig(path)
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	w := &wiring{
		cfgPath:         path,
		cfg:             cfg,
		lvl:             newLevelHolder(perm.DefaultLevel),
		defLevel:        newLevelHolder(perm.DefaultLevel),
		unattended:      newUnattendedHolder(false),
		permCeiling:     newLevelHolder(""),
		settingsDefault: conversation.Settings{Model: "test-model", Permission: string(perm.Permissive)},
	}
	return w, path
}

// TestApplySettingsPermCeiling 设置窗常规页写上限：快照读回、写盘进 permissions.max、
// 清空删键，并立即热更装配根活值。
func TestApplySettingsPermCeiling(t *testing.T) {
	t.Parallel()
	w, path := newCeilingSettingsRig(t)
	if _, err := w.applySettings(uiapi.SettingsPatch{
		Theme: "system", Lang: "zh", PermMax: " Strict ", PermMaxSet: true,
	}); err != nil {
		t.Fatalf("applySettings: %v", err)
	}
	if got := w.permCeilingNow(); got != perm.Strict {
		t.Fatalf("活值 = %q, want strict", got)
	}
	if got := w.settingsSnapshot().PermMax; got != "strict" {
		t.Fatalf("快照 PermMax = %q, want strict", got)
	}
	cfg, err := loadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Permissions.Max; got != "strict" {
		t.Fatalf("config permissions.max = %q, want strict", got)
	}

	// 非法档位拒写，不落盘。
	if _, err := w.applySettings(uiapi.SettingsPatch{
		Theme: "system", Lang: "zh", PermMax: "bogus", PermMaxSet: true,
	}); err == nil {
		t.Fatal("非法上限应报错")
	}
	if got := w.permCeilingNow(); got != perm.Strict {
		t.Fatalf("拒绝后活值 = %q, want strict", got)
	}

	// 清空 = 不设上限，删配置键。
	if _, err := w.applySettings(uiapi.SettingsPatch{
		Theme: "system", Lang: "zh", PermMax: "", PermMaxSet: true,
	}); err != nil {
		t.Fatalf("清空上限: %v", err)
	}
	if got := w.permCeilingNow(); got != "" {
		t.Fatalf("清空后活值 = %q, want empty", got)
	}
	cfg, err = loadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Permissions.Max != "" {
		t.Fatalf("清空后 config permissions.max = %q", cfg.Permissions.Max)
	}
}

// TestApplySettingsRawJSONPermCeiling 高级页整文件替换带 permissions.max：写后从新
// JSON 读取并热更；非法上限值在写盘前拦下。
func TestApplySettingsRawJSONPermCeiling(t *testing.T) {
	t.Parallel()
	w, path := newCeilingSettingsRig(t)
	raw := `{"permissions":{"max":"read-only"}}`
	if _, err := w.applySettings(uiapi.SettingsPatch{
		Theme: "system", Lang: "zh", RawJSON: raw,
	}); err != nil {
		t.Fatalf("raw apply: %v", err)
	}
	if got := w.permCeilingNow(); got != perm.ReadOnly {
		t.Fatalf("raw 热更后活值 = %q, want read-only", got)
	}
	cfg, err := loadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Permissions.Max != "read-only" {
		t.Fatalf("config permissions.max = %q, want read-only", cfg.Permissions.Max)
	}

	bad := `{"permissions":{"max":"bogus"}}`
	if _, err := w.applySettings(uiapi.SettingsPatch{
		Theme: "system", Lang: "zh", RawJSON: bad,
	}); err == nil {
		t.Fatal("raw 里的非法上限应报错")
	}
	cfg, err = loadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Permissions.Max != "read-only" {
		t.Fatalf("非法 raw 不该落盘：permissions.max = %q", cfg.Permissions.Max)
	}
}
