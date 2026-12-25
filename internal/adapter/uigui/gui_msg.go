package uigui

// 事件循环的桥接消息与分派：uiMsg 各类型、apply 与 drainInbox。

import (
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// uiMsg 桥接消息（事件循环消费）。
type uiMsg any

// 事件循环与外部世界的桥接消息。
type (
	// eventMsg Turn 事件（Emit 投递）。
	eventMsg struct{ ev port.Event }
	// sayMsg 纯文本行（Say 投递）。
	sayMsg struct{ text string }
	// inputMsg 注入一行提交（headless 测试与外部输入泵用；窗口侧走 model.submit）。
	inputMsg struct{ text string }
	// riskMsg 危险档确认请求（MODE-3）：菜单 / 托盘线程不能直接改界面状态，投到事件
	// 循环再开卡。level 是要切到的档（今天只有 full-access 会走这条路）。
	riskMsg struct{ level string }
	// editMsg 进入编辑态（D92/D97/D107 气泡右键编辑三方式经 shell 菜单分发投递）：目标
	// 节点 + 预填原文 + 修订方式（zero = Fresh）+ 正文分片序号（D107②，-1 = 缺省合段）；
	// D188 另带目标节点的已有附件快照（数据面 = port.TreeView.NodeAttachments）。
	// 提交/Esc 的生命周期见 model.editTarget 与 cancelEdit。
	editMsg struct {
		id   conversation.MessageID
		text string
		mode conversation.KeepMode
		part int
		atts []port.AttachmentView
	}
	// copyMsg 写剪贴板请求（D92 气泡菜单复制项经 shell 线程分发投递）：记账到
	// pendingCopy，下一帧经 gtx.Execute(clipboard.WriteCmd) 写入磁盘（剪贴板写入必须在
	// Gio 帧上下文执行，shell 线程不可直达）。
	copyMsg struct{ text string }
	// quoteMsg 引用请求（D98 气泡菜单「引用」经 shell 线程分发投递）：文本规则与复制
	// 一致（选区优先/整条渲染文本，D98①），Gio 侧经 quoteInto 追加引用块进输入框。
	quoteMsg struct{ text string }
	// attachMsg 文件选择框 / 拖拽的结果（D104/D186：shell 或平台线程 →
	// Gio inbox → 暂存列表；chip 呈现，发送随 Enter 走 Raw）。
	attachMsg struct{ paths []string }
	// pasteMsg 剪贴板贴图结果（D187）：ref = 已入附件库的引用，thumb = 缩略图
	// （nil = 解码超预算/失败，chip 回落回形针）；err / tooLarge / full 三选一 = 失败。
	pasteMsg struct {
		ref      *conversation.BlobRef
		thumb    *thumbSrc
		err      error
		tooLarge int64
		full     bool
	}
	// thumbMsg 路径附件的缩略图就绪（D187）：key = 暂存去重键（同一次输入的同一文件）。
	thumbMsg struct {
		key   string
		thumb *thumbSrc
	}
	// askMsg 提问请求（D184：ask_user 经 port.Asker 投递，输入栏原地展开成面板）。
	askMsg struct {
		req   port.AskRequest
		reply chan port.AskAnswer
	}
	// askDoneMsg 提问面板收尾（Ask 侧因取消/关窗自行收场时投递，撤下没人等的面板）。
	askDoneMsg struct{}
	// confirmMsg 确认请求（Confirm 投递；session = 请求归属会话，空 = 无会话上下文的老路径）。
	confirmMsg struct {
		session conversation.ID
		req     port.ConfirmRequest
		reply   chan port.ConfirmAnswer
		call    *confirmCall
	}
	// confirmResultMsg Confirm 侧自行得出应答后的确认态收尾（关态 + 记转写）。
	// share 非空 = 次窗（历史窗确认弹窗）的应答，其指针身份须与当前确认一致才生效（D157）。
	// reply 非空 = UI.Confirm 从前台输入通道读到的文本应答：模型核对当前确认身份，
	// 失配时把 input 退回 deferred 并通过 ack 告知未受理。
	confirmResultMsg struct {
		ans   port.ConfirmAnswer
		share *confirmShare
		reply chan port.ConfirmAnswer
		input *port.UserInput
		ack   chan bool
	}
	// confirmCancelMsg 确认被外部取消（如控制台先答）：撤下没人等的确认态，不记拒绝。
	confirmCancelMsg struct {
		reply chan port.ConfirmAnswer
	}
	// drainMsg 排空标记（Close 投递：处理到该标记即代表此前 post 全部落进状态机）。
	drainMsg struct{ done chan struct{} }
	// eofMsg 输入流结束（关窗/外部泵投递；err 非空 = 读取错误，Next 原样上抛）。
	eofMsg struct{ err error }
	// quitMsg 结束事件循环（Close 在 drain 之后投递）。
	quitMsg struct{}
	// showExpandMsg 呼出（托盘/快捷键从隐藏唤起）：展开输入栏 + 焦点入栏（§15.1）。
	showExpandMsg struct{}
	// openImageMsg 打开图片预览（D379）：历史窗分片页点缩略图。开窗动作归主窗事件
	// 循环——历史窗 goroutine 只能投递，不能直接动 wins。
	openImageMsg struct{ ref imgRef }
	// toggleExpandMsg 快捷键在窗口可见时：展开 ↔ 收起互切（§15.1）。
	toggleExpandMsg struct{}
	// themeMsg 主题档与配色预设切换（设置窗保存/启动校正；mode = system|light|dark，
	// preset = aqua|amber|forest|plum；空 preset = 沿用当前预设）。
	themeMsg struct {
		mode   string
		preset string
	}
	// sysThemeMsg 系统深浅变化（主窗 WM_SETTINGCHANGE 广播 → 仅 system 档重解析）。
	sysThemeMsg struct{}
	// jobCallMsg 工具调用绑定了任务（TASK：运行中的聊天工具卡显示转后台/停止按钮）。
	jobCallMsg struct {
		callID tool.CallID
		jobID  port.JobID
	}
	// jobWaitMsg 等待上报（TASKUI：job_run / job_wait 进入或离开阻塞等待，等待条数据源）。
	jobWaitMsg struct {
		session conversation.ID
		callID  tool.CallID
		job     port.Job
		waiting bool
	}
	// jobOutMsg 工具卡输出跟随器的一次读取回投（Status + 日志尾部；full = 查看全文整窗）。
	jobOutMsg struct {
		id     port.JobID
		seq    int
		full   bool
		job    port.Job
		jobErr error
		text   string
		logErr error
	}
	// voiceMsg 语音键结果（D179）：text = 转写文本（回填输入框、不自动发送）；
	// err 非空 = 录音/转写失败（状态行提示）。
	voiceMsg struct {
		text string
		err  error
	}
	// activityMsg 活动投影更新（watchActivity 投递；变化才投）。
	activityMsg struct{ snap ActivitySnapshot }
	// viewedMsg 打开/操作会话清待查看（历史窗/主窗投递）。
	viewedMsg struct{ id conversation.ID }
)

// routeEvent 先拦下「不进转写」的那几类事件：上下文全文（§7.1）与插件面板（D346）。
// 返回 true = 已消费，不再交给转写模型。
//
// 单独拎出来是因为 apply 已经顶到函数长度上限：再往里塞几条 if，那个数字就要往上抬，
// 而它抬上去之后下一个人就没有约束了。
func (u *UI) routeEvent(ev port.Event) bool {
	// 上下文全文走次窗，不进转写：一份十几万字符的排查材料，进转写区会把 markdown 解析
	// 与逐行选区一起拖进来。内容已先行写入磁盘，忽略也无损。
	if cv, ok := ev.(port.TextViewEvent); ok {
		u.showTextView(cv)
		return true
	}
	// 插件面板：事件里只有目标，内容由面板窗自己拉（拉模式）。
	if ov, ok := ev.(port.OpenViewEvent); ok {
		u.showPluginView(ov)
		return true
	}
	if cv, ok := ev.(port.CloseViewEvent); ok {
		u.closePluginView(cv.Plugin)
		return true
	}
	// 插件后台变化请求重绘：只标对应 (plugin, view) 的已开面板窗，下一帧合并重取一次。
	if rv, ok := ev.(port.RefreshViewEvent); ok {
		u.wins.refreshView(rv.Plugin, rv.ViewID)
		return true
	}
	return false
}

// applyConfirmResult 处理 Confirm 侧得出的确认应答。
// 带 reply 身份的是前台文本应答：核对当前确认身份，失配则把输入退回 deferred；
// 带 share 身份的是历史窗弹窗应答：只对同一次确认生效；两者皆无按全局前台应答。
func (u *UI) applyConfirmResult(m confirmResultMsg) {
	if m.reply != nil {
		if u.m.confirm == nil || u.m.confirm.reply != m.reply {
			if m.input != nil {
				u.deferInput(*m.input)
			}
			if m.ack != nil {
				m.ack <- false
			}
			return
		}
		u.m.replyConfirm(m.ans)
		if m.ack != nil {
			m.ack <- true
		}
		return
	}
	// D157：历史窗弹窗的迟到应答不误答刚好新起的下一条确认。
	if m.share != nil && (u.m.confirm == nil || u.m.confirm.share != m.share) {
		return
	}
	u.m.replyConfirm(m.ans)
}

// apply 把桥接消息应用到状态机（仅事件循环 goroutine 调用）；false = 循环应退出。
func (u *UI) apply(msg uiMsg) bool {
	switch m := msg.(type) {
	case eventMsg:
		if u.routeEvent(m.ev) {
			break
		}
		u.m.handleEvent(m.ev)
	case sayMsg:
		u.sayAndNotify(m.text)
	case jobErrMsg:
		u.m.addErr(m.text) // 面板动作失败：「点了没反应」是最坏的回执
	case jobCallMsg:
		u.m.bindJobCall(m.callID, m.jobID)
	case jobWaitMsg:
		u.applyJobWait(m)
	case jobOutMsg:
		u.applyJobOut(m)
	case inputMsg:
		u.m.submit(m.text)
	case riskMsg:
		u.beginExpand() // 卡只在展开态画：从球上右键唤出菜单时先展开，否则卡开了看不见
		u.askPermRisk(m.level)
	case editMsg:
		// D92/D97 编辑态入口：预填原文 + 修订方式 + 焦点入编辑框（同唤出规则——layout
		// 次帧执行 FocusCmd）；提交/Esc 的收尾见 model.submit 与 cancelEdit。
		// D106 修订⑷：多行原文先展开再预填（SingleLine=false 下 SetText 保真——
		// 原顺序会在进入编辑态就压平换行）。
		u.flushDraft() // DRAFT（D397）：抢在 editTarget 置位之前把框里那半句落盘（之后它就不算草稿）
		u.m.editTarget = m.id
		u.m.editMode = m.mode
		u.m.editPart = m.part // D107②：编辑目标正文分片序号（提交转 --part token）
		// D188：进编辑态先清掉上一次的删除标记，再挂上目标节点的已有附件；已在暂存的
		// 新附件保留（这些附件就在 chip 排里，用户看得见，提交时一并加进这次修订）。
		u.m.editAtts = m.atts
		u.m.editDropped = nil
		if strings.Contains(m.text, "\n") || len(m.atts) > 0 {
			u.setExpanded(true)
		}
		u.editor.SetText(m.text)
		u.focusPending = true
	case copyMsg, quoteMsg, attachMsg, pasteMsg, thumbMsg:
		u.applyDraftMsg(m)
	case imgMsg:
		// D207：转写区缩略图就绪（内容寻址键；迟到与重投都按首份为准）。
		u.applyImg(m)
	case askMsg:
		u.m.startAsk(m.req, m.reply)
	case askDoneMsg:
		u.m.endAsk()
		if u.expanded {
			u.setExpanded(false)
		}
	case confirmMsg:
		u.m.startConfirmWithCall(m.session, m.req, m.reply, m.call)
	case confirmResultMsg:
		u.applyConfirmResult(m)
	case confirmCancelMsg:
		u.m.abortConfirm(m.reply)
	case eofMsg:
		u.signalEOF(m.err)
	case drainMsg:
		close(m.done)
	case showExpandMsg:
		u.beginExpand() // 呼出 = 召回 + 展开（D50 召回、D54 动画）
	case openImageMsg:
		u.openImage(m.ref) // D379：历史窗分片页 → 预览次窗（单实例，原地换图）
	case toggleExpandMsg:
		u.toggleExpand() // 互切；动画中反向续跑（D54）
	case themeMsg:
		preset := m.preset
		if preset == "" {
			preset = u.themePreset
		}
		u.applyThemeFor(m.mode, preset) // 热生效（下一帧重绘，§15.4；事件循环 goroutine 独占）
	case sysThemeMsg:
		u.refreshHaloMotion() // 系统动效偏好可能同时变了（WM_SETTINGCHANGE）
		u.invalidate()
		if u.themeMode == "system" {
			u.applyThemeFor("system", u.themePreset) // 仅 system 档跟随；固定档忽略广播
		}
	case voiceMsg:
		u.finishVoice(m.text, m.err)
	case activityMsg:
		u.applyActivity(m.snap)
	case viewedMsg:
		u.viewSession(m.id)
	case quitMsg:
		return false
	}
	return true
}

// applyDraftMsg 输入草稿相关的桥接消息：复制、引用、暂存附件、粘贴与缩略图回填。
func (u *UI) applyDraftMsg(msg uiMsg) {
	switch m := msg.(type) {
	case copyMsg:
		u.pendingCopy = m.text // D92：记账，frame 内 flushCopy 落剪贴板
	case quoteMsg:
		// D98 引用："> " 引用块追加进输入框 + 焦点入框；不进编辑态（editTarget 不动，
		// 引用是起草新输入、非修订历史）。
		u.editor.SetText(quoteInto(u.editor.Text(), m.text))
		u.focusPending = true
	case attachMsg:
		// D186 多附件暂存：一次选中多个就都暂存（超上限的后几项逐条提示）；已有同名项
		// 不重复加。焦点入框便于接着写问题；发送随 Enter 走 Raw（model.submit 暂存分支）。
		for _, p := range m.paths {
			u.stagePath(p)
		}
		u.focusPending = true
	case pasteMsg:
		u.finishPaste(m)
	case thumbMsg:
		// 缩略图迟到也是常态（用户已经删掉那条附件）：按去重键找，找不到就丢。
		for i := range u.m.stagedFiles {
			if u.m.stagedFiles[i].key() == m.key {
				u.m.stagedFiles[i].thumb = m.thumb
				break
			}
		}
	}
}

// drainInbox 全量排空收件箱（每事件先应用再渲染，§15.5）；false = 循环应退出。
func (u *UI) drainInbox() bool {
	for {
		select {
		case msg := <-u.inbox:
			if !u.apply(msg) {
				return false
			}
		default:
			return true
		}
	}
}
