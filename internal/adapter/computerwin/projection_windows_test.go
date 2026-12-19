//go:build windows

package computerwin

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

type fakeNode struct {
	data     nodeData
	children []int
}

type fakeSource struct {
	nodes    []fakeNode
	readErr  map[int]error
	childErr map[int]error
	kept     map[int]port.ComputerElementID
	actions  map[int][]string
	released map[int]bool
}

func newFakeSource(nodes []fakeNode) *fakeSource {
	return &fakeSource{
		nodes:    nodes,
		readErr:  map[int]error{},
		childErr: map[int]error{},
		kept:     map[int]port.ComputerElementID{},
		actions:  map[int][]string{},
		released: map[int]bool{},
	}
}

func (s *fakeSource) read(el int) (nodeData, error) {
	if err := s.readErr[el]; err != nil {
		return nodeData{}, err
	}
	return s.nodes[el].data, nil
}

func (s *fakeSource) children(el int) ([]int, error) {
	if err := s.childErr[el]; err != nil {
		return nil, err
	}
	return append([]int(nil), s.nodes[el].children...), nil
}

func (s *fakeSource) keep(el int, id port.ComputerElementID, actions []string) {
	s.kept[el] = id
	s.actions[el] = actions
}

func (s *fakeSource) release(el int) { s.released[el] = true }

func node(ct int32, name, value string, actions ...string) nodeData {
	return nodeData{ControlType: ct, Name: name, Value: value, Actions: actions}
}

// 纯容器不输出行也不增层级；子节点缩进按实际父行算。
func TestProjectSkipsContainersAndIndents(t *testing.T) {
	src := newFakeSource([]fakeNode{
		{data: node(50026, "", ""), children: []int{1}},                                     // Group 纯容器
		{data: node(50000, "OK", "", port.ActSetValue, port.ActInvoke), children: []int{2}}, // Button
		{data: node(50004, "Name", "Bob", port.ActSetValue)},                                // Edit
	})
	got, err := projectSnapshot[int](src, 0, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	want := "- [e1] Button \"OK\" actions=invoke,setValue\n  - [e2] Edit \"Name\" value=\"Bob\" actions=setValue"
	if got.Text != want {
		t.Fatalf("text:\n%s\nwant:\n%s", got.Text, want)
	}
	if got.Nodes != 2 || got.Truncated {
		t.Fatalf("nodes=%d truncated=%v", got.Nodes, got.Truncated)
	}
	if src.kept[1] != "e1" || src.kept[2] != "e2" {
		t.Fatalf("kept = %v", src.kept)
	}
	if !src.released[0] {
		t.Fatal("纯容器引用应在投影后释放")
	}
	if src.released[1] || src.released[2] {
		t.Fatal("保留的元素不应被释放")
	}
	if got := strings.Join(src.actions[1], ","); got != "invoke,setValue" {
		t.Fatalf("actions = %q, want normalized order", got)
	}
}

// 名字与值里的换行/控制字符压成空格、合并空白，再按 Go 字符串字面量转义。
func TestProjectCleansAndQuotesText(t *testing.T) {
	src := newFakeSource([]fakeNode{
		{data: node(50000, "Say \"Hi\"\nNow\tplease  ", "  a\r\nb  ", port.ActInvoke)},
	})
	got, err := projectSnapshot[int](src, 0, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	want := `- [e1] Button "Say \"Hi\" Now please" value="a b" actions=invoke`
	if got.Text != want {
		t.Fatalf("text = %q, want %q", got.Text, want)
	}
}

func TestCleanNodeTextLimits(t *testing.T) {
	longName := strings.Repeat("界", maxNameRunes+10)
	cleaned := cleanNodeText(longName, maxNameRunes)
	if utf8.RuneCountInString(cleaned) != maxNameRunes {
		t.Fatalf("name runes = %d, want %d", utf8.RuneCountInString(cleaned), maxNameRunes)
	}
	if !strings.HasSuffix(cleaned, "...") {
		t.Fatalf("truncated name %q must end with ...", cleaned[len(cleaned)-6:])
	}
	longValue := strings.Repeat("v", maxValueRunes+10)
	if got := cleanNodeText(longValue, maxValueRunes); utf8.RuneCountInString(got) != maxValueRunes || !strings.HasSuffix(got, "...") {
		t.Fatalf("value = %d runes, suffix %q", utf8.RuneCountInString(got), got[len(got)-3:])
	}
	// 短限长不产生越界；控制字符先变成空格再参与限长。
	if got := cleanNodeText("abc\x00def", 2); got != "ab" {
		t.Fatalf("cleanNodeText short limit = %q, want %q", got, "ab")
	}
	if got := cleanNodeText("a\x00b\x1bc", 0); got != "a b c" {
		t.Fatalf("cleanNodeText control chars = %q, want %q", got, "a b c")
	}
	if got := cleanNodeText(" \t \n ", 0); got != "" {
		t.Fatalf("whitespace only = %q", got)
	}
}

// 达到节点上限即停，不输出第 maxNodes+1 棵，也不切半行；未处理的兄弟引用逐个释放。
func TestProjectNodeLimit(t *testing.T) {
	src := newFakeSource([]fakeNode{
		{data: node(50032, "Root", ""), children: []int{1, 2, 3}},
		{data: node(50000, "A", "", port.ActInvoke)},
		{data: node(50000, "B", "", port.ActInvoke)},
		{data: node(50000, "C", "", port.ActInvoke)},
	})
	got, err := projectSnapshot[int](src, 0, 3, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got.Nodes != 3 || !got.Truncated {
		t.Fatalf("nodes=%d truncated=%v", got.Nodes, got.Truncated)
	}
	if strings.Contains(got.Text, "C") || strings.Count(got.Text, "\n") != 2 {
		t.Fatalf("unexpected text:\n%s", got.Text)
	}
	if len(src.kept) != 3 {
		t.Fatalf("kept %d elements, want 3", len(src.kept))
	}
	if !src.released[3] {
		t.Fatal("截断后已取到的兄弟引用未释放")
	}
}

// 字符预算按整行判定：装不下下一行就截断，不输出半行，也不改变已写行。
func TestProjectCharLimit(t *testing.T) {
	tree := []fakeNode{
		{data: node(50032, "Root", ""), children: []int{1, 2, 3}},
		{data: node(50000, "A", "", port.ActInvoke)},
		{data: node(50000, "B", "", port.ActInvoke)},
		{data: node(50000, "C", "", port.ActInvoke)},
	}
	full, err := projectSnapshot[int](newFakeSource(tree), 0, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(full.Text, "\n")
	if len(lines) != 4 {
		t.Fatalf("baseline lines = %d", len(lines))
	}
	budget := utf8.RuneCountInString(strings.Join(lines[:3], "\n"))
	src := newFakeSource(tree)
	got, err := projectSnapshot[int](src, 0, 0, budget)
	if err != nil {
		t.Fatal(err)
	}
	if got.Nodes != 3 || !got.Truncated {
		t.Fatalf("nodes=%d truncated=%v", got.Nodes, got.Truncated)
	}
	want := strings.Join(lines[:3], "\n")
	if got.Text != want {
		t.Fatalf("text mismatch:\n%s\nwant:\n%s", got.Text, want)
	}
	if !src.released[3] {
		t.Fatal("字符预算截断后兄弟引用未释放")
	}
	// 比第一行还小：一行都不输出。
	small, err := projectSnapshot[int](newFakeSource(tree), 0, 0, 5)
	if err != nil {
		t.Fatal(err)
	}
	if small.Nodes != 0 || small.Text != "" || !small.Truncated {
		t.Fatalf("small budget = %+v", small)
	}
}

// 读取失败时释放当前引用；子节点读取失败时，已交给快照的保留元素由调用方统一释放。
func TestProjectErrorReleases(t *testing.T) {
	boom := errors.New("com boom")
	src := newFakeSource([]fakeNode{
		{data: node(50032, "Root", ""), children: []int{1}},
		{data: node(50000, "A", "", port.ActInvoke)},
	})
	src.readErr[0] = boom
	if _, err := projectSnapshot[int](src, 0, 0, 0); !errors.Is(err, boom) {
		t.Fatalf("read error = %v", err)
	}
	if !src.released[0] {
		t.Fatal("read 失败后引用未释放")
	}
	src = newFakeSource([]fakeNode{
		{data: node(50032, "Root", ""), children: []int{1}},
		{data: node(50000, "A", "", port.ActInvoke)},
	})
	src.childErr[0] = boom
	if _, err := projectSnapshot[int](src, 0, 0, 0); !errors.Is(err, boom) {
		t.Fatalf("children error = %v", err)
	}
	// 根已交给快照（keep），由调用方在失败路径上统一释放 src.elems；投影本身不重复释放。
	if src.kept[0] != "e1" || src.released[0] {
		t.Fatalf("kept=%v released=%v", src.kept, src.released)
	}
	// 纯容器没有交给快照，children 失败要释放容器自身。
	container := newFakeSource([]fakeNode{
		{data: node(50026, "", ""), children: []int{1}},
		{data: node(50000, "A", "", port.ActInvoke)},
	})
	container.childErr[0] = boom
	if _, err := projectSnapshot[int](container, 0, 0, 0); !errors.Is(err, boom) {
		t.Fatalf("container children error = %v", err)
	}
	if !container.released[0] {
		t.Fatal("纯容器 children 失败后未释放容器引用")
	}
	// 子节点读取失败时，尚未处理的兄弟也要释放。
	mid := newFakeSource([]fakeNode{
		{data: node(50032, "Root", ""), children: []int{1, 2, 3}},
		{data: node(50000, "A", "", port.ActInvoke)},
		{data: node(50000, "B", "", port.ActInvoke)},
		{data: node(50000, "C", "", port.ActInvoke)},
	})
	mid.readErr[2] = boom
	if _, err := projectSnapshot[int](mid, 0, 0, 0); !errors.Is(err, boom) {
		t.Fatalf("mid read error = %v", err)
	}
	if !mid.released[2] || !mid.released[3] {
		t.Fatalf("released = %v, want B and C released", mid.released)
	}
}

func TestNormalizeActionsAndControlTypes(t *testing.T) {
	got := normalizeActions([]string{port.ActSetValue, port.ActInvoke, port.ActSetValue, "other"})
	if strings.Join(got, ",") != "invoke,setValue" {
		t.Fatalf("normalizeActions = %v", got)
	}
	if normalizeActions(nil) == nil {
		t.Fatal("normalizeActions(nil) 应返回空切片而非 nil，方便断言")
	}
	if controlTypeName(50000) != "Button" || controlTypeName(50004) != "Edit" || controlTypeName(50032) != "Window" {
		t.Fatal("control type mapping drift")
	}
	if controlTypeName(0) != "Other" || controlTypeName(99999) != "Other" {
		t.Fatal("unknown control type should map to Other")
	}
}
