package boot

// replaycli_test.go `aquarius replay` 的参数解析、会话选择与端到端一次。
//
// 端到端那条要的不是"跑通了"，而是三条安全规则的落地：不带 --run 不落盘、--into 写到
// 目录下、--restore 写回原路径。三条都是"少写一行就变成事故"的那类约定。

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/adapter/storejson"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
	"github.com/Tonyjh07/Aquarius/internal/replay"
)

func TestReplayReorderArgsPutsPositionalLast(t *testing.T) {
	cases := []struct {
		in   []string
		want string // 末尾那个位置参数
	}{
		{[]string{"01M98", "--run"}, "01M98"},
		{[]string{"--run", "01M98"}, "01M98"},
		{[]string{"01M98", "--into", "out", "--run"}, "01M98"},
		{[]string{"--into", "out", "01M98"}, "01M98"},
		{[]string{"01M98", "--into=out"}, "01M98"},
	}
	for _, c := range cases {
		a, err := parseReplayArgs(c.in, &bytes.Buffer{})
		if err != nil {
			t.Fatalf("parse %v: %v", c.in, err)
		}
		if a.id != c.want {
			t.Errorf("parse %v: id = %q, want %q", c.in, a.id, c.want)
		}
	}
	// 值型 flag 的 token 不能被当成位置参数吞掉。
	a, err := parseReplayArgs([]string{"--into", "01M98", "--run"}, &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	if a.id != "" || a.into != "01M98" || !a.run {
		t.Fatalf("args = %+v; want into=01M98, no id, run on", a)
	}
}

func TestReplayOptionsRefuseUnsafeCombos(t *testing.T) {
	for _, in := range [][]string{
		{"x", "--restore", "--into", "out"},
		{"x", "--live", "--restore"},
		{"x", "--repro", "--live"},
		{"x", "--repro", "--restore"},
		{"x", "--repro", "--into", "out"},
	} {
		if _, code := mustParse(t, in).options(&bytes.Buffer{}); code == 0 {
			t.Errorf("%v: expected a refusal", in)
		}
	}
	if _, code := mustParse(t, []string{"x", "--live", "--into", "out"}).options(&bytes.Buffer{}); code != 0 {
		t.Errorf("live+into should be allowed, got %d", code)
	}
	// repro 单独给是允许的：它本来就按原路径跑，不需要 into。
	o, code := mustParse(t, []string{"x", "--repro"}).options(&bytes.Buffer{})
	if code != 0 || !o.Repro {
		t.Errorf("repro alone should be allowed, got %+v code %d", o, code)
	}
}

func mustParse(t *testing.T, args []string) replayArgs {
	t.Helper()
	a, err := parseReplayArgs(args, &bytes.Buffer{})
	if err != nil {
		t.Fatalf("parse %v: %v", args, err)
	}
	return a
}

func TestReplayPickSession(t *testing.T) {
	now := time.Now()
	sums := []port.ConversationSummary{
		{ID: "AAA111", Title: "one", UpdatedAt: now.Add(-time.Hour)},
		{ID: "AAB222", Title: "two", UpdatedAt: now},
	}
	if s, err := pickSession(sums, mustParse(t, []string{"--last"})); err != nil || s.ID != "AAB222" {
		t.Fatalf("--last = %+v, %v; want the newest", s, err)
	}
	if s, err := pickSession(sums, mustParse(t, []string{"AAA111"})); err != nil || s.ID != "AAA111" {
		t.Fatalf("exact = %+v, %v", s, err)
	}
	if s, err := pickSession(sums, mustParse(t, []string{"aab"})); err != nil || s.ID != "AAB222" {
		t.Fatalf("prefix should be case-insensitive: %+v, %v", s, err)
	}
	// 措辞不锁：这条断言只关心"前缀撞了就得报错"，文案归 i18n 表管。
	if _, err := pickSession(sums, mustParse(t, []string{"AA"})); err == nil {
		t.Fatal("an ambiguous prefix should fail")
	}
	if _, err := pickSession(sums, mustParse(t, []string{"ZZZ"})); err == nil {
		t.Fatal("unknown id should fail")
	}
	if _, err := pickSession(nil, mustParse(t, []string{"--last"})); err == nil {
		t.Fatal("--last with no conversations should fail")
	}
}

func TestReplayParseTime(t *testing.T) {
	for _, s := range []string{"2026-12-10", "2026-12-10 09:30", "2026-12-10 09:30:15"} {
		if _, err := parseReplayTime(s); err != nil {
			t.Errorf("%q: %v", s, err)
		}
	}
	if _, err := parseReplayTime("10/12/2026"); err == nil {
		t.Fatal("a wrong format should be reported")
	}
	if ts, _ := parseReplayTime(""); !ts.IsZero() {
		t.Fatal("empty should mean no bound")
	}
}

// seedReplayProfile 在临时数据根下写一条会话，返回会话 ID。
func seedReplayProfile(t *testing.T, dataDir string, files map[string]string) conversation.ID {
	t.Helper()
	convDir := filepath.Join(dataDir, "profiles", "default", "conversations")
	st, err := storejson.New(convDir)
	if err != nil {
		t.Fatal(err)
	}
	c := conversation.New(conversation.NewID(), "replay fixture")
	at := time.Now().Add(-time.Hour)
	for i, kv := range keyed(files) {
		at = at.Add(time.Minute)
		args, _ := json.Marshal(map[string]any{"path": kv.k, "content": kv.v})
		m := conversation.Message{
			ID: conversation.MessageID("rep" + replayItoa(int64(i))), Parent: c.Head,
			Role: conversation.RoleAssistant, CreatedAt: at, Outcome: conversation.OutcomeDone,
			Content: []conversation.Part{{Kind: conversation.PartTool, Tool: &conversation.ToolPart{
				CallID: "c" + replayItoa(int64(i)), Name: "file_write", Args: args,
				Result: &tool.Result{CallID: tool.CallID("c" + replayItoa(int64(i))), OK: true, Output: "wrote"},
			}}},
		}
		if err := c.AppendCommitted(m); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.Save(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	return c.ID
}

type kv struct{ k, v string }

// keyed 把 map 摊成有序切片（map 遍历顺序随机，而节点 ID 必须稳定）。
func keyed(m map[string]string) []kv {
	out := make([]kv, 0, len(m))
	for _, k := range replaySortedKeys(m) {
		out = append(out, kv{k, m[k]})
	}
	return out
}

func replaySortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

func replayItoa(n int64) string {
	if n < 10 {
		return string(rune('0' + n))
	}
	return replayItoa(n/10) + string(rune('0'+n%10))
}

// TestReplayEndToEnd 三条安全规则一次验完。
func TestReplayEndToEnd(t *testing.T) {
	data := t.TempDir()
	target := filepath.Join(t.TempDir(), "site", "index.html")
	id := seedReplayProfile(t, data, map[string]string{target: "<h1>hello</h1>"})

	// 一、只出计划：磁盘一个字节都不动。
	var out, errb bytes.Buffer
	if code := runReplay([]string{string(id), "--data", data}, &out, &errb); code != 0 {
		t.Fatalf("plan exit %d: %s", code, errb.String())
	}
	if !strings.Contains(out.String(), "file_write") || !strings.Contains(out.String(), "--run") {
		t.Fatalf("plan output missing the plan or the hint:\n%s", out.String())
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("plan wrote to disk: %v", err)
	}

	// 二、--run --into：产物落到目录下，原路径仍然没有。
	out.Reset()
	errb.Reset()
	dest := filepath.Join(t.TempDir(), "restore")
	if code := runReplay([]string{string(id), "--data", data, "--run", "--into", dest}, &out, &errb); code != 0 {
		t.Fatalf("run exit %d: %s", code, errb.String())
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("--into touched the original path: %v", err)
	}
	mapped := replay.MapPath(target, dest)
	if b, err := os.ReadFile(mapped); err != nil || string(b) != "<h1>hello</h1>" {
		t.Fatalf("mapped output = %q, err=%v (want %s)", b, err, mapped)
	}

	// 三、--restore 写回原路径：这是唯一会碰原路径的开关，且只写不删。
	out.Reset()
	if code := runReplay([]string{string(id), "--data", data, "--run", "--restore"}, &out, &errb); code != 0 {
		t.Fatalf("restore exit %d: %s", code, errb.String())
	}
	if b, err := os.ReadFile(target); err != nil || string(b) != "<h1>hello</h1>" {
		t.Fatalf("restored = %q, err=%v", b, err)
	}
}

// seedReplayConv 写一条任意工具分片的会话（seedReplayProfile 只会写 file_write）。
func seedReplayConv(t *testing.T, dataDir string, parts []conversation.Part) conversation.ID {
	t.Helper()
	convDir := filepath.Join(dataDir, "profiles", "default", "conversations")
	st, err := storejson.New(convDir)
	if err != nil {
		t.Fatal(err)
	}
	c := conversation.New(conversation.NewID(), "repro fixture")
	m := conversation.Message{
		ID: conversation.MessageID("rep1"), Parent: c.Head, Role: conversation.RoleAssistant,
		CreatedAt: time.Now().Add(-time.Hour), Outcome: conversation.OutcomeDone, Content: parts,
	}
	if err := c.AppendCommitted(m); err != nil {
		t.Fatal(err)
	}
	if err := st.Save(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	return c.ID
}

// TestReplayReproRunsFileWriteThenCommand 真复现的核心链路：file_write 写脚本到原路径，
// 紧跟着 term_exec 真去执行它。两件事都要真的发生，不是影子推演、不是跳过。
func TestReplayReproRunsFileWriteThenCommand(t *testing.T) {
	data := t.TempDir()
	script := filepath.Join(data, "scripts", "hello.py")
	marker := filepath.Join(data, "ran.txt")

	writeArgs, _ := json.Marshal(map[string]any{"path": script, "content": "open('" +
		filepath.ToSlash(marker) + "','w').write('ok')"})
	// 用当前可执行程序跑脚本不现实（Python 未必装），改成让命令写标记文件——
	// term_exec 真的跑起来这件事，用标记文件是否存在来证明，且跨平台。
	// 路径加双引号：Windows cmd 与 POSIX sh 都认，临时目录含空格也不会被截断。
	cmdLine := `echo ran > "` + marker + `"`
	execArgs, _ := json.Marshal(map[string]any{"command": cmdLine})
	id := seedReplayConv(t, data, []conversation.Part{
		{Kind: conversation.PartTool, Tool: &conversation.ToolPart{
			CallID: "c1", Name: "file_write", Args: writeArgs, Result: okReplayRes("c1"),
		}},
		{Kind: conversation.PartTool, Tool: &conversation.ToolPart{
			CallID: "c2", Name: "term_exec", Args: execArgs, Result: okReplayRes("c2"),
		}},
	})

	var out, errb bytes.Buffer
	code := runReplay([]string{string(id), "--data", data, "--run", "--repro"}, &out, &errb)
	if code != 0 {
		t.Fatalf("repro exit %d: %s\n%s", code, errb.String(), out.String())
	}
	// file_write 真写到原路径。
	if b, err := os.ReadFile(script); err != nil || !strings.Contains(string(b), "open(") {
		t.Fatalf("script not written to original path: %q, err=%v", b, err)
	}
	// term_exec 真跑了命令：标记文件出现。
	if b, err := os.ReadFile(marker); err != nil || !strings.Contains(string(b), "ran") {
		t.Fatalf("command did not really run (marker missing): %q, err=%v", b, err)
	}
	// 输出里有真复现的模式名与命令调用，警告不计失败所以退出码是 0（上面已验）。
	if !strings.Contains(out.String(), "term_exec") {
		t.Fatalf("output missing term_exec step:\n%s", out.String())
	}
}

func okReplayRes(callID string) *tool.Result {
	return &tool.Result{CallID: tool.CallID(callID), OK: true, Output: "done"}
}

func TestReplayJSONOutput(t *testing.T) {
	data := t.TempDir()
	target := filepath.Join(t.TempDir(), "a.txt")
	id := seedReplayProfile(t, data, map[string]string{target: "body"})
	var out, errb bytes.Buffer
	if code := runReplay([]string{string(id), "--data", data, "--json"}, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	var got struct {
		Ops   []map[string]any `json:"ops"`
		Files []struct {
			Path  string `json:"path"`
			Bytes int    `json:"bytes"`
			Base  bool   `json:"has_baseline"`
		} `json:"files"`
	}
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out.String())
	}
	if len(got.Ops) != 1 || len(got.Files) != 1 {
		t.Fatalf("json = %+v", got)
	}
	if got.Files[0].Path != target || got.Files[0].Bytes != 4 || !got.Files[0].Base {
		t.Fatalf("file entry = %+v", got.Files[0])
	}
}
