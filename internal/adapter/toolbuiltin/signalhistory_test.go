package toolbuiltin

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

type fakeHistory struct {
	recs []port.SignalRecord
	err  error
	q    port.SignalQuery
}

func (f *fakeHistory) History(_ context.Context, q port.SignalQuery) ([]port.SignalRecord, error) {
	f.q = q
	return f.recs, f.err
}

func (f *fakeHistory) DeadLetters(context.Context, int) ([]port.SignalDeadLetter, error) {
	return nil, nil
}

func findTool(tools []port.Tool, name string) port.Tool {
	for _, t := range tools {
		if t.Spec().Name == name {
			return t
		}
	}
	return nil
}

// TestSignalHistoryRegisteredOnlyWhenEnabled 没接流水面不声明 signal_history；接上才出现。
func TestSignalHistoryRegisteredOnlyWhenEnabled(t *testing.T) {
	if findTool(New(Deps{}), "signal_history") != nil {
		t.Fatal("未启用 signals 时不应注册 signal_history")
	}
	h := &fakeHistory{}
	tl := findTool(New(Deps{SignalHistory: h}), "signal_history")
	if tl == nil {
		t.Fatal("启用后应注册 signal_history")
	}
	if tl.Spec().Risk != tool.Safe {
		t.Fatalf("signal_history 应为 Safe，得到 %q", tl.Spec().Risk)
	}
}

// TestSignalHistoryExecute 返回格式化流水（最新在前标记、来源、投递数、摘要）；
// 空结果给 "(no signals)"；查询参数透传。
func TestSignalHistoryExecute(t *testing.T) {
	at := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	h := &fakeHistory{recs: []port.SignalRecord{
		{At: at, Topic: port.SignalJobDone, Source: "job:j1", Hits: 1, Delivered: 1, Text: "job finished"},
		{At: at.Add(-time.Minute), Topic: port.SignalFileChanged, Hits: 1, Observe: true, Truncated: true, Text: "changed"},
	}}
	tl := &signalHistoryTool{hist: h}
	res, err := tl.Execute(context.Background(), tool.Call{Args: []byte(`{"topic":"job.done","since_minutes":60,"query":"job","limit":5}`)})
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if !res.OK {
		t.Fatalf("OK = false: %+v", res)
	}
	for _, want := range []string{"job.done", "job:j1", "delivered 1/1", "job finished", "observe only", "truncated"} {
		if !strings.Contains(res.Output, want) {
			t.Fatalf("输出缺 %q：\n%s", want, res.Output)
		}
	}
	if h.q.Topic != "job.done" || h.q.Text != "job" || h.q.Limit != 5 || h.q.Since.IsZero() {
		t.Fatalf("查询参数 = %+v", h.q)
	}

	emptyHist := &fakeHistory{}
	empty := &signalHistoryTool{hist: emptyHist}
	res, err = empty.Execute(context.Background(), tool.Call{})
	if err != nil || res.Output != "(no signals)" {
		t.Fatalf("空结果 = %+v err=%v", res, err)
	}
	if emptyHist.q.Limit != 20 {
		t.Fatalf("缺省 limit 应显式落 20（schema/文案口径），得到 %d", emptyHist.q.Limit)
	}

	bad := &signalHistoryTool{hist: &fakeHistory{err: errors.New("io")}}
	if _, err := bad.Execute(context.Background(), tool.Call{}); err == nil {
		t.Fatal("底层错误应上抛")
	}
	if _, err := (&signalHistoryTool{}).Execute(context.Background(), tool.Call{}); err == nil {
		t.Fatal("nil 流水面应报错")
	}
	if _, err := empty.Execute(context.Background(), tool.Call{Args: []byte(`{"limit":999}`)}); err == nil {
		t.Fatal("limit 越界应报错")
	}
}
