package uigui

// settings_task_editor.go 任务编辑器（自动化页）的状态与动作：打开、草稿回填/采集、
// 表单⇄源码切换、保存（校验后原子写盘并重新加载）、删除、未保存保护。
//
// 表单模式读写结构化 TaskDraft（渲染与解析由任务服务负责，界面不拼 YAML）；源码模式
// 直接编辑 .aqt 原文。两种模式只有当前模式持有编辑态：切到源码时从表单生成文本，切回
// 表单时重新解析（解析失败就留在源码并报错）。

import (
	"errors"
	"strconv"
	"strings"

	"gioui.org/layout"
	"gioui.org/widget"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

const (
	edModeForm = iota
	edModeSource
)

// 分段控件取值词表（与任务文件字段同值）。
var (
	edActionValues  = []string{"prompt", "script", "notify"}
	edKindValues    = []string{"schedule", "cron", "signal"}
	edPresetValues  = []string{"every", "hourly", "daily", "weekly", "monthly", "once"}
	edWeekValues    = []string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"}
	edSessionValues = []string{"fresh", "reuse"}
	edPermValues    = []string{"read-only", "strict", "permissive", "full-access"}
	edOverlapValues = []string{"skip", "queue"}
	edMissedValues  = []string{"skip", "once"}
	edNotifyValues  = []string{"findings", "always", "failure", "never"}
)

// taskTriggerForm 单条触发器的表单控件。指针保存在切片里，增删不复制已用过的控件。
type taskTriggerForm struct {
	kindSeg   segmented // 0 schedule / 1 cron / 2 signal
	presetSeg segmented // every / hourly / daily / weekly / monthly / once
	weekSeg   segmented // mon..sun
	kind      int
	preset    int
	week      int
	every     widget.Editor
	hourlyMin widget.Editor
	at        widget.Editor
	monthDay  widget.Editor
	date      widget.Editor
	clock     widget.Editor
	cron      widget.Editor
	topic     widget.Editor
	prefix    widget.Editor
	jitter    widget.Editor
	del       widget.Clickable
}

// taskEditorState 任务编辑器浮层状态（本窗 goroutine 独占）。
type taskEditorState struct {
	open       bool
	mode       int
	isNew      bool
	baseline   string // 打开/保存时的内容指纹：与当前内容不同即「有未保存修改」
	errText    string
	err        bool
	discardAsk bool
	deleteAsk  bool
	extensions string // 原文件 extensions 段原文（表单保存原样附回）
	focus      bool
	id         string
	action     string
	sessMode   string
	perm       string
	overlap    string
	missed     string
	notifyWhen string
	modeSeg    segmented
	closeBtn   widget.Clickable
	cancelBtn  widget.Clickable
	saveBtn    widget.Clickable
	discardBtn widget.Clickable
	keepBtn    widget.Clickable
	delBtn     widget.Clickable
	delOKBtn   widget.Clickable
	delCancel  widget.Clickable
	addBtn     widget.Clickable
	idEd       widget.Editor
	name       widget.Editor
	desc       widget.Editor
	enabled    widget.Bool
	tz         widget.Editor
	window     widget.Editor
	triggers   []*taskTriggerForm
	actionSeg  segmented
	script     widget.Editor
	gate       widget.Editor
	body       widget.Editor
	sessSeg    segmented
	sessTitle  widget.Editor
	permSeg    segmented
	model      widget.Editor
	overlapSeg segmented
	missedSeg  segmented
	timeout    widget.Editor
	maxHour    widget.Editor
	maxDay     widget.Editor
	budgetRun  widget.Editor
	budgetDay  widget.Editor
	maxFail    widget.Editor
	until      widget.Editor
	notifySeg  segmented
	quiet      widget.Editor
	source     widget.Editor
	list       widget.List
	tag        struct{}
}

// initTaskEditorState 一次性控件骨架（在 newSettingsFormState 里调用）。
func (e *taskEditorState) init() {
	e.list.Axis = layout.Vertical
	for _, ed := range []*widget.Editor{
		&e.idEd, &e.name, &e.desc, &e.tz, &e.window,
		&e.script, &e.gate, &e.sessTitle, &e.model,
		&e.timeout, &e.maxHour, &e.maxDay, &e.budgetRun, &e.budgetDay, &e.maxFail, &e.until, &e.quiet,
	} {
		ed.SingleLine = true
	}
}

// newTaskTriggerForm 按草稿条目构建一条触发器表单。
func newTaskTriggerForm(td TaskTriggerDraft) *taskTriggerForm {
	t := &taskTriggerForm{}
	switch td.Kind {
	case "cron":
		t.kind = 1
	case "signal":
		t.kind = 2
	default:
		t.kind = 0
	}
	for _, ed := range []*widget.Editor{&t.every, &t.hourlyMin, &t.at, &t.monthDay, &t.date, &t.clock, &t.cron, &t.topic, &t.prefix, &t.jitter} {
		ed.SingleLine = true
	}
	t.cron.SetText(td.Cron)
	t.topic.SetText(td.Signal)
	t.prefix.SetText(td.SourcePrefix)
	t.jitter.SetText(td.Jitter)
	parseScheduleInto(t, td.Schedule)
	if t.kind == 0 && strings.TrimSpace(td.Schedule) == "" {
		t.preset = 2
		t.at.SetText("09:00")
	}
	return t
}

// parseScheduleInto 把 schedule 原文拆回预设与各参数控件。
func parseScheduleInto(t *taskTriggerForm, raw string) {
	toks := strings.Fields(strings.TrimSpace(raw))
	if len(toks) == 0 {
		return
	}
	switch strings.ToLower(toks[0]) {
	case "every":
		t.preset = 0
		if len(toks) > 1 {
			t.every.SetText(toks[1])
		}
	case "hourly":
		t.preset = 1
		if len(toks) > 1 {
			t.hourlyMin.SetText(toks[1])
		}
	case "daily":
		t.preset = 2
		if len(toks) > 1 {
			t.at.SetText(toks[1])
		}
	case "weekly":
		t.preset = 3
		if len(toks) > 1 {
			t.week = idxOf(edWeekValues, strings.ToLower(toks[1]))
		}
		if len(toks) > 2 {
			t.at.SetText(toks[2])
		}
	case "monthly":
		t.preset = 4
		if len(toks) > 1 {
			t.monthDay.SetText(toks[1])
		}
		if len(toks) > 2 {
			t.at.SetText(toks[2])
		}
	case "once":
		t.preset = 5
		if len(toks) > 1 {
			t.date.SetText(toks[1])
		}
		if len(toks) > 2 {
			t.clock.SetText(toks[2])
		}
	}
}

// scheduleText 把预设与参数控件拼回 schedule 原文。
func (t *taskTriggerForm) scheduleText() string {
	switch t.preset {
	case 0:
		return "every " + strings.TrimSpace(t.every.Text())
	case 1:
		if m := strings.TrimSpace(t.hourlyMin.Text()); m != "" {
			return "hourly " + m
		}
		return "hourly"
	case 2:
		return "daily " + strings.TrimSpace(t.at.Text())
	case 3:
		return "weekly " + edWeekValues[t.week] + " " + strings.TrimSpace(t.at.Text())
	case 4:
		return "monthly " + strings.TrimSpace(t.monthDay.Text()) + " " + strings.TrimSpace(t.at.Text())
	default:
		return "once " + strings.TrimSpace(t.date.Text()) + " " + strings.TrimSpace(t.clock.Text())
	}
}

// collect 当前触发器表单 → 草稿条目。
func (t *taskTriggerForm) collect() TaskTriggerDraft {
	out := TaskTriggerDraft{Kind: edKindValues[t.kind]}
	switch out.Kind {
	case "cron":
		out.Cron = strings.TrimSpace(t.cron.Text())
		out.Jitter = strings.TrimSpace(t.jitter.Text())
	case "signal":
		out.Signal = strings.TrimSpace(t.topic.Text())
		out.SourcePrefix = strings.TrimSpace(t.prefix.Text())
	default:
		out.Schedule = t.scheduleText()
		out.Jitter = strings.TrimSpace(t.jitter.Text())
	}
	return out
}

// idxOf 在词表里取下标；未命中归 0（分段控件始终有选中项）。
func idxOf(vals []string, v string) int {
	for i, x := range vals {
		if x == v {
			return i
		}
	}
	return 0
}

// pickValue 取词表内值；空或词表外回落默认。
func pickValue(v, def string, allowed []string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return def
	}
	for _, x := range allowed {
		if x == v {
			return v
		}
	}
	return def
}

// normNL 统一换行（脏标记比较用）。
func normNL(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
}

// newTaskDraft 新建任务的初始草稿（默认停用，避免没写完就被调度）。
func newTaskDraft() TaskDraft {
	return TaskDraft{
		Name:         i18n.T("ui.page.auto.ed.default_name"),
		Enabled:      false,
		Triggers:     []TaskTriggerDraft{{Kind: "schedule", Schedule: "daily 09:00"}},
		Action:       "prompt",
		SessionMode:  "fresh",
		SessionTitle: "${task}",
		Perm:         "read-only",
		Overlap:      "skip",
		Missed:       "skip",
		NotifyWhen:   "findings",
		Timeout:      "10m",
	}
}

// fillDraft 草稿 → 表单控件。
func (e *taskEditorState) fillDraft(d TaskDraft) {
	e.name.SetText(d.Name)
	e.desc.SetText(d.Description)
	e.enabled.Value = d.Enabled
	e.tz.SetText(d.TZ)
	e.window.SetText(d.Window)
	e.triggers = e.triggers[:0]
	for _, td := range d.Triggers {
		e.triggers = append(e.triggers, newTaskTriggerForm(td))
	}
	e.action = pickValue(d.Action, "prompt", edActionValues)
	e.script.SetText(d.Script)
	e.gate.SetText(d.Gate)
	e.body.SetText(d.Body)
	e.sessMode = pickValue(d.SessionMode, "fresh", edSessionValues)
	e.sessTitle.SetText(d.SessionTitle)
	e.perm = pickValue(d.Perm, "read-only", edPermValues)
	e.model.SetText(d.Model)
	e.overlap = pickValue(d.Overlap, "skip", edOverlapValues)
	e.missed = pickValue(d.Missed, "skip", edMissedValues)
	e.timeout.SetText(d.Timeout)
	setEditorInt(&e.maxHour, d.MaxPerHour)
	setEditorInt(&e.maxDay, d.MaxPerDay)
	setEditorFloat(&e.budgetRun, d.BudgetPerRunUSD)
	setEditorFloat(&e.budgetDay, d.BudgetPerDayUSD)
	if d.MaxFailures != nil {
		e.maxFail.SetText(strconv.Itoa(*d.MaxFailures))
	} else {
		e.maxFail.SetText("")
	}
	e.until.SetText(d.Until)
	e.notifyWhen = pickValue(d.NotifyWhen, "findings", edNotifyValues)
	e.quiet.SetText(d.QuietHours)
	e.extensions = d.ExtensionsRaw
}

func setEditorInt(ed *widget.Editor, n int) {
	if n > 0 {
		ed.SetText(strconv.Itoa(n))
		return
	}
	ed.SetText("")
}

func setEditorFloat(ed *widget.Editor, v float64) {
	if v > 0 {
		ed.SetText(strconv.FormatFloat(v, 'f', -1, 64))
		return
	}
	ed.SetText("")
}

// collectDraft 表单控件 → 草稿（数值格本地先拦非法/负数，其余交给服务端解析校验）。
func (e *taskEditorState) collectDraft() (TaskDraft, error) {
	d := TaskDraft{
		Name:          strings.TrimSpace(e.name.Text()),
		Description:   strings.TrimSpace(e.desc.Text()),
		Enabled:       e.enabled.Value,
		TZ:            strings.TrimSpace(e.tz.Text()),
		Window:        strings.TrimSpace(e.window.Text()),
		Action:        e.action,
		Script:        strings.TrimSpace(e.script.Text()),
		Gate:          strings.TrimSpace(e.gate.Text()),
		Body:          e.body.Text(),
		SessionMode:   e.sessMode,
		SessionTitle:  strings.TrimSpace(e.sessTitle.Text()),
		Perm:          e.perm,
		Model:         strings.TrimSpace(e.model.Text()),
		Overlap:       e.overlap,
		Missed:        e.missed,
		Timeout:       strings.TrimSpace(e.timeout.Text()),
		Until:         strings.TrimSpace(e.until.Text()),
		NotifyWhen:    e.notifyWhen,
		QuietHours:    strings.TrimSpace(e.quiet.Text()),
		ExtensionsRaw: e.extensions,
	}
	if d.Action != "script" {
		d.Script = ""
	}
	if d.Action == "script" {
		d.Body = ""
	}
	for _, t := range e.triggers {
		d.Triggers = append(d.Triggers, t.collect())
	}
	var err error
	if d.MaxPerHour, err = edOptInt(e.maxHour.Text(), "ui.page.auto.ed.max_hour"); err != nil {
		return d, err
	}
	if d.MaxPerDay, err = edOptInt(e.maxDay.Text(), "ui.page.auto.ed.max_day"); err != nil {
		return d, err
	}
	if d.BudgetPerRunUSD, err = edOptFloat(e.budgetRun.Text(), "ui.page.auto.ed.budget_run"); err != nil {
		return d, err
	}
	if d.BudgetPerDayUSD, err = edOptFloat(e.budgetDay.Text(), "ui.page.auto.ed.budget_day"); err != nil {
		return d, err
	}
	if d.MaxFailures, err = edOptIntPtr(e.maxFail.Text(), "ui.page.auto.ed.max_failures"); err != nil {
		return d, err
	}
	return d, nil
}

// edNumberErr 数值格非法时的统一文案。
func edNumberErr(fieldKey string) error {
	return errors.New(i18n.Tf("ui.page.auto.ed.err_number", "field", i18n.T(fieldKey)))
}

// edOptInt 可选非负整数：空 = 0。
func edOptInt(raw, fieldKey string) (int, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return 0, edNumberErr(fieldKey)
	}
	return n, nil
}

// edOptIntPtr 可选非负整数指针：空 = nil（沿用缺省）。
func edOptIntPtr(raw, fieldKey string) (*int, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return nil, edNumberErr(fieldKey)
	}
	return &n, nil
}

// edOptFloat 可选非负小数：空 = 0。
func edOptFloat(raw, fieldKey string) (float64, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, nil
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || v < 0 {
		return 0, edNumberErr(fieldKey)
	}
	return v, nil
}

// nextTaskID 找一个未占用的新任务 ID（new-task / new-task-2…）。
func (f *settingsForm) nextTaskID() string {
	taken := map[string]bool{}
	for _, e := range f.tasksSnap.Entries {
		taken[e.ID] = true
	}
	if !taken["new-task"] {
		return "new-task"
	}
	for i := 2; i <= 99; i++ {
		id := "new-task-" + strconv.Itoa(i)
		if !taken[id] {
			return id
		}
	}
	return "new-task"
}

// openTaskEditorNew 打开新建任务的编辑器（空白草稿，默认未启用）。
func (f *settingsForm) openTaskEditorNew() {
	if f.tasksAdmin == nil {
		return
	}
	f.syncTaskSnapshot()
	id := f.nextTaskID()
	d := newTaskDraft()
	e := &f.taskEd
	e.open = true
	e.mode = edModeForm
	e.isNew = true
	e.id = id
	e.idEd.ReadOnly = false
	e.idEd.SetText(id)
	e.fillDraft(d)
	e.baseline = f.tasksAdmin.RenderDraft(d)
	e.source.SetText("")
	e.errText, e.err, e.discardAsk, e.deleteAsk = "", false, false, false
	e.focus = true
	e.list.Position = layout.Position{}
}

// openTaskEditor 打开已有任务的编辑器；无效文件或 forceSource=true 直接进源码模式。
func (f *settingsForm) openTaskEditor(id string, forceSource bool) {
	if f.tasksAdmin == nil {
		return
	}
	f.syncTaskSnapshot() // 模型候选与列表状态随开窗刷新
	view := f.tasksAdmin.Edit(id)
	if view.Error != "" && !view.Valid && !view.Exists {
		f.setTaskStatus(view.Error, true)
		return
	}
	e := &f.taskEd
	e.open = true
	e.isNew = !view.Exists
	e.id = id
	e.idEd.SetText(id)
	e.idEd.ReadOnly = !e.isNew
	e.errText, e.err, e.discardAsk, e.deleteAsk = "", false, false, false
	e.source.SetText(view.Text)
	if view.Valid {
		e.fillDraft(view.Draft)
	} else {
		e.triggers = nil
		e.extensions = ""
	}
	if forceSource || !view.Valid {
		e.mode = edModeSource
		e.baseline = normNL(view.Text)
		if view.Error != "" {
			e.errText, e.err = view.Error, true
		}
	} else {
		e.mode = edModeForm
		e.baseline = f.tasksAdmin.RenderDraft(view.Draft)
	}
	e.focus = true
	e.list.Position = layout.Position{}
}

// closeTaskEditor 收起编辑器并清理瞬态。
func (f *settingsForm) closeTaskEditor() {
	e := &f.taskEd
	e.open = false
	e.discardAsk, e.deleteAsk = false, false
	e.errText, e.err = "", false
}

// taskEditorDirty 当前内容与基线不同（数字格非法也算有未保存修改）。
func (f *settingsForm) taskEditorDirty() bool {
	e := &f.taskEd
	if f.tasksAdmin == nil {
		return false
	}
	if e.mode == edModeSource {
		return normNL(e.source.Text()) != normNL(e.baseline)
	}
	d, err := e.collectDraft()
	if err != nil {
		return true
	}
	return f.tasksAdmin.RenderDraft(d) != e.baseline
}

// taskEditorRequestClose 关闭请求：脏则先问放弃，否则直接关。
func (f *settingsForm) taskEditorRequestClose() {
	e := &f.taskEd
	if e.discardAsk || e.deleteAsk {
		e.discardAsk, e.deleteAsk = false, false
		return
	}
	if f.taskEditorDirty() {
		e.discardAsk = true
		return
	}
	f.closeTaskEditor()
}

// taskEditorSetMode 表单 ⇄ 源码切换：只有当前模式持有编辑态。
func (f *settingsForm) taskEditorSetMode(target int) {
	e := &f.taskEd
	if target == e.mode || f.tasksAdmin == nil {
		return
	}
	e.errText, e.err = "", false
	if target == edModeSource {
		d, err := e.collectDraft()
		if err != nil {
			e.errText, e.err = err.Error(), true
			return
		}
		e.source.SetText(f.tasksAdmin.RenderDraft(d))
		e.mode = edModeSource
		e.list.Position = layout.Position{}
		e.focus = true
		return
	}
	id := strings.TrimSpace(e.idEd.Text())
	view := f.tasksAdmin.ParseDraft(id, e.source.Text())
	if !view.Valid {
		e.errText, e.err = view.Error, true
		return
	}
	wasDirty := normNL(e.source.Text()) != normNL(e.baseline)
	e.fillDraft(view.Draft)
	if !wasDirty {
		e.baseline = f.tasksAdmin.RenderDraft(view.Draft)
	}
	e.mode = edModeForm
	e.list.Position = layout.Position{}
	e.focus = true
}

// taskEditorSave 校验并保存（表单走 SaveDraft，源码走 SaveText），成功后重新加载并收起。
func (f *settingsForm) taskEditorSave() {
	e := &f.taskEd
	if f.tasksAdmin == nil {
		return
	}
	id := strings.TrimSpace(e.idEd.Text())
	var err error
	if e.mode == edModeForm {
		var d TaskDraft
		if d, err = e.collectDraft(); err == nil {
			err = f.tasksAdmin.SaveDraft(id, d, e.isNew)
		}
	} else {
		err = f.tasksAdmin.SaveText(id, e.source.Text(), e.isNew)
	}
	if err != nil {
		e.errText, e.err = err.Error(), true
		return
	}
	f.syncTaskSnapshot()
	f.taskOpen = id
	f.closeTaskEditor()
	next := ""
	for _, en := range f.tasksSnap.Entries {
		if en.ID == id {
			next = taskNextText(en)
			break
		}
	}
	f.setTaskStatus(i18n.Tf("ui.page.auto.ed.saved", "id", id, "next", next), false)
}

// taskEditorDelete 删除任务文件（确认后调用）：成功则刷新列表并收起。
func (f *settingsForm) taskEditorDelete() {
	e := &f.taskEd
	e.deleteAsk = false
	if f.tasksAdmin == nil || e.isNew {
		return
	}
	id := strings.TrimSpace(e.idEd.Text())
	if err := f.tasksAdmin.Delete(id); err != nil {
		e.errText, e.err = err.Error(), true
		return
	}
	f.syncTaskSnapshot()
	if f.taskOpen == id {
		f.taskOpen = ""
	}
	f.closeTaskEditor()
	f.setTaskStatus(i18n.Tf("ui.page.auto.ed.deleted", "id", id), false)
}

// taskEditorEvents 消费编辑器内的按钮与分段点击（渲染前调用）。
func (f *settingsForm) taskEditorEvents(gtx layout.Context) {
	e := &f.taskEd
	if e.closeBtn.Clicked(gtx) || e.cancelBtn.Clicked(gtx) {
		f.taskEditorRequestClose()
		if !e.open {
			return
		}
	}
	if e.discardBtn.Clicked(gtx) {
		e.discardAsk = false
		f.closeTaskEditor()
		return
	}
	if e.keepBtn.Clicked(gtx) {
		e.discardAsk = false
	}
	if e.delBtn.Clicked(gtx) {
		e.deleteAsk = true
	}
	if e.delCancel.Clicked(gtx) {
		e.deleteAsk = false
	}
	if e.delOKBtn.Clicked(gtx) {
		f.taskEditorDelete()
		if !e.open {
			return
		}
	}
	if e.saveBtn.Clicked(gtx) {
		f.taskEditorSave()
		if !e.open {
			return
		}
	}
	if idx := e.modeSeg.clicked(gtx); idx >= 0 {
		f.taskEditorSetMode(idx)
	}
	if e.mode == edModeForm {
		f.taskEditorFormEvents(gtx)
	}
}

// taskEditorFormEvents 表单模式下的分段切换与触发器增删。
func (f *settingsForm) taskEditorFormEvents(gtx layout.Context) {
	e := &f.taskEd
	if idx := e.actionSeg.clicked(gtx); idx >= 0 {
		e.action = edActionValues[idx]
	}
	if idx := e.sessSeg.clicked(gtx); idx >= 0 {
		e.sessMode = edSessionValues[idx]
	}
	if idx := e.permSeg.clicked(gtx); idx >= 0 {
		e.perm = edPermValues[idx]
	}
	if idx := e.overlapSeg.clicked(gtx); idx >= 0 {
		e.overlap = edOverlapValues[idx]
	}
	if idx := e.missedSeg.clicked(gtx); idx >= 0 {
		e.missed = edMissedValues[idx]
	}
	if idx := e.notifySeg.clicked(gtx); idx >= 0 {
		e.notifyWhen = edNotifyValues[idx]
	}
	if e.addBtn.Clicked(gtx) && len(e.triggers) < 16 {
		e.triggers = append(e.triggers, newTaskTriggerForm(TaskTriggerDraft{Kind: "schedule", Schedule: "daily 09:00"}))
	}
	remove := -1
	for i, t := range e.triggers {
		if t.del.Clicked(gtx) && len(e.triggers) > 1 {
			remove = i
		}
		if idx := t.kindSeg.clicked(gtx); idx >= 0 {
			t.kind = idx
		}
		if idx := t.presetSeg.clicked(gtx); idx >= 0 {
			t.preset = idx
		}
		if idx := t.weekSeg.clicked(gtx); idx >= 0 {
			t.week = idx
		}
	}
	if remove >= 0 {
		e.triggers = append(e.triggers[:remove], e.triggers[remove+1:]...)
	}
}
