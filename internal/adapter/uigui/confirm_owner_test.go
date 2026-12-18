package uigui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// TestConfirmParkAndRestoreAcrossFocus 非焦点会话的确认只停放，不进当前转写与输入栏；
// 切焦点时旧会话停放、新会话恢复，应答只回填对应请求。
func TestConfirmParkAndRestoreAcrossFocus(t *testing.T) {
	m, u := newTestModel(t)
	m.setFocusSession("A")
	replyA := make(chan port.ConfirmAnswer, 1)
	replyB := make(chan port.ConfirmAnswer, 1)
	m.startConfirmFor("A", port.ConfirmRequest{Prompt: "确认 A？"}, replyA)
	m.startConfirmFor("B", port.ConfirmRequest{Prompt: "确认 B？"}, replyB)

	if m.confirm == nil || m.confirm.reply != replyA {
		t.Fatal("前台应仍是 A 的确认")
	}
	if len(m.parkedConfirms["B"]) != 1 {
		t.Fatalf("B 的确认应停放 1 条，实际 %d", len(m.parkedConfirms["B"]))
	}
	if strings.Contains(allText(m), "确认 B？") {
		t.Fatalf("后台确认不应落进当前转写：%q", allText(m))
	}

	m.setFocusSession("B")
	if m.confirm == nil || m.confirm.reply != replyB {
		t.Fatal("切到 B 后应恢复 B 的确认")
	}
	if len(m.parkedConfirms["A"]) != 1 {
		t.Fatalf("A 的确认应转停放 1 条，实际 %d", len(m.parkedConfirms["A"]))
	}
	if share := u.confirmShare.Load(); share == nil || share.prompt != "确认 B？" {
		t.Fatalf("跨窗投影应为 B 的确认：%+v", share)
	}

	m.replyConfirm(port.ConfirmAnswer{Allow: true})
	select {
	case ans := <-replyB:
		if !ans.Allow {
			t.Fatalf("B 应答 = %+v, want allow", ans)
		}
	default:
		t.Fatal("B 的 reply 通道未收到应答")
	}
	if m.confirm != nil {
		t.Fatal("答完 B 后不应有前台确认")
	}

	m.setFocusSession("A")
	if m.confirm == nil || m.confirm.reply != replyA {
		t.Fatal("切回 A 后应恢复 A 的确认")
	}
	m.replyConfirm(port.ConfirmAnswer{})
	select {
	case ans := <-replyA:
		if ans.Allow {
			t.Fatalf("A 应答 = %+v, want deny", ans)
		}
	default:
		t.Fatal("A 的 reply 通道未收到应答")
	}
}

// TestConfirmClearKeepsForegroundAndParked 清屏重排块序不丢确认：前台确认保留同一
// 跨窗身份并重新登记一行，后台停放确认原样保留。
func TestConfirmClearKeepsForegroundAndParked(t *testing.T) {
	m, u := newTestModel(t)
	m.setFocusSession("A")
	replyA := make(chan port.ConfirmAnswer, 1)
	replyB := make(chan port.ConfirmAnswer, 1)
	m.startConfirmFor("A", port.ConfirmRequest{Prompt: "清屏前 A？"}, replyA)
	m.startConfirmFor("B", port.ConfirmRequest{Prompt: "后台 B？"}, replyB)
	shareBefore := m.confirm.share

	m.handleEvent(port.ClearEvent{})
	if m.confirm == nil || m.confirm.reply != replyA {
		t.Fatal("清屏后前台确认不应丢失")
	}
	if m.confirm.share != shareBefore {
		t.Fatal("清屏保留前台确认时应沿用同一跨窗投影身份")
	}
	if u.confirmShare.Load() != shareBefore {
		t.Fatal("清屏后跨窗投影应仍为当前前台确认")
	}
	if len(m.parkedConfirms["B"]) != 1 {
		t.Fatalf("后台停放确认应保留，实际 %d", len(m.parkedConfirms["B"]))
	}
	if !strings.Contains(allText(m), "清屏前 A？") {
		t.Fatalf("清屏后前台确认应重新登记一行：%q", allText(m))
	}
}

// TestConfirmDropOnlyFocusSession 当前会话收轮只丢它自己的前台确认，后台停放不动。
func TestConfirmDropOnlyFocusSession(t *testing.T) {
	m, _ := newTestModel(t)
	m.setFocusSession("A")
	replyA := make(chan port.ConfirmAnswer, 1)
	replyB := make(chan port.ConfirmAnswer, 1)
	m.startConfirmFor("A", port.ConfirmRequest{Prompt: "收轮 A？"}, replyA)
	m.startConfirmFor("B", port.ConfirmRequest{Prompt: "后台 B？"}, replyB)

	m.dropConfirmsFor("A")
	if m.confirm != nil {
		t.Fatal("A 收轮后前台确认应清掉")
	}
	if len(m.parkedConfirms["B"]) != 1 {
		t.Fatalf("B 停放确认不应被 A 收轮丢弃")
	}
	m.setFocusSession("B")
	if m.confirm == nil || m.confirm.reply != replyB {
		t.Fatal("切到 B 后应恢复 B 的确认")
	}
}

// TestAbortParkedConfirm 外部取消（控制台先答/轮次取消）能按 reply 清掉停放确认。
func TestAbortParkedConfirm(t *testing.T) {
	m, _ := newTestModel(t)
	m.setFocusSession("A")
	replyB := make(chan port.ConfirmAnswer, 1)
	m.startConfirmFor("B", port.ConfirmRequest{Prompt: "后台 B？"}, replyB)
	if len(m.parkedConfirms["B"]) != 1 {
		t.Fatal("前置：B 应已停放")
	}
	m.abortConfirm(replyB)
	if len(m.parkedConfirms["B"]) != 0 {
		t.Fatal("外部取消后停放确认应清掉")
	}
	m.setFocusSession("B")
	if m.confirm != nil {
		t.Fatal("已取消的确认不应在切焦点后恢复")
	}
}

// TestConfirmOwnedDoesNotReadInputChannel 带会话归属的确认不读共享 inCh，
// 不会把当前会话的排队输入误当 y/N 应答。
func TestConfirmOwnedDoesNotReadInputChannel(t *testing.T) {
	u := newHeadless(t, Options{})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	reply := make(chan port.ConfirmAnswer, 1)
	call := newConfirmCall(reply)
	resCh := make(chan port.ConfirmAnswer, 1)
	go func() {
		ans, err := u.confirmOwned(ctx, call)
		if err != nil {
			t.Errorf("confirmOwned err = %v", err)
		}
		resCh <- ans
	}()
	u.inCh <- port.UserInput{Text: "普通输入"}
	select {
	case ans := <-resCh:
		t.Fatalf("confirmOwned 不应自行读出应答：%+v", ans)
	case <-time.After(60 * time.Millisecond):
	}
	if len(u.inCh) != 1 {
		t.Fatalf("confirmOwned 抢走了输入通道：len=%d", len(u.inCh))
	}
	reply <- port.ConfirmAnswer{Allow: true}
	select {
	case ans := <-resCh:
		if !ans.Allow {
			t.Fatalf("answer = %+v, want allow", ans)
		}
	case <-time.After(time.Second):
		t.Fatal("reply 到达后 confirmOwned 未返回")
	}
	select {
	case in := <-u.inCh:
		if in.Text != "普通输入" {
			t.Fatalf("残留在 inCh 的输入 = %q", in.Text)
		}
	default:
		t.Fatal("普通输入不应被消费")
	}
}

// TestConfirmSessionBoundAnswersThroughModel 带会话 ID 的 Confirm 经模型前台确认应答。
func TestConfirmSessionBoundAnswersThroughModel(t *testing.T) {
	u := newHeadless(t, Options{})
	u.post(activityMsg{snap: ActivitySnapshot{Focus: "S"}})
	drainSync(t, u)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	ctx = port.WithSessionID(ctx, conversation.ID("S"))
	type result struct {
		ans port.ConfirmAnswer
		err error
	}
	resCh := make(chan result, 1)
	go func() {
		ans, err := u.Confirm(ctx, port.ConfirmRequest{Prompt: "会话内确认？"})
		resCh <- result{ans: ans, err: err}
	}()
	time.Sleep(100 * time.Millisecond)
	drainSync(t, u)
	if u.m.confirm == nil || u.m.confirm.prompt != "会话内确认？" {
		t.Fatalf("前台确认未建立：%+v", u.m.confirm)
	}
	u.post(confirmResultMsg{ans: port.ConfirmAnswer{Allow: true}})
	drainSync(t, u)
	select {
	case r := <-resCh:
		if r.err != nil || !r.ans.Allow {
			t.Fatalf("结果 = %+v, %v", r.ans, r.err)
		}
	case <-time.After(time.Second):
		t.Fatal("Confirm 未收到模型侧应答")
	}
	if u.m.confirm != nil {
		t.Fatal("应答后确认态应清除")
	}
}

// TestConfirmOwnedActiveAnswersTypedInput 前台确认（含切焦点恢复后）从输入通道读到
// y/N 时经模型身份核对后作为应答；后台停放期间不消费输入。
func TestConfirmOwnedActiveAnswersTypedInput(t *testing.T) {
	u := newHeadless(t, Options{})
	u.post(activityMsg{snap: ActivitySnapshot{Focus: "A"}})
	drainSync(t, u)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	ctx = port.WithSessionID(ctx, conversation.ID("B"))
	type result struct {
		ans port.ConfirmAnswer
		err error
	}
	resCh := make(chan result, 1)
	go func() {
		ans, err := u.Confirm(ctx, port.ConfirmRequest{Prompt: "后台 B 确认？"})
		resCh <- result{ans: ans, err: err}
	}()
	time.Sleep(100 * time.Millisecond)
	drainSync(t, u)
	if u.m.confirm != nil || len(u.m.parkedConfirms["B"]) != 1 {
		t.Fatalf("B 确认应停在后台：active=%+v parked=%d", u.m.confirm, len(u.m.parkedConfirms["B"]))
	}
	u.inCh <- port.UserInput{Text: "n"}
	select {
	case r := <-resCh:
		t.Fatalf("后台停放时不应被输入应答：%+v", r)
	case <-time.After(60 * time.Millisecond):
	}
	if len(u.inCh) != 1 {
		t.Fatalf("后台停放的确认抢走了输入：len=%d", len(u.inCh))
	}
	// 切到 B：停放确认恢复前台并叫醒 Confirm 侧，排队输入被当作这一条的应答。
	u.post(activityMsg{snap: ActivitySnapshot{Focus: "B", Sessions: []SessionActivity{{ID: "B", Pending: 1}}}})
	select {
	case r := <-resCh:
		if r.err != nil || r.ans.Allow {
			t.Fatalf("结果 = %+v, %v, want deny,nil", r.ans, r.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("切到 B 后确认未被唤醒应答")
	}
	drainSync(t, u)
	if u.m.confirm != nil {
		t.Fatal("应答后确认态应清除")
	}
	if len(u.inCh) != 0 {
		t.Fatalf("输入应已被消费：len=%d", len(u.inCh))
	}
}

// TestConfirmOwnedCancelPostsAbort 无应答取消时投 confirmCancelMsg 并返回 ctx 错误。
func TestConfirmOwnedCancelPostsAbort(t *testing.T) {
	u := newHeadless(t, Options{})
	ctx, cancel := context.WithCancel(context.Background())
	reply := make(chan port.ConfirmAnswer, 1)
	call := newConfirmCall(reply)
	resCh := make(chan error, 1)
	go func() {
		_, err := u.confirmOwned(ctx, call)
		resCh <- err
	}()
	cancel()
	select {
	case err := <-resCh:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("取消后 confirmOwned 未返回")
	}
	drainSync(t, u)
}
