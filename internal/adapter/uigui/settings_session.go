package uigui

// settings_session.go 本会话设置（CFGSC）的跨层类型与表单状态。
//
// 三层配置里中间那层是**会话**：模型与推理参数、上下文与压缩阈值、放行与确认策略、
// 能力开关。这一页改的就是它——立即生效、只影响本会话、不重启、不写 config。
//
// 与其余各页的根本差别是**数据面是活的**：别的页开窗取一次快照、改完点「保存并应用」
// 写回 config、重启生效；这里每帧现取，点一下当场生效。所以这一页没有「保存」概念，
// 底栏那颗按钮与它无关（它只提交别的页的表单）。
//
// 并发（与 MODE-4 同规则）：读走装配根的原子快照，写走 SetSessionSettingsHot，
// 落盘由会话 goroutine 在轮末与退出时完成——界面 goroutine 不碰会话文件。

import (
	"gioui.org/widget"

	"github.com/Tonyjh07/Aquarius/internal/i18n"
)

// SessionSettingsView 本会话设置页的快照：「控制值」给控件摆位，Hint 是已经取好词的
// 来源说明。
//
// 为什么不把生效值也搬上来、让界面自己拼那句话：来源说明要把「本会话的值」与「默认的
// 值」拼在一起说（「本会话」/「跟随默认 · 现为 strict」），措辞随语言变，还要处理
// 「设了但被上限压下来」这第三种情形——那是内核规则，界面只负责画出来。
type SessionSettingsView struct {
	// Wired 有活会话。false = 页面只画一行说明（启动早期、或没接线）。
	Wired bool

	// 控制值："" = 跟随默认。Think / Unattended 三态："on" / "off"。
	Model      string
	Think      string
	Effort     string
	Permission string
	Unattended string
	// MaxCtx / Threshold 同样是**文本**：直接回填编辑器。做成文本而不是数值，是因为
	// 「跟随默认」必须能与「设成 0」分开表达，而这两个框本来就只收用户敲的字。
	MaxCtx    string
	Threshold string

	ModelHint  string
	ThinkHint  string
	EffortHint string
	PermHint   string
	UnattHint  string
	MaxCtxHint string
	ThreshHint string
	// Ceiling 部署上限的一句话说明（空 = 不设上限，该行不出现）。
	Ceiling string
}

// SessionSettingsPatch 一次会话级改动：nil 字段 = 不动这一项。
//
// 指针是必需的：这些字段的零值本身就是合法语义（「跟随默认」与「改成 0」不是一回事），
// 值类型分不出「没提交」与「提交了零值」。数值两项用文本承载（空 = 跟随默认），解析与
// 范围校验在装配根与内核——界面只把用户敲的字交上去。
type SessionSettingsPatch struct {
	Model      *string
	Think      *string // "on" / "off" / ""（跟随默认）
	Effort     *string
	Permission *string
	Unattended *string
	MaxCtx     *string
	Threshold  *string
}

// SessionSettingsAdmin 本会话设置的读写面（装配根实现）。
//
// View 没有 error：读不到会话（启动早期）与「没有会话」是同一件事——页面画一行说明
// 即可，不必把「还没起来」当成错误弹给用户。
type SessionSettingsAdmin interface {
	View() SessionSettingsView
	// Patch 提交一次改动；返回错（词表外、数值非法、落盘失败）= 界面原样退回并红字说明。
	Patch(p SessionSettingsPatch) error
}

// sessionValues 本页四组分段的键值（config 与内核词表里的原文，不随语言变）。
// 首项恒为 ""，即「跟随默认」——本页所有字段都用「留空 = 跟随」这一条规则，不再另设
// 「重置」按钮：一个按钮能表达的事，不该让用户记两条规则。
var (
	sessThinkValues  = []string{"", "on", "off"}
	sessEffortValues = []string{"", "minimal", "low", "medium", "high"}
	sessUnattValues  = []string{"", "on", "off"}
	// sessPermValues 权限四档之前留一格「跟随默认」：sessPermLevels 的展示名与
	// permLevels 共用后四项的写法（规范值本身就是展示名）。
	sessPermValues = []string{"", "read-only", "strict", "permissive", "full-access"}
)

// sessPick 键值表里某个值的位置（不在表内 = 首项，即「跟随默认」）。
func sessPick(values []string, v string) int {
	for i, s := range values {
		if s == v {
			return i
		}
	}
	return 0
}

// sessValue 分段下标 → 键值（越界 = 首项）。
func sessValue(values []string, i int) string {
	if i < 0 || i >= len(values) {
		return values[0]
	}
	return values[i]
}

// sessionState 本页的表单状态（挂 settingsForm，构造见 initSession）。
type sessionState struct {
	admin SessionSettingsAdmin
	view  SessionSettingsView

	// 三个编辑档：模型名（可手填）、上下文上限、压缩阈值。都是「敲完点旁边那颗按钮」
	// 才提交——文本框每次按键都提交会把半截数字当成设置。
	model   widget.Editor
	budget  widget.Editor
	compact widget.Editor

	// 四组分段（点一下当场生效，没有模态）。
	think  segmented
	effort segmented
	perm   segmented
	unatt  segmented

	applyModel   widget.Clickable
	applyBudget  widget.Clickable
	applyCompact widget.Clickable

	status string // 最近一次改动 / 拒绝的反馈（本 goroutine 独占）
	err    bool   // 反馈为错误态（红字）
	// sig 上一次回填编辑档时的那三个值。帧首只在**底层值真变了**时才回填，否则每帧
	// SetText 会把正在敲的字冲掉（用户打一个字，下一帧就被快照覆盖回去）。
	sig string
}

// wireSession 开窗接线：取一次数据面并回填控件（进入本页时帧首同款再取）。
//
// 会话晚于本窗构造时 View 会报「未接线」，页面因此只画一行说明——不是错误。
func (f *settingsForm) wireSession(admin SessionSettingsAdmin) {
	f.sess.init(admin)
	f.syncSessionSnapshot()
}

// initSession 把三个编辑档设成单行（Enter 无提交语义，提交走按钮）。
func (s *sessionState) init(admin SessionSettingsAdmin) {
	s.admin = admin
	for _, ed := range []*widget.Editor{&s.model, &s.budget, &s.compact} {
		ed.SingleLine = true
	}
}

// syncSessionSnapshot 现取一次数据面并回填控件。帧首与每次提交后各调一次。
//
// 编辑器**总是**按快照回填（含提交失败的情形）：被拒的输入退回上一个已生效的值，配上
// 红字说明，读起来是「这次没改成」，而不是把一段非法文本留在框里让人猜。
func (f *settingsForm) syncSessionSnapshot() {
	s := &f.sess
	if s.admin == nil {
		s.view = SessionSettingsView{}
		return
	}
	s.view = s.admin.View()
	s.fillEditors()
}

// refreshSessionSnapshot 帧首的轻量刷新：说明与分段每帧跟手，编辑档只在底层值变了时
// 回填（见 sessionState.sig）。
func (f *settingsForm) refreshSessionSnapshot() {
	s := &f.sess
	if s.admin == nil {
		return
	}
	s.view = s.admin.View()
	if s.sig != s.editorsSig() {
		s.fillEditors()
	}
}

// fillEditors 把三个编辑档对齐到快照，并记下这次的签名。
func (s *sessionState) fillEditors() {
	s.model.SetText(s.view.Model)
	s.budget.SetText(s.view.MaxCtx)
	s.compact.SetText(s.view.Threshold)
	s.sig = s.editorsSig()
}

// editorsSig 三个编辑档对应值的签名（分隔符用 NUL：模型名里不会出现）。
func (s *sessionState) editorsSig() string {
	return s.view.Model + "\x00" + s.view.MaxCtx + "\x00" + s.view.Threshold
}

// submitSession 提交一次改动：成功绿字、失败红字，两种情况都立刻回读数据面
// （生效值可能与提交值不同：上限会压档、预算只能收紧）。
func (f *settingsForm) submitSession(p SessionSettingsPatch) {
	s := &f.sess
	if s.admin == nil {
		return
	}
	if err := s.admin.Patch(p); err != nil {
		s.status, s.err = err.Error(), true
	} else {
		s.status, s.err = i18n.T("ui.page.session.applied"), false
	}
	f.syncSessionSnapshot()
}

// strPtr 取字符串指针（提交构造用；调用方语义见 SessionSettingsPatch）。
func strPtr(v string) *string { return &v }
