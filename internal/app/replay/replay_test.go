package replay

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/adapter/toolbuiltin"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// bld 造一棵时间可控的会话树：AppendCommitted 直接给 CreatedAt，比 Append 依赖真实时钟
// 更稳（同一轮里多条调用本来就共享节点时间，测试要的正是"同秒不同序"）。
type bld struct {
	t  *testing.T
	c  *conversation.Conversation
	at time.Time
	n  int
}

func newBld(t *testing.T) *bld {
	t.Helper()
	return &bld{t: t, c: conversation.New(conversation.ID("C1"), "t"), at: time.Date(2026, 12, 10, 9, 0, 0, 0, time.Local)}
}

// node 追加一个 assistant 节点（带若干工具分片），时间每节点 +1 分钟。
func (b *bld) node(parts ...conversation.Part) conversation.MessageID {
	b.t.Helper()
	b.n++
	b.at = b.at.Add(time.Minute)
	id := conversation.MessageID("n" + itoa(b.n))
	m := conversation.Message{
		ID: id, Parent: b.c.Head, Role: conversation.RoleAssistant,
		Content: parts, Outcome: conversation.OutcomeDone, CreatedAt: b.at,
	}
	if err := b.c.AppendCommitted(m); err != nil {
		b.t.Fatalf("append: %v", err)
	}
	return id
}

// itoa 两位序号（避免引入 strconv 只为一处）。
func itoa(n int) string {
	if n < 10 {
		return "0" + string(rune('0'+n))
	}
	return string(rune('0'+n/10)) + string(rune('0'+n%10))
}

// toolPart 一个工具分片；res 传 nil 表示当时没有结果。
func toolPart(name, callID string, args any, res *tool.Result) conversation.Part {
	raw, _ := json.Marshal(args)
	return conversation.Part{Kind: conversation.PartTool, Tool: &conversation.ToolPart{
		CallID: callID, Name: name, Args: raw, Result: res,
	}}
}

func okRes(callID, out string) *tool.Result {
	return &tool.Result{CallID: tool.CallID(callID), OK: true, Output: out}
}

func TestExtractKeepsCallOrderAndExplainsSkips(t *testing.T) {
	b := newBld(t)
	b.node(
		toolPart("file_write", "c1", map[string]any{"path": "/a.txt", "content": "one"}, okRes("c1", "wrote")),
		toolPart("file_edit", "c2", map[string]any{"path": "/a.txt", "old_string": "one", "new_string": "two"}, okRes("c2", "edited")),
		// 同一节点内顺序必须保持：先写后改，反过来改会找不到原文。
		toolPart("file_write", "c3", map[string]any{"path": "/b.txt", "content": "x"}, nil),
	)

	ops, skips := Extract(b.c, Filter{})
	if len(ops) != 2 {
		t.Fatalf("ops = %d, want 2", len(ops))
	}
	if ops[0].Name != "file_write" || ops[1].Name != "file_edit" {
		t.Fatalf("order = %s,%s; want write,edit", ops[0].Name, ops[1].Name)
	}
	if ops[0].N != 1 || ops[1].N != 2 {
		t.Fatalf("numbers = %d,%d; want 1,2", ops[0].N, ops[1].N)
	}
	if len(skips) != 1 || skips[0].Reason != "no recorded result" {
		t.Fatalf("skips = %+v; want one no-result skip", skips)
	}

	// 白名单只留 edit：write 也要记成跳过，否则"为什么少了这一步"无处可查。
	ops, skips = Extract(b.c, Filter{Tools: []string{"file_edit"}})
	if len(ops) != 1 || ops[0].Name != "file_edit" {
		t.Fatalf("filtered ops = %+v", ops)
	}
	// c3 也是 file_write，同样被白名单挡在外面——白名单先于"有没有结果"生效。
	if len(skips) != 2 || !hasReason(skips, "not in the tool filter") {
		t.Fatalf("skips = %+v", skips)
	}
}

func hasReason(skips []Skip, reason string) bool {
	for _, s := range skips {
		if s.Reason == reason {
			return true
		}
	}
	return false
}

func TestExtractTimeWindow(t *testing.T) {
	b := newBld(t)
	b.node(toolPart("file_write", "c1", map[string]any{"path": "/a.txt", "content": "1"}, okRes("c1", "")))
	first := b.at
	b.node(toolPart("file_write", "c2", map[string]any{"path": "/a.txt", "content": "2"}, okRes("c2", "")))

	ops, skips := Extract(b.c, Filter{Until: first})
	if len(ops) != 1 || ops[0].CallID != "c1" {
		t.Fatalf("ops = %+v; want only the first", ops)
	}
	if !hasReason(skips, "outside the time window") {
		t.Fatalf("skips = %+v", skips)
	}
}

func TestShadowWriteEditDeleteKeepsDeletedContent(t *testing.T) {
	sh := NewShadow()
	ops := []Op{
		{Name: "file_write", Args: mustJSON(map[string]any{"path": "/a.txt", "content": "hello world"})},
		{Name: "file_edit", Args: mustJSON(map[string]any{"path": "/a.txt", "old_string": "world", "new_string": "there"})},
		{Name: "file_delete", Args: mustJSON(map[string]any{"path": "/a.txt"})},
	}
	for _, op := range ops {
		if st, ok := sh.Apply(op); !ok || st.Kind != StepOK {
			t.Fatalf("apply %s: ok=%v step=%+v", op.Name, ok, st)
		}
	}
	f := sh.File("/a.txt")
	if f == nil {
		t.Fatal("file missing")
	}
	if !f.Base || f.Present {
		t.Fatalf("base=%v present=%v; want base and not present", f.Base, f.Present)
	}
	if got := string(f.Content); got != "hello there" {
		t.Fatalf("content = %q, want the edited text kept after delete", got)
	}
	if f.Writes != 1 || f.Edits != 1 || f.Deletes != 1 {
		t.Fatalf("counts = %d/%d/%d", f.Writes, f.Edits, f.Deletes)
	}
}

func TestShadowWithoutBaselineIsNotRestorable(t *testing.T) {
	sh := NewShadow()
	op := Op{Name: "file_edit", Args: mustJSON(map[string]any{
		"path": "/user.css", "old_string": "a", "new_string": "b"})}
	st, ok := sh.Apply(op)
	if !ok || st.Kind != StepFailed {
		t.Fatalf("edit without baseline: ok=%v step=%+v; want a failed step", ok, st)
	}
	f := sh.File("/user.css")
	if f.Base {
		t.Fatal("Base = true; an edit alone cannot rebuild the file")
	}
	dir := t.TempDir()
	dumped, err := sh.Dump(filepath.Join(dir, "out"), DumpOpt{})
	if err != nil {
		t.Fatalf("dump: %v", err)
	}
	if len(dumped) != 0 {
		t.Fatalf("dumped %d files with no baseline", len(dumped))
	}
}

// TestShadowMatchesFileEdit 影子面的替换语义必须与 file_edit 逐字节一致。
//
// 同一批动作走两条路：影子树（内存推演）与真工具（写临时文件）。两条路结果不同就说明
// "历史里能复原"这件事不成立——影子面是本包唯一复制了语义的地方，这条测试是它的锁。
func TestShadowMatchesFileEdit(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "page.html")
	// 基线同时带 BOM 与 CRLF：这是最容易被"顺手规约行尾"搞坏的情形。
	base := "\ufeffline one\r\nline two\r\nline three\r\n"
	if err := os.WriteFile(path, []byte(base), 0o644); err != nil {
		t.Fatal(err)
	}

	edits := []map[string]any{
		{"path": path, "old_string": "line two\r\n", "new_string": "LINE TWO\r\n"},
		{"path": path, "old_string": "line three", "new_string": "line three!"},
	}
	sh := NewShadow()
	sh.Apply(Op{Name: "file_write", Args: mustJSON(map[string]any{"path": path, "content": base})})
	for _, a := range edits {
		sh.Apply(Op{Name: "file_edit", Args: mustJSON(a)})
	}

	tools := toolbuiltin.New(toolbuiltin.Deps{})
	var edit port.Tool
	for _, tl := range tools {
		if tl.Spec().Name == "file_edit" {
			edit = tl
		}
	}
	if edit == nil {
		t.Fatal("file_edit not registered")
	}
	for i, a := range edits {
		call := tool.Call{ID: tool.CallID(itoa(i + 1)), Name: "file_edit", Args: mustJSON(a)}
		res, err := edit.Execute(context.Background(), call)
		if err != nil || !res.OK {
			t.Fatalf("real file_edit #%d: err=%v res=%+v", i+1, err, res)
		}
	}

	real, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	got := sh.File(path)
	if !got.Base {
		t.Fatal("shadow lost the baseline")
	}
	if string(got.Content) != string(real) {
		t.Fatalf("shadow drifted from file_edit:\n shadow=%q\n   real=%q", string(got.Content), string(real))
	}
}

func TestShadowEditMissesAreReported(t *testing.T) {
	sh := NewShadow()
	sh.Apply(Op{Name: "file_write", Args: mustJSON(map[string]any{"path": "/a.txt", "content": "abc"})})
	st, _ := sh.Apply(Op{Name: "file_edit", Args: mustJSON(map[string]any{
		"path": "/a.txt", "old_string": "zzz", "new_string": "y"})})
	if st.Kind != StepFailed || !strings.Contains(st.Err, "not found") {
		t.Fatalf("step = %+v; want an old_string-not-found failure", st)
	}
	if f := sh.File("/a.txt"); f.Failed != 1 || len(f.Notes) == 0 {
		t.Fatalf("file = %+v; want one failure with a note", f)
	}
	if string(sh.File("/a.txt").Content) != "abc" {
		t.Fatal("a failed edit must leave the content alone")
	}
}

func TestRunShadowWritesIntoAndRestoresDeleted(t *testing.T) {
	dir := t.TempDir()
	live := filepath.Join(dir, "keep.txt")
	gone := filepath.Join(dir, "gone.txt")
	b := newBld(t)
	b.node(
		toolPart("file_write", "c1", map[string]any{"path": live, "content": "keep me"}, okRes("c1", "")),
		toolPart("file_write", "c2", map[string]any{"path": gone, "content": "deleted later"}, okRes("c2", "")),
	)
	b.node(toolPart("file_delete", "c3", map[string]any{"path": gone}, okRes("c3", "")))
	ops, _ := Extract(b.c, Filter{})

	out := filepath.Join(dir, "out")
	rep := Run(context.Background(), ops, Options{Into: out})
	if _, failed, _, _ := rep.Counts(); failed != 0 {
		t.Fatalf("failed steps: %+v", rep.Steps)
	}
	if len(rep.Dumped) != 1 {
		t.Fatalf("dumped %d, want 1 (the deleted one stays out by default)", len(rep.Dumped))
	}
	if got, err := os.ReadFile(MapPath(live, out)); err != nil || string(got) != "keep me" {
		t.Fatalf("dumped content = %q, err=%v", got, err)
	}

	// 恢复：IncludeDeleted 打开后，被删的那个也写出来——这正是"误删之后捞回来"。
	rep = Run(context.Background(), ops, Options{Into: out, IncludeDeleted: true})
	if len(rep.Dumped) != 2 {
		t.Fatalf("dumped %d with IncludeDeleted, want 2", len(rep.Dumped))
	}
	if got, err := os.ReadFile(MapPath(gone, out)); err != nil || string(got) != "deleted later" {
		t.Fatalf("restored deleted file = %q, err=%v", got, err)
	}
}

func TestRunRestoreWritesBackOriginalPaths(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "deep", "a.txt")
	b := newBld(t)
	b.node(toolPart("file_write", "c1", map[string]any{"path": target, "content": "back"}, okRes("c1", "")))
	ops, _ := Extract(b.c, Filter{})

	rep := Run(context.Background(), ops, Options{Restore: true})
	if len(rep.Dumped) != 1 || rep.Dumped[0].To != target {
		t.Fatalf("dumped = %+v; want the original path", rep.Dumped)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "back" {
		t.Fatalf("restored = %q, err=%v", got, err)
	}
}

// recordingExec 记下每条真执行的参数，并按名字决定成败。
type recordingExec struct {
	calls []tool.Call
	fail  map[string]bool
}

func (e *recordingExec) Execute(_ context.Context, call tool.Call) (tool.Result, error) {
	e.calls = append(e.calls, call)
	if e.fail[call.Name] {
		return tool.Result{CallID: call.ID, OK: false, Err: "boom"}, nil
	}
	return tool.Result{CallID: call.ID, OK: true, Output: "done"}, nil
}

func TestRunLiveMapsPathsAndRefusesBareWrites(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src", "a.txt")
	b := newBld(t)
	b.node(
		toolPart("file_read", "c1", map[string]any{"path": src}, okRes("c1", "")),
		toolPart("file_write", "c2", map[string]any{"path": src, "content": "x"}, okRes("c2", "")),
	)
	ops, _ := Extract(b.c, Filter{})

	// 没有 --into：只读工具照跑（读不到也是结论），写类必须拒绝——否则就是在改原路径。
	ex := &recordingExec{}
	rep := Run(context.Background(), ops, Options{Live: true, Exec: ex})
	if len(ex.calls) != 1 || ex.calls[0].Name != "file_read" {
		t.Fatalf("live calls = %+v; want only the read", ex.calls)
	}
	if rep.Steps[1].Kind != StepSkipped || !strings.Contains(rep.Steps[1].Err, "--into") {
		t.Fatalf("write step = %+v; want a skip explaining --into", rep.Steps[1])
	}

	// 有 --into：路径被映射到目录下，原路径不动。
	ex = &recordingExec{}
	out := filepath.Join(dir, "out")
	rep = Run(context.Background(), ops, Options{Live: true, Exec: ex, Into: out})
	var gotPath string
	for _, c := range ex.calls {
		if c.Name == "file_write" {
			var a struct {
				Path string `json:"path"`
			}
			_ = json.Unmarshal(c.Args, &a)
			gotPath = a.Path
		}
	}
	if gotPath != MapPath(src, out) {
		t.Fatalf("write path = %q, want %q", gotPath, MapPath(src, out))
	}
	if strings.Contains(gotPath, filepath.Join("src", "a.txt")) && !strings.HasPrefix(gotPath, out) {
		t.Fatalf("write escaped --into: %q", gotPath)
	}
	if _, failed, _, _ := rep.Counts(); failed != 0 {
		t.Fatalf("failed = %+v", rep.Steps)
	}

	// 删除缺省不执行：要开得单独 --delete。
	del := Op{Name: "file_delete", N: 9, Args: mustJSON(map[string]any{"path": src})}
	ex = &recordingExec{}
	rep = Run(context.Background(), []Op{del}, Options{Live: true, Exec: ex, Into: out})
	if len(ex.calls) != 0 || !strings.Contains(rep.Steps[0].Err, "--delete") {
		t.Fatalf("delete step = %+v calls=%+v", rep.Steps[0], ex.calls)
	}
}

// TestRunLiveSkipsWriteThatFailedThen 当时失败的写类调用，真执行会"成功"——那是在创造
// 一个历史上没发生过的副作用，必须跳过。
func TestRunLiveSkipsWriteThatFailedThen(t *testing.T) {
	b := newBld(t)
	b.node(toolPart("file_write", "c1", map[string]any{"path": "/a.txt", "content": "x"},
		&tool.Result{CallID: "c1", OK: false, Err: "disk full"}))
	ops, _ := Extract(b.c, Filter{})
	ex := &recordingExec{}
	rep := Run(context.Background(), ops, Options{Live: true, Exec: ex, Into: t.TempDir()})
	if len(ex.calls) != 0 {
		t.Fatalf("replayed a call that had failed: %+v", ex.calls)
	}
	if rep.Steps[0].Kind != StepSkipped {
		t.Fatalf("step = %+v", rep.Steps[0])
	}
}

// TestRunLiveReplaysFailedRead 只读调用当时失败，重放它是有价值的：失败原文就是证据。
// 写类失败则相反（见上一条）——那会凭空造出一个当时没发生的副作用。
func TestRunLiveReplaysFailedRead(t *testing.T) {
	b := newBld(t)
	b.node(toolPart("file_read", "c1", map[string]any{"path": "/missing.txt"},
		&tool.Result{CallID: "c1", OK: false, Err: "no such file"}))
	ops, _ := Extract(b.c, Filter{})
	ex := &recordingExec{fail: map[string]bool{"file_read": true}}
	rep := Run(context.Background(), ops, Options{Live: true, Exec: ex})
	if len(ex.calls) != 1 {
		t.Fatalf("calls = %d; a failed read is still worth replaying once", len(ex.calls))
	}
	if rep.Steps[0].Kind != StepFailed || rep.Steps[0].Err != "boom" {
		t.Fatalf("step = %+v; want the live failure", rep.Steps[0])
	}
}

// TestRunReproUsesOriginalArgsAndAllTools 真复现与 --live 的三条分界：路径不映射、
// 工具不筛选（含 term_exec 这类账外工具）、失败记 WARN 而不是中止后面步骤。
func TestRunReproUsesOriginalArgsAndAllTools(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "scripts", "build.py")
	b := newBld(t)
	b.node(
		toolPart("file_write", "c1", map[string]any{"path": src, "content": "print(1)"}, okRes("c1", "wrote")),
		toolPart("term_exec", "c2", map[string]any{"command": "python " + src}, okRes("c2", "1")),
		toolPart("file_read", "c3", map[string]any{"path": src}, okRes("c3", "print(1)")),
	)
	ops, _ := Extract(b.c, Filter{})

	ex := &recordingExec{fail: map[string]bool{"term_exec": true}}
	rep := Run(context.Background(), ops, Options{Repro: true, Exec: ex})

	// 三条调用全都真跑了，包括非文件的 term_exec。
	if len(ex.calls) != 3 {
		t.Fatalf("repro calls = %d, want all 3: %+v", len(ex.calls), ex.calls)
	}
	// 写类参数是原路径，没被映射进任何目录。
	var gotPath string
	var a struct {
		Path string `json:"path"`
	}
	_ = json.Unmarshal(ex.calls[0].Args, &a)
	gotPath = a.Path
	if gotPath != src {
		t.Fatalf("repro write path = %q, want original %q", gotPath, src)
	}
	// 命令工具的参数也原样透传。
	var cmd struct {
		Command string `json:"command"`
	}
	_ = json.Unmarshal(ex.calls[1].Args, &cmd)
	if cmd.Command != "python "+src {
		t.Fatalf("repro command = %q", cmd.Command)
	}
	// term_exec 失败记 WARN，但后面的 file_read 照跑；failed 计数为 0。
	if rep.Steps[1].Kind != StepWarn || !strings.Contains(rep.Steps[1].Err, "boom") {
		t.Fatalf("term_exec step = %+v; want WARN", rep.Steps[1])
	}
	ok, failed, skipped, warn := rep.Counts()
	if ok != 2 || failed != 0 || skipped != 0 || warn != 1 {
		t.Fatalf("counts = ok %d failed %d skipped %d warn %d", ok, failed, skipped, warn)
	}
	// Repro 不落盘：影子树只作账本，不能把真执行的副作用覆盖掉。
	if len(rep.Dumped) != 0 {
		t.Fatalf("repro dumped shadow files: %+v", rep.Dumped)
	}
}

// TestRunReproFlagsShadowDivergence 影子推演不下去、真执行却过了：这正是"文件与改动前
// 不一致"的信号，必须报出来而不是当成一次干净的成功。
func TestRunReproFlagsShadowDivergence(t *testing.T) {
	// 只有 edit、没有 write：影子面没有基线 → StepFailed；真执行替身却返回成功。
	op := Op{Name: "file_edit", N: 1, Args: mustJSON(map[string]any{
		"path": "/a.txt", "old_string": "one", "new_string": "two",
	})}
	rep := Run(context.Background(), []Op{op}, Options{Repro: true, Exec: &recordingExec{}})
	if rep.Steps[0].Kind != StepWarn || !strings.Contains(rep.Steps[0].Err, "shadow") {
		t.Fatalf("step = %+v; want a WARN pointing at the shadow divergence", rep.Steps[0])
	}
}

func TestMapPath(t *testing.T) {
	cases := []struct{ path, root, want string }{
		{`D:\site\index.html`, "out", filepath.Join("out", "D", "site", "index.html")},
		{`C:/Users/me/a.txt`, "/tmp/r", filepath.Join("/tmp/r", "C", "Users", "me", "a.txt")},
		{`/home/me/a.txt`, "out", filepath.Join("out", "home", "me", "a.txt")},
		{`relative/a.txt`, "out", filepath.Join("out", "relative", "a.txt")},
	}
	for _, c := range cases {
		if got := MapPath(c.path, c.root); got != c.want {
			t.Errorf("MapPath(%q,%q) = %q, want %q", c.path, c.root, got, c.want)
		}
	}
	// 两个盘的同名路径不能撞在一起。
	a := MapPath(`C:\x\a.txt`, "out")
	b := MapPath(`D:\x\a.txt`, "out")
	if a == b {
		t.Fatalf("paths from different drives collided: %q", a)
	}
}

func TestActionOfIgnoresOtherTools(t *testing.T) {
	if _, ok := ActionOf(Op{Name: "term_exec", Args: mustJSON(map[string]any{"command": "rm -rf x"})}); ok {
		t.Fatal("term_exec must not be treated as a file action")
	}
	if _, ok := ActionOf(Op{Name: "file_write", Args: mustJSON(map[string]any{"content": "no path"})}); ok {
		t.Fatal("a write without a path is not an action")
	}
}

func TestOutOfLedgerNamesIndirectTools(t *testing.T) {
	ops := []Op{
		{Name: "file_write"}, {Name: "term_exec"}, {Name: "job_start"}, {Name: "file_read"},
	}
	got := OutOfLedger(ops)
	if len(got) != 2 {
		t.Fatalf("out-of-ledger = %d, want 2 (term_exec, job_start)", len(got))
	}
}

// mustJSON 把 map 编成参数原文。
func mustJSON(v any) json.RawMessage {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return raw
}

var _ = errors.New
