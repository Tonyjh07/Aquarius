package uigui

// settings_about_test.go 「关于」页（D208）：行计划、版本文案、项目主页两条动作
// （打开走平台、复制走剪贴板）、失败反馈与图标加载。全走无窗口路径（§15.5）。

import (
	"context"
	"errors"
	"image"
	"strings"
	"testing"
	"time"

	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

// aboutPageUI 关于页测试台：装假平台 + 指定注入版本号的表单。
func aboutPageUI(t *testing.T, version string) (*UI, *settingsForm) {
	t.Helper()
	u := newHeadless(t, Options{Version: version})
	f := newSettingsForm(u)
	f.page = pageAbout
	return u, f
}

// aboutFrame 单帧渲染设置窗并提交 hit 树（剪贴板命令由 Router 收集）。
func aboutFrame(q *input.Router, u *UI, f *settingsForm, ops *op.Ops) {
	settingsFrame(layout.Context{
		Ops:         ops,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(720, 560)),
		Source:      q.Source(),
	}, testTheme(), u, f)
	q.Frame(ops)
}

// TestAboutPageRows 行计划：身份区 → 构建 → 项目 → 版权；状态行只在有反馈时出现。
func TestAboutPageRows(t *testing.T) {
	t.Parallel()
	restoreLight(t)
	u, f := aboutPageUI(t, "v0.1.0")
	_ = u

	rows := f.pageRows(pageAbout)
	if rows[0].kind != rowTitle || rows[0].text != pageName(pageAbout) {
		t.Fatalf("首行 = %+v, want 页标题「关于」", rows[0])
	}
	want := []rowKind{rowTitle, rowAboutHero, rowSection, rowAboutVersion, rowAboutUpdate, rowUpdEnabled, rowUpdRepo, rowAboutRuntime,
		rowSection, rowAboutProject, rowSection, rowAboutCopyright, rowAboutLicense, rowAboutNote}
	if len(rows) != len(want) {
		t.Fatalf("行数 = %d, want %d（%+v）", len(rows), len(want), rows)
	}
	for i, k := range want {
		if rows[i].kind != k {
			t.Errorf("行 %d = %v, want %v", i, rows[i].kind, k)
		}
	}
	for _, r := range rows {
		if r.kind == rowAboutStatus {
			t.Fatal("无反馈时不应出现状态行")
		}
	}

	// 有反馈 → 末尾多一条状态行；清空 → 行计划恢复。
	f.aboutStatus = "链接已复制"
	rows = f.pageRows(pageAbout)
	if rows[len(rows)-1].kind != rowAboutStatus {
		t.Fatalf("末行 = %v, want rowAboutStatus", rows[len(rows)-1].kind)
	}
	f.aboutStatus = ""
	if got := len(f.pageRows(pageAbout)); got != len(want) {
		t.Fatalf("清空反馈后行数 = %d, want %d", got, len(want))
	}

	// 身份区与说明/状态行不落卡（不是表单行），字段行落卡。
	for _, k := range []rowKind{rowAboutHero, rowAboutNote, rowAboutStatus} {
		if rowInCard(k) {
			t.Errorf("行型 %v 不应落卡", k)
		}
	}
	for _, k := range []rowKind{rowAboutVersion, rowAboutUpdate, rowAboutRuntime, rowAboutProject, rowAboutCopyright, rowAboutLicense} {
		if !rowInCard(k) {
			t.Errorf("行型 %v 应落卡", k)
		}
	}
}

// TestAboutVersionText 版本文案：注入值原样展示；空 / dev 明说开发构建。
func TestAboutVersionText(t *testing.T) {
	t.Parallel()
	devBuild := i18n.T("ui.page.about.dev_build")
	cases := []struct{ in, want string }{
		{"v0.1.0", "v0.1.0"},
		{"  v0.1.0  ", "v0.1.0"},
		{"", devBuild},
		{"dev", devBuild},
	}
	for _, c := range cases {
		if got := aboutVersionText(c.in); got != c.want {
			t.Errorf("aboutVersionText(%q) = %q, want %q", c.in, got, c.want)
		}
	}

	// 运行环境：平台 + Go 版本（两段都在，缺一段说明取值写错）。
	got := aboutRuntimeText()
	for _, part := range []string{"/", " · ", "go"} {
		if !strings.Contains(got, part) {
			t.Errorf("运行环境 = %q，缺 %q", got, part)
		}
	}

	// 表单从 Options.Version 取值（装配根注入点）。
	_, f := aboutPageUI(t, "v0.9.9")
	if f.aboutVersion != "v0.9.9" {
		t.Fatalf("表单版本 = %q, want v0.9.9", f.aboutVersion)
	}
	_, f = aboutPageUI(t, "")
	if got := aboutVersionText(f.aboutVersion); got != i18n.T("ui.page.about.dev_build") {
		t.Fatalf("无注入时 = %q", got)
	}
}

// TestAboutPageOpenProject 点「打开项目主页」→ 平台按正确 URL 打开；失败落红字反馈。
func TestAboutPageOpenProject(t *testing.T) {
	t.Parallel()
	restoreLight(t)
	u, f := aboutPageUI(t, "v0.1.0")
	fp := fakeOf(u)
	var ops op.Ops
	aboutFrame(new(input.Router), u, f, &ops) // 首帧建立按钮

	f.aboutOpen.Click()
	ops = op.Ops{}
	aboutFrame(new(input.Router), u, f, &ops)
	if len(fp.OpenURLs) != 1 || fp.OpenURLs[0] != aboutProjectURL {
		t.Fatalf("打开链接 = %v, want [%s]", fp.OpenURLs, aboutProjectURL)
	}
	if f.aboutErr || !strings.Contains(f.aboutStatus, i18n.T("ui.page.about.opened")) {
		t.Fatalf("成功反馈 = (%v, %q)", f.aboutErr, f.aboutStatus)
	}

	// 失败路径：原因就地显示（用户能读懂 + 提示改走复制）。
	fp.OpenURLErr = errors.New("没有默认浏览器")
	f.aboutOpen.Click()
	ops = op.Ops{}
	aboutFrame(new(input.Router), u, f, &ops)
	if !f.aboutErr {
		t.Fatal("打开失败应标记错误态")
	}
	if f.aboutStatus != i18n.Tf("ui.page.about.open_failed", "err", fp.OpenURLErr) {
		t.Fatalf("失败反馈 = %q，want 含原因与替代办法", f.aboutStatus)
	}
}

// TestAboutPageCopyLink 点「复制链接」→ 帧内写剪贴板 + 状态行反馈。
func TestAboutPageCopyLink(t *testing.T) {
	t.Parallel()
	restoreLight(t)
	u, f := aboutPageUI(t, "v0.1.0")
	q := new(input.Router)
	var ops op.Ops
	aboutFrame(q, u, f, &ops)

	f.aboutCopy.Click()
	ops = op.Ops{}
	aboutFrame(q, u, f, &ops)

	_, content, ok := q.WriteClipboard()
	if !ok {
		t.Fatal("复制链接应写剪贴板")
	}
	if got := strings.TrimSpace(string(content)); got != aboutProjectURL {
		t.Fatalf("剪贴板 = %q, want %q", got, aboutProjectURL)
	}
	if f.aboutErr || f.aboutStatus != i18n.T("ui.page.about.copied") {
		t.Fatalf("复制反馈 = (%v, %q)", f.aboutErr, f.aboutStatus)
	}
}

// TestAboutPageIcon 图标按（品牌色，目标像素）取预缩放图并缓存一档；非法尺寸不取图。
func TestAboutPageIcon(t *testing.T) {
	t.Parallel()
	var c aboutIconCache
	brand := lightPalette().brandColor
	if _, ok := aboutIconOp(&c, 0, brand); ok {
		t.Fatal("边长 0 不应取图")
	}
	if _, ok := aboutIconOp(nil, 64, brand); ok {
		t.Fatal("无缓存槽时不应取图")
	}
	if _, ok := aboutIconOp(&c, 72, brand); !ok {
		t.Fatal("内嵌图标应可解码")
	}
	if err := func() error {
		first, _ := aboutIconOp(&c, 72, brand)
		second, _ := aboutIconOp(&c, 72, brand)
		if first != second {
			return errors.New("同色同尺寸应命中缓存（每帧新建 ImageOp 会让纹理键每帧变化）")
		}
		third, _ := aboutIconOp(&c, 48, brand)
		if third == first {
			return errors.New("换尺寸应重建")
		}
		other, _ := aboutIconOp(&c, 48, amberLightPalette().brandColor)
		if other == third {
			return errors.New("换品牌色应重建（不能沿用上一套预设的图）")
		}
		return nil
	}(); err != nil {
		t.Fatal(err)
	}
	if c.px != 48 || c.brand != amberLightPalette().brandColor {
		t.Fatalf("缓存档 = (%d, %v)，want 最近一档 (48, amber)", c.px, c.brand)
	}
}

// TestAboutPageHasNoEditors 关于页没有编辑档：开窗焦点不落到本页。
func TestAboutPageHasNoEditors(t *testing.T) {
	t.Parallel()
	_, f := aboutPageUI(t, "v0.1.0")
	if ed := (aboutPage{}).FirstEditor(f); ed != nil {
		t.Fatal("关于页不应有编辑档（开窗不抢焦点）")
	}
}

// fakeUpdate 版本检查与一键更新的测试替身：按设定返回结果，并记下调用次数与 force。
type fakeUpdate struct {
	st    UpdateState
	err   error
	calls int
	force bool

	inst      InstallState
	instErr   error
	instCalls int
	auto      bool
	autoErr   error
	blocked   string
}

func (f *fakeUpdate) Check(_ context.Context, force bool) (UpdateState, error) {
	f.calls++
	f.force = force
	return f.st, f.err
}

func (f *fakeUpdate) Install(context.Context) (InstallState, error) {
	f.instCalls++
	return f.inst, f.instErr
}

func (f *fakeUpdate) Auto() bool { return f.auto }

func (f *fakeUpdate) SetAuto(on bool) error {
	if f.autoErr != nil {
		return f.autoErr
	}
	f.auto = on
	return nil
}

func (f *fakeUpdate) Blocked() string { return f.blocked }

// aboutUpdateUI 装一个带版本检查数据面的关于页表单。
func aboutUpdateUI(t *testing.T, mgr UpdateManager, plugins []string) (*UI, *settingsForm) {
	t.Helper()
	u := newHeadless(t, Options{Version: "v1.6.0", Update: mgr, BuildPlugins: plugins})
	f := newSettingsForm(u)
	f.page = pageAbout
	return u, f
}

// waitUpdate 等后台那趟回来（回投留在通道里，交给 drain 认领）。
func waitUpdate(t *testing.T, f *settingsForm) {
	t.Helper()
	select {
	case out := <-f.upd.res:
		f.upd.res <- out
	case <-time.After(2 * time.Second):
		t.Fatal("版本检查没回来")
	}
}

// TestAboutUpdateEnterUsesCache 进入本页只会顺手看一眼（force=false）；点按钮才强制联网。
func TestAboutUpdateEnterUsesCache(t *testing.T) {
	t.Parallel()
	restoreLight(t)
	mgr := &fakeUpdate{st: UpdateState{Current: "v1.6.0", Latest: "v1.6.0"}}
	u, f := aboutUpdateUI(t, mgr, nil)

	(aboutPage{}).OnEnter(u, f)
	waitUpdate(t, f)
	if mgr.calls != 1 || mgr.force {
		t.Fatalf("进页检查 = (%d 次, force=%v)，want 一次且不强制", mgr.calls, mgr.force)
	}
	// 已有结果时再进页不重复查（窗口在本页反复重绘不该反复联网）。
	f.drainUpdateResult()
	f.upd.have = true
	(aboutPage{}).OnEnter(u, f)
	if mgr.calls != 1 {
		t.Fatalf("已有结果仍发起了检查（%d 次）", mgr.calls)
	}

	var ops op.Ops
	aboutFrame(new(input.Router), u, f, &ops) // 首帧建立按钮
	f.upd.check.Click()
	ops = op.Ops{}
	aboutFrame(new(input.Router), u, f, &ops)
	waitUpdate(t, f)
	if mgr.calls != 2 || !mgr.force {
		t.Fatalf("点按钮 = (%d 次, force=%v)，want 强制再查一次", mgr.calls, mgr.force)
	}
}

// TestAboutUpdateStatusText 四种结果各自成句：有新版本 / 已是最新 / 开发构建 / 失败。
func TestAboutUpdateStatusText(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		out   updateOutcome
		want  string
		isErr bool
	}{
		{"有新版本", updateOutcome{st: UpdateState{Current: "v1.6.0", Latest: "v1.7.0", Available: true}},
			i18n.Tf("ui.page.about.check_new", "version", "v1.7.0"), false},
		{"已是最新", updateOutcome{st: UpdateState{Current: "v1.6.0", Latest: "v1.6.0"}},
			i18n.Tf("ui.page.about.check_latest", "version", "v1.6.0"), false},
		{"开发构建", updateOutcome{st: UpdateState{Current: "dev", Dev: true}},
			i18n.T("ui.page.about.check_dev"), false},
		{"失败", updateOutcome{err: errors.New("network down")},
			i18n.Tf("ui.page.about.check_failed", "err", "network down"), true},
	}
	for _, c := range cases {
		_, f := aboutUpdateUI(t, &fakeUpdate{}, nil)
		f.upd.res = make(chan updateOutcome, 1)
		f.upd.res <- c.out
		f.drainUpdateResult()
		if f.upd.status != c.want || f.upd.err != c.isErr {
			t.Errorf("%s：状态 = (%q, err=%v)，want (%q, err=%v)", c.name, f.upd.status, f.upd.err, c.want, c.isErr)
		}
		if f.upd.busy {
			t.Errorf("%s：结果回来之后不该还在忙", c.name)
		}
	}
}

// TestAboutPluginsRow 只有带内嵌插件的构建才多出警告行（无插件时这行不占位置）。
func TestAboutPluginsRow(t *testing.T) {
	t.Parallel()
	restoreLight(t)
	_, f := aboutUpdateUI(t, nil, nil)
	for _, r := range f.pageRows(pageAbout) {
		if r.kind == rowAboutPlugins {
			t.Fatal("没有内嵌插件时不应出现警告行")
		}
	}

	_, f = aboutUpdateUI(t, nil, []string{"sample", "other"})
	found := false
	for _, r := range f.pageRows(pageAbout) {
		if r.kind == rowAboutPlugins {
			found = true
		}
	}
	if !found {
		t.Fatal("带内嵌插件时应出现警告行")
	}
}

// TestAboutInstallRows 一键更新两行：挡住时换成一行原因，可用时给出开关与按钮。
func TestAboutInstallRows(t *testing.T) {
	t.Parallel()
	restoreLight(t)
	kinds := func(f *settingsForm) []rowKind {
		var out []rowKind
		for _, r := range f.pageRows(pageAbout) {
			out = append(out, r.kind)
		}
		return out
	}

	_, f := aboutUpdateUI(t, &fakeUpdate{}, nil)
	if got := kinds(f); !containsKind(got, rowAboutAuto) || !containsKind(got, rowAboutInstall) {
		t.Fatalf("可用时应出现开关与安装行：%v", got)
	} else if containsKind(got, rowAboutBlocked) {
		t.Fatalf("可用时不该出现原因行：%v", got)
	}

	blocked := i18n.T("ui.page.about.blocked_plugins")
	_, f = aboutUpdateUI(t, &fakeUpdate{blocked: blocked}, []string{"sample"})
	got := kinds(f)
	if !containsKind(got, rowAboutBlocked) {
		t.Fatalf("被挡住时应出现原因行：%v", got)
	}
	if containsKind(got, rowAboutAuto) || containsKind(got, rowAboutInstall) {
		t.Fatalf("被挡住时不该给出开关与按钮：%v", got)
	}
	if rowInCard(rowAboutBlocked) {
		t.Fatal("原因行不落卡（是一句说明，不是字段）")
	}

	// 未接数据面：既没有开关也没有原因行。
	_, f = aboutUpdateUI(t, nil, nil)
	got = kinds(f)
	if containsKind(got, rowAboutAuto) || containsKind(got, rowAboutBlocked) {
		t.Fatalf("未接线时不该有一键更新相关行：%v", got)
	}
}

// containsKind 行计划里有没有这一种行。
func containsKind(kinds []rowKind, k rowKind) bool {
	for _, got := range kinds {
		if got == k {
			return true
		}
	}
	return false
}

// TestAboutInstallFlow 勾选写回、按钮只在勾选后触发、结果两种文案（装好 / 已是最新）。
func TestAboutInstallFlow(t *testing.T) {
	t.Parallel()
	restoreLight(t)
	mgr := &fakeUpdate{inst: InstallState{Version: "v1.7.0", Staged: true}}
	u, f := aboutUpdateUI(t, mgr, nil)
	var ops op.Ops
	aboutFrame(new(input.Router), u, f, &ops) // 首帧建立按钮

	f.upd.installBtn.Click()
	ops = op.Ops{}
	aboutFrame(new(input.Router), u, f, &ops)
	if mgr.instCalls != 0 {
		t.Fatalf("没勾选就发起了安装（%d 次）", mgr.instCalls)
	}

	f.upd.auto.Value = true // 勾选（真实界面由复选框写回，这里直接置位）
	ops = op.Ops{}
	aboutFrame(new(input.Router), u, f, &ops) // 帧内写回 SetAuto
	if !mgr.auto {
		t.Fatal("勾选应写回 SetAuto")
	}
	f.upd.installBtn.Click()
	ops = op.Ops{}
	aboutFrame(new(input.Router), u, f, &ops)
	waitUpdate(t, f)
	f.drainUpdateResult()
	if mgr.instCalls != 1 {
		t.Fatalf("安装调用 = %d 次，want 1", mgr.instCalls)
	}
	if want := i18n.Tf("ui.page.about.installed", "version", "v1.7.0"); f.upd.instStatus != want || f.upd.instErr {
		t.Fatalf("装好反馈 = (%q, err=%v)，want %q", f.upd.instStatus, f.upd.instErr, want)
	}

	// 没有更新的版本：零值结果 = 一句话，不是失败。
	f.upd.res <- updateOutcome{gen: f.upd.gen, install: true}
	f.drainUpdateResult()
	if f.upd.instErr || f.upd.instStatus != i18n.T("ui.page.about.no_newer") {
		t.Fatalf("已是最新反馈 = (%q, err=%v)", f.upd.instStatus, f.upd.instErr)
	}

	// 失败：红字带原因。
	f.upd.res <- updateOutcome{gen: f.upd.gen, install: true, err: errors.New("checksum mismatch")}
	f.drainUpdateResult()
	if !f.upd.instErr || !strings.Contains(f.upd.instStatus, "checksum mismatch") {
		t.Fatalf("失败反馈 = (%q, err=%v)", f.upd.instStatus, f.upd.instErr)
	}
}

// TestAboutAutoInitialValue 开关初值取配置，不默认打开。
func TestAboutAutoInitialValue(t *testing.T) {
	t.Parallel()
	_, f := aboutUpdateUI(t, &fakeUpdate{auto: true}, nil)
	if !f.upd.auto.Value {
		t.Fatal("配置开了开关，界面初值应为勾选")
	}
	_, f = aboutUpdateUI(t, &fakeUpdate{}, nil)
	if f.upd.auto.Value {
		t.Fatal("默认应不勾选")
	}
}

// TestAboutUpdateUnwired 未接数据面：说明句改成「本构建没有接版本检查」，不出现检查按钮。
func TestAboutUpdateUnwired(t *testing.T) {
	t.Parallel()
	_, f := aboutUpdateUI(t, nil, nil)
	if got := aboutUpdateHint(f); got != i18n.T("ui.page.about.update_unwired") {
		t.Fatalf("未接线说明 = %q", got)
	}
	_, f = aboutUpdateUI(t, &fakeUpdate{}, nil)
	if got := aboutUpdateHint(f); got != i18n.T("ui.page.about.update_hint") {
		t.Fatalf("接线后说明 = %q", got)
	}
}
