package boot

// 技能管理面装配根侧测试（D202/D203）：用真实 skillfs.Catalog + Installer（临时目录）跑，
// 锁「安装即重扫并递增 Revision、快照给出可更新/可卸载、目录增删写回 config 并热生效、
// 相对路径与兜底根被拒」；不联网、不起 git。

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/adapter/skillfs"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port/uiapi"
)

// newSkillsWiring 造一份最小 wiring：profileDir + 可写的 config.json + 真实清单/安装器。
func newSkillsWiring(t *testing.T, extraDirs ...string) *wiring {
	t.Helper()
	base := t.TempDir()
	profileDir := filepath.Join(base, "profile")
	if err := os.MkdirAll(profileDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(profileDir, "config.json")
	body := `{"model":{"name":"x"}}`
	if len(extraDirs) > 0 {
		quoted := make([]string, 0, len(extraDirs))
		for _, d := range extraDirs {
			quoted = append(quoted, `"`+strings.ReplaceAll(d, `\`, `\\`)+`"`)
		}
		body = `{"model":{"name":"x"},"skills":{"dirs":[` + strings.Join(quoted, ",") + `]}}`
	}
	if err := os.WriteFile(cfgPath, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	w := &wiring{profileDir: profileDir, cfgPath: cfgPath}
	w.skills = skillfs.New(skillfs.Options{
		Dirs: append(append([]string{}, extraDirs...), filepath.Join(profileDir, "skills")),
	})
	inst, err := skillfs.NewInstaller(skillfs.InstallOptions{
		Root:       filepath.Join(profileDir, "skills"),
		CacheDir:   filepath.Join(profileDir, "skill-cache"),
		LedgerPath: filepath.Join(profileDir, "skill-installs.json"),
		Catalog:    w.skills,
	})
	if err != nil {
		t.Fatalf("NewInstaller: %v", err)
	}
	w.skillInstall = inst
	return w
}

// writeSkill 在 dir 下写一份合规 SKILL.md。
func writeSkill(t *testing.T, dir, name, desc string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "SKILL.md")
	doc := "---\nname: " + name + "\ndescription: " + desc + "\n---\n\n# " + name + "\n"
	if err := os.WriteFile(p, []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// diskStates 只看磁盘上的技能：内置技能（HOST-3）恒在快照最前，而这些用例关心的是
// 安装副本与外部根的归属，把内置段算进去只会让每条断言先减同一个常数。
func diskStates(list []uiapi.SkillState) []uiapi.SkillState {
	out := make([]uiapi.SkillState, 0, len(list))
	for _, s := range list {
		if !s.Builtin {
			out = append(out, s)
		}
	}
	return out
}

// TestSkillsAdminInstallAndSnapshot 安装 → 快照出现该技能（managed + 来源种类 + 可更新标记）。
func TestSkillsAdminInstallAndSnapshot(t *testing.T) {
	t.Parallel()
	w := newSkillsWiring(t)
	sa := &skillsAdmin{w: w}
	src := writeSkill(t, filepath.Join(t.TempDir(), "pdf"), "pdf", "Fill PDF forms.")

	if before := sa.Snapshot(); before.Revision != 0 || len(diskStates(before.Skills)) != 0 {
		t.Fatalf("初始快照 = %+v", before)
	}
	msg, err := sa.Install(src)
	if err != nil {
		t.Fatalf("Install: %v", err)
	}
	wantInstalled := i18n.Tf("cmd.skills.summary.list",
		"verb", i18n.T("skill.verb.installed"), "count", 1, "names", "pdf")
	if !strings.Contains(msg, wantInstalled) {
		t.Fatalf("安装文案 = %q", msg)
	}
	if w.skillsRev.Load() != 1 {
		t.Fatalf("Revision = %d, want 1", w.skillsRev.Load())
	}
	snap := sa.Snapshot()
	disk := diskStates(snap.Skills)
	if len(disk) != 1 {
		t.Fatalf("快照技能 = %+v", snap.Skills)
	}
	st := disk[0]
	if st.Name != "pdf" || !st.Managed || st.Kind != skillfs.KindFile || st.Updatable {
		t.Fatalf("技能快照 = %+v（单文件来源不可更新）", st)
	}
	if st.Updated == "" || len(st.Updated) != 10 {
		t.Fatalf("更新时间 = %q（应是日期短格式）", st.Updated)
	}
	if !strings.Contains(st.Description, "Fill PDF") {
		t.Fatalf("说明 = %q", st.Description)
	}
	// 目录表：额外根在前、兜底根垫底且标记 Fallback。
	if len(snap.Dirs) != 1 || !snap.Dirs[0].Fallback {
		t.Fatalf("目录表 = %+v", snap.Dirs)
	}
	if !strings.HasSuffix(snap.ManagedRoot, "skills") {
		t.Fatalf("安装根 = %q", snap.ManagedRoot)
	}

	// 卸载：副本消失、台账清空、Revision 递增。
	if err := sa.Remove("pdf"); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if w.skillsRev.Load() != 2 {
		t.Fatalf("卸载后 Revision = %d, want 2", w.skillsRev.Load())
	}
	if got := sa.Snapshot(); len(diskStates(got.Skills)) != 0 {
		t.Fatalf("卸载后仍有技能 = %+v", got.Skills)
	}
}

// TestSkillsAdminExternalAndManaged 外部技能根里的技能不算 managed，也不显示卸载。
func TestSkillsAdminExternalAndManaged(t *testing.T) {
	t.Parallel()
	extra := t.TempDir()
	writeSkill(t, filepath.Join(extra, "lint"), "lint", "Check style.")
	w := newSkillsWiring(t, extra)
	sa := &skillsAdmin{w: w}

	snap := sa.Snapshot()
	disk := diskStates(snap.Skills)
	if len(disk) != 1 || disk[0].Name != "lint" {
		t.Fatalf("快照技能 = %+v", snap.Skills)
	}
	if disk[0].Managed {
		t.Fatal("外部根里的技能不该标 managed（否则界面会给卸载按钮）")
	}
	if len(snap.Dirs) != 2 || snap.Dirs[0].Fallback || !snap.Dirs[1].Fallback {
		t.Fatalf("目录表顺序/兜底标记 = %+v", snap.Dirs)
	}
	// 同名技能的安装要被拒（外部根已生效）。
	src := writeSkill(t, filepath.Join(t.TempDir(), "lint"), "lint", "Another lint.")
	if _, err := sa.Install(src); err == nil ||
		err.Error() != i18n.Tf("skill.install.name_taken", "name", "lint", "source", extra) {
		t.Fatalf("同名安装应被拒：%v", err)
	}
}

// TestSkillsAdminDirsPersistAndApply 增删额外目录：写回 config 且立刻热生效；兜底根不可加不可删。
func TestSkillsAdminDirsPersistAndApply(t *testing.T) {
	t.Parallel()
	extra := t.TempDir()
	w := newSkillsWiring(t)
	sa := &skillsAdmin{w: w}
	fallback := filepath.Join(w.profileDir, "skills")

	// 相对路径 / 不存在的目录 / 兜底根：都拒。
	if err := sa.AddDir("skills"); err == nil ||
		err.Error() != i18n.Tf("cmd.skills.err.not_absolute", "dir", strconv.Quote("skills")) {
		t.Fatalf("相对路径应被拒：%v", err)
	}
	if err := sa.AddDir(filepath.Join(extra, "nope")); err == nil {
		t.Fatal("不存在的目录应被拒")
	}
	if err := sa.AddDir(fallback); err == nil || err.Error() != i18n.T("cmd.skills.err.builtin_dir_add") {
		t.Fatalf("兜底根应被拒：%v", err)
	}

	if err := sa.AddDir(extra); err != nil {
		t.Fatalf("AddDir: %v", err)
	}
	if w.skillsRev.Load() != 1 {
		t.Fatalf("Revision = %d, want 1", w.skillsRev.Load())
	}
	dirs := w.skills.Dirs()
	if len(dirs) != 2 || !samePath(dirs[0], extra) || !samePath(dirs[1], fallback) {
		t.Fatalf("热生效目录 = %v", dirs)
	}
	// 写入磁盘：重新读 config 应能看到额外目录。
	cfg, err := loadConfig(w.cfgPath)
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if len(cfg.Skills.Dirs) != 1 || !samePath(cfg.Skills.Dirs[0], extra) {
		t.Fatalf("config skills.dirs = %v", cfg.Skills.Dirs)
	}
	// 重复添加被拒。
	if err := sa.AddDir(extra); err == nil {
		t.Fatal("重复目录应被拒")
	}
	// 删兜底根被拒；删额外根成功并清空配置键。
	if err := sa.RemoveDir(fallback); err == nil || err.Error() != i18n.T("cmd.skills.err.builtin_dir_remove") {
		t.Fatalf("删兜底根应被拒：%v", err)
	}
	if err := sa.RemoveDir(extra); err != nil {
		t.Fatalf("RemoveDir: %v", err)
	}
	if dirs := w.skills.Dirs(); len(dirs) != 1 || !samePath(dirs[0], fallback) {
		t.Fatalf("移除后目录 = %v", dirs)
	}
	cfg, err = loadConfig(w.cfgPath)
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if len(cfg.Skills.Dirs) != 0 {
		t.Fatalf("config 仍留着目录 = %v", cfg.Skills.Dirs)
	}
	// 再删一次：明确报「已不在」。
	if err := sa.RemoveDir(extra); err == nil {
		t.Fatal("重复移除应报错")
	}
}

// TestSkillsAdminUnwired 未接线：动作报错、快照不 panic（页面显示只读占位）。
func TestSkillsAdminUnwired(t *testing.T) {
	t.Parallel()
	sa := &skillsAdmin{w: &wiring{}}
	if snap := sa.Snapshot(); snap.Revision != 0 || len(snap.Skills) != 0 {
		t.Fatalf("未接线快照 = %+v", snap)
	}
	if _, err := sa.Install("/tmp/x"); err == nil || err.Error() != i18n.T("cmd.skills.err.install_unwired") {
		t.Fatalf("未接线安装错误 = %v", err)
	}
	if err := sa.Rescan(); err == nil {
		t.Fatal("未接线重扫应报错")
	}
}

// TestSkillsAdminAppAdapter 命令面适配器：结构化结果（名字 + 备注 + 跳过），不含内部字段。
func TestSkillsAdminAppAdapter(t *testing.T) {
	t.Parallel()
	w := newSkillsWiring(t)
	app := skillsAdminApp{w: w}
	dir := t.TempDir()
	writeSkill(t, filepath.Join(dir, "alpha"), "alpha", "A.")
	// 一个坏条目：name 不合规范 → 跳过但不阻断。
	if err := os.MkdirAll(filepath.Join(dir, "bad"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bad", "SKILL.md"),
		[]byte("---\nname: Bad Name\ndescription: x\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	rep, err := app.Install(context.Background(), dir)
	if err != nil {
		t.Fatalf("Install: %v", err)
	}
	if len(rep.Skills) != 1 || rep.Skills[0] != "alpha" {
		t.Fatalf("结果技能 = %v", rep.Skills)
	}
	if len(rep.Skipped) != 1 || !strings.Contains(rep.Skipped[0], "bad") {
		t.Fatalf("跳过条目 = %v", rep.Skipped)
	}
	// 复制来源没有更新动作：错误原样上抛（命令层负责显示）。
	if _, err := app.Update(context.Background(), "alpha"); err == nil {
		t.Fatal("复制来源更新应报错")
	}
	if err := app.Remove(context.Background(), "alpha"); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if err := app.Remove(context.Background(), "alpha"); err == nil {
		t.Fatal("重复卸载应报错")
	}
}

// TestSkillsAdminRejectsBuiltinName 内置技能占住名字（HOST-3）：用户装同名的会被拒，并说清
// 是被谁占的——否则装上去也永远不生效（Catalog 里内置永远先命中），用户只会以为装失败。
func TestSkillsAdminRejectsBuiltinName(t *testing.T) {
	t.Parallel()
	w := newSkillsWiring(t)
	sa := &skillsAdmin{w: w}
	src := writeSkill(t, filepath.Join(t.TempDir(), "aquarius-diagrams"), "aquarius-diagrams", "A shadow copy.")
	_, err := sa.Install(src)
	if err == nil {
		t.Fatal("与内置同名的安装居然成功了")
	}
	if !strings.Contains(err.Error(), "aquarius-diagrams") || !strings.Contains(err.Error(), "builtin") {
		t.Fatalf("拒装原因 = %v，want 指名同名内置技能", err)
	}
}

// TestSetHiddenWritesConfigAndHides 隐藏内置技能（HOST-4）：写回 config 的
// `skills.disabled`、清单与载入立刻看不到、快照里留一行标 Hidden（用户要能恢复），
// 且**不碰** `skills.dirs`（两把开关同在 `skills` 段里，整段重写就会互相清掉）。
func TestSetHiddenWritesConfigAndHides(t *testing.T) {
	extra := t.TempDir()
	w := newSkillsWiring(t, extra)
	a := &skillsAdmin{w: w}
	name := skillfs.Builtins()[0].Name

	if err := a.SetHidden(name, true); err != nil {
		t.Fatalf("隐藏：%v", err)
	}
	raw, err := os.ReadFile(w.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Skills struct {
			Dirs     []string `json:"dirs"`
			Disabled []string `json:"disabled"`
		} `json:"skills"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatalf("config 不是合法 JSON：%v\n%s", err, raw)
	}
	if len(cfg.Skills.Disabled) != 1 || cfg.Skills.Disabled[0] != name {
		t.Fatalf("disabled = %v, want [%s]", cfg.Skills.Disabled, name)
	}
	if len(cfg.Skills.Dirs) != 1 || cfg.Skills.Dirs[0] != extra {
		t.Fatalf("隐藏动了技能目录：dirs = %v, want [%s]", cfg.Skills.Dirs, extra)
	}

	snap := a.Snapshot()
	var hidden *uiapi.SkillState
	for i := range snap.Skills {
		if snap.Skills[i].Name == name {
			hidden = &snap.Skills[i]
		}
	}
	if hidden == nil || !hidden.Hidden || !hidden.Builtin {
		t.Fatalf("快照里没有一行标 Hidden 的 %s：%+v", name, snap.Skills)
	}

	// 恢复：config 里那一条消失，技能回到清单。
	if err := a.SetHidden(name, false); err != nil {
		t.Fatalf("恢复：%v", err)
	}
	raw, err = os.ReadFile(w.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "disabled") {
		t.Fatalf("全部恢复后还留着 disabled 键：\n%s", raw)
	}
	for _, st := range a.Snapshot().Skills {
		if st.Name == name && st.Hidden {
			t.Fatalf("恢复后仍标 Hidden：%+v", st)
		}
	}
}

// TestSetHiddenRejectsUnknownName 名字必须真的在清单或隐藏区里：拼错的名字不写进名单，
// 否则设置页上看不到任何变化，用户会以为开关坏了（HOST-4 时只认内置，2026-12-03 起放宽到
// 任何清单里的名字，但「不存在」仍然要拒）。
func TestSetHiddenRejectsUnknownName(t *testing.T) {
	w := newSkillsWiring(t)
	a := &skillsAdmin{w: w}
	err := a.SetHidden("no-such-skill", true)
	want := i18n.Tf("cmd.skills.err.not_found", "name", "no-such-skill")
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
}

// TestSetHiddenDiskSkill 磁盘技能与内置同一套规则（2026-12-03）：隐藏后清单、载入、候选名
// 里都没有它，快照留一行标 Hidden 但**不**标 Builtin（标错用户会去内置里找一个不在那儿的
// 开关），恢复后回到清单。
func TestSetHiddenDiskSkill(t *testing.T) {
	extra := t.TempDir()
	writeSkill(t, filepath.Join(extra, "disk-only"), "disk-only", "A disk skill.")

	w := newSkillsWiring(t, extra)
	a := &skillsAdmin{w: w}

	if err := a.SetHidden("disk-only", true); err != nil {
		t.Fatalf("隐藏：%v", err)
	}
	if _, err := w.skills.Load(context.Background(), "disk-only"); err == nil {
		t.Fatal("隐藏的磁盘技能居然载得到")
	}
	for _, n := range w.skills.Names() {
		if n == "disk-only" {
			t.Fatal("隐藏的磁盘技能还在候选名里")
		}
	}
	var row *uiapi.SkillState
	snap := a.Snapshot()
	for i := range snap.Skills {
		if snap.Skills[i].Name == "disk-only" {
			row = &snap.Skills[i]
		}
	}
	if row == nil || !row.Hidden || row.Builtin {
		t.Fatalf("快照里那一行 = %+v, want Hidden 且非 Builtin", row)
	}
	if row.Dir == "" {
		t.Fatal("隐藏的磁盘技能丢了目录：用户看不出隐藏的是哪一份")
	}

	if err := a.SetHidden("disk-only", false); err != nil {
		t.Fatalf("恢复：%v", err)
	}
	if _, err := w.skills.Load(context.Background(), "disk-only"); err != nil {
		t.Fatalf("恢复后载不到：%v", err)
	}
}
