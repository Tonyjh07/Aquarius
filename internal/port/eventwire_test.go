package port

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
)

// 事件线格式审计（SRV 前置）：Presenter 的事件集能不能经 JSON 无损往返。
//
// port.Event 是 any，没有封闭联合，所以新增事件类型时编译器不会提醒补线格式。
// 下面这张表是唯一清单，加事件必须同步加进来——TestEventWireInventory 会核对条数。

type eventSample struct {
	Name  string
	Value any
	// Offline 按线格式契约不上线的字段（tag 为 `-`）：比较往返结果前要归一为零值，
	// 否则会把「本来就不发」当成「发丢了」。
	Offline []string
}

func eventSamples() []eventSample {
	usage := &conversation.Usage{
		InputTokens: 1200, OutputTokens: 340, CostUSD: 0.0125,
		CacheRead: 900, CacheWrite5m: 100, CostCurrency: "USD",
	}
	return []eventSample{
		{Name: "DeltaEvent", Value: DeltaEvent{
			MessageID: "m-1",
			Delta: Delta{
				Text:      "你好",
				Usage:     usage,
				Title:     "会话标题",
				Server:    &ServerBlock{Tool: "deepseek_read_url", Kind: "read_link", URL: "https://x.test/a", Title: "A", Raw: json.RawMessage(`{"a":1}`)},
				ToolCalls: []ToolCallDelta{{Index: 0, ID: "k-1", Name: "web_fetch", ArgsDelta: `{"u":"x"}`}},
				Reasoning: true, ReasoningSignature: "anthropic:sig",
			},
			Summary: true,
		}},
		{Name: "ToolCallEvent", Value: ToolCallEvent{
			MessageID: "m-2",
			Call:      tool.Call{ID: "k-2", Name: "read", Args: json.RawMessage(`{"path":"a.txt"}`)},
		}},
		{Name: "ToolResultEvent", Value: ToolResultEvent{
			Result: tool.Result{
				CallID: "k-2", OK: true, Output: "内容", Images: []tool.ImageRef{{Hash: "h", MIME: "image/png", Name: "a.png", Size: 12}},
				Fallback: "https://x.test/b",
			},
		}},
		{Name: "CommittedEvent", Value: CommittedEvent{Message: sampleMessage()}},
		{Name: "HistoryEvent", Value: HistoryEvent{Message: sampleMessage()}},
		{Name: "ClearEvent", Value: ClearEvent{}},
		{Name: "ErrorEvent", Value: ErrorEvent{Err: fmt.Errorf("上游 429: %w", ErrTransient)}, Offline: []string{"Err"}},
		{Name: "NoticeEvent", Value: NoticeEvent{Text: "已省略 3 条", Source: "plugin:demo", Attention: true}},
		{Name: "TextViewEvent", Value: TextViewEvent{Title: "装配上下文", Text: "……"}},
		{Name: "OpenViewEvent", Value: OpenViewEvent{Plugin: "p", ViewID: "main"}},
		{Name: "CloseViewEvent", Value: CloseViewEvent{Plugin: "p"}},
		{Name: "RefreshViewEvent", Value: RefreshViewEvent{Plugin: "p", ViewID: "main"}},
	}
}

func sampleMessage() conversation.Message {
	when := time.Date(2026, 12, 13, 18, 0, 0, 0, time.UTC)
	return conversation.Message{
		ID: "m-3", Parent: "m-2", Role: conversation.RoleAssistant,
		Content: []conversation.Part{
			{Kind: conversation.PartText, Text: "回答"},
			{Kind: conversation.PartThinking, Text: "想", Signature: "anthropic:sig"},
			{Kind: conversation.PartImage, Ref: &conversation.BlobRef{Hash: "h", MIME: "image/png", Name: "a.png", Size: 3}},
			{Kind: conversation.PartTool, Tool: &conversation.ToolPart{
				CallID: "k-1", Name: "read", Args: json.RawMessage(`{"p":1}`),
				Result: &tool.Result{CallID: "k-1", OK: true, Output: "ok"},
			}},
			{Kind: conversation.PartServer, Server: &conversation.ServerPart{Tool: "t", Kind: "read_link", URL: "https://x.test", Raw: json.RawMessage(`{"r":1}`)}},
		},
		Outcome: conversation.OutcomeDone, Model: "m", Usage: conversation.Usage{InputTokens: 1},
		Source: "job:x", Trigger: true, Trust: conversation.TrustHost, CreatedAt: when,
	}
}

// TestEventWireRoundTrip 每条事件 marshal → unmarshal → 再 marshal，要求两次字节
// 相同，且解码后的值与样本深相等。
//
// 字节相同只能证明「再编码稳定」，不能证明「没有丢字段」——丢掉的字段第二次编码
// 时同样缺席。所以要再比一次深相等。
func TestEventWireRoundTrip(t *testing.T) {
	for _, s := range eventSamples() {
		s := s
		t.Run(s.Name, func(t *testing.T) {
			raw, err := json.Marshal(s.Value)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			dst := reflect.New(reflect.TypeOf(s.Value))
			if err := json.Unmarshal(raw, dst.Interface()); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			got := dst.Elem().Interface()

			raw2, err := json.Marshal(got)
			if err != nil {
				t.Fatalf("re-marshal: %v", err)
			}
			if string(raw) != string(raw2) {
				t.Fatalf("再编码不稳定\n第一次: %s\n第二次: %s", raw, raw2)
			}
			want := zeroFields(s.Value, s.Offline)
			if !reflect.DeepEqual(want, got) {
				t.Fatalf("往返丢字段\n原值: %#v\n解码: %#v", want, got)
			}
		})
	}
}

// zeroFields 把不上线的字段置零，用于按线格式契约比较。
func zeroFields(v any, names []string) any {
	if len(names) == 0 {
		return v
	}
	rv := reflect.ValueOf(v)
	cp := reflect.New(rv.Type()).Elem()
	cp.Set(rv)
	for _, n := range names {
		if f := cp.FieldByName(n); f.IsValid() && f.CanSet() {
			f.Set(reflect.Zero(f.Type()))
		}
	}
	return cp.Interface()
}

// TestErrorEventErrStaysOffWire 钉住「错误文本必须另行投影」这条。
//
// Err 是接口，编码只能得到空对象：不投影的话，线上连一个字的错误原因都没有，
// 而接收端拿到 {} 还会解码失败。
func TestErrorEventErrStaysOffWire(t *testing.T) {
	raw, err := json.Marshal(ErrorEvent{Err: fmt.Errorf("上游 429: %w", ErrTransient)})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if string(raw) != "{}" {
		t.Fatalf("ErrorEvent 编码为 %s，期望 {}", raw)
	}
	if strings.Contains(string(raw), "429") {
		t.Fatalf("错误文本漏到线上: %s", raw)
	}
}

// TestEventWireSize 量一下单条事件多大，用来判断线格式要不要分帧与批量。
//
// 不是断言，是给设计用的数字：文本类事件（HistoryEvent / CommittedEvent）带着整篇
// 节点，一份摄取的长文档就是几 MB；增量类事件很小但条数多。
func TestEventWireSize(t *testing.T) {
	sizes := func(name string, v any) {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("%s: marshal: %v", name, err)
		}
		t.Logf("%-16s %8d 字节", name, len(raw))
	}

	sizes("DeltaEvent", DeltaEvent{MessageID: "c1m17", Delta: Delta{Text: "好"}})
	sizes("NoticeEvent", NoticeEvent{Text: "已省略 3 条"})

	big := sampleMessage()
	big.Content = []conversation.Part{{Kind: conversation.PartDoc, Text: strings.Repeat("文", 100_000)}}
	sizes("HistoryEvent/10万", HistoryEvent{Message: big})

	mid := sampleMessage()
	mid.Content = []conversation.Part{{Kind: conversation.PartText, Text: strings.Repeat("文", 3_000)}}
	sizes("CommittedEvent/3千", CommittedEvent{Message: mid})
}

// TestEventWireInventory 递归审计事件字段能否用 JSON 表达，并核对清单完整性。
//
// 四条判据：
//   - 不支持类型（func / chan / complex / unsafe.Pointer / 非字符串键的 map）→ 出线直接报错；
//   - 接口类型（含 error）若没标 `-` → 编码成空对象，语义丢失；
//   - 字段没有 json tag → 线名等于 Go 字段名，重命名即破协议；
//   - 标了 `-` 的字段是**显式不上线**，必须逐个登记，新增一个就要重新考虑线格式。
func TestEventWireInventory(t *testing.T) {
	var badType, badIface, noTag, offline []string
	seen := map[reflect.Type]bool{}

	var walk func(t reflect.Type, path string)
	walk = func(t reflect.Type, path string) {
		for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice || t.Kind() == reflect.Array {
			t = t.Elem()
		}
		if t.Kind() == reflect.Interface {
			badIface = append(badIface, path+": "+t.String())
			return
		}
		if t.PkgPath() == "" { // 内建类型
			switch t.Kind() {
			case reflect.Func, reflect.Chan, reflect.Complex64, reflect.Complex128, reflect.UnsafePointer:
				badType = append(badType, path+": "+t.String())
			}
			return
		}
		if t == reflect.TypeOf(json.RawMessage{}) || t == reflect.TypeOf(time.Time{}) {
			return
		}
		if seen[t] {
			return
		}
		seen[t] = true
		if t.Kind() == reflect.Map {
			if t.Key().Kind() != reflect.String {
				badType = append(badType, path+": map 键非字符串 "+t.String())
			}
			walk(t.Elem(), path+"[]")
			return
		}
		if t.Kind() != reflect.Struct {
			return
		}
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if !f.IsExported() {
				continue
			}
			fp := path + "." + f.Name
			if _, ok := f.Tag.Lookup("json"); !ok {
				noTag = append(noTag, fp)
			}
			if f.Tag.Get("json") == "-" {
				offline = append(offline, fp)
				continue
			}
			walk(f.Type, fp)
		}
	}

	for _, s := range eventSamples() {
		walk(reflect.TypeOf(s.Value), s.Name)
	}
	sort.Strings(badType)
	sort.Strings(badIface)
	sort.Strings(noTag)
	sort.Strings(offline)

	for _, l := range badType {
		t.Errorf("不可 JSON 表达的字段：%s", l)
	}
	for _, l := range badIface {
		t.Errorf("接口字段没标 `-`（编码后语义丢失）：%s", l)
	}
	for _, l := range noTag {
		t.Errorf("缺 json tag（线名随 Go 字段名漂移）：%s", l)
	}

	if len(eventSamples()) != 12 {
		t.Fatalf("事件样本 %d 条，ui.go 声明 12 类，加事件时同步更新本表", len(eventSamples()))
	}
	// 不上线的字段必须仍是这一个。多一个就要重新评估线格式：新加的 `-` 意味着
	// 某类信息在跨进程时没有承载物。
	wantOffline := []string{"ErrorEvent.Err"}
	if strings.Join(offline, ",") != strings.Join(wantOffline, ",") {
		t.Fatalf("不上线的字段清单变了：%v，期望 %v", offline, wantOffline)
	}
}
