package wire

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// TestErrorProjected 错误必须投影成 {code,message,transient}：跨进程之后 error 接口
// 编不出内容，哨兵值也不存在（§9.3）。
func TestErrorProjected(t *testing.T) {
	env, ok, err := FromEvent(7, port.ErrorEvent{Session: "s1", Err: errors.New("boom")})
	if err != nil || !ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	var e Error
	if err := json.Unmarshal(env.Payload, &e); err != nil {
		t.Fatal(err)
	}
	if e.Message != "boom" || e.Code == "" {
		t.Fatalf("投影 = %+v", e)
	}
	if env.Session != "s1" || env.Seq != 7 {
		t.Fatalf("信封 = %+v", env)
	}

	// 取消与超时各有自己的 code；超时算瞬时，取消不算。
	env, _, _ = FromEvent(1, port.ErrorEvent{Err: fmt.Errorf("wrap: %w", context.Canceled)})
	_ = json.Unmarshal(env.Payload, &e)
	if e.Code != "canceled" || e.Transient {
		t.Fatalf("取消投影 = %+v", e)
	}
	env, _, _ = FromEvent(2, port.ErrorEvent{Err: context.DeadlineExceeded})
	_ = json.Unmarshal(env.Payload, &e)
	if e.Code != "timeout" || !e.Transient {
		t.Fatalf("超时投影 = %+v", e)
	}
}

// transientErr 声明自己可重试的错误。
type transientErr struct{}

func (transientErr) Error() string   { return "rate limited" }
func (transientErr) Transient() bool { return true }

// TestTransientComesFromSender 「是不是瞬时」只能由发送端回答。
func TestTransientComesFromSender(t *testing.T) {
	env, _, _ := FromEvent(1, port.ErrorEvent{Err: transientErr{}})
	var e Error
	_ = json.Unmarshal(env.Payload, &e)
	if !e.Transient || e.Message != "rate limited" {
		t.Fatalf("投影 = %+v", e)
	}
}

// TestUnknownEventSkipped 不认识的事件跳过而不是报错：线格式比内核旧时照常工作。
func TestUnknownEventSkipped(t *testing.T) {
	if _, ok, err := FromEvent(1, struct{ X int }{X: 1}); ok || err != nil {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
}

// TestMessageProjection 节点只搬渲染字段：附件带引用、工具带名字与回填。
func TestMessageProjection(t *testing.T) {
	m := conversation.Message{
		ID:   "m1",
		Role: conversation.RoleAssistant,
		Content: []conversation.Part{
			{Kind: conversation.PartText, Text: "the answer"},
			{Kind: conversation.PartImage, Ref: &conversation.BlobRef{Hash: "h1", MIME: "image/png"}},
			{Kind: conversation.PartTool, Tool: &conversation.ToolPart{Name: "file_read", Args: json.RawMessage(`{"path":"a"}`)}},
		},
	}
	got := ProjectMessage(m)
	if got.ID != "m1" || got.Role != "assistant" || len(got.Parts) != 3 {
		t.Fatalf("投影 = %+v", got)
	}
	if got.Parts[1].Ref != "ref:h1" {
		t.Fatalf("附件引用 = %q", got.Parts[1].Ref)
	}
	if got.Parts[2].Tool == nil || got.Parts[2].Tool.Name != "file_read" || got.Parts[2].Tool.OK {
		t.Fatalf("工具分片 = %+v", got.Parts[2].Tool)
	}
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "image/png") {
		t.Fatalf("附件字节不该上线：%s", raw)
	}
}

// TestEnvelopeRoundTrip 信封编解码后语义不变（RawMessage 只当 JSON 值）。
func TestEnvelopeRoundTrip(t *testing.T) {
	env, _, err := FromEvent(3, port.NoticeEvent{Text: "a?p=1&q=2", Attention: true})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(env)
	if err != nil {
		t.Fatal(err)
	}
	var back Envelope
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	var n Notice
	if err := json.Unmarshal(back.Payload, &n); err != nil {
		t.Fatal(err)
	}
	if n.Text != "a?p=1&q=2" || !n.Attention {
		t.Fatalf("回读 = %+v", n)
	}
}

// TestChunkSplitJoin 大帧切块后拼回原样；缺块与重复块都要报错。
func TestChunkSplitJoin(t *testing.T) {
	body := []byte(strings.Repeat("界", MaxChunk)) // 多字节字符也会被按字节切开
	chunks, err := Split("f1", body)
	if err != nil {
		t.Fatal(err)
	}
	if len(chunks) < 2 {
		t.Fatalf("应当切块，得到 %d 块", len(chunks))
	}
	got, err := Join(chunks)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(body) {
		t.Fatalf("拼回内容不一致：%d vs %d 字节", len(got), len(body))
	}
	if _, err := Join(chunks[:len(chunks)-1]); err == nil {
		t.Fatal("缺块应当报错")
	}
	if _, err := Join(append(chunks[:1], chunks[0])); err == nil {
		t.Fatal("重复块应当报错")
	}
}

// TestDeltaKeepsReasoningApart 思维链与正文必须能分开：合成一条流，前端就只能把推理
// 当成回答显示。
func TestDeltaKeepsReasoningApart(t *testing.T) {
	env, ok, err := FromEvent(1, port.DeltaEvent{
		MessageID: "m1",
		Delta:     port.Delta{Text: "thinking first", Reasoning: true},
	})
	if err != nil || !ok {
		t.Fatalf("投影失败：%v", err)
	}
	var d Delta
	if err := json.Unmarshal(env.Payload, &d); err != nil {
		t.Fatal(err)
	}
	if !d.Reasoning || d.Text != "thinking first" {
		t.Fatalf("思维链增量 = %+v", d)
	}

	env, _, err = FromEvent(2, port.DeltaEvent{MessageID: "m1", Delta: port.Delta{Text: "the answer"}})
	if err != nil {
		t.Fatal(err)
	}
	var answer Delta
	if err := json.Unmarshal(env.Payload, &answer); err != nil {
		t.Fatal(err)
	}
	if answer.Reasoning {
		t.Fatal("正文被标成了思维链；摘要流与正文靠这个字段与推理分家")
	}
}

// TestClipOutput 工具输出摘帽：短的原样，长的留头尾并记下省略字节数。
func TestClipOutput(t *testing.T) {
	short := strings.Repeat("a", outputHead+outputTail)
	if got, n := ClipOutput(short); got != short || n != 0 {
		t.Fatalf("刚好到阈值不该摘：len=%d omitted=%d", len(got), n)
	}

	// 中文字符按 3 字节算：句柄切在字符中间时要退到边界，出来的文本不能再出现替换字符。
	body := strings.Repeat("界", 20000)
	got, n := ClipOutput(body)
	if n <= 0 {
		t.Fatalf("超长输出应当摘帽，omitted=%d", n)
	}
	if !strings.HasPrefix(got, strings.Repeat("界", 10)) {
		t.Fatal("头部丢了")
	}
	if !strings.HasSuffix(got, strings.Repeat("界", 10)) {
		t.Fatal("尾部丢了：退出码与末行常在末尾")
	}
	if strings.ContainsRune(got, utf8.RuneError) {
		t.Fatal("切点落在多字节字符中间，退回边界失败")
	}
	if want := len(body) - len(got) + len("\n…\n"); n != want {
		t.Fatalf("省略字节数 = %d，按输出长度推算应为 %d", n, want)
	}
}

// TestToolOutputClippedBothWays 两处投影共用摘帽：tool_result 与 committed 里的
// 同一段输出不该出现一个全量一个截断的错位。
func TestToolOutputClippedBothWays(t *testing.T) {
	out := strings.Repeat("x", 64<<10)
	res := tool.Result{CallID: "t1", OK: true, Output: out}
	env, ok, err := FromEvent(1, port.ToolResultEvent{Result: res})
	if err != nil || !ok {
		t.Fatalf("投影失败：%v", err)
	}
	var tr ToolResult
	if err := json.Unmarshal(env.Payload, &tr); err != nil {
		t.Fatal(err)
	}
	msg := ProjectMessage(conversation.Message{
		ID: "m1", Role: conversation.RoleAssistant,
		Content: []conversation.Part{{Kind: conversation.PartTool, Tool: &conversation.ToolPart{Name: "read", Result: &res}}},
	})
	tp := msg.Parts[0].Tool
	if tr.Omitted != tp.Omitted || len(tr.Output) != len(tp.Output) {
		t.Fatalf("两处切开的不一样：result omitted=%d len=%d / committed omitted=%d len=%d",
			tr.Omitted, len(tr.Output), tp.Omitted, len(tp.Output))
	}
	if tr.Omitted == 0 {
		t.Fatal("64 KiB 的输出应当被摘帽")
	}
}
