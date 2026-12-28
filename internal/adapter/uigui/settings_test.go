package uigui

// 设置窗 headless 测试（§15.5）核心档：快照填表（含密钥不回显）、保存流（patch 组装 +
// 命令入队 + 主题/快捷键热生效）、错误与只读路径——全部无窗口。
//
// 按页拆分的测试在 settings_<page>_test.go（profile / providers / page / tools / secrets /
// prompt / audio / web）；本文件只留跨页共用的核心流与测试基准快照。

import (
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/adapter/uigui/platform"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// snapProv 测试用 provider 快照（名字 / 端点 / 主标记 + 声明模型名；能力位与窗口留空，
// 需要时用例自己填）。
func snapProv(name, base string, primary bool, models ...string) ProviderSnapshot {
	s := ProviderSnapshot{Name: name, BaseURL: base, Primary: primary}
	for _, m := range models {
		s.Models = append(s.Models, ProviderModelSnapshot{Name: m, Enabled: true})
	}
	return s
}

// fillSnapshot 标准快照（测试基准）。
func fillSnapshot() SettingsSnapshot {
	return SettingsSnapshot{
		Permission: "permissive",
		Model:      "m1", Think: true, Effort: "high", Hotkey: "Ctrl+B", Theme: "dark",
	}
}

// TestNewSettingsFormSnapshot 快照填表：各控件取到同名键值；密钥字段恒空（D35）。
func TestNewSettingsFormSnapshot(t *testing.T) {
	t.Parallel()
	u := newHeadless(t, Options{
		Settings:      func() SettingsSnapshot { return fillSnapshot() },
		ApplySettings: func(p SettingsPatch) ([]port.Command, error) { return nil, nil },
	})
	f := newSettingsForm(u)
	if f.readOnly {
		t.Fatal("读写回调齐备不应只读")
	}
	if f.model.Text() != "m1" {
		t.Errorf("文本档填表错误: model=%q", f.model.Text())
	}
	if f.hotkey.Text() != "Ctrl+B" || !f.think.Value {
		t.Errorf("快捷键/思考档填表错误: hotkey=%q think=%v", f.hotkey.Text(), f.think.Value)
	}
	if f.perm.value() != "permissive" || f.effort.value() != "high" || f.theme.value() != "dark" {
		t.Errorf("枚举档填表错误: perm=%q effort=%q theme=%q",
			f.perm.value(), f.effort.value(), f.theme.value())
	}
}

// TestNewSettingsFormDefaults 快照空值：权限对齐默认档 strict（防误发切换）、
// 主题对齐 system、档位 = 未设、无人值守为关。
func TestNewSettingsFormDefaults(t *testing.T) {
	t.Parallel()
	u := newHeadless(t, Options{Settings: func() SettingsSnapshot { return SettingsSnapshot{} }})
	f := newSettingsForm(u)
	if f.perm.value() != "strict" {
		t.Errorf("空快照权限 = %q, want strict（perm.DefaultLevel）", f.perm.value())
	}
	if f.theme.value() != "system" || f.effort.value() != "" {
		t.Errorf("空快照枚举档: theme=%q effort=%q", f.theme.value(), f.effort.value())
	}
	if f.unattend.Value {
		t.Error("无人值守缺省应为关")
	}
}

// TestSettingsUnattendedRow D185：无人值守开关在「常规」页权限区、紧跟权限等级行
// （同一个议题的开关不该散到别的页）；快照 true 时勾上、保存回写 patch。
func TestSettingsUnattendedRow(t *testing.T) {
	t.Parallel()
	var got SettingsPatch
	snap := fillSnapshot()
	snap.Unattended = true
	u := newHeadless(t, Options{
		Settings:      func() SettingsSnapshot { return snap },
		ApplySettings: func(p SettingsPatch) ([]port.Command, error) { got = p; return nil, nil },
	})
	f := newSettingsForm(u)
	rows := f.pageRows(pageGeneral)
	idx := -1
	for i, r := range rows {
		if r.kind == rowUnattended {
			idx = i
			break
		}
	}
	if idx <= 0 {
		t.Fatalf("「常规」页缺 rowUnattended（idx=%d）", idx)
	}
	if prev := rows[idx-1].kind; prev != rowPermMax {
		t.Fatalf("无人值守行应紧跟权限上限行：前一行 = %v", prev)
	}
	if prev := rows[idx-2].kind; prev != rowPerm {
		t.Fatalf("权限上限行应紧跟权限等级行：前一行 = %v", prev)
	}
	if !f.unattend.Value {
		t.Fatal("快照 Unattended=true 时开关应勾上")
	}
	u.saveSettings(f)
	if !got.Unattended {
		t.Fatal("保存应把开关状态带进 patch")
	}
	// 关掉再保存 → patch 反映关（布尔恒写，不做「留空 = 不改」）。
	f.unattend.Value = false
	u.saveSettings(f)
	if got.Unattended {
		t.Fatal("取消勾选后 patch 应为 false")
	}
}

// TestSettingsBackupKeepRow D254：备份代数行在「常规」页「存储」区；快照回填后
// 保存进 patch，越界（<1 或 >20）就地拦下不写入磁盘。
func TestSettingsBackupKeepRow(t *testing.T) {
	t.Parallel()
	var got SettingsPatch
	snap := fillSnapshot()
	snap.BackupKeep = 5
	u := newHeadless(t, Options{
		Settings:      func() SettingsSnapshot { return snap },
		ApplySettings: func(p SettingsPatch) ([]port.Command, error) { got = p; return nil, nil },
	})
	f := newSettingsForm(u)
	rows := f.pageRows(pageGeneral)
	found := false
	for _, r := range rows {
		if r.kind == rowBackupKeep {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("「常规」页缺 rowBackupKeep")
	}
	if f.backupKeep.Text() != "5" {
		t.Fatalf("快照 BackupKeep=5 应回填表单，得到 %q", f.backupKeep.Text())
	}
	// 改值保存 → patch 带上新值。
	f.backupKeep.SetText("7")
	u.saveSettings(f)
	if got.BackupKeep != 7 {
		t.Fatalf("保存后 patch.BackupKeep = %d, want 7", got.BackupKeep)
	}
	// 留空 → 不改（0）。
	f.backupKeep.SetText("")
	u.saveSettings(f)
	if got.BackupKeep != 0 {
		t.Fatalf("留空保存 patch.BackupKeep = %d, want 0（不改）", got.BackupKeep)
	}
	// 越界拒写。
	for _, bad := range []string{"0", "21", "x"} {
		f.backupKeep.SetText(bad)
		got = SettingsPatch{}
		u.saveSettings(f)
		if !f.err || got.BackupKeep != 0 {
			t.Errorf("备份代数 %q 应就地拦下，err=%v patch=%+v", bad, f.err, got)
		}
	}
}

// TestSettingsOutputFileRow 常规页输出区镜像文件行：快照回填、恒写（空 = 关）、
// 控制字符就地拦下不触达写回调。
func TestSettingsOutputFileRow(t *testing.T) {
	t.Parallel()
	snap := fillSnapshot()
	snap.OutputFile = "notes/a.md"
	var got SettingsPatch
	u := newHeadless(t, Options{
		Settings:      func() SettingsSnapshot { return snap },
		ApplySettings: func(p SettingsPatch) ([]port.Command, error) { got = p; return nil, nil },
	})
	f := newSettingsForm(u)
	found := false
	for _, r := range f.pageRows(pageGeneral) {
		if r.kind == rowOutputFile {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("「常规」页缺 rowOutputFile")
	}
	if f.outputFile.Text() != "notes/a.md" {
		t.Fatalf("快照回填 = %q", f.outputFile.Text())
	}
	f.outputFile.SetText("  logs/b.md ")
	u.saveSettings(f)
	if f.err || got.OutputFile != "logs/b.md" {
		t.Fatalf("保存 OutputFile = %q (err=%v)", got.OutputFile, f.err)
	}
	f.outputFile.SetText("bad\x01path")
	got = SettingsPatch{}
	u.saveSettings(f)
	if !f.err || got.OutputFile != "" {
		t.Fatalf("含控制字符应就地拦下: err=%v patch=%+v", f.err, got)
	}
	f.err = false
	f.outputFile.SetText("")
	u.saveSettings(f)
	if f.err || got.OutputFile != "" {
		t.Fatalf("清空应写空串: err=%v file=%q", f.err, got.OutputFile)
	}
}

// TestNewSettingsFormReadOnly 无任何回调 = 只读占位（空表 + 保存报错）。
func TestNewSettingsFormReadOnly(t *testing.T) {
	t.Parallel()
	u := newHeadless(t, Options{})
	f := newSettingsForm(u)
	if !f.readOnly {
		t.Fatal("回调全 nil 应为只读占位")
	}
	u.saveSettings(f)
	if !f.err || !strings.Contains(f.status, i18n.T("ui.settings.act.not_wired")) {
		t.Errorf("只读保存反馈 = (%v, %q)", f.err, f.status)
	}
}

// TestSaveSettingsHeadless 保存流全链：patch 组装 → 写回调 → 内核命令入队（inCh）
// → 主题热生效（事件循环消息）→ 快捷键原子槽 → 反馈与快照基准更新。
func TestSaveSettingsHeadless(t *testing.T) {
	t.Parallel()
	restoreLight(t)
	var gotPatch SettingsPatch
	called := 0
	u := newHeadless(t, Options{
		Theme: "system",
		Settings: func() SettingsSnapshot {
			return SettingsSnapshot{
				Permission: "strict", Model: "m1",
				Think: true, Effort: "", Theme: "system",
			}
		},
		ApplySettings: func(p SettingsPatch) ([]port.Command, error) {
			called++
			gotPatch = p
			return []port.Command{
				{Name: "permission", Args: []string{"permissive"}},
				{Name: "effort", Args: []string{"low"}},
			}, nil
		},
	})
	f := newSettingsForm(u)
	f.perm.setValue("permissive")
	f.effort.setValue("low")
	f.model.SetText("m2")
	f.hotkey.SetText("Ctrl+B")
	f.theme.setValue("dark")
	u.saveSettings(f)

	if called != 1 {
		t.Fatalf("写回调调用 = %d, want 1", called)
	}
	if gotPatch.Permission != "permissive" || gotPatch.Theme != "dark" ||
		gotPatch.Hotkey != "Ctrl+B" || gotPatch.Effort != "low" {
		t.Errorf("patch = %+v", gotPatch)
	}
	if gotPatch.Model != "m2" {
		t.Errorf("模型名 = %q, want m2（表单改动直传）", gotPatch.Model)
	}
	if len(u.inCh) != 2 {
		t.Fatalf("排队命令 = %d, want 2", len(u.inCh))
	}
	for _, want := range []string{"permission", "effort"} {
		in := <-u.inCh
		if in.Command == nil || in.Command.Name != want {
			t.Errorf("排队命令 = %+v, want %s", in.Command, want)
		}
	}
	drainSync(t, u) // themeMsg 落进状态机后才可读
	if u.themeMode != "dark" {
		t.Errorf("主题热生效 = %q, want dark", u.themeMode)
	}
	if hk, _ := u.hotkeyCfg.Load().(string); hk != "Ctrl+B" {
		t.Errorf("快捷键槽 = %q, want Ctrl+B", hk)
	}
	if f.err || !strings.Contains(f.status, i18n.T("ui.settings.act.saved_model")) {
		t.Errorf("反馈 = (%v, %q)", f.err, f.status)
	}
	if f.snap.Theme != "dark" || f.snap.Model != "m2" {
		t.Errorf("二次保存基准未更新: %+v", f.snap)
	}
}

// TestSaveSettingsErrors 错误路径：写回调失败/快捷键非法均不排队命令、不热生效、
// 反馈错误态；快捷键非法在写回调之前拦截（不写入磁盘）。
func TestSaveSettingsErrors(t *testing.T) {
	t.Parallel()
	t.Run("写回调失败", func(t *testing.T) {
		restoreLight(t)
		u := newHeadless(t, Options{
			Settings: func() SettingsSnapshot { return fillSnapshot() },
			ApplySettings: func(p SettingsPatch) ([]port.Command, error) {
				return []port.Command{{Name: "model", Args: []string{"m2"}}},
					errors.New("磁盘已满")
			},
		})
		f := newSettingsForm(u)
		u.saveSettings(f)
		if !f.err || !strings.Contains(f.status, i18n.Tf("ui.settings.act.save_failed", "err", "磁盘已满")) {
			t.Errorf("反馈 = (%v, %q)", f.err, f.status)
		}
		if len(u.inCh) != 0 {
			t.Errorf("失败后不应排队命令，实排 %d", len(u.inCh))
		}
	})
	t.Run("快捷键非法", func(t *testing.T) {
		restoreLight(t)
		called := 0
		u := newHeadless(t, Options{
			Settings: func() SettingsSnapshot { return fillSnapshot() },
			ApplySettings: func(p SettingsPatch) ([]port.Command, error) {
				called++
				return nil, nil
			},
		})
		f := newSettingsForm(u)
		f.hotkey.SetText("Nope+Nope")
		u.saveSettings(f)
		if !f.err || !strings.Contains(f.status,
			i18n.T("ui.settings.err.hotkey")+": "+platform.ValidateHotkey("Nope+Nope").Error()) {
			t.Errorf("反馈 = (%v, %q)", f.err, f.status)
		}
		if called != 0 {
			t.Error("快捷键非法必须在写回调之前拦截（不写入磁盘）")
		}
	})
}

// TestSaveSettingsThemePreset 配色预设的填表、保存进 patch、热生效与二次保存基准：
// 只改配色不改深浅档时也要发 themeMsg（带新预设），并把快照基准更新为新预设。
func TestSaveSettingsThemePreset(t *testing.T) {
	restoreLight(t)
	var gotPatch SettingsPatch
	snap := fillSnapshot()
	snap.Theme = "light"
	snap.ThemePreset = "aqua"
	u := newHeadless(t, Options{
		Theme:         "light",
		ThemePreset:   "forest",
		Settings:      func() SettingsSnapshot { return snap },
		ApplySettings: func(p SettingsPatch) ([]port.Command, error) { gotPatch = p; return nil, nil },
	})
	drainSync(t, u)
	f := newSettingsForm(u)
	if got := f.themePreset.value(); got != "aqua" {
		t.Fatalf("配色预设填表 = %q, want aqua", got)
	}
	if got := f.themePreset.displays; len(got) != len(port.ThemePresetValues()) {
		t.Fatalf("配色预设选项数 = %d, want %d", len(got), len(port.ThemePresetValues()))
	}
	f.themePreset.setValue("plum")
	u.saveSettings(f)
	drainSync(t, u)
	if f.err {
		t.Fatalf("保存失败: %s", f.status)
	}
	if gotPatch.ThemePreset != "plum" {
		t.Fatalf("patch.ThemePreset = %q, want plum", gotPatch.ThemePreset)
	}
	if got := currentPalette(); got.preset() != "plum" || got.mode() != "light" {
		t.Errorf("热生效结果 = %q/%q, want plum/light", got.preset(), got.mode())
	}
	if f.snap.ThemePreset != "plum" {
		t.Errorf("保存后快照基准 ThemePreset = %q, want plum", f.snap.ThemePreset)
	}
	// 再存一次未改动：不应再投递 themeMsg（快照基准已同步）。
	u.saveSettings(f)
	drainSync(t, u)
	if got := currentPalette(); got.preset() != "plum" {
		t.Errorf("未改动二次保存后预设 = %q, want plum", got.preset())
	}
}

// TestSaveSettingsThemePresetFallback 空快照的配色预设填表回落首项 aqua（读侧归一）。
func TestSaveSettingsThemePresetFallback(t *testing.T) {
	t.Parallel()
	u := newHeadless(t, Options{Settings: func() SettingsSnapshot { return SettingsSnapshot{} }})
	f := newSettingsForm(u)
	if got := f.themePreset.value(); got != port.ThemePresetDefault {
		t.Errorf("空快照配色预设 = %q, want %q", got, port.ThemePresetDefault)
	}
	if got := f.themePreset.value(); got != "aqua" {
		t.Errorf("空快照配色预设应展示为 aqua: %q", got)
	}
}

// TestSaveSettingsThemeUnchanged 主题档未改动 = 不投递 themeMsg（活动快照指针
// 不换；applyTheme 每次投递都会存新指针，可作跳过判据）。
func TestSaveSettingsThemeUnchanged(t *testing.T) {
	t.Parallel()
	restoreLight(t)
	u := newHeadless(t, Options{
		Theme:         "light",
		Settings:      func() SettingsSnapshot { return fillSnapshot() }, // Theme = dark ≠ light…
		ApplySettings: func(p SettingsPatch) ([]port.Command, error) { return nil, nil },
	}) // …表单按快照填 dark，与快照一致 → 跳过投递
	drainSync(t, u)
	before := u.pal.Load()
	f := newSettingsForm(u)
	u.saveSettings(f)
	drainSync(t, u)
	if u.pal.Load() != before {
		t.Error("主题未改动仍投递了 themeMsg（应按 snap 基准跳过）")
	}
	if u.themeMode != "light" {
		t.Errorf("主题档应保持 light，实为 %q", u.themeMode)
	}
}

// TestSaveSettingsZoomKnobs D90 三旋钮保存流：缩放 cycle/字号/窗口尺寸进 patch、
// zoom 槽热更（下帧 Metric 咽喉点生效）、窗口尺寸 headless no-op（mainHWND=0）、
// 快照基准更新含新字段。
func TestSaveSettingsZoomKnobs(t *testing.T) {
	t.Parallel()
	restoreLight(t)
	var gotPatch SettingsPatch
	u := newHeadless(t, Options{
		Settings: func() SettingsSnapshot {
			s := fillSnapshot()
			s.Scale, s.FontSize = 1.25, 15
			s.WindowWidth, s.WindowHeight = 608, 460
			return s
		},
		ApplySettings: func(p SettingsPatch) ([]port.Command, error) {
			gotPatch = p
			return nil, nil
		},
	})
	f := newSettingsForm(u)
	if got := f.scale.value(); got != "1.25" {
		t.Fatalf("缩放档填表 = %q, want 1.25", got)
	}
	f.scale.setValue("1.5")
	f.fontSize.SetText("20")
	f.winW.SetText("304")
	f.winH.SetText("920")
	u.saveSettings(f)

	if gotPatch.Scale != 1.5 || gotPatch.FontSize != 20 ||
		gotPatch.WindowWidth != 304 || gotPatch.WindowHeight != 920 {
		t.Fatalf("patch 旋钮 = %+v", gotPatch)
	}
	if z := u.zoomLoad(); z != (zoomKnobs{scale: 1.5, fontSp: 20}) {
		t.Errorf("zoom 槽 = %+v, want {1.5 20}（热更）", z)
	}
	if f.err || !strings.Contains(f.status, i18n.T("ui.settings.act.saved")) {
		t.Errorf("反馈 = (%v, %q)", f.err, f.status)
	}
	if f.snap.Scale != 1.5 || f.snap.FontSize != 20 ||
		f.snap.WindowWidth != 304 || f.snap.WindowHeight != 920 {
		t.Errorf("二次保存基准 = %+v", f.snap)
	}
}

// TestSaveSettingsZoomDefaults 空快照旋钮归一：缩放/字号空值填表为缺省（1.0/15），
// 窗口尺寸空 = 保持缺省（0）——保存不误写非零。
func TestSaveSettingsZoomDefaults(t *testing.T) {
	t.Parallel()
	restoreLight(t)
	var gotPatch SettingsPatch
	u := newHeadless(t, Options{
		Settings:      func() SettingsSnapshot { return SettingsSnapshot{} },
		ApplySettings: func(p SettingsPatch) ([]port.Command, error) { gotPatch = p; return nil, nil },
	})
	f := newSettingsForm(u)
	u.saveSettings(f)
	if gotPatch.Scale != 1 || gotPatch.FontSize != 15 {
		t.Errorf("空快照旋钮 patch = %v/%v, want 1/15", gotPatch.Scale, gotPatch.FontSize)
	}
	if gotPatch.WindowWidth != 0 || gotPatch.WindowHeight != 0 {
		t.Errorf("空窗口尺寸 patch = %d/%d, want 0/0（缺省）",
			gotPatch.WindowWidth, gotPatch.WindowHeight)
	}
	if z := u.zoomLoad(); z != (zoomKnobs{scale: 1, fontSp: 15}) {
		t.Errorf("zoom 槽 = %+v, want {1 15}", z)
	}
}

// TestPatchHasNoSideEffects 采集与提交分成两段后，`patch` 必须是纯读：非法输入只返回错误，
// 不碰写回调、不投递事件、不动快照基准；合法输入也只产出 patch。保存流之所以能先拦后提交，
// 靠的就是这一条——校验失败时磁盘与界面状态都不该发生任何变化。
func TestPatchHasNoSideEffects(t *testing.T) {
	t.Parallel()
	restoreLight(t)
	called := 0
	u := newHeadless(t, Options{
		Settings: func() SettingsSnapshot {
			s := fillSnapshot()
			s.Scale, s.FontSize = 1, 15
			return s
		},
		ApplySettings: func(p SettingsPatch) ([]port.Command, error) { called++; return nil, nil },
	})
	f := newSettingsForm(u)
	before := f.snap
	beforeChain := len(f.snapChain)

	// 非法：返回错误，表单只记错误反馈。
	f.fontSize.SetText("abc")
	if _, err := f.patch(); err == nil {
		t.Fatal("非法字号应返回错误")
	}
	if called != 0 {
		t.Error("patch 不应触达写回调")
	}
	if f.snap.FontSize != before.FontSize || f.snap.Model != before.Model ||
		len(f.snap.PromptModules) != len(before.PromptModules) || f.snap.RawJSON != before.RawJSON {
		t.Error("patch 不应改动快照基准")
	}
	if f.status != "" || f.err {
		t.Errorf("patch 不应自己写反馈: (%v, %q)", f.err, f.status)
	}

	// 合法：产出 patch，依然无副作用。
	f.fontSize.SetText("18")
	p, err := f.patch()
	if err != nil {
		t.Fatalf("合法字号应通过: %v", err)
	}
	if p.FontSize != 18 {
		t.Errorf("patch 字号 = %g", p.FontSize)
	}
	if called != 0 || f.snap.FontSize != before.FontSize || f.err {
		t.Errorf("patch 引入了副作用: called=%d err=%v", called, f.err)
	}
	if len(f.snapChain) != beforeChain {
		t.Error("patch 不应改动降级链基准")
	}
}

// TestSaveSettingsZoomErrors 旋钮非法输入在写回调之前拦截（不写入磁盘、不热更）。
func TestSaveSettingsZoomErrors(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name       string
		font, w, h string
		wantMsg    string
	}{
		{"字号非数值", "abc", "", "", "字号"},
		{"窗口宽非数值", "", "3O4", "920", "窗口"},
		{"窗口高负值", "", "304", "-1", "窗口"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			restoreLight(t)
			called := 0
			u := newHeadless(t, Options{
				Settings: func() SettingsSnapshot {
					s := fillSnapshot()
					s.Scale, s.FontSize = 1, 15
					return s
				},
				ApplySettings: func(p SettingsPatch) ([]port.Command, error) { called++; return nil, nil },
			})
			f := newSettingsForm(u)
			f.fontSize.SetText(c.font)
			f.winW.SetText(c.w)
			f.winH.SetText(c.h)
			u.saveSettings(f)
			if !f.err || !strings.Contains(f.status, c.wantMsg) {
				t.Errorf("反馈 = (%v, %q), want 含 %q", f.err, f.status, c.wantMsg)
			}
			if called != 0 {
				t.Error("非法输入必须在写回调之前拦截")
			}
		})
	}
}

// TestSaveSettingsFullGroupsHeadless 全量分组页保存流（D110③）：输出布尔恒写、
// 限制数值空 = 不改/非法拦截、提示词恒写、raw JSON 改动进 patch。
func TestSaveSettingsFullGroupsHeadless(t *testing.T) {
	t.Parallel()
	restoreLight(t)
	var got SettingsPatch
	u := newHeadless(t, Options{
		Settings: func() SettingsSnapshot {
			return SettingsSnapshot{
				Permission: "strict", Model: "m1", Think: true, Theme: "system",
				Notify: true, MaxTurns: 8, MaxContextTokens: 64000,
				CompactThreshold: 0.7, ToolOutputChars: 20000, ToolTimeoutSec: 60,
				SystemPrompt: "旧人格", MCPServers: []string{"docs", "web"},
				RawJSON: `{"a": 1}`,
			}
		},
		ApplySettings: func(p SettingsPatch) ([]port.Command, error) { got = p; return nil, nil },
	})
	f := newSettingsForm(u)
	if !f.notify.Value || f.maxTurns.Text() != "8" || f.compact.Text() != "0.7" {
		t.Fatalf("分组页填表: notify=%v maxTurns=%q compact=%q", f.notify.Value, f.maxTurns.Text(), f.compact.Text())
	}
	if len(f.snap.MCPServers) != 2 {
		t.Fatalf("MCP 只读清单 = %v", f.snap.MCPServers)
	}

	// 非法数值拦截：压缩阈值越界不写入磁盘。
	f.compact.SetText("1.5")
	u.saveSettings(f)
	if !f.err || !strings.Contains(f.status,
		i18n.Tf("ui.settings.err.compact", "min", port.SettingsCompactMin, "max", port.SettingsCompactMax)) {
		t.Fatalf("阈值拦截 = (%v, %q)", f.err, f.status)
	}
	f.compact.SetText("0.8")
	f.tts.Value = true
	f.maxCtx.SetText("") // 空 = 不改
	f.sysPrompt.SetText("新人格")
	f.rawCfg.SetText(`{"a": 2}`) // 改动 → 进 patch
	u.saveSettings(f)
	if f.err {
		t.Fatalf("保存反馈 = %q", f.status)
	}
	if !got.Notify || !got.TTS || got.MaxTurns != 8 || got.MaxContextTokens != 0 ||
		got.CompactThreshold != 0.8 || got.SystemPrompt != "新人格" {
		t.Fatalf("patch = %+v", got)
	}
	if got.RawJSON != `{"a": 2}` {
		t.Fatalf("raw patch = %q", got.RawJSON)
	}
	// raw 与当前快照一致（TrimSpace 规则）→ 不进 patch（got.RawJSON 留零值）。
	f.rawCfg.SetText(strings.TrimSpace(f.snap.RawJSON))
	u.saveSettings(f)
	if got.RawJSON != "" {
		t.Fatalf("raw 未改动不应进 patch: %q", got.RawJSON)
	}
}

// TestSettingsPermMaxRow PERM：常规页有权限上限行；快照回填、保存带 PermMaxSet；
// 只改高级页 raw JSON 而没动上限选择器时不把旧值写回覆盖 raw 里的 permissions.max。
func TestSettingsPermMaxRow(t *testing.T) {
	t.Parallel()
	restoreLight(t)
	var got SettingsPatch
	u := newHeadless(t, Options{
		Settings: func() SettingsSnapshot {
			s := fillSnapshot()
			s.PermMax = "strict"
			s.RawJSON = `{"a": 1}`
			return s
		},
		ApplySettings: func(p SettingsPatch) ([]port.Command, error) { got = p; return nil, nil },
	})
	f := newSettingsForm(u)
	if f.permMax.value() != "strict" {
		t.Fatalf("上限选择器回填 = %q, want strict", f.permMax.value())
	}
	rows := f.pageRows(pageGeneral)
	found := false
	for _, r := range rows {
		if r.kind == rowPermMax {
			found = true
		}
	}
	if !found {
		t.Fatal("「常规」页缺 rowPermMax")
	}
	f.permMax.setValue("read-only")
	u.saveSettings(f)
	if f.err {
		t.Fatalf("保存反馈 = %q", f.status)
	}
	if got.PermMax != "read-only" || !got.PermMaxSet {
		t.Fatalf("上限 patch = (%q, %v), want (read-only, true)", got.PermMax, got.PermMaxSet)
	}
	if f.snap.PermMax != "read-only" || f.permMax.value() != "read-only" {
		t.Fatalf("保存后快照基准 = %q 选择器 = %q, want read-only", f.snap.PermMax, f.permMax.value())
	}
	// 保存后只改 raw JSON（选择器保持 read-only）：不再把旧上限一起发上去覆盖 raw。
	got = SettingsPatch{}
	f.rawCfg.SetText(`{"permissions":{"max":"permissive"}}`)
	u.saveSettings(f)
	if f.err {
		t.Fatalf("保存反馈 = %q", f.status)
	}
	if got.RawJSON != `{"permissions":{"max":"permissive"}}` || got.PermMaxSet || got.PermMax != "" {
		t.Fatalf("只改 raw 时不应写上限：%+v", got)
	}
	if f.snap.PermMax != "permissive" || f.permMax.value() != "permissive" {
		t.Fatalf("raw 改上限后快照基准 = %q 选择器 = %q, want permissive", f.snap.PermMax, f.permMax.value())
	}
	// 选择器仍与快照相同时只改 raw：上限不带 PermMaxSet（走 raw 内的值）。
	got = SettingsPatch{}
	f.rawCfg.SetText(`{"a":2,"permissions":{"max":"permissive"}}`)
	u.saveSettings(f)
	if f.err {
		t.Fatalf("保存反馈 = %q", f.status)
	}
	if got.RawJSON != `{"a":2,"permissions":{"max":"permissive"}}` {
		t.Fatalf("raw patch = %q", got.RawJSON)
	}
	if got.PermMaxSet || got.PermMax != "" {
		t.Fatalf("只改 raw 时不应写上限：%+v", got)
	}
}

// TestSettingsLangRow 界面语言档（D275/§7.8）：快照回填、patch 带走、未改动不误报重启、
// 改动后反馈明说「重启后生效」。语言名按惯例各用自己那套写法（English / 简体中文），不随
// 当前界面语言变。
func TestSettingsLangRow(t *testing.T) {
	t.Parallel()
	restoreLight(t)
	u := newHeadless(t, Options{
		Settings: func() SettingsSnapshot {
			s := fillSnapshot()
			s.Lang = "en"
			return s
		},
		ApplySettings: func(p SettingsPatch) ([]port.Command, error) { return nil, nil },
	})
	f := newSettingsForm(u)
	if got := f.uiLang.value(); got != "en" {
		t.Fatalf("回填 lang = %q, want en", got)
	}
	if got := f.uiLang.display(); got != "English" {
		t.Errorf("en 档展示名 = %q, want English", got)
	}
	if n := len(f.uiLang.displays); n != len(uiLangValues) {
		t.Errorf("展示名 %d 条与键值 %d 条不等长", n, len(uiLangValues))
	}

	p, err := f.patch()
	if err != nil {
		t.Fatalf("patch: %v", err)
	}
	if p.Lang != "en" {
		t.Errorf("patch lang = %q, want en", p.Lang)
	}
	// 没动过 = 「已保存」，不该冒出「重启后生效」。
	if got := savedStatus(p, f.snap, f.snapChain); got != i18n.T("ui.settings.act.saved") {
		t.Errorf("未改语言时反馈 = %q", got)
	}

	f.uiLang.setValue("zh")
	p, err = f.patch()
	if err != nil {
		t.Fatalf("patch: %v", err)
	}
	if p.Lang != "zh" {
		t.Fatalf("patch lang = %q, want zh", p.Lang)
	}
	if got := savedStatus(p, f.snap, f.snapChain); got != i18n.T("ui.settings.act.saved_lang") {
		t.Errorf("改语言后反馈 = %q", got)
	}
	// 快照里的空串与表单的 auto 是同一档：不归一就会白提示一次重启。
	if got := langOf(""); got != "auto" {
		t.Errorf("空值归一 = %q, want auto", got)
	}
	if langOf("") == langOf("zh") {
		t.Error("空值与 zh 不应归一为同一档")
	}
}

// TestPatchDecideFields decide 全键表单的采集与校验（v1.0.0）：填了才带 DecideSet 与
// 各字段；数值越界整份拒绝（返回零值 patch，不拿半成品提交）；没改过的保存不带 DecideSet。
func TestPatchDecideFields(t *testing.T) {
	f := newTestForm(t) // 快照零值：decide 段缺失
	if p, err := f.patch(); err != nil || p.DecideSet {
		t.Fatalf("未改动的保存不应带 DecideSet：(err=%v, set=%v)", err, p.DecideSet)
	}

	f.decideMode.setValue("shadow")
	f.decideBase.SetText(" http://127.0.0.1:11434 ")
	f.decideModel.SetText("clef-flash")
	f.decideTimeout.SetText("2000")
	f.decideTaskChars.SetText("120")
	f.decideRisk.SetText("0.4")
	f.decideHuman.SetText("0.1")
	f.decideDenyAbove.SetText("0.9")
	f.decideDeny.Value = true
	warm := f.decideWarmup.Value
	p, err := f.patch()
	if err != nil {
		t.Fatalf("patch: %v", err)
	}
	if !p.DecideSet || p.DecideMode != "shadow" || p.DecideBaseURL != "http://127.0.0.1:11434" ||
		p.DecideModel != "clef-flash" || p.DecideTimeoutMS != 2000 || p.DecideTaskChars != 120 ||
		p.DecideRiskBelow != 0.4 || p.DecideHumanBelow != 0.1 || p.DecideHumanAbove != 0.9 ||
		p.DecideWarmup == nil || *p.DecideWarmup != warm || p.DecideDenyEnabled == nil || !*p.DecideDenyEnabled {
		t.Fatalf("patch = %+v", p)
	}

	// 数值非法：整份拒绝。
	f.decideTimeout.SetText("10")
	if _, err := f.patch(); err == nil {
		t.Fatal("timeout 越下界应拒")
	}
	f.decideTimeout.SetText("")
	f.decideRisk.SetText("3")
	if _, err := f.patch(); err == nil {
		t.Fatal("risk 越上界应拒")
	}
}

// TestPatchToolsModeChangedOnlyOnDiff 呈现模式与快照相同 = 没改（不带键），不同才带。
func TestPatchToolsModeChangedOnlyOnDiff(t *testing.T) {
	f := newTestForm(t)
	f.toolsMode.setValue("native") // 快照缺省即 native
	p, err := f.patch()
	if err != nil {
		t.Fatalf("patch: %v", err)
	}
	if p.ToolsMode != "" {
		t.Fatalf("与快照相同不应带键: %q", p.ToolsMode)
	}
	f.toolsMode.setValue("ptc")
	if p, err = f.patch(); err != nil || p.ToolsMode != "ptc" {
		t.Fatalf("patch = (%+v, %v)", p, err)
	}
}

// newTestForm 带零值快照的空表单（decide/呈现模式采集用例）：快照全零 = decide 段
// 缺失、呈现模式键缺失（归一为 native）。
func newTestForm(t *testing.T) *settingsForm {
	t.Helper()
	u := newHeadless(t, Options{
		Settings:      func() SettingsSnapshot { return SettingsSnapshot{} },
		ApplySettings: func(p SettingsPatch) ([]port.Command, error) { return nil, nil },
	})
	return newSettingsForm(u)
}

// TestMaxTurnsBoundsHeadless 最大轮数在表单侧就拦住 0 与超限。为什么要有上界：每轮是
// 一次请求，手滑填个 99999 等于把「什么时候停」交给模型自己判断（缺省 64 的来历见
// app.defaultMaxTurns）。
func TestMaxTurnsBoundsHeadless(t *testing.T) {
	t.Parallel()
	restoreLight(t)
	cases := []string{"0", "-1", strconv.Itoa(port.SettingsMaxTurnsMax + 1), "abc"}
	for _, v := range cases {
		t.Run(v, func(t *testing.T) {
			called := false
			u := newHeadless(t, Options{
				Settings: func() SettingsSnapshot {
					return SettingsSnapshot{Model: "m1", Theme: "system", MaxTurns: 64}
				},
				ApplySettings: func(SettingsPatch) ([]port.Command, error) { called = true; return nil, nil },
			})
			f := newSettingsForm(u)
			f.maxTurns.SetText(v)
			u.saveSettings(f)
			if called {
				t.Fatalf("%q 不该触达写回调", v)
			}
			want := i18n.Tf("ui.settings.err.max_turns", "max", port.SettingsMaxTurnsMax)
			if !f.err || !strings.Contains(f.status, want) {
				t.Fatalf("反馈 = (%v, %q), want 含 %q", f.err, f.status, want)
			}
		})
	}
}

// TestMaxTurnsNeedsRestart 最大轮数改动要提示重启，改成同一个值则不提示。
// 为什么单独测：它是装配期读的（Agent 构造时取一次），漏判会让人以为下一轮就按新值跑。
func TestMaxTurnsNeedsRestart(t *testing.T) {
	t.Parallel()
	restoreLight(t)
	run := func(v string) (SettingsPatch, *settingsForm) {
		var got SettingsPatch
		u := newHeadless(t, Options{
			Settings: func() SettingsSnapshot {
				return SettingsSnapshot{Model: "m1", Theme: "system", MaxTurns: 64}
			},
			ApplySettings: func(p SettingsPatch) ([]port.Command, error) { got = p; return nil, nil },
		})
		f := newSettingsForm(u)
		f.maxTurns.SetText(v)
		u.saveSettings(f)
		if f.err {
			t.Fatalf("%q 保存失败: %s", v, f.status)
		}
		return got, f
	}
	if got, f := run("96"); got.MaxTurns != 96 || !strings.Contains(f.status, i18n.T("ui.settings.act.saved_restart")) {
		t.Fatalf("改成 96：patch=%d status=%q", got.MaxTurns, f.status)
	}
	if got, f := run("64"); got.MaxTurns != 64 || strings.Contains(f.status, i18n.T("ui.settings.act.saved_restart")) {
		t.Fatalf("保持 64：patch=%d status=%q", got.MaxTurns, f.status)
	}
}
