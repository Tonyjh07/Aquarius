package uigui

// joboutput_test.go 工具卡任务输出（TASKUI）：正文清洗与 64KiB 尾部截断、失败退避、
// 跟随器状态机（终态二次补读定稿、缺失/失败、LRU 淘汰）、日志缺失回退（完成报告 >
// 工具结果 > 明说没有）、查看全文与模型侧绑定（JOBID 持久化、回放、报告缓存、复制/原文）。

import (
	"encoding/json"
	"image"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"gioui.org/layout"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// outUI 带任务数据面与回投槽的最小界面（无窗、无事件循环）。
func outUI(j *fakeJobPanel) *UI {
	u := newEditUI()
	u.wins = newWinHost(nil)
	u.inbox = make(chan uiMsg, 8)
	if j != nil {
		u.opts.Jobs = j
	}
	return u
}

// setDone 把一条任务置为成功终态并换掉日志（替身内部加锁）。
func (f *fakeJobPanel) setDone(id port.JobID, logs string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := time.Now()
	for i := range f.jobs {
		if f.jobs[i].ID == id {
			f.jobs[i].Status, f.jobs[i].ExitCode, f.jobs[i].EndedAt = port.JobDone, 0, now
		}
	}
	f.logs = logs
}

// TestJobOutBodyStripsHeaderAndMarker 命令输出正文：去掉 `$ 命令` 头行与终态退出标记，
// CRLF 归一，控制字符清零；运行中保留尚未定稿的末行。
func TestJobOutBodyStripsHeaderAndMarker(t *testing.T) {
	t.Parallel()
	done := port.Job{Status: port.JobDone}
	raw := "$ go test ./...\r\nok 1\r\nok 2\r\n[exit code=0 status=done]\r\n"
	if got := jobOutBody(raw, done); got != "ok 1\nok 2" {
		t.Fatalf("done body = %q, want ok 1\\nok 2", got)
	}
	if got := jobOutBody("$ run\nline\n[exit code=1 status=failed]\n", port.Job{Status: port.JobFailed}); got != "line" {
		t.Fatalf("failed body = %q, want line", got)
	}
	// 运行中：退出标记不算数（那可能只是命令自己打印的内容）。
	if got := jobOutBody("$ run\nline\n[exit code=0 status=done]\n", port.Job{Status: port.JobRunning}); !strings.Contains(got, "[exit code=0 status=done]") {
		t.Fatalf("running body = %q，运行中不该抹末行", got)
	}
	// 无命令头：原样清洗（不误删第一行）。
	if got := jobOutBody("plain\n\x1b[31merr\x1b[0m", done); got != "plain\nerr" {
		t.Fatalf("no-header body = %q, want plain\\nerr", got)
	}
	// 只有命令头没有输出：空。
	if got := jobOutBody("$ echo hi\n", done); got != "" {
		t.Fatalf("header-only body = %q, want empty", got)
	}
}

// TestJobOutTailTruncatesAt64KiB 尾部缓存上限 64KiB：按 UTF-8 字符边界裁切（不切出半个
// 汉字），返回的正文是原正文的后缀并标截断；未超限原样返回不标截断。
func TestJobOutTailTruncatesAt64KiB(t *testing.T) {
	t.Parallel()
	done := port.Job{Status: port.JobDone}
	if got, trunc := jobOutTail("short\n", done); got != "short" || trunc {
		t.Fatalf("short = %q/%v, want short/false", got, trunc)
	}
	body := strings.Repeat("中", jobOutCacheBytes) // 每字 3 字节 → 远超 64KiB
	got, trunc := jobOutTail(body, done)
	if !trunc {
		t.Fatal("超 64KiB 应标截断")
	}
	if len(got) > jobOutCacheBytes || len(got) < jobOutCacheBytes-2 {
		t.Fatalf("缓存长度 %d，期望贴住 %d", len(got), jobOutCacheBytes)
	}
	if !strings.HasSuffix(body, got) || !utf8.ValidString(got) {
		t.Fatalf("截断结果不是合法后缀（len=%d）", len(got))
	}
}

// TestJobOutBackoff 失败退避 1s→2s→4s→8s→16s 封顶。
func TestJobOutBackoff(t *testing.T) {
	t.Parallel()
	want := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second, 16 * time.Second}
	for i, w := range want {
		if got := jobOutBackoff(i + 1); got != w {
			t.Fatalf("fails=%d backoff=%v, want %v", i+1, got, w)
		}
	}
}

// TestJobOutStatusLine 状态行：四种任务态的图标/配色与关键信息（ID、退出码、耗时）。
func TestJobOutStatusLine(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 1, 1, 0, 0, 10, 0, time.UTC)
	start := now.Add(-3 * time.Second)
	run := port.Job{ID: "j1", Status: port.JobRunning, StartedAt: start}
	line, _ := jobOutStatusLine(run, now)
	if want := "● " + i18n.Tf("ui.jobs.out_running", "id", "j1", "took", jobElapsed(3*time.Second)); line != want {
		t.Fatalf("running line = %q, want %q", line, want)
	}
	done := port.Job{ID: "j1", Status: port.JobDone, ExitCode: 0, StartedAt: start, EndedAt: now}
	line, _ = jobOutStatusLine(done, now)
	if want := "✓ " + i18n.Tf("ui.jobs.out_done", "code", 0, "took", "3.0s"); line != want {
		t.Fatalf("done line = %q, want %q", line, want)
	}
	killed := done
	killed.Status = port.JobKilled
	if line, _ = jobOutStatusLine(killed, now); !strings.HasPrefix(line, "■ ") {
		t.Fatalf("killed line = %q", line)
	}
	failed := done
	failed.Status = port.JobFailed
	failed.ExitCode = 2
	line, _ = jobOutStatusLine(failed, now)
	if want := "✗ " + i18n.Tf("ui.jobs.out_failed", "code", 2, "took", "3.0s"); line != want {
		t.Fatalf("failed line = %q, want %q", line, want)
	}
	// 超过一分钟用分:秒。
	long := done
	long.StartedAt = now.Add(-90 * time.Second)
	if line, _ = jobOutStatusLine(long, now); !strings.Contains(line, "1:30") {
		t.Fatalf("long line = %q, want 1:30", line)
	}
}

// TestApplyJobOutFinalizesAfterSecondTerminalRead 跟随器：运行中更新正文；首次看到终态
// 只转 terminal（下一拍补读最终输出）；第二次看到终态才 exited 定稿。过期序号回投丢弃。
func TestApplyJobOutFinalizesAfterSecondTerminalRead(t *testing.T) {
	t.Parallel()
	u := outUI(nil)
	st := u.jobOutGet("j1")
	st.seq, st.busy = 1, true
	run := port.Job{ID: "j1", Status: port.JobRunning, StartedAt: time.Now()}
	u.applyJobOut(jobOutMsg{id: "j1", seq: 1, job: run, text: "$ run\nlive 1\n"})
	if st.busy || !st.hasJob || st.text != "live 1" || st.terminal || st.exited || st.logErr {
		t.Fatalf("运行回投后 = %+v", st)
	}
	// 过期序号：直接丢。
	u.applyJobOut(jobOutMsg{id: "j1", seq: 0, job: run, text: "stale"})
	if st.text != "live 1" {
		t.Fatalf("过期回投覆盖了正文: %q", st.text)
	}
	// 首次终态：terminal=true，还要补读一次定稿。
	st.seq, st.busy = 2, true
	done := run
	done.Status, done.ExitCode, done.EndedAt = port.JobDone, 0, time.Now()
	u.applyJobOut(jobOutMsg{id: "j1", seq: 2, job: done, text: "$ run\nlive 1\nfinal 2\n[exit code=0 status=done]\n"})
	if !st.terminal || st.exited || st.text != "live 1\nfinal 2" {
		t.Fatalf("首次终态后 = %+v", st)
	}
	// 第二次终态：补读完成，定稿不再追。
	st.seq, st.busy = 3, true
	u.applyJobOut(jobOutMsg{id: "j1", seq: 3, job: done, text: "$ run\nlive 1\nfinal 2\n[exit code=0 status=done]\n"})
	if !st.exited || u.jobOutFollowing() {
		t.Fatalf("二次终态后未定稿: %+v", st)
	}
	// 未知 ID 的回投静默丢弃。
	u.applyJobOut(jobOutMsg{id: "nope", seq: 1, job: run})
}

// TestApplyJobOutErrors Status 失败记缺失永久定稿；日志读失败按退避重试，终态补读连续
// 失败超过 3 次后定稿（不让一条读不出的日志把时钟永远挂着）。
func TestApplyJobOutErrors(t *testing.T) {
	t.Parallel()
	u := outUI(nil)
	// Status 失败 → missing + exited。
	ms := u.jobOutGet("j9")
	ms.seq, ms.busy = 1, true
	u.applyJobOut(jobOutMsg{id: "j9", seq: 1, jobErr: errString("no such job")})
	if !ms.missing || !ms.exited {
		t.Fatalf("Status 失败后 = %+v, want missing+exited", ms)
	}

	// 日志读失败：退避推进，不置 missing；终态补读失败超过 3 次后 exited。
	st := u.jobOutGet("j1")
	done := port.Job{ID: "j1", Status: port.JobDone, StartedAt: time.Now(), EndedAt: time.Now()}
	seq := 0
	failRead := func() {
		seq++
		st.seq, st.busy = seq, true
		u.applyJobOut(jobOutMsg{id: "j1", seq: seq, job: done, logErr: errString("disk busy")})
	}
	failRead()
	if !st.terminal || st.exited || !st.logErr || st.fails != 1 {
		t.Fatalf("首次终态日志失败后 = %+v", st)
	}
	for i := 2; i <= jobOutRetries+1; i++ {
		failRead()
	}
	if !st.exited {
		t.Fatalf("终态补读失败 %d 次后仍未定稿: %+v", st.finalFails, st)
	}
	if st.nextAt.Before(time.Now()) {
		t.Fatalf("失败后 nextAt 应推到未来: %v", st.nextAt)
	}
}

// TestJobOutCacheEvictsLRU 缓存上限 32 条：最久未触碰的一条被淘汰；读取在飞的跳过。
func TestJobOutCacheEvictsLRU(t *testing.T) {
	t.Parallel()
	u := outUI(nil)
	ids := make([]port.JobID, 0, jobOutCacheMax)
	for i := 0; i < jobOutCacheMax; i++ {
		id := port.JobID("j" + string(rune('a'+i)))
		ids = append(ids, id)
		u.touchJobOut(u.jobOutGet(id))
	}
	// 最旧一条在飞（跳过）→ 淘汰次旧；刚触碰的保留。
	u.jobOuts[ids[0]].busy = true
	u.touchJobOut(u.jobOuts[ids[2]])
	u.jobOutGet("new")
	if len(u.jobOuts) != jobOutCacheMax {
		t.Fatalf("缓存条数 = %d, want %d", len(u.jobOuts), jobOutCacheMax)
	}
	if u.jobOuts[ids[0]] == nil || u.jobOuts[ids[1]] != nil || u.jobOuts[ids[2]] == nil {
		t.Fatal("应跳过在飞的 ids[0]、淘汰次旧的 ids[1]、保留刚触碰的 ids[2]")
	}
	if u.jobOuts["new"] == nil {
		t.Fatal("新项未入缓存")
	}
}

// TestJobOutDisplayAndFallback 显示数据：未读到前「读取输出…」；读到后状态行+正文；
// 空正文区分「还没有输出」与「日志读取失败」；记录缺失时回落完成报告 > 工具结果 > 明说。
func TestJobOutDisplayAndFallback(t *testing.T) {
	t.Parallel()
	u := outUI(nil)
	c := &toolChip{id: "c1", name: "job_run", jobID: "j1", done: true, ok: true, result: "tool result"}
	if status, _, body, live := u.jobOutDisplay(c, time.Now()); status != i18n.T("ui.jobs.out_wait") || body != "" || live {
		t.Fatalf("无缓存时 = %q/%q/%v", status, body, live)
	}
	st := u.jobOutGet("j1")
	if status, _, body, live := u.jobOutDisplay(c, time.Now()); status != i18n.T("ui.jobs.out_wait") || body != "" || live {
		t.Fatalf("首读未回时 = %q/%q/%v", status, body, live)
	}
	st.hasJob = true
	st.job = port.Job{ID: "j1", Status: port.JobRunning, StartedAt: time.Now()}
	st.text = "hello"
	if status, _, body, live := u.jobOutDisplay(c, time.Now()); !strings.Contains(status, "j1") || body != "hello" || !live {
		t.Fatalf("运行中 = %q/%q/%v", status, body, live)
	}
	st.text = ""
	if _, _, body, live := u.jobOutDisplay(c, time.Now()); body != i18n.T("ui.jobs.out_empty") || live {
		t.Fatalf("空正文 = %q/%v", body, live)
	}
	st.logErr = true
	if _, _, body, live := u.jobOutDisplay(c, time.Now()); body != i18n.T("ui.jobs.log_failed") || live {
		t.Fatalf("日志失败空正文 = %q/%v", body, live)
	}

	// 记录缺失：报告 > 结果 > 空提示。
	st.missing = true
	u.m.noteJobReport("job:j1", "report body")
	if status, _, body, live := u.jobOutDisplay(c, time.Now()); status != i18n.T("ui.jobs.out_gone") || body != "report body" || !live {
		t.Fatalf("报告回退 = %q/%q/%v", status, body, live)
	}
	delete(u.m.jobReports, "j1")
	if status, _, body, live := u.jobOutDisplay(c, time.Now()); status != i18n.T("ui.jobs.out_gone") || body != "tool result" || !live {
		t.Fatalf("结果回退 = %q/%q/%v", status, body, live)
	}
	c.result = ""
	if status, _, body, live := u.jobOutDisplay(c, time.Now()); status != i18n.T("ui.jobs.out_gone_empty") || body != "" || live {
		t.Fatalf("无结果可回退 = %q/%q/%v", status, body, live)
	}
}

// TestRequestJobFullOpensViewer 「查看全文」：记录还在 → 发起整窗读取回来铺进只读次窗；
// 记录已缺失 → 直接用回退正文开窗（不再空读一次）。
func TestRequestJobFullOpensViewer(t *testing.T) {
	t.Parallel()
	j := &fakeJobPanel{jobs: []port.Job{{ID: "j1", Status: port.JobDone}}, logs: "$ run\nfull body\n"}
	u := outUI(j)
	u.m.blocks = []block{{kind: blockTool, chip: &toolChip{id: "c1", name: "job_run", jobID: "j1"}}}
	st := u.jobOutGet("j1")
	u.requestJobFull("j1")
	select {
	case msg := <-u.inbox:
		m, ok := msg.(jobOutMsg)
		if !ok || !m.full || m.seq != st.seq {
			t.Fatalf("整窗读取回投 = %+v", msg)
		}
		u.applyJobOut(m)
	case <-time.After(3 * time.Second):
		t.Fatal("查看全文未发起读取")
	}
	c := u.rawView.Load()
	if c == nil || !strings.Contains(c.title, "j1") || c.text != "full body" {
		t.Fatalf("次窗内容 = %+v", c)
	}

	// 缺失：用回退正文（完成报告）开窗。
	u.m.noteJobReport("job:j2", "saved report")
	u.m.blocks = append(u.m.blocks, block{kind: blockTool, chip: &toolChip{id: "c2", name: "job_run", jobID: "j2"}})
	u.jobOutGet("j2").missing = true
	u.requestJobFull("j2")
	c = u.rawView.Load()
	if c == nil || c.text != "saved report" {
		t.Fatalf("缺失时次窗 = %+v, want 完成报告", c)
	}
}

// TestJobOutputSyncFollowsOpenChipOnly 跟随器只在工具卡展开时跟踪：折叠不建缓存；
// 展开后每秒内只发起一趟，读到终态补读一次才停；定稿后不再读盘。
func TestJobOutputSyncFollowsOpenChipOnly(t *testing.T) {
	t.Parallel()
	j := &fakeJobPanel{
		jobs: []port.Job{{ID: "j1", Spec: port.JobSpec{Command: "go"}, Status: port.JobRunning, StartedAt: time.Now()}},
		logs: "$ run\nlive\n",
	}
	u := outUI(j)
	u.m.blocks = []block{{kind: blockTool, chip: &toolChip{id: "c1", name: "job_run", jobID: "j1"}}}
	gtx := testGtx()
	gtx.Now = time.Now()

	u.jobOutputSync(gtx) // 未展开：不建缓存不读
	if len(u.jobOuts) != 0 || len(u.inbox) != 0 {
		t.Fatalf("折叠态不该跟踪: outs=%d inbox=%d", len(u.jobOuts), len(u.inbox))
	}
	u.chipOpen = map[int]bool{0: true}
	u.jobOutputSync(gtx)
	st := u.jobOuts["j1"]
	if st == nil || !st.busy {
		t.Fatalf("展开后未发起读取: %+v", st)
	}
	// 同一秒内再调不重复发起：只有一趟回投。
	waitUntil(t, "首趟读取回投", func() bool { return len(u.inbox) == 1 })
	u.jobOutputSync(gtx)
	time.Sleep(50 * time.Millisecond)
	if len(u.inbox) != 1 {
		t.Fatalf("1s 内应只发起一趟，实际 inbox=%d", len(u.inbox))
	}
	u.applyJobOut(recvJobOut(t, u))
	if st.text != "live" || st.terminal || !u.jobOutFollowing() {
		t.Fatalf("运行回投后 = %+v following=%v", st, u.jobOutFollowing())
	}
	// 任务结束：下一拍读到终态（terminal），再下一拍补读定稿（exited）。
	j.setDone("j1", "$ run\nlive\nfinal\n[exit code=0 status=done]\n")
	gtx.Now = gtx.Now.Add(2 * time.Second)
	u.jobOutputSync(gtx)
	u.applyJobOut(recvJobOut(t, u))
	if !st.terminal || st.exited || st.text != "live\nfinal" {
		t.Fatalf("首次终态 = %+v", st)
	}
	gtx.Now = gtx.Now.Add(2 * time.Second)
	u.jobOutputSync(gtx)
	u.applyJobOut(recvJobOut(t, u))
	if !st.exited || u.jobOutFollowing() {
		t.Fatalf("二次终态未定稿: %+v following=%v", st, u.jobOutFollowing())
	}
	// 定稿后不读盘。
	gtx.Now = gtx.Now.Add(2 * time.Second)
	u.jobOutputSync(gtx)
	if len(u.inbox) != 0 {
		t.Fatalf("定稿后仍在读取: inbox=%d", len(u.inbox))
	}
}

// TestJobOutputSyncFollowsPanelSelection 面板展开选中任务时同样纳入跟踪。
func TestJobOutputSyncFollowsPanelSelection(t *testing.T) {
	t.Parallel()
	j := &fakeJobPanel{
		jobs: []port.Job{{ID: "j1", Status: port.JobRunning, StartedAt: time.Now()}},
		logs: "panel\n",
	}
	u := outUI(j)
	u.jpanel.open = true
	u.jpanel.sel = "j:j1"
	gtx := testGtx()
	gtx.Now = time.Now()
	u.jobOutputSync(gtx)
	st := u.jobOuts["j1"]
	if st == nil || !st.busy {
		t.Fatalf("面板选中未跟踪: %+v", st)
	}
	u.applyJobOut(recvJobOut(t, u))
	if st.text != "panel" {
		t.Fatalf("面板选中输出 = %q", st.text)
	}
	// 面板日志块优先用同一份缓存。
	if _, lines := u.jobLogText(); len(lines) != 1 || lines[0] != "panel" {
		t.Fatalf("面板日志未用缓存: %v", lines)
	}
}

// recvJobOut 等一趟跟随器读取回投。
func recvJobOut(t *testing.T, u *UI) jobOutMsg {
	t.Helper()
	select {
	case msg := <-u.inbox:
		m, ok := msg.(jobOutMsg)
		if !ok {
			t.Fatalf("回投类型 = %T", msg)
		}
		return m
	case <-time.After(3 * time.Second):
		t.Fatal("等待跟随器回投超时")
		return jobOutMsg{}
	}
}

// TestAttachToolResultBindsJobID 结果带 job_id 时：既有 chip 记下任务并写 jobIDs；
// 找不到调用 chip 时兜底新建也带 id 与任务；replay 从 ToolPart.JobID 认回任务。
func TestAttachToolResultBindsJobID(t *testing.T) {
	t.Parallel()
	u := newEditUI()
	m := newModel(u)
	m.addToolCall(tool.Call{ID: "c1", Name: "job_run", Args: json.RawMessage(`{}`)})
	m.attachToolResult(tool.Result{CallID: "c1", OK: true, Output: "started", JobID: "j1"})
	c := m.blocks[0].chip
	if c.jobID != "j1" || m.jobIDs["c1"] != "j1" || !c.done || !c.ok {
		t.Fatalf("绑定后 chip = %+v jobIDs = %v", c, m.jobIDs)
	}
	// 无调用 chip 的迟到结果：兜底 chip 也带调用 ID 与任务。
	m.attachToolResult(tool.Result{CallID: "c2", OK: true, Output: "later", JobID: "j2"})
	last := m.blocks[len(m.blocks)-1].chip
	if last == nil || last.id != "c2" || last.jobID != "j2" || m.jobIDs["c2"] != "j2" {
		t.Fatalf("兜底 chip = %+v", last)
	}

	// replay：ToolPart.JobID 绑定到 chip 与 jobIDs。
	m2 := newModel(u)
	m2.replay(conversation.Message{
		ID: "a1", Role: conversation.RoleAssistant, Outcome: conversation.OutcomeDone,
		Content: []conversation.Part{{
			Kind: conversation.PartTool,
			Tool: &conversation.ToolPart{
				CallID: "c3", Name: "job_wait", JobID: "j3",
				Result: &tool.Result{CallID: "c3", OK: true, Output: "done", JobID: "j3"},
			},
		}},
	})
	if len(m2.blocks) != 1 || m2.blocks[0].chip == nil {
		t.Fatalf("replay 块 = %+v", m2.blocks)
	}
	rc := m2.blocks[0].chip
	if rc.id != "c3" || rc.jobID != "j3" || m2.jobIDs["c3"] != "j3" || !rc.done {
		t.Fatalf("replay chip = %+v jobIDs = %v", rc, m2.jobIDs)
	}
}

// TestNoteJobReportCachesCompletionReport 任务完成报告（source=job:<id>）另外缓存到
// jobReports，普通注入不缓存；轮内注入分片同样缓存。
func TestNoteJobReportCachesCompletionReport(t *testing.T) {
	t.Parallel()
	u := newEditUI()
	m := newModel(u)
	m.addInject("job j1 finished report", "job:j1", false)
	m.addInject("plain context note", "memory", false)
	if m.jobReports["j1"] != "job j1 finished report" {
		t.Fatalf("jobReports = %v", m.jobReports)
	}
	if _, ok := m.jobReports["memory"]; ok {
		t.Fatal("非任务来源不该进 jobReports")
	}
	m.addInjectPart(conversation.InjectPart{
		Source: "job:j2",
		Parts:  []conversation.Part{{Kind: conversation.PartText, Text: "part report"}},
	})
	if m.jobReports["j2"] != "part report" {
		t.Fatalf("轮内注入报告未缓存: %v", m.jobReports)
	}
}

// TestChipCopyAndRawIncludeJobOutput 复制文本与查看原文都带关联任务的输出与任务 ID
// （结果里已有同一段输出时不重复追加）。
func TestChipCopyAndRawIncludeJobOutput(t *testing.T) {
	t.Parallel()
	u := outUI(nil)
	st := u.jobOutGet("j1")
	st.hasJob = true
	st.job = port.Job{ID: "j1", Status: port.JobRunning, StartedAt: time.Now()}
	st.text = "job output line"
	c := &toolChip{id: "c1", name: "job_run", args: `{"command":"run"}`, jobID: "j1", done: true, ok: true, result: "receipt"}
	copyText := u.chipCopyText(c)
	if !strings.Contains(copyText, "job output line") {
		t.Fatalf("复制文本缺任务输出: %q", copyText)
	}
	// 结果里已经包含同一段输出：不重复写第二份。
	c.result = "receipt\njob output line"
	if got := strings.Count(u.chipCopyText(c), "job output line"); got != 1 {
		t.Fatalf("输出重复出现 %d 次: %q", got, u.chipCopyText(c))
	}
	raw := u.chipRaw(c)
	var got struct {
		Tool      string `json:"tool"`
		JobID     string `json:"job_id"`
		JobOutput string `json:"job_output"`
	}
	if err := json.Unmarshal([]byte(raw.text), &got); err != nil {
		t.Fatalf("原文不是合法 JSON: %v (%q)", err, raw.text)
	}
	if got.Tool != "job_run" || got.JobID != "j1" || got.JobOutput != "job output line" {
		t.Fatalf("原文内容 = %+v", got)
	}
	// 任务记录缺失：不带旧输出（不让复制/原文兜出过期内容）。
	st.missing = true
	if got := u.chipJobOutput(c); got != "" {
		t.Fatalf("缺失任务仍有输出: %q", got)
	}
}

// TestJobOutBoxLimitsHeight 输出区限高：行数超出预览容量时只铺末尾若干行并让出一行给
// 「查看全文」按钮（含按钮的总高仍等于预览限高）；短输出全部铺开。
func TestJobOutBoxLimitsHeight(t *testing.T) {
	t.Parallel()
	u := outUI(nil)
	u.th = testTheme()
	u.m.blocks = []block{{kind: blockTool, chip: &toolChip{id: "c1", name: "job_run", jobID: "j1"}}}
	u.chipJobCtl(0)
	gtx := testGtx()
	gtx.Constraints = layout.Constraints{Max: image.Pt(400, 2000)}
	pad := gtx.Dp(6)
	lineH := gtx.Dp(jobOutLineDp)
	short := u.jobOutBox(gtx, 0, "a\nb", false)
	if short.Size.Y != 2*pad+2*lineH {
		t.Fatalf("短输出高 = %d, want %d", short.Size.Y, 2*pad+2*lineH)
	}
	vis := (gtx.Dp(jobOutPreviewDp) - 2*pad) / lineH
	many := strings.Repeat("line\n", vis+5)
	long := u.jobOutBox(gtx, 0, strings.TrimRight(many, "\n"), false)
	if long.Size.Y != 2*pad+vis*lineH {
		t.Fatalf("长输出高 = %d, want %d", long.Size.Y, 2*pad+vis*lineH)
	}
	if long.Size.Y <= short.Size.Y {
		t.Fatalf("长输出高 %d 应大于短输出 %d", long.Size.Y, short.Size.Y)
	}
}
