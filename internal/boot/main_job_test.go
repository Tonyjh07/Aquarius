package boot

// main_job_test.go 命令与后台任务：job_run 执行与拒绝、任务生命周期、
// 杀掉长任务。

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
)

// jobToolOutputText 从请求 JSON 里递归找带 log tail 且提到 quoted e2e 的字符串
// （解码后的工具回填正文，不受 JSON 转义干扰）。
func jobToolOutputText(raw []byte) string {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return ""
	}
	var walk func(any) string
	walk = func(x any) string {
		switch t := x.(type) {
		case string:
			if strings.Contains(t, "quoted e2e") && strings.Contains(t, "log tail") {
				return t
			}
		case []any:
			for _, e := range t {
				if s := walk(e); s != "" {
					return s
				}
			}
		case map[string]any:
			for _, e := range t {
				if s := walk(e); s != "" {
					return s
				}
			}
		}
		return ""
	}
	return walk(v)
}

// jobEchoSpec 平台安全的 echo 后台任务参数（job_run 的 shell 行 + background）。
// 命令先等两秒再输出，保证任务在首轮 Turn 收场后才结束：完成报告走轮末落盘 +
// 空闲唤醒起下一轮，三次请求的下标才稳定；快任务会在轮内以 steer 注入进同一 Turn。
func jobEchoSpec(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		return `{"command":"ping -n 3 127.0.0.1 >nul & echo job-e2e","background":true}`
	}
	return `{"command":"sleep 2; echo job-e2e","background":true}`
}

// TestRunJobRunE2E M3 验收①：job_run 经确认路径执行，
// 输出回填给模型（第二次请求可见）、tool 节点 OK 写入会话树。
// 命令带引号（Windows 回归：cmd /c 的原始命令行不得被 argv 转义破坏）。
func TestRunJobRunE2E(t *testing.T) {
	srv, reqs := rawScriptServer(t, [][]string{
		{toolCallData("call_te", "job_run", `{"command":"echo \"quoted e2e\""}`)},
		{contentData("执行完成")},
	})
	dir := t.TempDir()
	writeConfig(t, dir, srv.URL, "m")

	var out bytes.Buffer
	if code := run([]string{"-data", dir}, strings.NewReader("跑一下 echo\ny\n/quit\n"), &out, io.Discard); code != 0 {
		t.Fatalf("code = %d, out = %q", code, out.String())
	}
	got := out.String()
	for _, want := range []string{"[y/N]", "job_run", "[tool ok]", "执行完成"} {
		if !strings.Contains(got, want) {
			t.Fatalf("stdout 缺 %q: %q", want, got)
		}
	}
	if reqs.len() != 2 {
		t.Fatalf("llm requests = %d, want 2", reqs.len())
	}
	// 引号语义（工具参数 JSON 预览本身含转义，不算破坏）：
	// sh -c 吃掉引号（quoted e2e）；cmd /c 保留引号且结果段不出现反斜杠残留。
	// REPL 预览会截断多行回执，所以解析第二次请求，看回填给模型的完整输出字符串。
	outText := jobToolOutputText(reqs.at(1).body)
	if outText == "" {
		t.Fatalf("第二次请求应回填命令输出: %.400s", reqs.at(1).body)
	}
	if runtime.GOOS == "windows" {
		if !strings.Contains(outText, `"quoted e2e"`) || strings.Contains(outText, `\"quoted e2e\"`) {
			t.Fatalf("cmd /c 引号被转义破坏: %q", outText)
		}
	} else if !strings.Contains(outText, "quoted e2e") {
		t.Fatalf("结果缺命令输出: %q", outText)
	}
	c := loadTree(t, dir)
	tp, ok := findToolPart(c)
	if !ok || tp.Result == nil || !tp.Result.OK {
		t.Fatalf("tool 分片 = %+v", tp)
	}
}

// TestRunJobRunRejectE2E strict 下拒绝确认：不执行、OK=false 回填（工具列 D22）。
func TestRunJobRunRejectE2E(t *testing.T) {
	srv, _ := rawScriptServer(t, [][]string{
		{toolCallData("call_te", "job_run", `{"command":"echo should-not-run"}`)},
		{contentData("好的，不执行。")},
	})
	dir := t.TempDir()
	writeConfig(t, dir, srv.URL, "m")

	var out bytes.Buffer
	if code := run([]string{"-data", dir}, strings.NewReader("跑一下\nn\n/quit\n"), &out, io.Discard); code != 0 {
		t.Fatalf("code = %d, out = %q", code, out.String())
	}
	if !strings.Contains(out.String(), "user denied") {
		t.Fatalf("stdout 缺拒绝痕迹: %q", out.String())
	}
	c := loadTree(t, dir)
	tp, ok := findToolPart(c)
	if !ok || tp.Result == nil || tp.Result.OK || !strings.Contains(tp.Result.Err, "user denied") {
		t.Fatalf("tool 分片 = %+v", tp)
	}
}

// findJobInject 找一条带 job 来源的注入节点，返回注入节点所在的会话与正文。
func findJobInject(convs []*conversation.Conversation) (*conversation.Conversation, string) {
	for _, c := range convs {
		for _, m := range c.Snapshot().Nodes {
			if m.Role != conversation.RoleInject || !strings.Contains(m.Source, "job:") {
				continue
			}
			var b strings.Builder
			for _, p := range m.Content {
				b.WriteString(p.Text)
			}
			return c, b.String()
		}
	}
	return nil, ""
}

// TestRunJobLifecycleE2E M3 验收②：job_run 后台启动（经确认），`/jobs` 列表可见、
// `/jobs logs` 日志可查（日志写入磁盘 ~/.aquarius/jobs/<id>.log），任务结束后完成报告
// 落进会话并起一轮（D189）。
//
// 时序不靠 sleep 猜（§10：任务不随退出终止，猜时间既会撞上「子进程还攥着日志句柄」的
// 清理失败，也会撞上「报告还没实现」的空断言）：喂前段 → 轮询会话树等注入出现，
// 再喂后段。/jobs logs 放最后一段，正好也验了「日志在任务结束后仍可查」。
func TestRunJobLifecycleE2E(t *testing.T) {
	srv, reqs := rawScriptServer(t, [][]string{
		{toolCallData("call_js", "job_run", jobEchoSpec(t))},
		{contentData("已启动。")},
		{contentData("收到完成报告。")},
	})
	dir := t.TempDir()
	writeConfig(t, dir, srv.URL, "m")

	var out bytes.Buffer
	pr, pw := io.Pipe()
	code := make(chan int, 1)
	go func() { code <- run([]string{"-data", dir}, pr, &out, io.Discard) }()

	if _, err := io.WriteString(pw, "启动后台任务\ny\n"); err != nil {
		t.Fatalf("写 stdin: %v", err)
	}
	// 等任务真的结束并写成注入：这时收割者已写完日志与台账，Settle 也已销账。
	var report string
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if _, report = findJobInject(loadAllConversations(t, dir)); report != "" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if report == "" {
		// 不读 out：run 还在写 out（边写边读是数据竞争），等退出后由下面的断言报。
		t.Fatal("没等到任务完成报告（注入没送达）")
	}
	// 报告送达即起一轮（D189）：等这次请求发出，再收尾，断言才有确定的下标。
	//
	// 这一段不能提前塞 /jobs：用户输入优先于空闲唤醒（repl.Next 先取 lines），命令
	// 会抢在注入前面把这次注入变成「未触发」，第三轮就永远不来。任务在首轮结束前
	// 就完成时也会走轮内 steer 注入，同样不会单独起第三轮。
	reqDeadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(reqDeadline) && reqs.len() < 3 {
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := io.WriteString(pw, "/jobs\n/jobs logs j001\n/quit\n"); err != nil {
		t.Fatalf("写 stdin: %v", err)
	}
	_ = pw.Close()
	select {
	case c := <-code:
		if c != 0 {
			t.Fatalf("code = %d, out = %q", c, out.String())
		}
	case <-time.After(30 * time.Second):
		t.Fatal("程序未退出")
	}
	got := out.String()
	for _, want := range []string{"[y/N]", "job_run", "已启动。", "j001"} {
		if !strings.Contains(got, want) {
			t.Fatalf("stdout 缺 %q: %q", want, got)
		}
	}
	if !strings.Contains(got, "job-e2e") {
		t.Fatalf("日志应回显任务输出: %q", got)
	}
	// 三次请求：起任务 → 回填启动结果 → 完成报告起的那一轮。
	if reqs.len() != 3 {
		t.Fatalf("llm requests = %d, want 3（起任务 / 回填 / 完成报告）; out = %q", reqs.len(), out.String())
	}
	if !strings.Contains(string(reqs.at(1).body), "j001") {
		t.Fatalf("第二次请求应回填启动结果: %.400s", reqs.at(1).body)
	}
	if !strings.Contains(string(reqs.at(2).body), "job-e2e") {
		t.Fatalf("第三次请求应带上完成报告里的日志: %.400s", reqs.at(2).body)
	}
	if !strings.Contains(report, "job-e2e") {
		t.Fatalf("完成报告正文 = %q，应含日志末段", report)
	}
	// 任务日志文件写入磁盘（jobs/<id>.log）。
	logPath := filepath.Join(dir, "profiles", "default", "jobs", "j001.log")
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("读日志文件: %v", err)
	}
	if !strings.Contains(string(data), "job-e2e") {
		t.Fatalf("日志文件 = %q", data)
	}
	// 会话树里工具分片 OK（启动成功回填，D95）。
	c := loadTree(t, dir)
	tp, ok := findToolPart(c)
	if !ok || tp.Result == nil || !tp.Result.OK || !strings.Contains(tp.Result.Output, "j001") {
		t.Fatalf("tool 分片 = %+v", tp)
	}
}

// longSleepSpec 平台可靠的长睡眠任务（约 30s；供 kill 测试启动）。
func longSleepSpec(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		// ping 计时在无交互控制台下可靠等待（timeout 会因 stdin 重定向报错）。
		return `{"command":"ping -n 30 127.0.0.1","background":true}`
	}
	return `{"command":"sleep 30","background":true}`
}

// TestRunJobKillE2E M3：`/jobs kill` 终止后台任务（full-access 免确认启动）。
func TestRunJobKillE2E(t *testing.T) {
	srv, _ := rawScriptServer(t, [][]string{
		{toolCallData("call_js", "job_run", longSleepSpec(t))},
		{contentData("已启动。")},
	})
	dir := t.TempDir()
	writeConfigLevel(t, dir, srv.URL, "m", "full-access")

	var out bytes.Buffer
	stdin := "启动长任务\n/jobs kill j001\n/quit\n"
	if code := run([]string{"-data", dir}, strings.NewReader(stdin), &out, io.Discard); code != 0 {
		t.Fatalf("code = %d, out = %q", code, out.String())
	}
	got := out.String()
	for _, want := range []string{"j001", "已终止 j001"} {
		if !strings.Contains(got, want) {
			t.Fatalf("stdout 缺 %q: %q", want, got)
		}
	}
}
