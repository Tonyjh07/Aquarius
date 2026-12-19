package uigui

// jobpanel.go 后台任务面板（P4-6 JOBUI）：状态行左侧一枚入口 chip，点开是一块面板，
// 逐条列后台任务与已派出的委派。
//
// 为什么在状态行而不是侧栏：主窗是悬浮球形态的窄窗，没有侧栏可放；而「现在有哪些活
// 在跑」本来就是状态——状态行上已经有「生成中 · 模型」那枚 chip，任务入口与它同行。
//
// 入口只在**有在跑的活**（或面板开着）时出现：一堆早就跑完的任务不该常驻状态行。
// 面板只是读侧——关掉它不影响任何任务继续跑。
//
// 数据两条路：任务表与转交表都是内存快照（帧内取，不读盘）；日志读文件，所以放后台
// goroutine，回投按序号认领（用户换展开项时旧结果直接丢）。状态变化由 jobproc /
// acpgate 推送（Watch），面板不轮询——唯一的定时器是「已运行多久」这只时钟本身。

import (
	"context"
	"image"
	"image/color"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// 面板几何与判据（dp / 行数）。
const (
	jobCardDp unit.Dp = 320 // 面板宽（窄窗按可用宽夹取）
	jobRowDp  unit.Dp = 34  // 一行任务
	jobHeadDp unit.Dp = 22  // 标题行
	jobFootDp unit.Dp = 20  // 底部说明
	jobPadDp  unit.Dp = 10
	jobLogDp  unit.Dp = 96 // 展开的日志块高
	// jobLogLineDp 日志块里一行的行距（日志是窄行距的等宽感文字，比正文紧一档）。
	// 它是**行距**不是字号：字号来自 Caption，行距必须容得下那行的字高，否则上下两行
	// 会叠在一起（12dp 就叠过）。
	jobLogLineDp unit.Dp = 15
	// jobLogTail 日志只取尾部这几行：整份读进内存与「看尾部」是两件事，这里只要后者。
	// 这个数同时是「取几行」与「块里放得下几行」（96dp 的高度正好容下 5 行 15dp + 标题行）。
	jobLogTail = 5
	// jobMaxRows 面板最多列几条，余下折成底部一句（面板是「看现在」，不是任务档案馆）。
	jobMaxRows = 5
	// jobTickEvery 「已运行多久」这只时钟的节拍：时长以秒为单位显示，一秒一拍刚好。
	jobTickEvery = time.Second
	// jobStopGrace 停止动作的等待上限：杀进程树可能要等对方收尸，但界面不能无限等。
	jobStopGrace = 5 * time.Second
	// jobReadGrace 日志/快照读取的等待上限（读盘偶发卡顿时的兜底）。
	jobReadGrace = 3 * time.Second
)

// jobRow 面板里的一行（任务或委派）：渲染与命中都用这份推导，不各算一遍。
type jobRow struct {
	key      string // 展开项的键（"j:<id>" / "d:<id>"）
	id       string
	deleg    bool
	title    string
	meta     string
	state    string // running | done | failed | killed
	running  bool
	detached bool // 曾脱附（已后台；面板行不再显示「转后台」）
	started  time.Time
}

// jobLogReply 日志 worker 的回投（seq = 发起时的序号，过期结果直接丢）。
type jobLogReply struct {
	seq    int
	key    string
	text   string
	failed bool
}

// jobPanelState 面板的帧态（除 mu 保护的回投槽外，仅事件循环 goroutine 读写）。
type jobPanelState struct {
	open   bool
	loaded bool
	at     time.Time // 上次取快照的时刻（时钟只服务「已运行多久」）
	jobs   []port.Job
	runs   []port.DelegateRunInfo
	rows   []jobRow // 上一帧画出来的行（点击按这个下标回查）

	sel       string // 展开日志的那一条
	logFor    string // 已取到的日志属于谁
	logText   string
	logFailed bool
	logSeq    int
	logBusy   bool

	rowClicks    []*widget.Clickable
	stopClicks   []*widget.Clickable
	detachClicks []*widget.Clickable
	locateClicks []*widget.Clickable
	chipWin      image.Rectangle // 入口 chip 的窗口系矩形（面板锚定）

	mu       sync.Mutex
	logReply jobLogReply
}

// jobErrMsg 面板动作的失败回执（「点了停止却没停成」这类）：进转写区的错误折叠条，
// 不占一行正文——回执说完就该消失，不该留在对话里。
type jobErrMsg struct{ text string }

// jobKey 展开项的键：任务与委派的 id 各自独立编号，前缀把两类分开。
func jobKey(kind, id string) string { return kind + ":" + id }

// rowClick 第 i 行的点击件（按行序 get-or-create）。
func (st *jobPanelState) rowClick(i int) *widget.Clickable {
	for len(st.rowClicks) <= i {
		st.rowClicks = append(st.rowClicks, new(widget.Clickable))
	}
	return st.rowClicks[i]
}

// stopClick 第 i 行的「停止」点击件。
func (st *jobPanelState) stopClick(i int) *widget.Clickable {
	for len(st.stopClicks) <= i {
		st.stopClicks = append(st.stopClicks, new(widget.Clickable))
	}
	return st.stopClicks[i]
}

// detachClick 第 i 行的「转后台」点击件。
func (st *jobPanelState) detachClick(i int) *widget.Clickable {
	for len(st.detachClicks) <= i {
		st.detachClicks = append(st.detachClicks, new(widget.Clickable))
	}
	return st.detachClicks[i]
}

// locateClick 第 i 行的「定位」点击件（展开对应工具卡并滚过去）。
func (st *jobPanelState) locateClick(i int) *widget.Clickable {
	for len(st.locateClicks) <= i {
		st.locateClicks = append(st.locateClicks, new(widget.Clickable))
	}
	return st.locateClicks[i]
}

// NoteJobCall 工具侧报告某次调用关联的任务（TASK）：投到事件循环回填聊天工具卡。
func (u *UI) NoteJobCall(callID tool.CallID, id port.JobID) {
	u.post(jobCallMsg{callID: callID, jobID: id})
}

// jobRunning 在跑的活数与其中最久一条的起始时刻（0 = 没有在跑的）。
func (u *UI) jobRunning() (int, time.Time) {
	st := &u.jpanel
	n := 0
	var oldest time.Time
	take := func(started time.Time) {
		n++
		if oldest.IsZero() || started.Before(oldest) {
			oldest = started
		}
	}
	for _, j := range st.jobs {
		if j.Status == port.JobRunning {
			take(j.StartedAt)
		}
	}
	for _, r := range st.runs {
		if r.State == "running" {
			take(r.Started)
		}
	}
	return n, oldest
}

// jobChipText 入口 chip 的文本：有在跑的给条数与最久一条跑了多久；全安静了但面板开着
// 就给总数（不然面板会失去锚点）。空串 = 入口不占位。
func (u *UI) jobChipText(now time.Time) string {
	// 本构建没有任务面板（没注入数据面）：入口恒不占位。
	if !u.panelAvailable() {
		return ""
	}
	if n, since := u.jobRunning(); n > 0 {
		return i18n.Tf("ui.jobs.chip_running", "n", n, "took", jobElapsed(now.Sub(since)))
	}
	st := &u.jpanel
	if total := len(st.jobs) + len(st.runs); st.open && total > 0 {
		return i18n.Tf("ui.jobs.chip_idle", "n", total)
	}
	return ""
}

// jobElapsed 时长的人读形态：分:秒，过小时进位成时:分:秒（不显示天数——后台任务不该跑那么久）。
func jobElapsed(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	s := int(d / time.Second)
	if s >= 3600 {
		return strconv.Itoa(s/3600) + ":" + pad2((s/60)%60) + ":" + pad2(s%60)
	}
	return strconv.Itoa(s/60) + ":" + pad2(s%60)
}

// pad2 两位补零（秒与分）。
func pad2(v int) string {
	if v < 10 {
		return "0" + strconv.Itoa(v)
	}
	return strconv.Itoa(v)
}

// panelAvailable 本构建有没有任务面板（两条数据面一条都没有 = 不出现入口）。
func (u *UI) panelAvailable() bool {
	return u.opts.Jobs != nil || u.opts.DelegateRuns != nil
}

// StartJobWatch 订阅任务表与转交表的变更（JOBUI）：由装配根在管理器就绪后调一次，
// 重复调用无副作用。
//
// 为什么要等装配根叫这一声：界面先于工具装配创建（确认器要由界面提供），构造时拿到的
// 是代理而不是管理器本身；订阅登记在管理器上，只有它真就位了才订得上。
func (u *UI) StartJobWatch() {
	if u.jobsWatched || !u.panelAvailable() {
		return
	}
	u.jobsWatched = true
	ch := make(chan struct{}, 1)
	if u.opts.Jobs != nil {
		u.jobCancels = append(u.jobCancels, u.opts.Jobs.Watch(ch))
	}
	if u.opts.DelegateRuns != nil {
		u.jobCancels = append(u.jobCancels, u.opts.DelegateRuns.Watch(ch))
	}
	go func() {
		for {
			select {
			case <-ch:
				u.jobsDirty.Store(true)
				u.invalidate()
			case <-u.done:
				return
			}
		}
	}()
}

// stopJobsWatch 注销订阅（Close 时调；重复调用无副作用）。
func (u *UI) stopJobsWatch() {
	for _, cancel := range u.jobCancels {
		cancel()
	}
	u.jobCancels = nil
	u.jobsWatched = false
}

// jobPanelSync 帧首的面板事务：认领日志回投 → （推送置脏 / 首次 / 面板开着且时钟走过
// 一秒）重取快照 → 展开项变了就起一趟取日志。
func (u *UI) jobPanelSync(gtx layout.Context) {
	if !u.panelAvailable() {
		return
	}
	st := &u.jpanel
	// 1. 认领回投：序号对不上 = 用户已经换了展开项，这份结果只配丢弃。
	st.mu.Lock()
	reply := st.logReply
	st.logReply = jobLogReply{}
	st.mu.Unlock()
	if reply.seq != 0 && reply.seq == st.logSeq {
		st.logBusy = false
		st.logFor, st.logText, st.logFailed = reply.key, reply.text, reply.failed
	}
	// 2. 快照。推送是主路；面板开着时每秒再取一次，只为让「已运行多久」跟着走
	//    （取回的是同一张内存表，顺带校正状态也不会更差）。
	dirty := u.jobsDirty.Swap(false)
	if dirty || !st.loaded || (st.open && gtx.Now.Sub(st.at) >= jobTickEvery) {
		u.reloadJobs()
		st.at = gtx.Now
		st.loaded = true
		if len(st.jobs)+len(st.runs) == 0 {
			st.open = false // 一条都没有：入口与面板一起消失（不占位）
		}
	}
	// 3. 展开项变了 → 起一趟取日志（读盘只能在后台；指定时刻之前不重发）。
	if st.sel != "" && strings.HasPrefix(st.sel, "j:") && st.logFor != st.sel && !st.logBusy {
		u.startJobLog(st.sel)
	}
}

// reloadJobs 取两张表的快照（都是内存表：帧内直接取，不读盘、不落盘）。
func (u *UI) reloadJobs() {
	st := &u.jpanel
	ctx, cancel := context.WithTimeout(context.Background(), jobReadGrace)
	defer cancel()
	if u.opts.Jobs != nil {
		if list, err := u.opts.Jobs.List(ctx); err == nil {
			st.jobs = list
		}
	}
	if u.opts.DelegateRuns != nil {
		if list, err := u.opts.DelegateRuns.Runs(ctx); err == nil {
			st.runs = list
		}
	}
}

// startJobLog 交一趟取日志（只取尾部 jobLogTail 行）。同一时刻只跑一趟：换展开项时
// 序号递增，到期回来的旧结果按序号丢弃。
func (u *UI) startJobLog(key string) {
	st := &u.jpanel
	id := port.JobID(strings.TrimPrefix(key, "j:"))
	st.logSeq++
	seq := st.logSeq
	st.logBusy = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), jobReadGrace)
		defer cancel()
		text, err := u.opts.Jobs.Logs(ctx, id, jobLogTail)
		st.mu.Lock()
		st.logReply = jobLogReply{seq: seq, key: key, text: text, failed: err != nil}
		st.mu.Unlock()
		u.invalidate()
	}()
}

// stopJobRow 停止第 i 行（运行中的才有这颗钮）。杀进程可能要等对方收尸，所以放后台；
// 失败进转写区的错误折叠条——「点了停止却什么都没发生」是最坏的一种回执。
func (u *UI) stopJobRow(i int) {
	st := &u.jpanel
	if i >= len(st.rows) {
		return
	}
	row := st.rows[i]
	if !row.running {
		return
	}
	if row.deleg {
		id := port.DelegateID(row.id)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), jobStopGrace)
			defer cancel()
			if u.opts.DelegateRuns != nil {
				if err := u.opts.DelegateRuns.Kill(ctx, id); err != nil {
					u.post(jobErrMsg{text: i18n.Tf("ui.jobs.stop_failed", "id", id, "err", err)})
				}
			}
			u.jobsDirty.Store(true)
			u.invalidate()
		}()
		return
	}
	u.killJobID(port.JobID(row.id))
}

// detachJobRow 把第 i 行转后台（已脱附或委派没有这颗钮）。
func (u *UI) detachJobRow(i int) {
	st := &u.jpanel
	if i >= len(st.rows) {
		return
	}
	row := st.rows[i]
	if !row.running || row.deleg || row.detached {
		return
	}
	u.detachJobID(port.JobID(row.id))
}

// killJobID 终止任务（面板行与聊天工具卡共用）：成功由 watcher 装饰器撤 watcher 并销账。
func (u *UI) killJobID(id port.JobID) {
	if u.opts.Jobs == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), jobStopGrace)
		defer cancel()
		if err := u.opts.Jobs.Kill(ctx, id); err != nil {
			u.post(jobErrMsg{text: i18n.Tf("ui.jobs.stop_failed", "id", id, "err", err)})
		}
		u.jobsDirty.Store(true)
		u.invalidate()
	}()
}

// detachJobID 解除任务当前等待方的挂接（转后台）：任务继续跑，阻塞中的工具调用回 running 回执。
func (u *UI) detachJobID(id port.JobID) {
	if u.opts.Jobs == nil || id == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), jobReadGrace)
		defer cancel()
		if err := u.opts.Jobs.Detach(ctx, id); err != nil {
			u.post(jobErrMsg{text: i18n.Tf("ui.jobs.detach_failed", "id", id, "err", err)})
		}
		u.jobsDirty.Store(true)
		u.invalidate()
	}()
}

// jobClicks 任务面板的点击（P4-6）：入口 chip 开/收面板 → 停止 → 展开/收回日志。
// 停止优先：它的命中区从行主体里让出来了，同一次点击不该同时算成两个动作。
func (u *UI) jobClicks(gtx layout.Context) {
	if !u.panelAvailable() {
		return
	}
	st := &u.jpanel
	if u.jobBtn.Clicked(gtx) {
		st.open = !st.open && !u.collapsed
		if st.open {
			u.jobsDirty.Store(true) // 开面板先取一份新快照（不拿旧表糊弄人）
		}
	}
	if !st.open {
		return
	}
	for i := range st.rows {
		if st.rows[i].running && !st.rows[i].deleg && !st.rows[i].detached && st.detachClick(i).Clicked(gtx) {
			u.detachJobRow(i)
			return
		}
	}
	for i := range st.rows {
		if st.rows[i].running && st.stopClick(i).Clicked(gtx) {
			u.stopJobRow(i)
			return
		}
	}
	for i := range st.rows {
		if !st.rows[i].deleg && u.jobCallBlock(st.rows[i].id) >= 0 && st.locateClick(i).Clicked(gtx) {
			if bi := u.jobCallBlock(st.rows[i].id); bi >= 0 {
				u.openChipBlock(bi)
			}
			return
		}
	}
	for i := range st.rows {
		if st.rowClick(i).Clicked(gtx) {
			u.toggleJobRow(i)
			return
		}
	}
}

// jobCallBlock 面板某条任务对应的工具卡块序（没有对应调用返回 -1）。
func (u *UI) jobCallBlock(id string) int {
	if id == "" {
		return -1
	}
	for i := len(u.m.blocks) - 1; i >= 0; i-- {
		c := u.m.blocks[i].chip
		if u.m.blocks[i].kind == blockTool && c != nil && string(c.jobID) == id {
			return i
		}
	}
	return -1
}

// armJobTick 「已运行多久」这只时钟（入口可见时走）：chip 与行里的时长每秒都要变一次，
// 没有它就只能等下一次推送。面板收起后停——静息态照旧零帧。
func (u *UI) armJobTick() {
	// 收起态（球）没有状态行，入口不可见：时长字没人看，就不为它唤帧。
	need := false
	if !u.collapsed && u.w != nil {
		if n, _ := u.jobRunning(); n > 0 {
			need = true
		} else if u.jobOutFollowing() || len(u.jobWait) > 0 {
			// 任务刚结束还差终态补读，或等待条还要走时长：时钟不能立刻停。
			need = true
		}
	}
	if need && u.w != nil {
		if u.jobTick != nil {
			return
		}
		ch := make(chan struct{})
		u.jobTick = ch
		go func() {
			t := time.NewTicker(jobTickEvery)
			defer t.Stop()
			for {
				select {
				case <-t.C:
					u.w.Invalidate() // 并发安全（与停靠动画 ticker 同模式）
				case <-ch:
					return
				case <-u.done:
					return
				}
			}
		}()
		return
	}
	if u.jobTick != nil {
		close(u.jobTick)
		u.jobTick = nil
	}
}

// toggleJobRow 点一行 = 展开/收回它的日志（委派没有运行日志，展开给一句说明）。
func (u *UI) toggleJobRow(i int) {
	st := &u.jpanel
	if i >= len(st.rows) {
		return
	}
	r := st.rows[i]
	if st.sel == r.key {
		st.sel, st.logFor, st.logText, st.logFailed = "", "", "", false
		return
	}
	st.sel = r.key
	st.logFor, st.logText, st.logFailed = "", "", false
	st.logSeq++ // 在飞的那趟作废
	if r.deleg {
		st.logFor = r.key // 委派不落运行日志：直接标「已取到」，不再发起读盘
	}
}

// jobRows 快照 → 行表（在跑的排前面，其余按开始时间倒序）。多出来的条数由调用方折成
// 底部一句。
func (u *UI) jobRows() ([]jobRow, int) {
	st := &u.jpanel
	rows := make([]jobRow, 0, len(st.jobs)+len(st.runs))
	for _, j := range st.jobs {
		rows = append(rows, jobRow{
			key: jobKey("j", string(j.ID)), id: string(j.ID),
			title: jobLabel(j.Spec), state: string(j.Status),
			meta:     i18n.Tf("ui.jobs.meta_job", "pid", j.PID, "at", j.StartedAt.Format("15:04:05")),
			running:  j.Status == port.JobRunning,
			detached: j.Detached,
			started:  j.StartedAt,
		})
	}
	for _, r := range st.runs {
		rows = append(rows, jobRow{
			key: jobKey("d", string(r.ID)), id: string(r.ID), deleg: true,
			title: r.Agent + " · " + r.Task, state: r.State,
			meta:    i18n.Tf("ui.jobs.meta_delegate", "agent", r.Agent, "at", r.Started.Format("15:04:05")),
			running: r.State == "running", started: r.Started,
		})
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].running != rows[j].running {
			return rows[i].running
		}
		return rows[i].started.After(rows[j].started)
	})
	more := 0
	if len(rows) > jobMaxRows {
		more = len(rows) - jobMaxRows
		rows = rows[:jobMaxRows]
	}
	return rows, more
}

// jobLabel 一行任务的名字：命令行末段 + 参数压成一行（完整命令行在 /jobs 与日志头部）。
func jobLabel(spec port.JobSpec) string {
	parts := append([]string{filepath.Base(spec.Command)}, spec.Args...)
	return oneLineArgv(parts, 64)
}

// oneLineArgv 参数压成一行并截断（多余的用省略号标出来，不假装完整）。
func oneLineArgv(parts []string, max int) string {
	s := strings.Join(strings.Fields(strings.Join(parts, " ")), " ")
	if rs := []rune(s); len(rs) > max {
		return string(rs[:max]) + "…"
	}
	return s
}

// jobStateText 状态词的展示名（文案表；未知状态原样给，不吞掉信息）。
func jobStateText(state string) string {
	switch state {
	case "running", "done", "failed", "killed":
		return i18n.T("ui.jobs.state." + state)
	}
	return state
}

// jobStateColor 状态色：运行中是正常文字色，失败/已停止用错误色，完成压一档。
func jobStateColor(state string) color.NRGBA {
	switch state {
	case "failed", "killed":
		return tok().textError
	case "running":
		return tok().popText
	}
	return tok().popDim
}
