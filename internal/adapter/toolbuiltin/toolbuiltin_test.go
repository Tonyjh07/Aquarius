package toolbuiltin

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// fakeMem 内存记忆替身（port.MemoryStore 契约内行为：按名寻址、缺失报哨兵错误）。
type fakeMem struct{ docs map[string]string }

var _ port.MemoryStore = (*fakeMem)(nil)

func newFakeMem() *fakeMem { return &fakeMem{docs: map[string]string{}} }

func (m *fakeMem) Index(context.Context) ([]port.MemoryIndexEntry, error) {
	var out []port.MemoryIndexEntry
	for name, content := range m.docs {
		if strings.TrimSpace(content) == "" {
			continue
		}
		out = append(out, port.MemoryIndexEntry{Name: name, Summary: strings.Split(content, "\n")[0]})
	}
	return out, nil
}

func (m *fakeMem) Read(_ context.Context, name string) (port.MemoryDoc, error) {
	c, ok := m.docs[name]
	if !ok {
		return port.MemoryDoc{}, port.ErrMemoryNotFound
	}
	return port.MemoryDoc{Name: name, Content: c}, nil
}

func (m *fakeMem) Write(_ context.Context, doc port.MemoryDoc) error {
	m.docs[doc.Name] = doc.Content
	return nil
}

func (m *fakeMem) Remove(_ context.Context, name string) error {
	if _, ok := m.docs[name]; !ok {
		return port.ErrMemoryNotFound
	}
	delete(m.docs, name)
	return nil
}

func (m *fakeMem) Search(_ context.Context, q string) ([]port.MemoryHit, error) {
	var out []port.MemoryHit
	ql := strings.ToLower(q)
	for name, content := range m.docs {
		for i, line := range strings.Split(content, "\n") {
			if strings.Contains(strings.ToLower(line), ql) {
				out = append(out, port.MemoryHit{Name: name, Line: i + 1, Snippet: line})
			}
		}
	}
	return out, nil
}

// call 构造工具调用。
func call(args string) tool.Call {
	return tool.Call{ID: tool.CallID("c1"), Args: json.RawMessage(args)}
}

// sessCtx 注入会话 ID 的执行上下文。
func sessCtx(id string) context.Context {
	return port.WithSessionID(context.Background(), conversation.ID(id))
}

// pick 按名字取工具。
func pick(t *testing.T, tools []port.Tool, name string) port.Tool {
	t.Helper()
	for _, tl := range tools {
		if tl.Spec().Name == name {
			return tl
		}
	}
	t.Fatalf("工具 %s 未注册", name)
	return nil
}

// TestNewRegistersAllTools 注册集合与 Risk 声明对齐 §4.3。
func TestNewRegistersAllTools(t *testing.T) {
	tools := New(Deps{Capture: &fakeCapture{}})
	want := map[string]tool.Risk{
		"memory_list": tool.Safe, "memory_read": tool.Safe, "memory_search": tool.Safe,
		"memory_write": tool.Confirm,
		"file_read":    tool.Safe, "file_list": tool.Safe, "file_search": tool.Safe,
		"file_grep":  tool.Safe,
		"file_edit":  tool.Confirm,
		"file_write": tool.Confirm, "file_delete": tool.Confirm,
		"think":     tool.Safe,
		"sleep":     tool.Safe,
		"term_exec": tool.Confirm, "job_start": tool.Confirm,
		"secret_put": tool.Confirm, "secret_forget": tool.Confirm, "secret_list": tool.Safe,
		"job_list": tool.Safe, "job_status": tool.Safe, "job_logs": tool.Safe, "job_kill": tool.Safe, "job_wait": tool.Safe,
		"watch_start": tool.Confirm, "watch_list": tool.Safe, "watch_stop": tool.Safe,
		"window_list": tool.Safe, "screen_capture": tool.Confirm,
		"ask_user":   tool.Safe,
		"web_search": tool.Safe, "web_fetch": tool.Safe,
		"skill": tool.Safe,
	}
	if len(tools) != len(want) {
		t.Fatalf("tools = %d, want %d", len(tools), len(want))
	}
	seen := map[string]bool{}
	for _, tl := range tools {
		s := tl.Spec()
		if seen[s.Name] {
			t.Fatalf("重名工具 %s", s.Name)
		}
		seen[s.Name] = true
		r, ok := want[s.Name]
		if !ok {
			t.Fatalf("未知工具 %s", s.Name)
		}
		if s.Risk != r {
			t.Fatalf("%s risk = %v, want %v", s.Name, s.Risk, r)
		}
		if len(s.Schema) == 0 || s.Description == "" {
			t.Fatalf("%s 缺 description/schema", s.Name)
		}
	}
}

// TestNamesAndDisplayNames S6/D143：Names() 的前段与 New() 的 Spec 名一一对应（词表对照
// 的单一事实源不漂移），其后是恒在名单里的几组工具——环境工具、桌面操作、host_help 与
// delegate*（各自缺依赖时不注册，但管理页要看见），且中文词表覆盖全部内置工具。
func TestNamesAndDisplayNames(t *testing.T) {
	names := Names()
	// 给截屏端口：环境工具要有屏幕才注册（envTools），词表覆盖的是「有屏幕时」的全集。
	// 桌面操作同理给一份可用实现，否则那两名只在清单里、不在工具表里。
	tools := New(Deps{Capture: &fakeCapture{}, Computer: usableFake()})
	// 尾部只剩「缺依赖时也不从清单里消失」的两组：host_help 与 delegate*。环境工具与
	// 桌面操作在上面已经给了依赖，落在前段里。
	tail := append(append([]string{}, hostNames...), delegateNames...)
	if len(names) != len(tools)+len(tail) {
		t.Fatalf("Names() = %d, New() = %d（+%d 个恒在名单里的）, want 对得上",
			len(names), len(tools), len(tail))
	}
	for i, tl := range tools {
		if want := tl.Spec().Name; names[i] != want {
			t.Fatalf("Names()[%d] = %q, want %q（须与 Spec 名一致）", i, names[i], want)
		}
	}
	for i, want := range tail {
		if got := names[len(tools)+i]; got != want {
			t.Fatalf("Names() 尾部第 %d 个 = %q, want %q（恒在清单里）", i, got, want)
		}
	}
	seen := map[string]bool{}
	for _, n := range names {
		if seen[n] {
			t.Fatalf("Names 重复 %s", n)
		}
		seen[n] = true
		if DisplayName(n) == "" || DisplayName(n) == n {
			t.Fatalf("%s 缺中文词表（DisplayName 回退原名字面）", n)
		}
	}
}

// TestDelegateNamesNotRegisteredWithoutAgents delegate* 在清单里但**不注册**：零可用代理时
// 模型面不该出现一个必然失败的入口（清单/注册两件事分开的理由）。
func TestDelegateNamesNotRegisteredWithoutAgents(t *testing.T) {
	registered := map[string]bool{}
	for _, tl := range New(Deps{}) {
		registered[tl.Spec().Name] = true
	}
	for _, n := range delegateNames {
		if registered[n] {
			t.Fatalf("%s 不该在零可用代理时注册", n)
		}
	}
}

// TestEnvToolsNeedCapture 环境工具（窗口清单、截屏）没有截屏端口就不注册：无图形产物的
// 构建给的是 nil，模型面不该出现两个必然报「本构建没有」的入口。
func TestEnvToolsNeedCapture(t *testing.T) {
	registered := map[string]bool{}
	for _, tl := range New(Deps{}) {
		registered[tl.Spec().Name] = true
	}
	for _, n := range envNames {
		if registered[n] {
			t.Fatalf("%s 不该在没有截屏端口时注册", n)
		}
	}
	withCapture := map[string]bool{}
	for _, tl := range New(Deps{Capture: &fakeCapture{}}) {
		withCapture[tl.Spec().Name] = true
	}
	for _, n := range envNames {
		if !withCapture[n] {
			t.Fatalf("%s 有截屏端口时应当注册", n)
		}
	}
}

// TestMemoryScope 记忆工具只碰全局 + 当前会话两份（§4.4）。
func TestMemoryScope(t *testing.T) {
	mem := newFakeMem()
	tools := newAllTools(mem, nil)
	ctx := sessCtx("conv1")
	other := port.SessionMemoryDoc("conv2")

	// 写其他会话记忆：Target 拒、Execute 报错。
	w := pick(t, tools, "memory_write")
	if _, _, ok := w.(port.FileTarget).Target(ctx, call(`{"name":"`+other+`","content":"x"}`)); ok {
		t.Fatal("Target 不应申报其他会话的记忆")
	}
	if _, err := w.Execute(ctx, call(`{"name":"`+other+`","content":"x"}`)); err == nil ||
		!strings.Contains(err.Error(), "can only access") {
		t.Fatalf("err = %v, want 会话隔离", err)
	}
	if _, err := w.Execute(context.Background(), call(`{"name":"`+port.SessionMemoryDoc("conv1")+`","content":"x"}`)); err == nil ||
		!strings.Contains(err.Error(), "no session context") {
		t.Fatalf("无会话上下文 err = %v", err)
	}

	// 全局写（append 缺省）与会话写。
	if _, err := w.Execute(ctx, call(`{"name":"memories.md","content":"喜欢简洁"}`)); err != nil {
		t.Fatalf("全局写: %v", err)
	}
	sname := port.SessionMemoryDoc("conv1")
	if _, err := w.Execute(ctx, call(`{"name":"`+sname+`","content":"会话要点"}`)); err != nil {
		t.Fatalf("会话写: %v", err)
	}
	if mem.docs[port.GlobalMemoryDoc] != "喜欢简洁" || mem.docs[sname] != "会话要点" {
		t.Fatalf("docs = %+v", mem.docs)
	}

	// append 拼接 / overwrite 覆盖 / 未知 mode 报错。
	if _, err := w.Execute(ctx, call(`{"name":"memories.md","content":"第二条"}`)); err != nil {
		t.Fatalf("append: %v", err)
	}
	if mem.docs[port.GlobalMemoryDoc] != "喜欢简洁\n第二条" {
		t.Fatalf("append 结果 = %q", mem.docs[port.GlobalMemoryDoc])
	}
	if _, err := w.Execute(ctx, call(`{"name":"memories.md","content":"重写","mode":"overwrite"}`)); err != nil {
		t.Fatalf("overwrite: %v", err)
	}
	if mem.docs[port.GlobalMemoryDoc] != "重写" {
		t.Fatalf("overwrite 结果 = %q", mem.docs[port.GlobalMemoryDoc])
	}
	if _, err := w.Execute(ctx, call(`{"name":"memories.md","content":"x","mode":"merge"}`)); err == nil {
		t.Fatal("未知 mode 应报错")
	}
	if _, err := w.Execute(ctx, call(`{"name":"memories.md"}`)); err == nil ||
		!strings.Contains(err.Error(), "content must not be empty") {
		t.Fatalf("空 content err = %v", err)
	}

	// list 只显示白名单两份（其它会话记忆即使存在也不可见）。
	mem.docs[other] = "别会话"
	l := pick(t, tools, "memory_list")
	res, err := l.Execute(ctx, call(""))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(res.Output, "conv2") {
		t.Fatalf("list 泄漏其他会话: %q", res.Output)
	}
	if !strings.Contains(res.Output, port.GlobalMemoryDoc) || !strings.Contains(res.Output, sname) {
		t.Fatalf("list 缺白名单项: %q", res.Output)
	}

	// read / search 同样受白名单约束。
	r := pick(t, tools, "memory_read")
	if _, err := r.Execute(ctx, call(`{"name":"`+other+`"}`)); err == nil {
		t.Fatal("read 其他会话应报错")
	}
	if res, err := r.Execute(ctx, call(`{"name":"`+port.GlobalMemoryDoc+`"}`)); err != nil || res.Output != "重写" {
		t.Fatalf("read = %q, %v", res.Output, err)
	}
	s := pick(t, tools, "memory_search")
	res, err = s.Execute(ctx, call(`{"query":"别"}`))
	if err != nil || strings.Contains(res.Output, "conv2") {
		t.Fatalf("search 泄漏: %q, %v", res.Output, err)
	}
	res, err = s.Execute(ctx, call(`{"query":"要点"}`))
	if err != nil || !strings.Contains(res.Output, sname+":1:") {
		t.Fatalf("search 缺命中: %q, %v", res.Output, err)
	}

	// memory_write 申报的 FileTarget = 写 + 解析出的磁盘路径。
	pathOf := func(name string) (string, bool) { return filepath.Join("D", name), true }
	wt := pick(t, newAllTools(mem, pathOf), "memory_write").(port.FileTarget)
	p, op, ok := wt.Target(ctx, call(`{"name":"memories.md","content":"x"}`))
	if !ok || op.String() != "write" || filepath.Base(p) != port.GlobalMemoryDoc {
		t.Fatalf("Target = %q/%v/%v", p, op, ok)
	}
}

// TestMemoryFileTargetWithoutPathOf 未注入路径解析时不申报（回退执行类判定）。
func TestMemoryFileTargetWithoutPathOf(t *testing.T) {
	w := pick(t, newAllTools(newFakeMem(), nil), "memory_write").(port.FileTarget)
	if _, _, ok := w.Target(sessCtx("c"), call(`{"name":"memories.md","content":"x"}`)); ok {
		t.Fatal("pathOf 为 nil 不应申报")
	}
}

// TestRelativePathSuggestsSandbox 相对路径报错附特权沙盒提示（装配根注入沙盒时，
// 反馈：报错需给出可行动的替代路径）；未注入（空）时保持原消息。
func TestRelativePathSuggestsSandbox(t *testing.T) {
	ctx := context.Background()
	sbx := filepath.Join(t.TempDir(), "sandbox") // 平台合法绝对路径
	tools := New(Deps{Memory: newFakeMem(), Jobs: &fakeJobs{}, Sandbox: sbx})
	w := pick(t, tools, "file_write")
	args := call(`{"path":"rel/x.md","content":"c"}`)
	_, err := w.Execute(ctx, args)
	if err == nil {
		t.Fatal("相对路径应报错")
	}
	for _, want := range []string{"must be absolute", "privileged sandbox", fmt.Sprintf("%q", sbx)} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("err = %v, 缺 %q", err, want)
		}
	}
	// Target 仍不申报相对路径（提示只出现在执行错误里）。
	if _, _, ok := w.(port.FileTarget).Target(ctx, args); ok {
		t.Fatal("Target 不应申报相对路径")
	}
	// 未注入沙盒：原消息、不带提示（既有测试缺省路径）。
	plain := pick(t, newAllTools(newFakeMem(), nil), "file_write")
	_, err = plain.Execute(ctx, args)
	if err == nil || strings.Contains(err.Error(), "privileged sandbox") {
		t.Fatalf("空沙盒 err = %v, want 原消息无提示", err)
	}
	// 相对沙盒同样不提示——不能建议一个会被同一条规则再次拒绝的路径。
	rel := pick(t, New(Deps{Memory: newFakeMem(), Jobs: &fakeJobs{}, Sandbox: "rel-sandbox"}), "file_write")
	_, err = rel.Execute(ctx, args)
	if err == nil || strings.Contains(err.Error(), "privileged sandbox") {
		t.Fatalf("相对沙盒 err = %v, want 无提示", err)
	}
}

// TestFileTools 文件工具：绝对路径强制、读写删、二进制拒绝、搜索。
func TestFileTools(t *testing.T) {
	dir := t.TempDir()
	tools := newAllTools(newFakeMem(), nil)
	ctx := context.Background()

	// 相对路径一律拒绝（无工作区概念）。
	for _, name := range []string{"file_read", "file_list", "file_write", "file_delete"} {
		tl := pick(t, tools, name)
		args := `{"path":"rel/x.txt"}`
		if name == "file_write" {
			args = `{"path":"rel/x.txt","content":"c"}`
		}
		if _, err := tl.Execute(ctx, call(args)); err == nil ||
			!strings.Contains(err.Error(), "must be absolute") {
			t.Fatalf("%s 相对路径 err = %v", name, err)
		}
		if _, _, ok := tl.(port.FileTarget).Target(ctx, call(args)); ok {
			t.Fatalf("%s Target 不应申报相对路径", name)
		}
	}

	// write → read 往返（父目录自动创建、原子换入无 .tmp 残留）。
	target := filepath.Join(dir, "sub", "a.txt")
	w := pick(t, tools, "file_write")
	if _, err := w.Execute(ctx, call(`{"path":`+js(target)+`,"content":"你好 world"}`)); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("文件未写入磁盘: %v", err)
	}
	if m, _ := filepath.Glob(target + "*"); len(m) > 1 {
		t.Fatalf("残留临时文件: %v", m)
	}
	r := pick(t, tools, "file_read")
	res, err := r.Execute(ctx, call(`{"path":`+js(target)+`}`))
	if err != nil || res.Output != "1: 你好 world" {
		t.Fatalf("read = %q, %v", res.Output, err)
	}
	// 申报：读/写分开。
	if _, op, ok := r.(port.FileTarget).Target(ctx, call(`{"path":`+js(target)+`}`)); !ok || op.String() != "read" {
		t.Fatalf("read Target = %v/%v", op, ok)
	}
	if _, op, ok := w.(port.FileTarget).Target(ctx, call(`{"path":`+js(target)+`,"content":"x"}`)); !ok || op.String() != "write" {
		t.Fatalf("write Target = %v/%v", op, ok)
	}

	// 二进制拒绝。
	bin := filepath.Join(dir, "b.bin")
	if err := os.WriteFile(bin, []byte{1, 2, 0, 4}, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Execute(ctx, call(`{"path":`+js(bin)+`}`)); err == nil ||
		!strings.Contains(err.Error(), "binary") {
		t.Fatalf("binary err = %v", err)
	}

	// list：目录名带 /，空目录提示。
	l := pick(t, tools, "file_list")
	res, err = l.Execute(ctx, call(`{"path":`+js(dir)+`}`))
	if err != nil || !strings.Contains(res.Output, "sub/") || !strings.Contains(res.Output, "b.bin") {
		t.Fatalf("list = %q, %v", res.Output, err)
	}
	empty := filepath.Join(dir, "empty")
	if err := os.Mkdir(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	if res, err = l.Execute(ctx, call(`{"path":`+js(empty)+`}`)); err != nil || res.Output != "(no entries)" {
		t.Fatalf("empty list = %q, %v", res.Output, err)
	}

	// search：大小写不敏感、命中绝对路径、缺 query 报错。
	s := pick(t, tools, "file_search")
	res, err = s.Execute(ctx, call(`{"path":`+js(dir)+`,"query":"A.TXT"}`))
	if err != nil || !strings.Contains(res.Output, target) {
		t.Fatalf("search = %q, %v", res.Output, err)
	}
	if _, err := s.Execute(ctx, call(`{"path":`+js(dir)+`,"query":""}`)); err == nil {
		t.Fatal("空 query 应报错")
	}

	// delete：删文件成功、删不存在报错。
	d := pick(t, tools, "file_delete")
	if _, err := d.Execute(ctx, call(`{"path":`+js(target)+`}`)); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := d.Execute(ctx, call(`{"path":`+js(target)+`}`)); err == nil {
		t.Fatal("重复删除应报错")
	}
	// 非空目录拒绝。
	if _, err := d.Execute(ctx, call(`{"path":`+js(dir)+`}`)); err == nil {
		t.Fatal("非空目录删除应报错")
	}
}

// TestReadMissingFile 不存在文件的报错可读。
func TestReadMissingFile(t *testing.T) {
	tools := newAllTools(newFakeMem(), nil)
	r := pick(t, tools, "file_read")
	p := filepath.Join(t.TempDir(), "nope.txt")
	if _, err := r.Execute(context.Background(), call(`{"path":`+js(p)+`}`)); err == nil {
		t.Fatal("缺失文件应报错")
	}
}

// TestThinkNoOp think 为 Safe no-op。
func TestThinkNoOp(t *testing.T) {
	th := pick(t, newAllTools(newFakeMem(), nil), "think")
	if th.Spec().Risk != tool.Safe {
		t.Fatalf("risk = %v", th.Spec().Risk)
	}
	res, err := th.Execute(context.Background(), call(`{"thought":"先想清楚再答"}`))
	if err != nil || !res.OK {
		t.Fatalf("think = %+v, %v", res, err)
	}
	// 空白内容（含缺 thought 键）报失败，不入树。
	for _, args := range []string{`{"thought":"  "}`, `{}`} {
		if res, err := th.Execute(context.Background(), call(args)); err == nil || res.OK {
			t.Fatalf("空白 thought 应报错, args=%s res=%+v err=%v", args, res, err)
		}
	}
}

// TestBadJSONArgs 非法参数统一报 JSON 错误。
func TestBadJSONArgs(t *testing.T) {
	tools := newAllTools(newFakeMem(), nil)
	bad := tool.Call{ID: "c", Args: json.RawMessage(`not-json`)}
	for _, name := range []string{"memory_read", "memory_write", "file_read", "think"} {
		if _, err := pick(t, tools, name).Execute(context.Background(), bad); err == nil {
			t.Fatalf("%s 非法 JSON 应报错", name)
		}
	}
}

// js JSON 字符串字面量（路径入参）。
func js(s string) string { b, _ := json.Marshal(s); return string(b) }
