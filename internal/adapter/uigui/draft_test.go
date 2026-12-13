package uigui

// draft_test.go 输入草稿（DRAFT/D397）：按停顿落盘、启动/切会话恢复、发送即清、
// 编辑态不吞草稿。

import (
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// fakeDrafts 内存版草稿库（与 draftfs 同一份语义：空文本 = 删除）。
type fakeDrafts struct {
	m     map[conversation.ID]string
	saves int
}

func newFakeDrafts() *fakeDrafts {
	return &fakeDrafts{m: map[conversation.ID]string{}}
}

func (f *fakeDrafts) Load(id conversation.ID) (string, error) { return f.m[id], nil }

func (f *fakeDrafts) Save(id conversation.ID, text string) error {
	f.m[id] = text
	f.saves++
	return nil
}

func (f *fakeDrafts) Clear(id conversation.ID) error {
	delete(f.m, id)
	f.saves++
	return nil
}

// newDraftUI 造一个「会话 ID 可变」的界面：改 *key 就等于内核发布了新会话。
func newDraftUI(key *conversation.ID) (*UI, *fakeDrafts) {
	u := newEditUI()
	st := newFakeDrafts()
	u.opts.Drafts = st
	u.opts.Status = func() Status {
		return Status{Facts: port.SessionFacts{ConvID: string(*key)}}
	}
	return u, st
}

// settle 把「框里现在是这一版」推到落盘完成：认改动（排落盘时刻）→ 等过停顿 → 落盘。
// 返回推进到的时刻，方便接着算下一次。首帧还要负责「认出当前会话」，故三步都给。
func settle(u *UI, at time.Time) time.Time {
	u.syncDraft(at)
	u.syncDraft(at.Add(time.Millisecond))
	at = at.Add(draftPause + 2*time.Millisecond)
	u.syncDraft(at)
	return at
}

// TestDraftSavesOnPause 打字期间不写盘，停手一版才落；落盘值就是框里的原文。
func TestDraftSavesOnPause(t *testing.T) {
	t.Parallel()
	key := conversation.ID("A")
	u, st := newDraftUI(&key)
	t0 := time.Now()

	u.editor.SetText("half-typed words")
	u.syncDraft(t0) // 首帧：认会话
	u.syncDraft(t0.Add(200 * time.Millisecond))
	if st.saves != 0 {
		t.Fatalf("打字期间就写盘了（%d 次）", st.saves)
	}
	u.syncDraft(t0.Add(200*time.Millisecond + draftPause + time.Millisecond))
	if got := st.m[key]; got != "half-typed words" {
		t.Fatalf("停顿之后草稿 = %q，想要框里那一版", got)
	}

	// 再改一次：上一版已落盘，新的一版要等下一次停顿。
	at := t0.Add(time.Second)
	u.editor.SetText("half-typed, one more line")
	u.syncDraft(at)
	if got := st.m[key]; got != "half-typed words" {
		t.Fatalf("又改动之后不该立刻覆盖，草稿 = %q", got)
	}
	u.syncDraft(at.Add(draftPause + time.Millisecond))
	if got := st.m[key]; got != "half-typed, one more line" {
		t.Fatalf("第二次停顿之后草稿 = %q", got)
	}
}

// TestDraftRestoresOnShow 重开时把该会话的草稿放回框里，光标落在末尾接着写。
func TestDraftRestoresOnShow(t *testing.T) {
	t.Parallel()
	key := conversation.ID("A")
	u, st := newDraftUI(&key)
	st.m[key] = "half-typed last time"
	u.syncDraft(time.Now())
	if got := u.editor.Text(); got != "half-typed last time" {
		t.Fatalf("重启后框里 = %q", got)
	}
	if s, e := u.editor.Selection(); s != e || s == 0 {
		t.Fatalf("光标应在末尾，实际选区 %d-%d", s, e)
	}
	// 恢复出来的内容不再写回去（已经一致）。
	before := st.saves
	u.syncDraft(time.Now().Add(time.Second))
	if st.saves != before {
		t.Fatal("恢复后不该重复写盘")
	}
}

// TestDraftFollowsSession 切会话：原来那半句跟着旧会话走，框里换成新会话的草稿。
func TestDraftFollowsSession(t *testing.T) {
	t.Parallel()
	key := conversation.ID("A")
	u, st := newDraftUI(&key)
	t0 := time.Now()
	u.editor.SetText("draft of A")
	u.syncDraft(t0) // 认会话（还没到落盘时刻）

	key = "B" // 内核切到 B
	st.m[key] = "draft of B"
	u.syncDraft(t0.Add(100 * time.Millisecond))

	if got := st.m["A"]; got != "draft of A" {
		t.Fatalf("切走时旧会话草稿 = %q，切走不该丢", got)
	}
	if got := u.editor.Text(); got != "draft of B" {
		t.Fatalf("切到 B 之后框里 = %q", got)
	}
	if got := st.m["B"]; got != "draft of B" {
		t.Fatalf("B 的草稿被改成了 %q", got)
	}
}

// TestDraftClearedOnSubmit 发送成功即清：已经发出去的话不该在重开时又冒出来。
func TestDraftClearedOnSubmit(t *testing.T) {
	t.Parallel()
	key := conversation.ID("A")
	u, st := newDraftUI(&key)
	u.editor.SetText("this one goes out")
	settle(u, time.Now())
	if st.m[key] == "" {
		t.Fatal("发送前草稿没落盘")
	}

	u.submitEditor()
	if _, ok := st.m[key]; ok {
		t.Fatalf("发送之后草稿还在：%q", st.m[key])
	}
	// 发送后的空框不该被当成「用户删了草稿」再写一次。
	before := st.saves
	u.syncDraft(time.Now().Add(2 * time.Second))
	if st.saves != before {
		t.Fatal("发送后空框又触发了一次落盘")
	}
}

// TestDraftSurvivesEditMode 进编辑态前把草稿落盘；编辑里改的字不算草稿；取消编辑不
// 把草稿清掉（那是用户另起的头，不是草稿）。
func TestDraftSurvivesEditMode(t *testing.T) {
	t.Parallel()
	key := conversation.ID("A")
	u, st := newDraftUI(&key)
	t0 := time.Now()
	u.m.addMsg(blockUser, "old question", "u1")
	u.editor.SetText("my draft")
	u.syncDraft(t0) // 认会话，排落盘（还没到点）

	u.apply(editMsg{id: "u1", text: "old question"})
	if got := st.m[key]; got != "my draft" {
		t.Fatalf("进编辑态前没把草稿落盘：%q", got)
	}

	// 编辑态里改字：框里是原文，不该当成草稿写回去。
	u.editor.SetText("edit the old question")
	for i := 1; i <= 3; i++ {
		u.syncDraft(t0.Add(time.Duration(i) * time.Second))
	}
	if got := st.m[key]; got != "my draft" {
		t.Fatalf("编辑态里的原文被当成了草稿：%q", got)
	}

	u.cancelEdit() // Esc：退出编辑态，框清空
	u.syncDraft(t0.Add(4 * time.Second))
	if got := st.m[key]; got != "my draft" {
		t.Fatalf("取消编辑之后草稿丢了：%q", got)
	}
	if u.editor.Text() != "" {
		t.Fatalf("取消编辑之后框里 = %q", u.editor.Text())
	}
}

// TestDraftFlushesWhenConfirmAppears 确认卡弹出来那一刻就把框里的草稿落盘——之后框里是
// 应答，等着停顿就没人来写这半句了；确认期间改的字也不算草稿。
func TestDraftFlushesWhenConfirmAppears(t *testing.T) {
	t.Parallel()
	key := conversation.ID("A")
	u, st := newDraftUI(&key)
	t0 := time.Now()
	u.editor.SetText("not yet persisted")
	u.syncDraft(t0) // 认会话，排落盘（还没到点）

	u.m.confirm = &pendingConfirm{}
	u.syncDraft(t0.Add(10 * time.Millisecond))
	if got := st.m[key]; got != "not yet persisted" {
		t.Fatalf("确认卡弹出时没落盘：%q", got)
	}

	u.editor.SetText("y") // 应答
	u.syncDraft(t0.Add(2 * time.Second))
	if got := st.m[key]; got != "not yet persisted" {
		t.Fatalf("应答被当成了草稿：%q", got)
	}
}

// TestDraftEmptyClears 把字全删光等价于删草稿：不留空文件，重开也不会恢复出空串。
func TestDraftEmptyClears(t *testing.T) {
	t.Parallel()
	key := conversation.ID("A")
	u, st := newDraftUI(&key)
	u.editor.SetText("first line")
	at := settle(u, time.Now())
	if st.m[key] == "" {
		t.Fatal("第一版没落盘")
	}
	u.editor.SetText("")
	settle(u, at)
	if _, ok := st.m[key]; ok {
		t.Fatalf("删光之后草稿还在：%q", st.m[key])
	}
}
