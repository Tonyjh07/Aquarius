package uigui

// draft.go 输入草稿的落盘（DRAFT/D397）：输入框里的原文按会话存在 profile 目录下，
// 重启或切回该会话时恢复，发送成功即清除。
//
// 三条规则：
//   - **按停顿落盘**，不是每次按键：打字时一帧一个字符，逐字写盘既费 IO 也没意义——
//     要救的是「写了一半的话」，一个停顿之后的那一版就是它；
//   - **只记普通输入**：编辑既有消息、确认态、提问面板里的文字不是草稿（它们各有关主），
//     进这些态之前先把框里的原文落盘，出来之后不拿旧草稿盖掉用户眼前的东西；
//   - **发送即清**：已经发出去的话不该在重开时又冒出来，那会让人以为没发成功。
//
// 会话归属取自 `Status().Facts.ConvID`（D82 的已发布快照，无锁原子读）：界面不该自己
// 持有「现在是谁」，两处各记一份迟早会不一致。

import (
	"time"
	"unicode/utf8"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
)

// draftPause 停手多久才落盘。短于一次思考停顿、长于一次连续输入里的按键间隔；再短
// 就退化成逐字写盘，再长则强杀时丢掉的内容多到用户能察觉。
const draftPause = 600 * time.Millisecond

// draftWritable 此刻输入框里的字算不算「草稿」：只有平常的新输入算。编辑既有消息时框里
// 是原文（改了也不是草稿），确认态与提问面板里框里是应答。
func (u *UI) draftWritable() bool {
	return u.m != nil && u.m.editTarget == "" && u.m.confirm == nil && u.m.ask == nil
}

// syncDraft 每帧一次（frame 里、layout 之前）：跟住当前会话、按停顿落盘。
func (u *UI) syncDraft(now time.Time) {
	if u.opts.Drafts == nil || u.opts.Status == nil || u.m == nil {
		return
	}
	key := conversation.ID(u.opts.Status().Facts.ConvID)
	if key == "" {
		return // 会话快照还没发布（启动早期）：下一帧再看
	}
	if key != u.draftKey {
		u.switchDraft(key)
		return
	}
	if !u.draftWritable() {
		// 进非输入态之前把框里的原文收好（进编辑态的那条路已在入口先落过盘，这里
		// 兜确认态与提问态）；之后框里是什么都不算草稿，且别让它盖掉已存的那份。
		if !u.draftHold && u.m.editTarget == "" {
			u.flushDraftNow() // 此刻框里还是那半句草稿，下面就要变成应答/原文了
		}
		u.draftHold = true
		u.draftSeen = u.editor.Text()
		u.stopDraftTimer()
		return
	}
	if u.draftHold {
		// 回到普通输入：以眼前这一刻为基准，不把「编辑/应答留下的空框」当成用户删了草稿。
		// 这一帧到此为止——接着往下走会把空框与已存的草稿一比，当成「用户删光了」。
		u.draftHold = false
		u.draftSeen = u.editor.Text()
		u.draftDue = time.Time{}
		return
	}
	text := u.editor.Text()
	if text != u.draftSeen {
		// 内容变了：重排落盘时刻，让停顿把它带走。
		u.draftSeen = text
		u.draftDue = now.Add(draftPause)
		u.armDraftFlush(draftPause)
		return
	}
	if text != u.draftSaved && !now.Before(u.draftDue) {
		u.saveDraft(text)
	}
}

// switchDraft 会话变了（/switch、/new、/load、/fork 都由内核发布新 ID）：旧会话的草稿
// 先落盘，框清空，再取新会话的那份。
//
// 框里的字**跟着会话走**：切走那一刻还在框里的半句话属于原来那个会话（刚给它落过盘），
// 留在新会话的框里就成了两份，发送时还会发错地方。这一帧的先后是确定的，不存在「用户
// 正在打字被抢掉」——帧是串行的，抢也只抢到一帧之内。
func (u *UI) switchDraft(key conversation.ID) {
	prev := u.draftKey
	u.flushDraft()
	u.stopDraftTimer()
	u.draftKey = key
	u.draftSaved = ""
	u.draftSeen = ""
	u.draftDue = time.Time{}
	u.draftHold = !u.draftWritable()
	if !u.draftWritable() {
		return // 编辑/确认/提问态里不动框里的东西（那份文字各有关主）
	}
	// 首帧（还没有「上一个会话」）不清框：那里的字可能就是崩溃前留下的一半草稿，
	// 只是还没落过盘。真正的切换才清（刚给旧会话落过盘）。
	if prev != "" && u.editor.Text() != "" {
		u.editor.SetText("")
	}
	text, err := u.opts.Drafts.Load(key)
	if err != nil {
		return // 读不出来当没有：草稿不值得挡住启动，也不值得弹提示
	}
	if text == "" {
		return
	}
	u.editor.SetText(text)
	n := utf8.RuneCountInString(text)
	u.editor.SetCaret(n, n)
	u.draftSaved, u.draftSeen = text, text
}

// flushDraft 立刻把输入框原文落盘（切会话、进编辑态、退出时用）。框里的内容与已落盘的
// 一致就什么也不做。
func (u *UI) flushDraft() {
	if !u.draftWritable() {
		return
	}
	u.flushDraftNow()
}

// flushDraftNow 不管当前是什么态，把框里的原文按当前会话落盘。只有两处用到：上面这个
// 带态判断的入口，以及「刚要离开普通输入态」那一刻（确认卡弹出来时框里还留着草稿，
// 再等一个停顿就没人来写了）。
func (u *UI) flushDraftNow() {
	if u.opts.Drafts == nil || u.draftKey == "" {
		return
	}
	u.stopDraftTimer()
	u.draftDue = time.Time{}
	text := u.editor.Text()
	u.draftSeen = text
	if text == u.draftSaved {
		return
	}
	u.saveDraft(text)
}

// clearDraft 发送成功即清：这句话已经走了，重开时再冒出来会让人以为没发出去。
func (u *UI) clearDraft() {
	u.stopDraftTimer()
	u.draftDue = time.Time{}
	u.draftSeen = ""
	if u.opts.Drafts == nil || u.draftKey == "" {
		u.draftSaved = ""
		return
	}
	_ = u.opts.Drafts.Clear(u.draftKey) // 失败也只是留下一份过期草稿，不影响这次发送
	u.draftSaved = ""
}

// saveDraft 落一份；空文本走删除（不留空文件）。
func (u *UI) saveDraft(text string) {
	var err error
	if text == "" {
		err = u.opts.Drafts.Clear(u.draftKey)
	} else {
		err = u.opts.Drafts.Save(u.draftKey, text)
	}
	if err != nil {
		// 不更新 draftSaved：下一次改动之后还会试。写不了盘是持续故障，静默处理（与输入
		// 历史同一条规则：草稿不该打断对话）。
		return
	}
	u.draftSaved = text
}

// armDraftFlush 停手之后得有人叫一帧：键盘事件停了就没有帧，最后一次改动会一直等不到
// 落盘。定时器只负责 Invalidate（并发安全），不碰 UI 字段。
func (u *UI) armDraftFlush(d time.Duration) {
	if u.draftTimer != nil {
		u.draftTimer.Stop()
		u.draftTimer = nil
	}
	if u.w == nil {
		return // headless：调用方手动推进时钟
	}
	u.draftTimer = time.AfterFunc(d, u.w.Invalidate)
}

// stopDraftTimer 收掉待发的停顿唤醒。
func (u *UI) stopDraftTimer() {
	if u.draftTimer != nil {
		u.draftTimer.Stop()
		u.draftTimer = nil
	}
}
