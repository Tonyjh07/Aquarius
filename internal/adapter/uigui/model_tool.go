package uigui

// 工具分片与确认回路：命令投递、chip 增删与结果回填、确认问答与回显。

import (
	"strings"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/adapter/uicommon"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// submitCommand 投递一条命令且**不入转写块**（D81 分叉按钮）：与 model.submit 同走
// `inCh`（壳内不旁路内核，同 D72/D73 菜单规则），区别仅在不回显——按钮不是用户输入，
// 转写里写一行 `/goto <ulid>` 是噪音。返回 false = 输入缓冲满（点击丢弃，调用方给提示）。
//
// 但**返回文本仍要归处**（D265）：记下命令行，结果回来时归进命令折叠条——否则结果会以
// 纯文本行的样子落在一轮回答后面，与助手气泡同底板，看着像模型说的话。
func (m *model) submitCommand(line string) bool {
	select {
	case m.u.inCh <- parseInput(line):
		m.pendingCmd = line
		return true
	default:
		return false
	}
}

// addToolCall 新开一个工具调用 chip（D67：调用/确认/结果合并，默认折叠）。
func (m *model) addToolCall(call tool.Call) {
	c := &toolChip{
		id:   call.ID,
		name: call.Name,
		args: sanitizeControl(string(call.Args)),
	}
	if m.jobIDs != nil {
		c.jobID = m.jobIDs[call.ID]
	}
	m.blocks = append(m.blocks, block{kind: blockTool, chip: c})
}

// bindJobCall 记录工具调用关联的任务 ID（工具侧通知；迟到通知也回填到已有 chip）。
func (m *model) bindJobCall(callID tool.CallID, id port.JobID) {
	if callID == "" || id == "" {
		return
	}
	m.noteJobID(callID, id)
	for i := len(m.blocks) - 1; i >= 0; i-- {
		if c := m.blocks[i].chip; c != nil && c.id == callID {
			c.jobID = id
			return
		}
	}
}

// attachToolResult 按 CallID 回填最新匹配 chip（D67；并行调用交错不错配）；
// 找不到（历史截断等）则新开结果 chip 兜底。结果里带的任务 ID 一并绑到 chip
// 与 jobIDs（replay 与实时两条路都由此认回任务）。
func (m *model) attachToolResult(r tool.Result) {
	jobID := port.JobID(r.JobID)
	for i := len(m.blocks) - 1; i >= 0; i-- {
		c := m.blocks[i].chip
		if c == nil || c.id != r.CallID {
			continue
		}
		c.done, c.ok = true, r.OK
		if r.OK {
			c.result = sanitizeControl(r.Output)
		} else {
			c.result = sanitizeControl(r.Err)
		}
		if jobID != "" {
			c.jobID = jobID
			m.noteJobID(r.CallID, jobID)
		}
		c.images = append(c.images, r.Images...) // D207：工具产出的图进 chip 展开体
		return
	}
	m.blocks = append(m.blocks, block{kind: blockTool, chip: &toolChip{
		id:     r.CallID,
		jobID:  jobID,
		done:   true,
		ok:     r.OK,
		result: sanitizeControl(resultText(r)),
		images: append([]tool.ImageRef(nil), r.Images...),
	}})
	if jobID != "" {
		m.noteJobID(r.CallID, jobID)
	}
}

// noteJobID 记下工具调用与任务的绑定（空值不记；调用 ID 为空不记）。
func (m *model) noteJobID(callID tool.CallID, id port.JobID) {
	if callID == "" || id == "" {
		return
	}
	if m.jobIDs == nil {
		m.jobIDs = map[tool.CallID]port.JobID{}
	}
	m.jobIDs[callID] = id
}

// resultText 取结果文本（ok = 输出，!ok = 错误）。
func resultText(r tool.Result) string {
	if r.OK {
		return r.Output
	}
	return r.Err
}

// closeOpenChips 收口所有未完成 chip（commit 时：取消/异常收尾没有结果事件，D67）。
func (m *model) closeOpenChips() {
	for i := range m.blocks {
		if c := m.blocks[i].chip; c != nil && !c.done {
			c.done = true
			c.ok = false
			c.result = i18n.T("ui.chat.tool_not_returned")
		}
	}
}

// startConfirm 打开确认态（无会话上下文的老入口，归属当前前台；测试与旧路径使用）。
func (m *model) startConfirm(req port.ConfirmRequest, reply chan port.ConfirmAnswer) {
	m.startConfirmFor("", req, reply)
}

// startConfirmFor 打开确认态（Confirm 投递；输入栏切按钮组，§15.2）。
// session 为请求归属会话：只有当前焦点会话（或焦点未知/会话为空）的确认才进前台
// 输入栏与转写；非焦点会话的确认停放在 parkedConfirms，等切到该会话再恢复。
// 工具权限确认（问句含工具名且最新 chip 未完成）并入该 chip（D67）；
// 其余（/rm 二次确认等）保持独立文本行。
// 已有确认在等应答时，新来的排进队列（并行调用会同时举手），不顶掉当前这条。
func (m *model) startConfirmFor(session conversation.ID, req port.ConfirmRequest, reply chan port.ConfirmAnswer) {
	m.startConfirmWithCall(session, req, reply, nil)
}

// startConfirmWithCall 同 startConfirmFor，另带 UI.Confirm 的前台门控（call 可为 nil）。
func (m *model) startConfirmWithCall(session conversation.ID, req port.ConfirmRequest, reply chan port.ConfirmAnswer, call *confirmCall) {
	pc := &pendingConfirm{
		prompt:  sanitizeControl(req.Prompt),
		reply:   reply,
		req:     req,
		session: session,
		call:    call,
		chip:    -1,
		bi:      -1,
	}
	pc.line = confirmLine(pc.prompt)
	if !m.confirmInFocus(session) {
		if m.parkedConfirms == nil {
			m.parkedConfirms = map[conversation.ID][]*pendingConfirm{}
		}
		m.parkedConfirms[session] = append(m.parkedConfirms[session], pc)
		return
	}
	// 归属先认下来：排队期间块序不变，轮到它时按这个序回填问答。
	if i := m.reopenChipFor(req.Tool); i >= 0 {
		// D282：同一件请求又回来了（选档位后被判 Ask）——沿用那块 chip，只换问句。
		pc.chip = i
		m.blocks[i].chip.confirmQ = pc.prompt
		m.blocks[i].chip.confirmA = ""
	} else if i := m.openChipFor(req.Tool); i >= 0 {
		pc.chip = i
		m.blocks[i].chip.confirmQ = pc.prompt
	}
	if m.confirm != nil { // 前一条还等着回答：排队，问句与按钮等轮到它再换
		m.confirmQueue = append(m.confirmQueue, pc)
		return
	}
	m.activateConfirm(pc)
}

// confirmInFocus 该会话的确认是否应进前台；焦点未知或请求无会话上下文按前台处理。
func (m *model) confirmInFocus(session conversation.ID) bool {
	return session == "" || m.focusSession == "" || session == m.focusSession
}

// setFocusSession 活动投影的焦点会话变化：旧焦点会话的前台确认停放到后台，
// 新焦点会话停放的确认恢复进前台队列。仅事件循环 goroutine 调用。
func (m *model) setFocusSession(id conversation.ID) {
	if m.focusSession == id {
		return
	}
	m.focusSession = id
	all := make([]*pendingConfirm, 0, 1+len(m.confirmQueue))
	if m.confirm != nil {
		all = append(all, m.confirm)
	}
	for _, pc := range m.confirmQueue {
		if pc != nil {
			all = append(all, pc)
		}
	}
	hadActive := m.confirm != nil
	m.confirm = nil
	m.confirmChip = -1
	m.confirmQueue = nil
	m.u.levelPickOpen = false
	if hadActive {
		m.u.publishConfirm(nil)
	}
	var kept []*pendingConfirm
	for _, pc := range all {
		pc.call.setActive(false)
		pc.chip = -1
		pc.bi, pc.ci = -1, -1
		if pc.session == "" || pc.session == id {
			kept = append(kept, pc)
			continue
		}
		if m.parkedConfirms == nil {
			m.parkedConfirms = map[conversation.ID][]*pendingConfirm{}
		}
		m.parkedConfirms[pc.session] = append(m.parkedConfirms[pc.session], pc)
	}
	if id != "" && m.parkedConfirms != nil {
		if parked := m.parkedConfirms[id]; len(parked) > 0 {
			delete(m.parkedConfirms, id)
			for _, pc := range parked {
				pc.chip = -1
				pc.bi, pc.ci = -1, -1
				kept = append(kept, pc)
			}
		}
	}
	if len(kept) > 0 {
		m.confirmQueue = append(m.confirmQueue, kept[1:]...)
		m.activateConfirm(kept[0])
	}
}

// activateConfirm 把一条确认推到前台（输入栏按钮组、原因框、跨窗投影、转写行）。
// 每次重新上台都换一份新的跨窗投影响应身份，避免旧的迟到应答误落到这次确认上。
func (m *model) activateConfirm(pc *pendingConfirm) {
	pc.share = &confirmShare{prompt: pc.prompt}
	m.presentConfirm(pc)
}

// presentConfirm 把已选定的确认画到当前前台（activate 与清屏重登记共用）。
func (m *model) presentConfirm(pc *pendingConfirm) {
	m.confirm = pc
	m.confirmChip = pc.chip
	pc.call.setActive(true)
	if pc.share == nil {
		pc.share = &confirmShare{prompt: pc.prompt}
	}
	// D157：发布跨窗投影（历史窗据此画同步确认弹窗；窗口未开则只存快照）。
	m.u.publishConfirm(pc.share)
	m.u.reasonEd.SetText("")  // D86：原因框清空待填
	m.u.reasonFocus = true    // 焦点让入原因框（主编辑器确认态隐藏，D63 一次性规则）
	m.u.levelPickOpen = false // D282：换一次确认 = 档位列表收起（旧列表不该跟到新问句上）
	if pc.chip < 0 {
		// 没有 chip 承载（脚本内并行调用、命令确认）：并进确认折叠条，收起只报数与成败。
		if pc.bi < 0 || pc.bi >= len(m.blocks) {
			pc.bi, pc.ci = m.addConfirmEntry(pc.line)
		}
	}
}

// confirmLine 转写行的问句文本：空白压平，**保留全文**（展开的确认条按宽度折行）。
// 问句是这一条要批准的究竟是什么，截掉后半句会让「总是询问 + 无人值守」这类长句只剩
// 前半截（用户截图实测）。收起态不铺问句，故全文不会把转写区顶满；用户点开或正在等
// 答复（自动展开）时读到的必须是完整一句。
func confirmLine(prompt string) string {
	return strings.Join(strings.Fields(prompt), " ")
}

// reopenChipFor 刚答过又立刻回来的同一次确认（D282 直选档位 → 判 Ask → 回到确认态）：
// 只看最新一块，且最新一块必须留过一版问答。不跨块向前找——并行调用里找错 chip 会把问句
// 贴到另一次调用上。
func (m *model) reopenChipFor(name string) int {
	if name == "" || len(m.blocks) == 0 {
		return -1
	}
	i := len(m.blocks) - 1
	c := m.blocks[i].chip
	if c == nil || c.done || c.name != name || c.confirmQ == "" {
		return -1
	}
	return i
}

// openChipFor 确认归属的最新未完成 chip（D67）：读请求里的工具名精确匹配。
// 命令确认（/rm、插件授权）没有工具名，不并入，保持独立文本行。
func (m *model) openChipFor(name string) int {
	if name == "" {
		return -1
	}
	for i := len(m.blocks) - 1; i >= 0; i-- {
		c := m.blocks[i].chip
		if c == nil {
			continue
		}
		if !c.done && c.confirmQ == "" && c.name == name {
			return i
		}
		return -1
	}
	return -1
}

// replyConfirm 应答进行中的确认（缓冲 1 + default：取消后迟到的应答不阻塞）。
// chip 确认把问答留痕在 chip 内（D67）；其余保持文本行回显。两条路径都必须把应答
// 送回 runner（否则权限等待永不解除）。
// 队列里还有下一条时直接接上：并行调用的确认逐条问，不把后面的丢在待确认里没人问。
func (m *model) replyConfirm(ans port.ConfirmAnswer) {
	if m.confirm == nil {
		return
	}
	pc := m.confirm
	pc.call.setActive(false)
	if pc.chip >= 0 && pc.chip < len(m.blocks) {
		if c := m.blocks[pc.chip].chip; c != nil && c.confirmQ != "" {
			c.confirmA = confirmEcho(ans) // D86：允许 / 拒绝 / 拒绝：<原因>
		}
	}
	m.confirm = nil
	m.confirmChip = -1
	m.u.levelPickOpen = false // D282：答完即收档位列表，不留一张浮卡在下一轮上
	if pc.chip < 0 {
		m.echoConfirmEntry(pc, ans)
	}
	if next := m.takeConfirm(); next != nil {
		m.activateConfirm(next) // 投影直接换成下一条，中间不撤（否则历史窗会闪一下空弹窗）
	} else {
		m.u.publishConfirm(nil) // D157：收尾即撤下跨窗投影（历史窗下一帧收起弹窗）
	}
	select {
	case pc.reply <- ans:
	default:
	}
}

// takeConfirm 取队列里的下一条确认（无则 nil，并收掉空队列）。
func (m *model) takeConfirm() *pendingConfirm {
	for len(m.confirmQueue) > 0 {
		pc := m.confirmQueue[0]
		m.confirmQueue = m.confirmQueue[1:]
		if pc != nil {
			return pc
		}
	}
	m.confirmQueue = nil
	return nil
}

// dropConfirms 丢掉前台进行中与排队的确认（不含后台停放的；老入口/无会话过滤）。
func (m *model) dropConfirms() {
	m.dropConfirmsMatching(func(*pendingConfirm) bool { return true })
}

// dropConfirmsFor 只丢属于 session 的前台确认（本轮收尾：该会话没有工具在等答复了）。
// 其他会话停放或排队的确认保留。
func (m *model) dropConfirmsFor(session conversation.ID) {
	if m.focusSession == "" || session == "" {
		m.dropConfirms()
		return
	}
	m.dropConfirmsMatching(func(pc *pendingConfirm) bool {
		return pc.session == "" || pc.session == session
	})
}

// dropConfirmsMatching 丢掉满足 match 的前台确认；前台上那条已在确认条里落过项：
// 改写成「未作答」，否则那一行会永远挂在「待答 1」上。只清界面状态，不回射应答。
func (m *model) dropConfirmsMatching(match func(*pendingConfirm) bool) {
	if m.confirm == nil && len(m.confirmQueue) == 0 {
		return
	}
	activeDropped := false
	if pc := m.confirm; pc != nil && match(pc) {
		pc.call.setActive(false)
		m.markConfirmUnanswered(pc)
		m.confirm = nil
		m.confirmChip = -1
		m.u.levelPickOpen = false
		activeDropped = true
	}
	if len(m.confirmQueue) > 0 {
		kept := m.confirmQueue[:0]
		for _, pc := range m.confirmQueue {
			if pc == nil || match(pc) {
				continue
			}
			kept = append(kept, pc)
		}
		if len(kept) == 0 {
			m.confirmQueue = nil
		} else {
			m.confirmQueue = kept
		}
	}
	if activeDropped {
		if next := m.takeConfirm(); next != nil {
			m.activateConfirm(next)
		} else {
			m.u.publishConfirm(nil)
		}
	} else if m.confirm == nil && len(m.confirmQueue) == 0 {
		m.u.publishConfirm(nil)
	}
}

// markConfirmUnanswered 把前台确认条里那条未答项改写成「未作答」。
func (m *model) markConfirmUnanswered(pc *pendingConfirm) {
	if pc == nil || pc.chip >= 0 || pc.bi < 0 || pc.bi >= len(m.blocks) {
		return
	}
	if es := m.blocks[pc.bi].confirms; pc.ci >= 0 && pc.ci < len(es) && es[pc.ci].a == "" {
		es[pc.ci].a = i18n.T("ui.confirm.strip_unanswered")
		es[pc.ci].silent = true
	}
}

// resetConfirmsForClear 清屏后重绑前台确认（块序已重排）：不丢确认，只清掉它们
// 与旧转写块的绑定并把前台那条重新登记到新转写区；后台停放确认原样保留。
func (m *model) resetConfirmsForClear() {
	if m.confirm == nil && len(m.confirmQueue) == 0 {
		return
	}
	if pc := m.confirm; pc != nil {
		pc.chip = -1
		pc.bi, pc.ci = -1, -1
	}
	for _, pc := range m.confirmQueue {
		if pc != nil {
			pc.chip = -1
			pc.bi, pc.ci = -1, -1
		}
	}
	if pc := m.confirm; pc != nil {
		m.presentConfirm(pc)
	}
}

// abortConfirm 撤下被外部取消的那条确认（按 reply 通道认人，不动队列里其他确认）。
// 不记允许/拒绝，只在原来的位置留一句「已由其他端处理」，避免看起来像没发生过。
func (m *model) abortConfirm(reply chan port.ConfirmAnswer) {
	note := i18n.T("ui.confirm.strip_remote")
	dropEntry := func(pc *pendingConfirm) {
		if pc == nil {
			return
		}
		if pc.chip >= 0 && pc.chip < len(m.blocks) {
			if c := m.blocks[pc.chip].chip; c != nil && c.confirmQ != "" {
				c.confirmA = note
			}
		}
		if pc.chip < 0 && pc.bi >= 0 && pc.bi < len(m.blocks) {
			if es := m.blocks[pc.bi].confirms; pc.ci >= 0 && pc.ci < len(es) && es[pc.ci].a == "" {
				es[pc.ci].a = note
				es[pc.ci].silent = true
			}
		}
	}
	if m.confirm != nil && m.confirm.reply == reply {
		m.confirm.call.setActive(false)
		dropEntry(m.confirm)
		m.confirm = nil
		m.confirmChip = -1
		m.u.levelPickOpen = false
		if next := m.takeConfirm(); next != nil {
			m.activateConfirm(next)
		} else {
			m.u.publishConfirm(nil)
		}
		return
	}
	for i, pc := range m.confirmQueue {
		if pc != nil && pc.reply == reply {
			dropEntry(pc)
			m.confirmQueue = append(m.confirmQueue[:i], m.confirmQueue[i+1:]...)
			return
		}
	}
	for id, list := range m.parkedConfirms {
		for i, pc := range list {
			if pc == nil || pc.reply != reply {
				continue
			}
			dropEntry(pc)
			list = append(list[:i], list[i+1:]...)
			if len(list) == 0 {
				delete(m.parkedConfirms, id)
			} else {
				m.parkedConfirms[id] = list
			}
			return
		}
	}
}

// confirmEcho 应答回显文案（D86/D282）：改档位 / 允许 / 拒绝 / 拒绝：<原因>（原因消毒
// 同问句；Allow 时忽略原因）。chip confirmA 与 plain 行回显共用。
func confirmEcho(ans port.ConfirmAnswer) string {
	if lv := strings.TrimSpace(ans.Level); lv != "" {
		// 只记「选了哪档」：放没放行由 runner 按新档重判，可能紧接着又弹一次确认。
		return i18n.Tf("ui.confirm.level_echo", "level", lv)
	}
	if ans.Allow {
		if ans.Persist {
			// D282：点了「以后都允许」——回显要把这半句带上，否则用户看到的与点普通的
			// 允许一模一样，下次不再来问时用户会以为哪里坏了。
			return i18n.T("ui.confirm.always_echo")
		}
		return i18n.T("ui.common.allow")
	}
	if r := sanitizeControl(strings.TrimSpace(ans.Reason)); r != "" {
		return i18n.Tf("ui.confirm.deny_with_reason", "reason", r)
	}
	return i18n.T("ui.common.deny")
}

// flushThink 把进行中的思维链落为定稿思考块（D34/§15.3：定稿带耗时毫秒）。
func (m *model) flushThink() {
	m.addThinkBlock(m.TakeThink())
}

// addThinkBlock 落一块定稿思考块（共用状态机的 FlushThink 出口；text = "" 时不落）。
func (m *model) addThinkBlock(text string) {
	if text == "" {
		return
	}
	ms := 0
	if !m.thinkAt.IsZero() {
		ms = int(time.Since(m.thinkAt).Milliseconds())
	}
	m.blocks = append(m.blocks, block{kind: blockThinking, text: text, ms: ms})
	m.thinkAt = time.Time{}
}

// flushDraftSegment 工具边界把流式草稿落为正文气泡（D95 Turn 粒度）。
func (m *model) flushDraftSegment() {
	m.addDraftSegment(m.TakeDraftSegment())
}

// addDraftSegment 落一块正文草稿段并记入待调和清单（共用状态机的 FlushSegment 出口）：
// 块先不带节点 ID（提交调和时回填权威文本并盖章），raw = "" 时不落块；草稿清空后
// 第 2 轮文本重新流式。
func (m *model) addDraftSegment(raw string) {
	if raw == "" {
		return
	}
	m.Flushed = append(m.Flushed, len(m.blocks))
	m.blocks = append(m.blocks, block{kind: blockAssistant, text: raw, part: -1}) // 段序提交调和时盖（D107④）
}

// add 追加定稿块。思考块缺省 ms=-1（回放无耗时；addThinkBlock 自行填）。
func (m *model) add(kind blockKind, text string) {
	m.addMsg(kind, text, "")
}

// addMsg 追加定稿块并记下其所源节点（D81：UI 据此在气泡下方画分叉编号；
// 空 id = 不参与分叉呈现，如命令输出/notice/思考块）。
func (m *model) addMsg(kind blockKind, text string, id conversation.MessageID) {
	if strings.TrimSpace(text) == "" {
		return
	}
	b := block{kind: kind, text: text, id: id, part: -1}
	if kind == blockThinking {
		b.ms = -1
	}
	m.blocks = append(m.blocks, b)
}

// addInject 追加注入块（D166）：来源/触发只作头部展示（D150 的实现事实）。
// 空正文的注入不落块——没有可读内容，头部单独成行只会制造噪声。
// 任务完成报告（source=job:<id>）另存一份，供工具卡在日志不可用时回填最终输出。
func (m *model) addInject(text, source string, trigger bool) {
	if strings.TrimSpace(text) == "" {
		return
	}
	m.noteJobReport(source, text)
	m.blocks = append(m.blocks, block{
		kind: blockInject, text: text, source: source, trigger: trigger, part: -1,
	})
}

// noteJobReport 记下一份任务完成报告（source=job:<id>）。
func (m *model) noteJobReport(source, text string) {
	id, ok := strings.CutPrefix(source, "job:")
	if !ok || id == "" {
		return
	}
	if m.jobReports == nil {
		m.jobReports = map[port.JobID]string{}
	}
	m.jobReports[port.JobID(id)] = text
}

// addInjectPart 轮内注入分片（INJECT）：与独立注入节点同一张折叠卡，来源取分片，
// 展开体不写触发状态；正文按纯文本呈现，附件只留可读占位。
func (m *model) addInjectPart(part conversation.InjectPart) {
	m.addInjectPartPart(&part)
}

func (m *model) addInjectPartPart(part *conversation.InjectPart) {
	if part == nil {
		return
	}
	text := uicommon.PartsText(part.Parts, uicommon.ImageNamed)
	if strings.TrimSpace(text) == "" {
		return
	}
	m.noteJobReport(part.Source, text)
	m.blocks = append(m.blocks, block{
		kind: blockInject, text: text, source: part.Source, inline: true, part: -1,
	})
}

// partsText 节点文本：文本分片直连，其余留占位（§4.2 多模态呈现 MVP）；
// 出口统一剥控制序列（提交内容是不可信模型输出，§9）。
// 思考分片不并入正文——回放路径单独渲染为思考块（D42）；
// 工具分片不并入正文——回放路径单独渲染为 chip（D95）。
// 实现与终端/TUI 共用（uicommon）；图片由真缩略图承载，正文只在无引用时留占位（D207）。
func partsText(parts []conversation.Part) string {
	return uicommon.PartsText(parts, uicommon.ImageWhenUnaddressable)
}

// appendPartText 把一个分片的呈现文本写入 b（partsText/切段共用规则）。
func appendPartText(b *strings.Builder, p conversation.Part) {
	uicommon.AppendPartText(b, p, uicommon.ImageWhenUnaddressable)
}

// sanitizeControl 剥除转义序列与控制字符（保留 \n\t；§9 不可信数据只渲染）。
// 实现在 internal/adapter/uicommon，四个消费方共用。
func sanitizeControl(s string) string {
	return uicommon.SanitizeControl(s, uicommon.KeepLayout)
}
