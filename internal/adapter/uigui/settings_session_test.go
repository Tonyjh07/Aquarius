package uigui

// 本会话页（CFGSC）测试：页契约（未接线只留说明、接线后七项齐全）、分段与编辑档的提交
// 内容、失败反馈，以及「帧首刷新不冲掉正在敲的字」这条最容易被写崩的规则。

import (
	"errors"
	"image"
	"testing"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

// fakeSessionAdmin 本会话设置的假数据面：记下每次提交，回放预设的数据面与错误。
type fakeSessionAdmin struct {
	view    SessionSettingsView
	patches []SessionSettingsPatch
	err     error
}

func (a *fakeSessionAdmin) View() SessionSettingsView { return a.view }

func (a *fakeSessionAdmin) Patch(p SessionSettingsPatch) error {
	a.patches = append(a.patches, p)
	return a.err
}

// wiredSessionView 一份「七项全在」的数据面（接线后页面的常规形态）。
func wiredSessionView() SessionSettingsView {
	return SessionSettingsView{
		Wired: true, Model: "a/m1", ModelHint: "本会话",
		Think: "on", ThinkHint: "本会话",
		Effort: "high", EffortHint: "本会话",
		Permission: "strict", PermHint: "本会话",
		Unattended: "off", UnattHint: "跟随默认 · 现为 off",
		MaxCtx: "8000", MaxCtxHint: "本会话",
		Threshold: "0.7", ThreshHint: "本会话",
		Ceiling: "部署上限：strict",
	}
}

// newSessionForm 造一个只接本会话数据面的设置窗表单。
func newSessionForm(t *testing.T, admin SessionSettingsAdmin) (*settingsForm, *UI) {
	t.Helper()
	u := newHeadless(t, Options{Session: admin})
	return newSettingsForm(u), u
}

// renderSessionPage 把本会话页画一遍（分段控件的可点区域在 layout 时才建出来）。
func renderSessionPage(t *testing.T, f *settingsForm) layout.Context {
	t.Helper()
	th := testTheme()
	var ops op.Ops
	gtx := layout.Context{
		Ops:         &ops,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Constraints{Max: image.Pt(540, 400)},
	}
	rows := f.pageRows(pageSession)
	for i := range rows {
		if _, ok := frameworkRow(gtx, th, rows[i]); ok {
			continue
		}
		settingsPages[pageSession].Body(gtx, th, f, rows, i)
	}
	return gtx
}

// TestSessionPageRowsContract 未接线 / 还没会话 = 只留一行说明；接线后七项齐全，
// 上限说明与反馈行按需出现。
func TestSessionPageRowsContract(t *testing.T) {
	t.Parallel()

	f, _ := newSessionForm(t, nil)
	if rows := f.pageRows(pageSession); len(rows) != 2 { // 标题 + 说明
		t.Fatalf("未接线时行数 = %d, want 2（标题 + 说明）", len(rows))
	}

	admin := &fakeSessionAdmin{view: wiredSessionView()}
	f, _ = newSessionForm(t, admin)
	got := map[rowKind]bool{}
	for _, r := range f.pageRows(pageSession) {
		got[r.kind] = true
	}
	for _, k := range []rowKind{
		rowSessNote, rowSessModel, rowSessThink, rowSessEffort,
		rowSessPerm, rowSessUnatt, rowSessCeiling, rowSessBudget, rowSessCompact,
	} {
		if !got[k] {
			t.Errorf("接线后缺行 %v", k)
		}
	}
	if got[rowSessStatus] {
		t.Error("没有反馈时不该出现 rowSessStatus")
	}
	f.sess.status = "已在本会话生效"
	if !hasRowKind(f.pageRows(pageSession), rowSessStatus) {
		t.Error("有反馈时应有 rowSessStatus")
	}
	// 不设上限就不该有那一行（空文案的分区说明只会让人猜）。
	admin.view.Ceiling = ""
	f.refreshSessionSnapshot()
	if hasRowKind(f.pageRows(pageSession), rowSessCeiling) {
		t.Error("不设上限时应没有 rowSessCeiling")
	}
}

// TestSessionPageFieldsAreSearchable 本会话页的七项要能被左栏搜索到（D384）。索引靠
// f.fieldRow 接走标签，用包级 fieldRow 的页面会静默从搜索里消失——这条把它钉住。
func TestSessionPageFieldsAreSearchable(t *testing.T) {
	t.Parallel()
	admin := &fakeSessionAdmin{view: wiredSessionView()}
	f, _ := newSessionForm(t, admin)
	f.search.buildIndex(searchGtx(), testTheme(), f)
	if h := findHit(f.search.all, pageSession, rowSessBudget); h == nil {
		t.Fatal("「本会话」页的上下文上限行没进搜索索引")
	} else if want := i18n.T("ui.page.session.budget_label"); h.label != want {
		t.Fatalf("索引标签 = %q, want %q", h.label, want)
	}
}

// TestSessionPageSegmentsSubmit 四组分段各自提交自己那一个字段（其余字段不动）。
func TestSessionPageSegmentsSubmit(t *testing.T) {
	t.Parallel()
	admin := &fakeSessionAdmin{view: wiredSessionView()}
	f, u := newSessionForm(t, admin)
	gtx := renderSessionPage(t, f)

	// 权限选到 full-access（下标 5 = 表尾）。
	f.sess.perm.btns[5].Click()
	sessionPage{}.Events(gtx, u, f)
	if n := len(admin.patches); n != 1 {
		t.Fatalf("提交次数 = %d, want 1", n)
	}
	if p := admin.patches[0]; p.Permission == nil || *p.Permission != "full-access" {
		t.Fatalf("权限提交 = %v, want full-access", p.Permission)
	}
	// 同一帧里别的字段不该被顺手带上去。
	p := admin.patches[0]
	if p.Model != nil || p.Think != nil || p.Effort != nil || p.Unattended != nil ||
		p.MaxCtx != nil || p.Threshold != nil {
		t.Error("一次分段点击只该提交它自己那一项")
	}

	// 思考选「关」（下标 2）、无人值守选「跟随默认」（下标 0）。
	f.sess.think.btns[2].Click()
	sessionPage{}.Events(gtx, u, f)
	if p := admin.patches[1]; p.Think == nil || *p.Think != "off" {
		t.Fatalf("思考提交 = %v, want off", p.Think)
	}
	f.sess.unatt.btns[0].Click()
	sessionPage{}.Events(gtx, u, f)
	if p := admin.patches[2]; p.Unattended == nil || *p.Unattended != "" {
		t.Fatalf("无人值守提交 = %v, want 空（跟随默认）", p.Unattended)
	}
	// 推理档位选 high（下标 4）。
	f.sess.effort.btns[4].Click()
	sessionPage{}.Events(gtx, u, f)
	if p := admin.patches[3]; p.Effort == nil || *p.Effort != "high" {
		t.Fatalf("档位提交 = %v, want high", p.Effort)
	}
}

// TestSessionPagePermUnattendedComboGuard 本会话页同样做组合防呆：生效态无人值守时选
// always-ask（以及生效档位是 always-ask 时选无人值守开）先弹组合确认卡，确认才提交。
func TestSessionPagePermUnattendedComboGuard(t *testing.T) {
	t.Parallel()
	view := wiredSessionView()
	view.EffectivePermission = "strict"
	view.EffectiveUnattended = true
	admin := &fakeSessionAdmin{view: view}
	f, u := newSessionForm(t, admin)
	gtx := renderSessionPage(t, f)

	// always-ask 下标 1：先弹卡，不直接提交。
	f.sess.perm.btns[1].Click()
	sessionPage{}.Events(gtx, u, f)
	if len(admin.patches) != 0 {
		t.Fatalf("弹卡前不应提交，got %d", len(admin.patches))
	}
	if !f.risk.open || f.risk.done == nil {
		t.Fatal("组合防呆未弹确认卡")
	}
	// 取消：保持原状。
	f.risk.close()
	if len(admin.patches) != 0 {
		t.Fatalf("取消后不应提交，got %d", len(admin.patches))
	}
	// 再来一次并确认：提交 always-ask。
	f.sess.perm.btns[1].Click()
	sessionPage{}.Events(gtx, u, f)
	done := f.risk.done
	f.risk.close()
	done(true)
	if len(admin.patches) != 1 {
		t.Fatalf("确认后提交次数 = %d, want 1", len(admin.patches))
	}
	if p := admin.patches[0]; p.Permission == nil || *p.Permission != "always-ask" {
		t.Fatalf("权限提交 = %v, want always-ask", p.Permission)
	}

	// 反向：生效档位 always-ask 时把无人值守选成开，同样先弹卡。
	view = wiredSessionView()
	view.EffectivePermission = "always-ask"
	view.EffectiveUnattended = false
	admin = &fakeSessionAdmin{view: view}
	f, u = newSessionForm(t, admin)
	gtx = renderSessionPage(t, f)
	f.sess.unatt.btns[1].Click() // 下标 1 = on
	sessionPage{}.Events(gtx, u, f)
	if len(admin.patches) != 0 || !f.risk.open {
		t.Fatalf("反向组合未弹卡：patches=%d open=%v", len(admin.patches), f.risk.open)
	}
	done = f.risk.done
	f.risk.close()
	done(true)
	if len(admin.patches) != 1 {
		t.Fatalf("反向确认后提交次数 = %d, want 1", len(admin.patches))
	}
	if p := admin.patches[0]; p.Unattended == nil || *p.Unattended != "on" {
		t.Fatalf("无人值守提交 = %v, want on", p.Unattended)
	}
}

// TestSessionPageEditorApply 两个数值档与模型档走「敲完点应用」；空框 = 跟随默认。
func TestSessionPageEditorApply(t *testing.T) {
	t.Parallel()
	admin := &fakeSessionAdmin{view: wiredSessionView()}
	f, u := newSessionForm(t, admin)
	gtx := renderSessionPage(t, f)

	f.sess.budget.SetText(" 12000 ")
	f.sess.applyBudget.Click()
	sessionPage{}.Events(gtx, u, f)
	if p := admin.patches[0]; p.MaxCtx == nil || *p.MaxCtx != "12000" {
		t.Fatalf("预算提交 = %v, want 12000（应去掉首尾空白）", p.MaxCtx)
	}

	f.sess.compact.SetText("")
	f.sess.applyCompact.Click()
	sessionPage{}.Events(gtx, u, f)
	if p := admin.patches[1]; p.Threshold == nil || *p.Threshold != "" {
		t.Fatalf("阈值提交 = %v, want 空（跟随默认）", p.Threshold)
	}

	f.sess.model.SetText("b/m2")
	f.sess.applyModel.Click()
	sessionPage{}.Events(gtx, u, f)
	if p := admin.patches[2]; p.Model == nil || *p.Model != "b/m2" {
		t.Fatalf("模型提交 = %v, want b/m2", p.Model)
	}
	if f.sess.err {
		t.Error("成功提交不该是错误态")
	}
}

// TestSessionPageSubmitErrorShowsRed 被内核拒绝时红字说明，并把编辑框退回已生效值
// ——非法文本留在框里，用户只会以为「保存被吞了」。
func TestSessionPageSubmitErrorShowsRed(t *testing.T) {
	t.Parallel()
	admin := &fakeSessionAdmin{view: wiredSessionView(), err: errors.New("不是有效的 token 数")}
	f, u := newSessionForm(t, admin)
	gtx := renderSessionPage(t, f)

	f.sess.budget.SetText("abc")
	f.sess.applyBudget.Click()
	sessionPage{}.Events(gtx, u, f)
	if !f.sess.err || f.sess.status == "" {
		t.Fatalf("被拒后应为错误态并带说明：err=%v status=%q", f.sess.err, f.sess.status)
	}
	if got := f.sess.budget.Text(); got != "8000" {
		t.Errorf("编辑框 = %q, want 退回数据面的 8000", got)
	}
}

// TestSessionPageFramesKeepTypedText 帧首刷新不能冲掉正在敲的字：底层值没变时三个编辑档
// 一个字都不动，变了才回填（切换会话、别处 /model 改了模型都走这条路）。
func TestSessionPageFramesKeepTypedText(t *testing.T) {
	t.Parallel()
	admin := &fakeSessionAdmin{view: wiredSessionView()}
	f, _ := newSessionForm(t, admin)

	f.sess.model.SetText("typed-by-user")
	f.sess.budget.SetText("123")
	for i := 0; i < 3; i++ {
		f.refreshSessionSnapshot()
	}
	if got := f.sess.model.Text(); got != "typed-by-user" {
		t.Fatalf("模型框 = %q, 被帧首刷新冲掉了", got)
	}
	if got := f.sess.budget.Text(); got != "123" {
		t.Fatalf("预算框 = %q, 被帧首刷新冲掉了", got)
	}

	// 底层值变了（切了会话 / 别处改过）→ 回填。
	admin.view.Model = "c/m3"
	f.refreshSessionSnapshot()
	if got := f.sess.model.Text(); got != "c/m3" {
		t.Fatalf("底层值变了之后模型框 = %q, want c/m3", got)
	}
	if got := f.sess.budget.Text(); got != "8000" {
		t.Fatalf("预算框 = %q, want 8000", got)
	}
}
