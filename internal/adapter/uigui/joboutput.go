package uigui

// joboutput.go 工具卡任务输出（TASKUI）：按任务 ID 缓存的输出跟随器与展开体渲染。
//
// 输出归属发起它的工具调用（job_run / job_wait 展开体）；跟随器语义对照 opencode：
// 运行中每秒轮询（复用 jobTick，不新增定时器），看到终态后再补读一次才定稿；
// 单次读取 15s 超时、失败指数退避（1s→16s）、终态补读失败最多重试 3 次，任务不存在
// 则永久记缺失不再请求；每任务缓存尾部 64KiB、最多 32 个（LRU）；内容未变不重绘。
// 只在工具卡展开（或面板选中）时轮询，折叠即停；终态定稿后不再读盘。
//
// 日志不可用（重启后无记录、或记录随日志滚动被淘汰）时回退到会话里的完成报告或
// 工具结果文本，两者都没有就明确说日志已清理——不留空白。

import (
	"context"
	"image"
	"image/color"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget/material"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

const (
	jobOutCacheMax   = 32       // 每任务输出缓存最多几条（LRU）
	jobOutCacheBytes = 64 << 10 // 每条缓存保留的尾部字节上限
	jobOutTailLines  = 200      // 每次读取取日志末尾这些行（够铺预览与缓存）
	jobOutPreviewDp  = 240      // 内嵌输出区限高（dp）；超出给「查看全文」
	jobOutLineDp     = 15       // 输出区一行的行距（与面板日志块同款）
	jobOutGrace      = 15 * time.Second
	jobOutPollEvery  = time.Second
	jobOutBackoffMax = 16 * time.Second
	jobOutRetries    = 3
)

// jobOutState 单个任务的输出缓存与跟随器状态（仅事件循环 goroutine 读写）。
type jobOutState struct {
	id     port.JobID
	job    port.Job // 最近一次拿到的快照
	hasJob bool
	text   string // 已去头行与退出标记、过滤控制字符的尾部输出
	trunc  bool   // text 被 64KiB 上限截过（查看全文能看更多）

	seq        int       // 在飞读取的序号（过期回投直接丢）
	busy       bool      // 有一趟读取在飞
	lastStart  time.Time // 上一趟的发起时刻（1s 节拍的依据）
	fails      int       // 连续读取失败次数（退避用）
	finalFails int       // 终态补读失败次数（上限 jobOutRetries）
	nextAt     time.Time // 失败退避：下次可发起的最早时刻
	terminal   bool      // 已看到终态（还差一次补读才定稿）
	exited     bool      // 已定稿：不再要求读取
	missing    bool      // 任务记录不存在（重启后/已被淘汰）：永久记住
	logErr     bool      // 最近一次读日志失败
	touched    int64     // LRU 时间戳
}

// jobOutputSync 帧首跟随事务：把展开着（或面板选中）的任务卡纳入跟踪，到点发起读取。
// 读取在后台 goroutine 里做，结果经 jobOutMsg 回投事件循环。
func (u *UI) jobOutputSync(gtx layout.Context) {
	if u.opts.Jobs == nil {
		return
	}
	now := gtx.Now
	seen := map[port.JobID]bool{}
	add := func(id port.JobID) {
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		st := u.jobOutGet(id)
		u.touchJobOut(st)
		if st.missing || st.exited || st.busy || now.Before(st.nextAt) {
			return
		}
		if !st.lastStart.IsZero() && now.Sub(st.lastStart) < jobOutPollEvery {
			return
		}
		u.startJobOutRead(st, false, now)
	}
	for bi, b := range u.m.blocks {
		if b.kind != blockTool || b.chip == nil || b.chip.jobID == "" {
			continue
		}
		if !u.chipIsOpen(bi, b.chip) {
			continue
		}
		add(b.chip.jobID)
	}
	if u.jpanel.open && strings.HasPrefix(u.jpanel.sel, "j:") {
		add(port.JobID(strings.TrimPrefix(u.jpanel.sel, "j:")))
	}
}

// jobOutFollowing 是否还有展开中的任务输出等待下一拍：让每秒时钟在任务刚结束、
// 还差终态补读时继续走，定稿后自然停。
func (u *UI) jobOutFollowing() bool {
	if u.opts.Jobs == nil {
		return false
	}
	for bi, b := range u.m.blocks {
		c := b.chip
		if b.kind != blockTool || c == nil || c.jobID == "" || !u.chipIsOpen(bi, c) {
			continue
		}
		st := u.jobOuts[c.jobID]
		if st == nil || (!st.exited && !st.missing) {
			return true
		}
	}
	return false
}

// jobOutGet 取（或创建）任务输出缓存；超过上限先淘汰最久未用的一个。
func (u *UI) jobOutGet(id port.JobID) *jobOutState {
	if u.jobOuts == nil {
		u.jobOuts = map[port.JobID]*jobOutState{}
	}
	if st := u.jobOuts[id]; st != nil {
		return st
	}
	if len(u.jobOuts) >= jobOutCacheMax {
		u.evictJobOut()
	}
	st := &jobOutState{id: id}
	u.jobOuts[id] = st
	return st
}

// evictJobOut 淘汰最久未用的一个缓存项（有读取在飞的跳过）。
func (u *UI) evictJobOut() {
	var victim *jobOutState
	for _, st := range u.jobOuts {
		if st.busy {
			continue
		}
		if victim == nil || st.touched < victim.touched {
			victim = st
		}
	}
	if victim != nil {
		delete(u.jobOuts, victim.id)
	}
}

// touchJobOut 刷新 LRU 时间戳。
func (u *UI) touchJobOut(st *jobOutState) {
	u.jobOutClock++
	st.touched = u.jobOutClock
}

// startJobOutRead 起一趟后台读取：Status + 日志尾（full = 查看全文时读整窗）。
func (u *UI) startJobOutRead(st *jobOutState, full bool, now time.Time) {
	jobs := u.opts.Jobs
	if jobs == nil || st.id == "" {
		return
	}
	st.busy = true
	st.lastStart = now
	st.seq++
	seq := st.seq
	id := st.id
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), jobOutGrace)
		defer cancel()
		m := jobOutMsg{id: id, seq: seq, full: full}
		j, err := jobs.Status(ctx, id)
		m.job, m.jobErr = j, err
		if err == nil {
			if full {
				m.text, m.logErr = jobs.Logs(ctx, id, 0)
			} else {
				m.text, m.logErr = jobs.Logs(ctx, id, jobOutTailLines)
			}
		}
		u.post(m)
	}()
}

// requestJobFull 「查看全文」：读一份完整读取窗口（最多 1MB），回来打开只读次窗；
// 记录已不存在时直接用已回退的正文开窗（不再去读一份没有的日志）。
func (u *UI) requestJobFull(id port.JobID) {
	if u.opts.Jobs == nil || id == "" {
		return
	}
	st := u.jobOutGet(id)
	if st.busy {
		return
	}
	if st.missing {
		title := i18n.Tf("ui.jobs.out_full_title", "id", id)
		text := i18n.T("ui.jobs.out_empty")
		if c := u.jobChipByJob(id); c != nil {
			if _, _, body, _ := u.jobOutFallback(c); strings.TrimSpace(body) != "" {
				text = body
			}
		}
		u.showTextView(port.TextViewEvent{Title: title, Text: text})
		return
	}
	u.startJobOutRead(st, true, time.Now())
}

// jobChipByJob 在转写块里找绑定了该任务的工具卡（没有返回 nil）。
func (u *UI) jobChipByJob(id port.JobID) *toolChip {
	for i := len(u.m.blocks) - 1; i >= 0; i-- {
		if c := u.m.blocks[i].chip; c != nil && c.jobID == id {
			return c
		}
	}
	return nil
}

// applyJobOut 处理一趟读取的回投（事件循环 goroutine）。
func (u *UI) applyJobOut(m jobOutMsg) {
	st := u.jobOuts[m.id]
	if st == nil || st.seq != m.seq {
		return // 过期回投（缓存被淘汰/换了跟踪对象）
	}
	st.busy = false
	if m.full {
		u.openJobFullLog(st, m)
		return
	}
	if m.jobErr != nil {
		st.missing = true
		st.exited = true
		u.invalidate()
		return
	}
	now := time.Now()
	changed := false
	st.job, st.hasJob = m.job, true
	if m.logErr != nil {
		st.logErr = true
		st.fails++
		st.nextAt = now.Add(jobOutBackoff(st.fails))
		if st.terminal {
			st.finalFails++
			if st.finalFails > jobOutRetries {
				st.exited = true
			}
		}
		changed = true
	} else {
		st.logErr = false
		st.fails = 0
		st.finalFails = 0
		body, trunc := jobOutTail(m.text, m.job)
		if body != st.text || trunc != st.trunc {
			st.text, st.trunc = body, trunc
			changed = true
		}
	}
	if m.job.Status != port.JobRunning {
		if st.terminal {
			st.exited = true // 第二次看到终态 = 终态补读完成，输出定稿
		} else {
			st.terminal = true // 首次看到终态：下一拍再补读一次最终输出
		}
		changed = true
	}
	if changed {
		u.invalidate()
	}
}

// openJobFullLog 把整窗读取结果铺进只读次窗；读失败或空时回落缓存的尾部输出。
func (u *UI) openJobFullLog(st *jobOutState, m jobOutMsg) {
	text := ""
	if m.logErr == nil && m.jobErr == nil {
		text = jobOutBody(m.text, m.job)
	}
	if strings.TrimSpace(text) == "" {
		text = st.text
	}
	if strings.TrimSpace(text) == "" {
		text = i18n.T("ui.jobs.out_empty")
	}
	u.showTextView(port.TextViewEvent{Title: i18n.Tf("ui.jobs.out_full_title", "id", m.id), Text: text})
}

// jobOutBackoff 失败退避：1s,2s,4s,8s,16s 封顶。
func jobOutBackoff(fails int) time.Duration {
	d := time.Second
	for i := 1; i < fails && d < jobOutBackoffMax; i++ {
		d *= 2
	}
	if d > jobOutBackoffMax {
		d = jobOutBackoffMax
	}
	return d
}

// jobOutTail 从日志文本取出展示用正文并截到尾部 64KiB（返回是否被截）。
func jobOutTail(raw string, j port.Job) (string, bool) {
	s := jobOutBody(raw, j)
	if len(s) <= jobOutCacheBytes {
		return s, false
	}
	cut := len(s) - jobOutCacheBytes
	for cut < len(s) && !utf8.RuneStart(s[cut]) {
		cut++
	}
	return s[cut:], true
}

// jobOutBody 从任务日志里取出命令输出正文：去掉日志头的 `$ 命令` 行、终态退出标记行
// 与控制字符（等宽纯文本，不解析 markdown）。
func jobOutBody(raw string, j port.Job) string {
	s := raw
	if rest, ok := strings.CutPrefix(s, "$ "); ok {
		if i := strings.IndexByte(rest, '\n'); i >= 0 {
			s = rest[i+1:]
		} else {
			s = ""
		}
	}
	s = strings.TrimRight(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	if j.Status != port.JobRunning {
		if i := strings.LastIndexByte(s, '\n'); i >= 0 && isJobExitMarker(s[i+1:]) {
			s = strings.TrimRight(s[:i], "\n")
		} else if isJobExitMarker(s) {
			s = ""
		}
	}
	// 制表符等宽字体里画成豆腐块（标签排版不认 \t）：展示前展开成空格。
	return strings.ReplaceAll(sanitizeControl(s), "\t", "    ")
}

// isJobExitMarker 日志末行的退出标记（`[exit code=0 status=done]`）。
func isJobExitMarker(line string) bool {
	line = strings.TrimSpace(line)
	return strings.HasPrefix(line, "[exit code=") && strings.HasSuffix(line, "]")
}

// jobOutLines 按行切分输出正文（空串 → nil）。
func jobOutLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

// jobOutDuration 任务耗时；运行中取到 now 为止。
func jobOutDuration(j port.Job, now time.Time) time.Duration {
	start, end := j.StartedAt, j.EndedAt
	if j.Status == port.JobRunning {
		end = now
	}
	if start.IsZero() || end.IsZero() {
		return 0
	}
	d := end.Sub(start)
	if d < 0 {
		return 0
	}
	return d
}

// jobOutTook 状态行里的耗时形态：一分钟内 12.4s，再长按分:秒。
func jobOutTook(d time.Duration) string {
	if d < time.Minute {
		return strconv.FormatFloat(d.Seconds(), 'f', 1, 64) + "s"
	}
	return jobElapsed(d)
}

// jobOutStatusLine 状态行文本与配色（bullet + 状态 + 耗时/退出码）。
func jobOutStatusLine(j port.Job, now time.Time) (string, color.NRGBA) {
	col := jobStateColor(string(j.Status))
	switch j.Status {
	case port.JobRunning:
		took := jobElapsed(now.Sub(j.StartedAt))
		return "● " + i18n.Tf("ui.jobs.out_running", "id", j.ID, "took", took), col
	case port.JobDone:
		took := jobOutTook(jobOutDuration(j, now))
		return "✓ " + i18n.Tf("ui.jobs.out_done", "code", j.ExitCode, "took", took), col
	case port.JobKilled:
		took := jobOutTook(jobOutDuration(j, now))
		return "■ " + i18n.Tf("ui.jobs.out_killed", "took", took), col
	default:
		took := jobOutTook(jobOutDuration(j, now))
		return "✗ " + i18n.Tf("ui.jobs.out_failed", "code", j.ExitCode, "took", took), col
	}
}

// jobOutDisplay 工具卡展开体的输出块数据：状态行、配色、正文、是否还有全文可看。
func (u *UI) jobOutDisplay(c *toolChip, now time.Time) (string, color.NRGBA, string, bool) {
	id := c.jobID
	st := u.jobOuts[id]
	if st == nil || (!st.hasJob && !st.missing) {
		return i18n.T("ui.jobs.out_wait"), tok().textDim, "", false
	}
	if st.missing {
		return u.jobOutFallback(c)
	}
	status, col := jobOutStatusLine(st.job, now)
	body := st.text
	if strings.TrimSpace(body) == "" {
		if st.logErr {
			return status, col, i18n.T("ui.jobs.log_failed"), false
		}
		return status, col, i18n.T("ui.jobs.out_empty"), false
	}
	return status, col, body, true
}

// jobOutFallback 日志缺失（重启后/记录被淘汰）时的回退：优先完成报告，其次工具结果。
func (u *UI) jobOutFallback(c *toolChip) (string, color.NRGBA, string, bool) {
	id := c.jobID
	if rep := strings.TrimSpace(u.m.jobReports[id]); rep != "" {
		return i18n.T("ui.jobs.out_gone"), tok().textDim, sanitizeControl(rep), true
	}
	if res := strings.TrimSpace(c.result); res != "" {
		return i18n.T("ui.jobs.out_gone"), tok().textDim, res, true
	}
	return i18n.T("ui.jobs.out_gone_empty"), tok().textDim, "", false
}

// jobOutView 工具卡展开体里的任务输出块：状态行 + 限高输出区。
func (u *UI) jobOutView(gtx layout.Context, chipIdx int, c *toolChip) layout.Dimensions {
	status, col, body, live := u.jobOutDisplay(c, gtx.Now)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			l := material.Caption(u.th, status)
			l.Color = col
			return l.Layout(gtx)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if strings.TrimSpace(body) == "" {
				return layout.Dimensions{}
			}
			gtx.Constraints.Min.Y = 0
			return u.jobOutBox(gtx, chipIdx, body, live)
		}),
	)
}

// jobOutBox 限高输出区：等宽纯文本，只铺末尾放得下的行；还有更多内容时尾行给
// 「查看全文」（打开只读次窗看完整窗口）。截断标记或行数超出都会显示这颗按钮。
func (u *UI) jobOutBox(gtx layout.Context, chipIdx int, body string, live bool) layout.Dimensions {
	pad := gtx.Dp(6)
	lineH := gtx.Dp(jobOutLineDp)
	width := gtx.Constraints.Max.X
	if width <= 0 {
		width = gtx.Dp(jobCardDp)
	}
	innerW := width - 2*pad
	if innerW < 20 {
		return layout.Dimensions{}
	}
	lines := jobOutLines(body)
	vis := (gtx.Dp(jobOutPreviewDp) - 2*pad) / lineH
	if vis < 1 {
		vis = 1
	}
	// 是否还有更多内容：行数超出预览容量，或缓存本身被 64KiB 截过（live 才可能）。
	more := len(lines) > vis || (live && u.jobOutTruncatedFor(chipIdx, body))
	if more {
		vis-- // 让出一行放「查看全文」
		if vis < 1 {
			vis = 1
		}
	}
	if len(lines) > vis {
		lines = lines[len(lines)-vis:]
	}
	h := 2*pad + len(lines)*lineH
	if more {
		h += lineH
	}
	rr := clip.UniformRRect(image.Rect(0, 0, width, h), gtx.Dp(6)).Push(gtx.Ops)
	paint.Fill(gtx.Ops, tok().pillBg)
	rr.Pop()
	y := pad
	for _, ln := range lines {
		off := op.Offset(image.Pt(pad, y)).Push(gtx.Ops)
		gtx2 := gtx
		gtx2.Constraints = layout.Constraints{Max: image.Pt(innerW, lineH)}
		l := material.Caption(u.th, ln)
		l.Font = codeFont()
		l.Color = tok().textMuted
		l.MaxLines = 1
		l.Layout(gtx2)
		off.Pop()
		y += lineH
	}
	if more {
		label := i18n.T("ui.jobs.out_view_full")
		w := measureLabel(gtx, material.Caption(u.th, label))
		btnH := lineH
		rect := image.Rect(width-pad-w-6, h-pad-btnH, width-pad, h-pad)
		ctl := u.chipJobCtl(chipIdx)
		u.jobActionBtn(gtx, &ctl.full, rect, label, tok().popText)
	}
	return layout.Dimensions{Size: image.Pt(width, h)}
}

// resetBlockOff 每帧复位块定位偏移（frameItems 调）。
func (u *UI) resetBlockOff() {
	if len(u.blockOff) < len(u.m.blocks) {
		u.blockOff = make([]int, len(u.m.blocks))
	}
	for i := range u.blockOff {
		u.blockOff[i] = -1
	}
}

// noteBlockOff 记录工具块在转写内容坐标里的起点（上一帧绘制记录，定位滚动用）。
func (u *UI) noteBlockOff(it blockView, off int) {
	if it.kind == blockTool && it.bi >= 0 && it.bi < len(u.blockOff) {
		u.blockOff[it.bi] = off
	}
}

// jobOutTruncatedFor 缓存是否被 64KiB 截过（按块序回查绑定任务）。
func (u *UI) jobOutTruncatedFor(chipIdx int, body string) bool {
	if chipIdx < 0 || chipIdx >= len(u.m.blocks) {
		return false
	}
	c := u.m.blocks[chipIdx].chip
	if c == nil || c.jobID == "" {
		return false
	}
	st := u.jobOuts[c.jobID]
	return st != nil && st.trunc
}
