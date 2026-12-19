package uigui

// 本文件只留转写模型的状态与入口（块与 chip 类型、model 结构、事件分流、清屏）；
// 提交与回放见 model_commit.go，发送与附件见 model_submit.go，工具与确认见 model_tool.go。

import (
	"fmt"
	"strings"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/adapter/uicommon"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// blockKind 转写块种类（样式由渲染期按 kind 决定——GUI 不做入块期着色，
// 与 uitui 的 lipgloss 入块样式不同：Gio 主题令牌在 window.go，§15.4）。
// 基枚举与 TUI 共用（uicommon.BlockKind）；GUI 专有种从 100 起另立区间扩展，
// 不挤进共用段——分叉行/折叠条是 GUI 的呈现形态，TUI 无对应块。
type blockKind = uicommon.BlockKind

const (
	blockPlain     = uicommon.BlockPlain
	blockUser      = uicommon.BlockUser
	blockAssistant = uicommon.BlockAssistant
	blockTool      = uicommon.BlockTool
	blockNotice    = uicommon.BlockNotice
	blockError     = uicommon.BlockError
	blockSystem    = uicommon.BlockSystem
	blockThinking  = uicommon.BlockThinking
	blockInject    = uicommon.BlockInject
)

// GUI 扩展块种。
const (
	blockBranch  blockKind = 100 + iota // 分叉行（D81）：气泡下方的 `◀ i/n ▶` 切换条
	blockCommand                        // 命令折叠条（D265）：连续命令合成一条，默认只留一行
	blockTurn                           // Turn 过程摘要（D326）：本轮思考+工具折成一行，点击展开铺回
	blockConfirm                        // 权限确认折叠条（D329）：连续确认合成一条，收起只报数与成败
)

// block 一段定稿转写（text 已剥控制序列，§9）。
// ms 仅思考块使用：>=0 定稿耗时毫秒（<1s 显示毫秒，>=1s 显示一位小数的秒），-1 = 回放无耗时。
// chip 仅工具块使用（D67）：一次调用合并调用/确认/结果。
// id 仅 user/assistant 正文块使用（D81）：所源节点——分叉编号与左右切换的数据键。
type block struct {
	kind blockKind
	text string
	ms   int
	chip *toolChip
	id   conversation.MessageID
	// source/trigger 仅注入块使用（D166）：来源键（展示期经 port.InjectSourceLabel
	// 翻成用户面措辞）与实现时是否随附起了响应。inline 表示轮内注入分片（INJECT），
	// 非独立节点，展开体不写触发状态。
	source  string
	trigger bool
	inline  bool
	// part 正文分片序号（D107②）：该块所源正文段内首个 PartText 在节点 Content 中的
	// 序号（0 起；编辑回传 --part 用）——回放/提交调和两路盖章；-1 = 未盖章（草稿期/
	// 非正文块）。
	part int
	// imgs 该块要显示的图片（D207）：附件分片（PartImage）与工具产出的图片都收在这里，
	// 渲染期按固定方图排（见 imgthumb.go）。空 = 纯文本块。
	imgs []imgRef
	// cmds 命令折叠条的条目（D265）：连续的命令与各自返回文本合成一条，默认折成一行。
	// 只有 blockCommand 有内容；text 不参与该种类的渲染（正文全在条目里）。
	cmds []cmdEntry
	// turn 仅摘要块使用（D326）：被折叠的本轮思考/chip 子块视图（m.blocks 不动，
	// 摘要只在渲染分组层产出，展开态按原样铺回）。
	turn *turnView
	// confirms 权限确认折叠条的条目：没有 chip 承载的确认（脚本内并行调用、命令确认）
	// 逐条进这里，收起态只报数与成败——每次确认各占一行会把正文顶出去。
	confirms []confirmEntry
}

// toolChip 一次工具调用的合并视图（D67/§15.3）：调用 + 权限确认 + 结果同组，
// 默认折叠、点击展开。args/result 为不可信数据，只渲染（§9），全文不截断。
// images 本次调用产出的图片（D207：截屏、file_read 内联图）——折叠态只给张数记号，
// 展开后按方格出缩略图。
type toolChip struct {
	id       tool.CallID
	name     string
	args     string     // 原始 JSON 参数
	jobID    port.JobID // 关联任务（运行中的 job_run / job_wait 工具卡操作按钮用）
	confirmQ string     // 权限问句（"" = 未触发确认）
	confirmA string     // 应答（"允许"/"拒绝"；空 = 待应答/未触发）
	done     bool
	ok       bool
	result   string // 输出（ok）或错误（!ok）全文
	images   []tool.ImageRef
}

// pendingConfirm 进行中的确认（输入栏确认态，§15.2 非模态按钮组）。
type pendingConfirm struct {
	prompt string
	reply  chan port.ConfirmAnswer
	// session 这次确认归属的会话（空 = 无会话上下文的老路径，按当前前台处理）；
	// 非焦点会话的确认只停放在 parkedConfirms 里，不进当前转写与输入栏。
	session conversation.ID
	// call UI.Confirm 侧的前台门控（直接调用模型的老测试/旧路径为 nil）：只有被
	// activateConfirm/presentConfirm 推到前台时才允许读取共享输入通道。
	call *confirmCall
	// req 这次确认的完整请求（D280）：界面读来源决定给不给「直选档位」（D282 只对
	// 工具确认成立），后续「以后都允许」也要用工具与目标算范围。
	req port.ConfirmRequest
	// share 本次确认在窗间的投影身份（D157）：由 startConfirm 发布、replyConfirm 撤下；
	// 次窗应答据此校验「答的是不是这一次」（迟到应答不得落到下一次确认上）。
	share *confirmShare
	// chip 本次确认归属的 chip 块序（-1 = 无 chip 承载，如脚本内并行调用/命令确认）。
	// 排队等待期间也先绑好，否则轮到它时已认不出是哪一次调用。
	chip int
	// line 转写里的一行问句（无 chip 承载时显示）：空白压平、保留全文（展开的确认条
	// 折行显示）；跨窗弹窗与应答回显仍用 prompt。
	line string
	// bi/ci 这一行问句所在折叠条的块序与条内序号（bi < 0 = 没有落行或已被清屏）：
	// 应答时就地改写这一项，不再追加——问句与「→ 允许」各占一行等于同一次确认在
	// 转写里出现两遍。
	bi int
	ci int
}

// model 渲染状态机：事件面规则与 uitui/model.go 同一套（§15.5）——通用事件走共用
// 转写状态机（uicommon.Transcript，本结构体内嵌持有：Draft/Drafting/Think/Usage/
// Flushed），GUI 出口经 sink 钩子接块列表；CommittedEvent 定稿落块、HistoryEvent
// 回放（思考卡先行）、Say 纯文本块。仅事件循环 goroutine 读写；
// 输入编辑态在 Gio editor（window.go），不在此处。
type model struct {
	u *UI

	uicommon.Transcript               // 转写语义状态机（共用）
	sink                uicommon.Sink // 共用事件分流的 GUI 出口
	blocks              []block
	// jobIDs 工具调用 → 任务 ID（job_run/job_wait 启动/挂接任务时由工具侧通知，
	// 供运行中的聊天工具卡显示「转后台 / 停止」；清屏时随块一起清掉）。
	jobIDs map[tool.CallID]port.JobID
	// jobReports 后台任务完成报告缓存（任务 ID → 注入报告正文）：重启或任务记录被
	// 滚动淘汰后，工具卡展开体据此回填最终输出（只读，不再刷新）。
	jobReports map[port.JobID]string
	thinkAt    time.Time // 首个思考增量时刻（flush → ms 定稿耗时）

	confirm *pendingConfirm
	// confirmQueue 排队的后续确认：并行工具调用会同时举手要权限，界面一次只问一条，
	// 答完自动接上下一条。没有这个队列，后来的问句会直接顶掉前一条——前一条的
	// Confirm 永远等不到应答，那一轮就卡在那里（界面显示待确认却没有可点的钮）。
	confirmQueue []*pendingConfirm
	// parkedConfirms 非焦点会话的挂起确认（按会话保序）：切到该会话时恢复；
	// 不占当前转写与输入栏，也不随别的会话清屏/收轮被丢弃。
	parkedConfirms map[conversation.ID][]*pendingConfirm
	// focusSession 当前焦点会话（活动投影下发；空 = 尚未知，按全前台处理）。
	focusSession conversation.ID
	// ask 进行中的提问面板（D184）：非空时输入栏画面板、按键走面板语义。
	ask         *pendingAsk
	confirmChip int // 确认归属的 chip 块序（D67；-1 = 非 chip 确认，如 /rm）
	// editTarget 编辑态目标节点（D92 气泡右键「编辑」）：非空时提交 = 结构化 /edit
	// 命令（不回显，修订结果由清屏回放呈现）；"" = 非编辑态。仅事件循环 goroutine 读写。
	editTarget conversation.MessageID
	// editMode 编辑态修订方式（D97 分叉三方式）：随 editMsg 进入时设定，zero = Fresh；
	// 提交时转为 --keep/--copy token（与 typed 路径同解析，D97①）。
	editMode conversation.KeepMode
	// editPart 编辑态正文分片序号（D107②）：随 editMsg 进入时设定（-1 = 缺省合段），
	// 提交时转为 --part token；编辑态生命周期与 editTarget 同步收尾。
	editPart int
	// stagedFiles 已暂存附件（D186 多附件）：非空时附件槽显示 chip、Enter 提交
	// Raw{Kind:"file", Attachments, Text:已输入文本}。D188 起编辑态也消费 stagedFiles——那是
	// **新增**的附件（提交时按 chip 序进 Command.Attachments），不再是"留到下一条"。
	stagedFiles []stagedAtt
	// editAtts 编辑态目标节点的已有附件（D188，进编辑态时从 port.TreeView 取一次快照）。
	// 序号规则与 /edit --drop N 一致（附件分片出现序）。生命周期与 editTarget 同步收尾。
	editAtts []port.AttachmentView
	// editDropped 编辑态已标记删除的已有附件序号（D188：提交时翻成 --drop N）。
	editDropped map[int]bool

	// pendingCmd 最近一次提交的命令行（D265）：命令结果要到 Handle 返回后才到，
	// 中间可能被清屏（/switch、/regen 会清屏回放），那时末尾已经没有该命令的命令条了。
	// 记着命令行，迟到的结果才能归进一条新的折叠条，而不是以纯文本行落在一轮回答后面。
	pendingCmd string
}

// newModel 初始状态机。
func newModel(u *UI) *model {
	m := &model{u: u}
	m.sink = m.newSink()
	return m
}

// newSink 共用事件分流的 GUI 出口：块结构与样式留在 GUI（chip/折叠条/盖章），事件
// 语义全在共用状态机。
func (m *model) newSink() uicommon.Sink {
	return uicommon.Sink{
		OnThink: func(first bool) {
			if first {
				m.thinkAt = time.Now() // 定稿耗时的起点
			}
		},
		FlushThink:   m.addThinkBlock,
		FlushSegment: m.addDraftSegment,
		ServerRead: func(text string) {
			// 服务端读链接（D310）：正文不进客户端——改变了本轮上下文预期，
			// 留在转写里当一行提示。
			m.add(blockNotice, text)
		},
		ToolCall:   m.addToolCall,
		ToolResult: m.attachToolResult,
		Committed:  m.commit,
		History:    m.replay,
		Inject:     m.addInjectPart,
		Error:      m.addErr,
		Notice: func(text string, attention bool) {
			// D267：回执收进折叠条；改变了本轮上下文预期的才留在转写里当一行提示。
			if attention {
				m.add(blockNotice, text)
			} else {
				m.addNote(text)
			}
		},
		Clear: m.clear,
		Unhandled: func(ev port.Event) {
			m.add(blockPlain, sanitizeControl(fmt.Sprintf("%v", ev)))
		},
	}
}

// say 纯文本行（启动提示）。命令结果走 attachCommandOut 先进折叠条（D265）——
// 只有找不到归属的命令结果才写成纯文本行。
func (m *model) say(text string) {
	m.flushThink() // 时序：思维链先于外部输出
	s := sanitizeControl(text)
	if m.attachCommandOut(s) {
		return
	}
	// 没有命令可归、但紧跟在一条操作回执后面 = 这次操作的输出（左栏点会话、设置窗
	// 动作这类直投命令，没有输入行可回显也就没有 pendingCmd）——并进同一条，别以
	// 纯文本行（助手气泡底板）冒充发言（D267）。
	if m.attachNoteOut(s) {
		return
	}
	m.add(blockPlain, s)
}

// echoInput 提交回显（D265）：命令行进折叠条——命令不是发言，不该占一条用户气泡
// 的位置（真按下去打字时，气泡里会有 `/regen 01KQ7X3M…` 这种没人读得懂的东西）；
// 普通发言照旧进用户气泡。
func (m *model) echoInput(line string) {
	if isCommandLine(line) {
		m.addCommand(line)
		return
	}
	m.add(blockUser, line)
}

// isCommandLine 这一行是不是斜杠命令（与内核 parseInput 同一判据：剥空白后以 `/` 起）。
func isCommandLine(line string) bool {
	return strings.HasPrefix(strings.TrimSpace(line), "/")
}

// addNote 操作回执（D267）：不是命令输出、也没有命令可归（「已切换到会话 X」「正在
// 录音」「密钥在冷却」）——归进末尾的折叠条（同一次操作的一串，或前一条提示），
// 没有就自成一条「提示条」。操作回执本来会以纯文本行（助手气泡底板）落在转写里，既占位置
// 又冒充发言；收进折叠条后收起只是一枚窄条。
func (m *model) addNote(text string) {
	m.flushThink() // 时序：提示在思维链之后
	if n := len(m.blocks); n > 0 && m.blocks[n-1].kind == blockCommand {
		b := &m.blocks[n-1]
		if k := len(b.cmds) - 1; k >= 0 && b.cmds[k].out == "" && b.cmds[k].note == "" && b.cmds[k].err == "" {
			b.cmds[k].note = text // 紧跟在命令回显后 = 这次操作的附注
			return
		}
		b.cmds = append(b.cmds, cmdEntry{note: text})
		return
	}
	m.blocks = append(m.blocks, block{
		kind: blockCommand, part: -1, cmds: []cmdEntry{{note: text}},
	})
}

// addErr 错误进折叠条（D323）：错误也是运行输出——反复失败（重试、批量命令）的整宽
// 红卡是转写区里最占位置的东西，而错误详情只在排障时才需要全文。归进末尾的折叠条
// （紧邻时与命令/回执同条），没有归属就自成一条「错误条」；展开后用错误色渲染，
// 收起态头行报错误数并转红。
func (m *model) addErr(text string) {
	m.flushThink() // 时序：错误在思维链之后
	if n := len(m.blocks); n > 0 && m.blocks[n-1].kind == blockCommand {
		b := &m.blocks[n-1]
		b.cmds = append(b.cmds, cmdEntry{err: text})
		return
	}
	m.blocks = append(m.blocks, block{
		kind: blockCommand, part: -1, cmds: []cmdEntry{{err: text}},
	})
}

// addCommand 命令回显并入末尾的命令折叠条（连续命令共用一条），否则新开一条。
func (m *model) addCommand(line string) {
	m.flushThink() // 时序：命令回显在思维链之后
	m.pendingCmd = line
	if n := len(m.blocks); n > 0 && m.blocks[n-1].kind == blockCommand {
		b := &m.blocks[n-1]
		b.cmds = append(b.cmds, cmdEntry{cmd: line})
		return
	}
	m.blocks = append(m.blocks, block{
		kind: blockCommand, part: -1, cmds: []cmdEntry{{cmd: line}},
	})
}

// attachNoteOut 把「无命令出处的输出」并进紧邻的操作回执条（D267）：只在末尾那条的
// 最后一项是 note（= 这条是回执条）时才收——普通纯文本行（启动提示）仍落 blockPlain。
func (m *model) attachNoteOut(s string) bool {
	n := len(m.blocks)
	if n == 0 || m.blocks[n-1].kind != blockCommand {
		return false
	}
	b := &m.blocks[n-1]
	k := len(b.cmds) - 1
	if k < 0 || b.cmds[k].note == "" || b.cmds[k].out != "" {
		return false
	}
	b.cmds = append(b.cmds, cmdEntry{out: s})
	return true
}

// attachCommandOut 把一条命令结果挂进命令折叠条（D265）：优先挂末尾那条（同一命令的
// 输出紧接着到）；末尾已被清屏/回放冲掉时，用记下的命令行另起一条。返回 false =
// 这不是命令结果（启动提示等），交给调用方按纯文本行处理。
func (m *model) attachCommandOut(s string) bool {
	if n := len(m.blocks); n > 0 && m.blocks[n-1].kind == blockCommand {
		b := &m.blocks[n-1]
		if k := len(b.cmds) - 1; k >= 0 && b.cmds[k].out == "" && b.cmds[k].note == "" && b.cmds[k].err == "" {
			b.cmds[k].out = s
			m.pendingCmd = ""
			return true
		}
	}
	if m.pendingCmd == "" {
		return false
	}
	// 末尾已是命令条但末项被回执占了位（note 与 out 共用第二格）：输出另起一项，
	// 别再开一条新条——同一次操作该落在同一条里（D267）。
	if n := len(m.blocks); n > 0 && m.blocks[n-1].kind == blockCommand {
		b := &m.blocks[n-1]
		b.cmds = append(b.cmds, cmdEntry{out: s})
		m.pendingCmd = ""
		return true
	}
	m.blocks = append(m.blocks, block{
		kind: blockCommand, part: -1,
		cmds: []cmdEntry{{cmd: m.pendingCmd, out: s}},
	})
	m.pendingCmd = ""
	return true
}

// handleEvent Turn 事件 → 转写块（与 repl.Emit 同呈现语义）：通用事件走共用状态机
// （uicommon.Transcript.Dispatch），GUI 出口经 sink 钩子接块列表。
func (m *model) handleEvent(ev port.Event) {
	m.Dispatch(ev, &m.sink)
}

// clear 清屏（D75：/switch、/new）：丢弃转写块；草稿、思维链、待调和段与用量由共用
// 状态机的 Reset 归零；转写滚动与行选态在 UI 侧一并归零——内容没了，偏移/高度失去
// 意义，恢复跟随贴底。
func (m *model) clear() {
	if m.ask != nil {
		m.askDismiss() // D184：清屏（/switch、/new）时提问面板一并收场（放弃全部）
	}
	// 清屏会重排块序：前台确认仍可能被后台会话等着，不能随清屏丢掉——清掉它与旧
	// 转写块的绑定并重新登记一行；后台停放的确认原样保留。
	m.blocks = nil
	m.resetConfirmsForClear()
	m.jobIDs = nil
	m.jobReports = nil
	m.u.chipJobCtls = nil
	m.thinkAt = time.Time{}
	m.u.scrollPx, m.u.contentH = 0, 0
	m.u.followTail = true
	// D333/D334：清屏是整体置换，不是流式增长——追及时间线与回底按钮一起归零（否则
	// 新会话第一屏会从上一会话的偏移「滑」下来）。
	m.u.scrollTarget = 0
	m.u.snapScroll()
	m.u.pillAn = pillAnim{}
	m.u.selRows = m.u.selRows[:0]
	m.u.sel.clear() // D91 ④：清屏也清转写选区（键清零 → 指纹失配自愈）
	m.u.keyRects = m.u.keyRects[:0]
	m.u.keyFp = 0
	// D182：思考块折叠态按块序缓存（块只增不减），清屏后块序从 0 重排——一并复位，
	// 新会话的思考块回到默认折叠，不继承上一会话某个序位的开合。
	m.u.thinkOpen = nil
	m.u.codeCards.reset() // D365：代码卡顶栏的按压态同规则，不跨清屏继承
	m.u.diagBtns.reset()  // 图块重画钮同规则
	m.u.cmdOpen = nil     // D265 同一套规则：命令条的开合也不跨清屏继承
	m.u.confirmOpen = nil // 权限确认条同规则：新会话不继承上一会话某条的开合
	m.u.injectOpen = nil  // 注入块的折叠态同一套规则
	m.u.turnOpen = nil    // D326：Turn 过程摘要的开合同规则
	m.u.turnClicks = m.u.turnClicks[:0]
	m.u.turnAnchors = nil
	m.u.turnShow = nil
	// 排版记忆跟块序走：清屏后块序从 0 重排，旧条目留着只会白占内存（键里有原文，
	// 误命中的余地很小，但没理由留）。解析缓存不在此列——原文寻址，跨会话仍有效。
	m.u.rowMemo.m = nil
	// D332：揭示时间线跟块序走，清屏后块序重排——一并复位，别让新会话第一块继承
	// 上一会话某个序位的半开状态；在跑的表也停掉。
	m.u.stopMotionTicker()
	m.u.reveals = nil
	// pendingCmd **不清**（D265）：清屏正发生在 /switch、/regen 这类命令中途，
	// 这类命令的返回文本还没到——抹掉就等于让那条结果无处可归。
}
