package jobproc

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

// TestJobHelperProcess 假任务进程（helper 模式，不依赖 shell，跨平台）：
// AQUARIUS_JOB_HELPER=1 时按 -test.run 后的模式执行，否则跳过。
//
//	echo  → 打印余下参数（空格连接）后退出 0
//	fail  → 打印 failing 后以 3 退出
//	lines → 打印 N 行（line-1..line-N）后退出 0
//	fill  → 输出约 N 字节（供日志窗口/输出上限测试）后退出 0
//	gbk   → 输出 GBK 中文字节 + 孤立坏字节（供 D41 解码测试）后退出 0
//	sleep → 睡 30s（供 Kill/Timeout 测试）
func TestJobHelperProcess(t *testing.T) {
	if os.Getenv("AQUARIUS_JOB_HELPER") != "1" {
		t.Skip("非 helper 进程运行")
	}
	args := flag.Args()
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "helper: 缺少模式")
		os.Exit(2)
	}
	switch args[0] {
	case "echo":
		fmt.Println(strings.Join(args[1:], " "))
		os.Exit(0)
	case "fail":
		fmt.Println("failing")
		os.Exit(3)
	case "lines":
		n := 0
		fmt.Sscanf(args[1], "%d", &n)
		for i := 1; i <= n; i++ {
			fmt.Printf("line-%d\n", i)
		}
		os.Exit(0)
	case "fill":
		total := 1 << 20
		fmt.Sscanf(args[1], "%d", &total)
		block := strings.Repeat("y", 4096)
		for written := 0; written < total; {
			n := len(block)
			if remain := total - written; remain < n {
				n = remain
			}
			fmt.Print(block[:n])
			written += n
		}
		os.Exit(0)
	case "gbk":
		// 原样吐出 GBK 字节（模拟 Windows cmd/OEM 代码页输出，D41 解码测试）：
		// ASCII 行 + GBK"中文"行 + 尾部孤立非法前导字节。
		_, _ = os.Stdout.Write([]byte("ascii header\r\n\xd6\xd0\xce\xc4\r\n\x81"))
		os.Exit(0)
	case "sleep":
		time.Sleep(30 * time.Second)
		os.Exit(0)
	default:
		fmt.Fprintln(os.Stderr, "helper: 未知模式", args[0])
		os.Exit(2)
	}
}

// helperSpec 构造指向本测试二进制的 JobSpec（绝对路径 + helper 环境开关）。
func helperSpec(t *testing.T, workDir string, mode string, extra ...string) port.JobSpec {
	t.Helper()
	exe, err := filepath.Abs(os.Args[0])
	if err != nil {
		t.Fatalf("abs: %v", err)
	}
	return port.JobSpec{
		Command: exe,
		Args:    append([]string{"-test.run=TestJobHelperProcess", mode}, extra...),
		Env:     map[string]string{"AQUARIUS_JOB_HELPER": "1"},
		WorkDir: workDir,
	}
}

// waitFor 轮询条件成立（避免硬 sleep）。
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("等待 %s 超时", what)
}

// awaitReaper 等收割者真的收尾（写完退出行、关日志句柄、标台账终态）。
//
// 只看 Status 变了还不够：那一瞬收割者手上还有活（§5.8 的关停不变量），TempDir 清理会撞上
// 仍在写盘的子进程/未关闭的句柄。Wait 等的是 done——收割者把这一切做完才关 done。
func awaitReaper(t *testing.T, m *Manager, id port.JobID) {
	t.Helper()
	if _, err := m.Wait(context.Background(), id); err != nil {
		t.Fatalf("wait %s: %v", id, err)
	}
}

// TestStartWaitEcho Start + Wait：独立进程写日志，终态 done，日志含输出与退出标记。
func TestStartWaitEcho(t *testing.T) {
	t.Parallel()
	m, err := New(t.TempDir(), Options{})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	t.Cleanup(func() { m.Close() })
	job, err := m.Start(context.Background(), helperSpec(t, t.TempDir(), "echo", "hello", "world"))
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	j, err := m.Wait(context.Background(), job.ID)
	if err != nil {
		t.Fatalf("wait: %v", err)
	}
	if j.Status != port.JobDone || j.ExitCode != 0 {
		t.Fatalf("job = %+v", j)
	}
	logs, err := m.Logs(context.Background(), job.ID, 0)
	if err != nil || !strings.Contains(logs, "hello world") {
		t.Fatalf("logs = %q, err = %v", logs, err)
	}
}

// TestWaitDecodesGBKOutput 日志读出按 D41 解码：GBK 行出中文、ASCII 行原样、
// 结构非法字节落 U+FFFD（Windows cmd 默认 OEM 代码页场景的跨平台复现）。
func TestWaitDecodesGBKOutput(t *testing.T) {
	// 固定代码页：断的是「输出真的解码」，不是「本机控制台是哪张表」。
	// 例如在 `chcp 65001` 的终端里跑测试时，实际代码页是 65001，按原样透传。
	defer func(old func() uint32) { consoleCP = old }(consoleCP)
	consoleCP = func() uint32 { return 936 }
	m, err := New(t.TempDir(), Options{})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	t.Cleanup(func() { m.Close() })
	job, err := m.Start(context.Background(), helperSpec(t, t.TempDir(), "gbk"))
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if _, err := m.Wait(context.Background(), job.ID); err != nil {
		t.Fatalf("wait: %v", err)
	}
	logs, err := m.Logs(context.Background(), job.ID, 0)
	if err != nil {
		t.Fatalf("logs: %v", err)
	}
	for _, want := range []string{"ascii header", "中文"} {
		if !strings.Contains(logs, want) {
			t.Fatalf("logs 缺 %q: %q", want, logs)
		}
	}
	if !utf8.ValidString(logs) {
		t.Fatalf("logs 非法 UTF-8: % x", logs)
	}
}

// TestWaitFailExitCode 非零退出：状态 failed、退出码确定、日志带回输出（交模型自行纠正）。
func TestWaitFailExitCode(t *testing.T) {
	t.Parallel()
	m, err := New(t.TempDir(), Options{})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	t.Cleanup(func() { m.Close() })
	job, err := m.Start(context.Background(), helperSpec(t, t.TempDir(), "fail"))
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	j, err := m.Wait(context.Background(), job.ID)
	if err != nil {
		t.Fatalf("wait: %v", err)
	}
	if j.Status != port.JobFailed || j.ExitCode != 3 {
		t.Fatalf("job = %+v, want failed exit 3", j)
	}
	logs, err := m.Logs(context.Background(), job.ID, 0)
	if err != nil || !strings.Contains(logs, "failing") {
		t.Fatalf("logs = %q, err = %v", logs, err)
	}
}

// TestStartSpawnFailure 启动失败（命令不存在）报错，任务表与日志目录不留痕。
func TestStartSpawnFailure(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	m, err := New(dir, Options{})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	t.Cleanup(func() { m.Close() })
	if _, err := m.Start(context.Background(), port.JobSpec{Command: "aquarius-definitely-missing-binary-xyz"}); err == nil ||
		!strings.Contains(err.Error(), "start") {
		t.Fatalf("err = %v, want start error", err)
	}
	if list, _ := m.List(context.Background()); len(list) != 0 {
		t.Fatalf("list = %+v, want 空", list)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Fatalf("日志目录残留: %v", entries)
	}
}

// TestStartEmptyCommand 空 command 报错且不建日志。
func TestStartEmptyCommand(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	m, err := New(dir, Options{})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	t.Cleanup(func() { m.Close() })
	if _, err := m.Start(context.Background(), port.JobSpec{}); err == nil {
		t.Fatal("空 command 应报错")
	}
}

// TestStartLifecycle 后台启动：日志写入磁盘（头行/输出/退出标记）、状态收敛 done、List 可见。
func TestStartLifecycle(t *testing.T) {
	dir := t.TempDir()
	m, err := New(dir, Options{})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	t.Cleanup(func() { m.Close() })
	job, err := m.Start(context.Background(), helperSpec(t, t.TempDir(), "echo", "bg", "ok"))
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if job.ID == "" || job.PID <= 0 {
		t.Fatalf("job = %+v", job)
	}
	waitFor(t, "任务完成", func() bool {
		j, serr := m.Status(context.Background(), job.ID)
		return serr == nil && j.Status == port.JobDone
	})
	j, err := m.Status(context.Background(), job.ID)
	if err != nil || j.ExitCode != 0 || j.EndedAt.IsZero() {
		t.Fatalf("status = %+v, err = %v", j, err)
	}
	list, err := m.List(context.Background())
	if err != nil || len(list) != 1 || list[0].ID != job.ID {
		t.Fatalf("list = %+v, err = %v", list, err)
	}
	// 日志：命令头 + 输出 + 退出标记。
	logs, err := m.Logs(context.Background(), job.ID, 0)
	if err != nil {
		t.Fatalf("logs: %v", err)
	}
	for _, want := range []string{"$ ", "bg ok", "[exit code=0 status=done]"} {
		if !strings.Contains(logs, want) {
			t.Fatalf("日志缺 %q: %q", want, logs)
		}
	}
	// 头行先于子进程输出（§14 M3 遗留：cmd.Start 之前写入，杜绝抢行）。
	if first := strings.SplitN(logs, "\n", 2)[0]; !strings.HasPrefix(first, "$ ") {
		t.Fatalf("日志首行 = %q, want $ 命令头", first)
	}
	if _, err := os.Stat(filepath.Join(dir, string(job.ID)+".log")); err != nil {
		t.Fatalf("日志文件未写入磁盘: %v", err)
	}
}

// TestStartKill 显式终止：状态 killed、重复 Kill/未知任务报错。
func TestStartKill(t *testing.T) {
	m, err := New(t.TempDir(), Options{})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	t.Cleanup(func() { m.Close() })
	job, err := m.Start(context.Background(), helperSpec(t, t.TempDir(), "sleep"))
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if err := m.Kill(context.Background(), job.ID); err != nil {
		t.Fatalf("kill: %v", err)
	}
	waitFor(t, "任务被终止", func() bool {
		j, serr := m.Status(context.Background(), job.ID)
		return serr == nil && j.Status == port.JobKilled
	})
	awaitReaper(t, m, job.ID)
	if err := m.Kill(context.Background(), job.ID); err == nil || !strings.Contains(err.Error(), "already finished") {
		t.Fatalf("重复 kill err = %v, want already finished", err)
	}
	if _, err := m.Status(context.Background(), "j999"); err == nil || !strings.Contains(err.Error(), "no task") {
		t.Fatalf("未知任务 err = %v", err)
	}
	if _, err := m.Logs(context.Background(), "j999", 0); err == nil {
		t.Fatal("未知任务取日志应报错")
	}
}

// TestWaitReturnsOnExit 完成是事件（D189）：不必反复问 Status，Wait 在进程收割者
// 写终态时返回；已结束的任务立即返回；ctx 取消只停止等待、不动任务。
func TestWaitReturnsOnExit(t *testing.T) {
	t.Parallel()
	m, err := New(t.TempDir(), Options{})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	t.Cleanup(func() { m.Close() })
	job, err := m.Start(context.Background(), helperSpec(t, t.TempDir(), "echo", "wait ok"))
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	j, err := m.Wait(context.Background(), job.ID)
	if err != nil {
		t.Fatalf("wait: %v", err)
	}
	if j.Status != port.JobDone || j.ExitCode != 0 || j.EndedAt.IsZero() {
		t.Fatalf("终态快照 = %+v", j)
	}
	// 已结束：再 Wait 立即返回（不阻塞）。
	done := make(chan struct{})
	go func() {
		if _, err := m.Wait(context.Background(), job.ID); err != nil {
			t.Errorf("重复 wait: %v", err)
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("已结束的任务 Wait 不该阻塞")
	}
	if _, err := m.Wait(context.Background(), "j999"); err == nil || !strings.Contains(err.Error(), "no task") {
		t.Fatalf("未知任务 err = %v", err)
	}
}

// TestWaitCancelDoesNotKill 等待方取消只结束等待，不影响任务本身（任务不随会话取消）。
func TestWaitCancelDoesNotKill(t *testing.T) {
	m, err := New(t.TempDir(), Options{})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	t.Cleanup(func() { m.Close() })
	job, err := m.Start(context.Background(), helperSpec(t, t.TempDir(), "sleep"))
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	defer func() {
		_ = m.Kill(context.Background(), job.ID)
		_, _ = m.Wait(context.Background(), job.ID) // 等收割收尾：否则日志句柄还开着
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := m.Wait(ctx, job.ID); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want DeadlineExceeded", err)
	}
	if j, err := m.Status(context.Background(), job.ID); err != nil || j.Status != port.JobRunning || j.Detached {
		t.Fatalf("等待取消后任务应在跑且未被标脱附: %+v, err = %v", j, err)
	}
}

// treeSpec 构造"父包装 + 子进程写标记"的任务（§14 M3 遗留：进程树终止的自动化验证）：
// 父 = 被 Kill 的直接进程（cmd/sh），子 = 每秒追加 marker 的进程（ping / 内层 sh 循环）。
// 若 killTree 只杀父进程，孤儿子进程会继续追加 → marker 增长 → 测试判失败。
// 写入方均为**有界循环**（审查修复：断言失败时不留永久孤儿）。
func treeSpec(mark string) port.JobSpec {
	if runtime.GOOS == "windows" {
		return port.JobSpec{
			Command: "cmd",
			Args:    []string{"/c", `ping -n 60 127.0.0.1 >> "` + mark + `"`},
		}
	}
	return port.JobSpec{
		Command: "/bin/sh",
		Args:    []string{"-c", `sh -c 'i=0; while [ $i -lt 120 ]; do echo x >> "` + mark + `"; i=$((i+1)); sleep 1; done' & wait`},
	}
}

// TestStartFailureCleansUp 启动失败（不存在的命令）：不留日志、不入任务表
// （审查修复：头行改到 Start 前写入后，失败分支的清理需要回归保护）。
func TestStartFailureCleansUp(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	m, err := New(dir, Options{})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	t.Cleanup(func() { m.Close() })
	if _, err := m.Start(context.Background(), port.JobSpec{
		Command: filepath.Join(dir, "definitely-missing-binary-xyz"),
	}); err == nil {
		t.Fatal("不存在的命令应报错")
	}
	if list, _ := m.List(context.Background()); len(list) != 0 {
		t.Fatalf("list = %+v, want 空", list)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("日志目录残留: %v", names)
	}
}

// TestKillTerminatesProcessTree 杀整棵进程树：Kill 后孤儿子进程也必须终止
// （以 marker 是否停增判定；直接进程死亡由 TestStartKill 覆盖）。
func TestKillTerminatesProcessTree(t *testing.T) {
	m, err := New(t.TempDir(), Options{})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	t.Cleanup(func() { m.Close() })
	mark := filepath.Join(t.TempDir(), "mark.txt")
	job, err := m.Start(context.Background(), treeSpec(mark))
	if err != nil {
		t.Fatalf("start: %v", err)
	}

	// 子进程开始写标记（首写 ≤ 数秒；轮询至多 8s）。
	waitFor(t, "子进程写入标记", func() bool {
		st, serr := os.Stat(mark)
		return serr == nil && st.Size() > 0
	})

	if err := m.Kill(context.Background(), job.ID); err != nil {
		t.Fatalf("kill: %v", err)
	}
	// 失败路径兜底：断言失败也回收任务（含其进程树），避免测试间残留。
	t.Cleanup(func() {
		_ = m.Kill(context.Background(), job.ID)
		_, _ = m.Wait(context.Background(), job.ID)
	})
	waitFor(t, "任务被终止", func() bool {
		j, serr := m.Status(context.Background(), job.ID)
		return serr == nil && j.Status == port.JobKilled
	})
	// 先 settle：taskkill /T 逐个终止，直接进程先死会让状态先行，
	// 立即快照可能撞上尚在写入周期内的子进程（审查修复的误判窗口）。
	time.Sleep(500 * time.Millisecond)
	// 快照后观察 3s（≥2 个写入周期）：仍在增长 = 孤儿子进程存活。
	st1, err := os.Stat(mark)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	time.Sleep(3 * time.Second)
	st2, err := os.Stat(mark)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if st2.Size() != st1.Size() {
		t.Fatalf("Kill 后 marker 仍增长 %d→%d：进程树未杀净（孤儿子进程存活）",
			st1.Size(), st2.Size())
	}
}

// TestStartTimeout Timeout 到点自动终止：状态 failed。
func TestStartTimeout(t *testing.T) {
	m, err := New(t.TempDir(), Options{})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	t.Cleanup(func() { m.Close() })
	spec := helperSpec(t, t.TempDir(), "sleep")
	spec.Timeout = 300 * time.Millisecond
	job, err := m.Start(context.Background(), spec)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	waitFor(t, "超时终止", func() bool {
		j, serr := m.Status(context.Background(), job.ID)
		return serr == nil && j.Status == port.JobFailed
	})
}

// TestWaitStopsTimeoutTimer 任务正常结束后超时定时器被停掉：留着该定时器只会在到点时
// 空转一次（被 Status 守卫吃掉），任务多时白占一堆 timer。
func TestWaitStopsTimeoutTimer(t *testing.T) {
	t.Parallel()
	m, err := New(t.TempDir(), Options{})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	t.Cleanup(func() { m.Close() })
	spec := helperSpec(t, t.TempDir(), "echo", "quick")
	spec.Timeout = time.Hour
	job, err := m.Start(context.Background(), spec)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if _, err := m.Wait(context.Background(), job.ID); err != nil {
		t.Fatalf("wait: %v", err)
	}
	m.mu.Lock()
	rec := m.byID[job.ID]
	m.mu.Unlock()
	if rec == nil {
		t.Fatalf("任务 %s 不在表内", job.ID)
	}
	if rec.timer == nil {
		t.Fatal("带 Timeout 的任务应记录定时器")
	}
	if rec.timer.Stop() {
		t.Fatal("收割者没有停掉超时定时器")
	}
}

// TestStartSkipsExistingLog 序号遇旧日志跳号（跨进程重启不撞号）。
func TestStartSkipsExistingLog(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "j001.log"), []byte("old"), 0o644); err != nil {
		t.Fatalf("seed: %v", err)
	}
	m, err := New(dir, Options{})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	t.Cleanup(func() { m.Close() })
	job, err := m.Start(context.Background(), helperSpec(t, t.TempDir(), "echo", "hi"))
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if job.ID != "j002" {
		t.Fatalf("id = %s, want j002（跳过占用的 j001）", job.ID)
	}
	waitFor(t, "任务完成", func() bool {
		j, serr := m.Status(context.Background(), job.ID)
		return serr == nil && j.Status == port.JobDone
	})
}

// TestLogsTail Logs(id, tail>0) 只回末尾 N 行（末行是退出标记）。
func TestLogsTail(t *testing.T) {
	t.Parallel()
	m, err := New(t.TempDir(), Options{})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	t.Cleanup(func() { m.Close() })
	job, err := m.Start(context.Background(), helperSpec(t, t.TempDir(), "lines", "5"))
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	waitFor(t, "任务完成", func() bool {
		j, serr := m.Status(context.Background(), job.ID)
		return serr == nil && j.Status == port.JobDone
	})
	logs, err := m.Logs(context.Background(), job.ID, 2)
	if err != nil {
		t.Fatalf("logs: %v", err)
	}
	if !strings.Contains(logs, "line-5") || !strings.Contains(logs, "[exit code=0") {
		t.Fatalf("末尾 2 行缺内容: %q", logs)
	}
	if strings.Contains(logs, "line-3") {
		t.Fatalf("tail 裁剪失效: %q", logs)
	}
}

// TestLogsDecodesGBKOutput 后台任务日志读出与 Run 同规则按 D41 解码（job_logs 路径）。
func TestLogsDecodesGBKOutput(t *testing.T) {
	// 同上：固定代码页，别让本机控制台的 chcp 决定期望。
	defer func(old func() uint32) { consoleCP = old }(consoleCP)
	consoleCP = func() uint32 { return 936 }
	m, err := New(t.TempDir(), Options{})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	t.Cleanup(func() { m.Close() })
	job, err := m.Start(context.Background(), helperSpec(t, t.TempDir(), "gbk"))
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	waitFor(t, "任务完成", func() bool {
		j, serr := m.Status(context.Background(), job.ID)
		return serr == nil && j.Status == port.JobDone
	})
	logs, err := m.Logs(context.Background(), job.ID, 0)
	if err != nil {
		t.Fatalf("logs: %v", err)
	}
	if !strings.Contains(logs, "ascii header") || !strings.Contains(logs, "中文") {
		t.Fatalf("日志未解码: %q", logs)
	}
	if !utf8.ValidString(logs) {
		t.Fatalf("日志非法 UTF-8: % x", logs)
	}
}

// TestStartCmdQuoting Windows：cmd /c 的含引号命令不被 Go 的 argv 转义破坏
// （`"`→`\"`，cmd.exe 不认反斜杠转义）——setupProc 以 SysProcAttr.CmdLine 直传。
// 非 Windows 跳过（sh -c 走 argv，无此问题）。
func TestStartCmdQuoting(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "windows" {
		t.Skip("仅 Windows 有 cmd.exe 转义问题")
	}
	m, err := New(t.TempDir(), Options{})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	t.Cleanup(func() { m.Close() })
	job, err := m.Start(context.Background(), port.JobSpec{
		Command: "cmd",
		Args:    []string{"/c", `echo "a b"`},
	})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if _, err := m.Wait(context.Background(), job.ID); err != nil {
		t.Fatalf("wait: %v", err)
	}
	logs, err := m.Logs(context.Background(), job.ID, 0)
	if err != nil {
		t.Fatalf("logs: %v", err)
	}
	out := logs
	if i := strings.IndexByte(out, '\n'); i >= 0 {
		out = out[i+1:] // 去掉 $ 命令头行（那一行本来就会给参数加引号）
	}
	if !strings.Contains(out, `"a b"`) {
		t.Fatalf("引号未保留: %q（期望输出含 \"a b\"）", out)
	}
	if strings.Contains(out, `\"`) {
		t.Fatalf("出现 argv 转义残留 \": %q", out)
	}
}

// TestStartDetachedSpec 启动即脱附（job_start 路）：快照与列表都标曾脱附。
func TestStartDetachedSpec(t *testing.T) {
	t.Parallel()
	m, err := New(t.TempDir(), Options{})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	t.Cleanup(func() { m.Close() })
	spec := helperSpec(t, t.TempDir(), "echo", "detached")
	spec.Detached = true
	job, err := m.Start(context.Background(), spec)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if !job.Detached {
		t.Fatalf("job = %+v, want Detached=true", job)
	}
	if _, err := m.Wait(context.Background(), job.ID); err != nil {
		t.Fatalf("wait: %v", err)
	}
	list, err := m.List(context.Background())
	if err != nil || len(list) != 1 || !list[0].Detached {
		t.Fatalf("list = %+v, err = %v", list, err)
	}
}

// TestDetachMarksJob Detach 把运行中的任务标为曾脱附；未知/已终态任务报错。
func TestDetachMarksJob(t *testing.T) {
	t.Parallel()
	m, err := New(t.TempDir(), Options{})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	t.Cleanup(func() { m.Close() })
	job, err := m.Start(context.Background(), helperSpec(t, t.TempDir(), "sleep"))
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Cleanup(func() {
		_ = m.Kill(context.Background(), job.ID)
		_, _ = m.Wait(context.Background(), job.ID)
	})
	ch := make(chan struct{}, 1)
	cancel := m.Watch(ch)
	t.Cleanup(cancel)
	if err := m.Detach(context.Background(), job.ID); err != nil {
		t.Fatalf("detach: %v", err)
	}
	select {
	case <-ch:
	default:
		t.Fatal("Detach 后应通知任务表变更")
	}
	j, err := m.Status(context.Background(), job.ID)
	if err != nil || !j.Detached || j.Status != port.JobRunning {
		t.Fatalf("status = %+v, err = %v, want running+detached", j, err)
	}
	if err := m.Detach(context.Background(), "j999"); err == nil || !strings.Contains(err.Error(), "no task") {
		t.Fatalf("未知任务 err = %v", err)
	}
	// 已终态：Detach 报错（不是把已结束任务再标一次）。
	done, err := m.Start(context.Background(), helperSpec(t, t.TempDir(), "echo", "x"))
	if err != nil {
		t.Fatalf("start done: %v", err)
	}
	if _, err := m.Wait(context.Background(), done.ID); err != nil {
		t.Fatalf("wait done: %v", err)
	}
	if err := m.Detach(context.Background(), done.ID); err == nil || !strings.Contains(err.Error(), "already finished") {
		t.Fatalf("已终态 detach err = %v, want already finished", err)
	}
}

// TestForgetCleansPureForeground 纯前台任务交付后 Forget：记录、日志与台账条目一起清理。
func TestForgetCleansPureForeground(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	m, err := New(dir, Options{})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	t.Cleanup(func() { m.Close() })
	job, err := m.Start(context.Background(), helperSpec(t, dir, "echo", "pure"))
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if _, err := m.Wait(context.Background(), job.ID); err != nil {
		t.Fatalf("wait: %v", err)
	}
	if err := m.Forget(context.Background(), job.ID); err != nil {
		t.Fatalf("forget: %v", err)
	}
	if list, _ := m.List(context.Background()); len(list) != 0 {
		t.Fatalf("清理后 list = %+v, want 空", list)
	}
	if _, err := m.Status(context.Background(), job.ID); err == nil {
		t.Fatal("清理后任务记录仍在")
	}
	if _, err := os.Stat(filepath.Join(dir, string(job.ID)+".log")); !os.IsNotExist(err) {
		t.Fatalf("清理后日志仍在: %v", err)
	}
	if d := readLedgerFile(t, dir); len(d.Entries) != 0 {
		t.Fatalf("清理后台账 = %+v, want 空", d.Entries)
	}
}

// TestForgetRunningCleansAfterExit 仍在跑时 Forget 记下待清，收割进终态后清掉
// （必须等退出行/日志句柄/台账收尾完，否则删不干净）。
func TestForgetRunningCleansAfterExit(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	m, err := New(dir, Options{})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	t.Cleanup(func() { m.Close() })
	job, err := m.Start(context.Background(), helperSpec(t, dir, "sleep"))
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if err := m.Forget(context.Background(), job.ID); err != nil {
		t.Fatalf("forget: %v", err)
	}
	if _, err := m.Status(context.Background(), job.ID); err != nil {
		t.Fatalf("待清期间记录不该提前删: %v", err)
	}
	if err := m.Kill(context.Background(), job.ID); err != nil {
		t.Fatalf("kill: %v", err)
	}
	waitFor(t, "收割后清理", func() bool {
		list, _ := m.List(context.Background())
		return len(list) == 0
	})
	if _, err := os.Stat(filepath.Join(dir, string(job.ID)+".log")); !os.IsNotExist(err) {
		t.Fatalf("清理后日志仍在: %v", err)
	}
	if d := readLedgerFile(t, dir); len(d.Entries) != 0 {
		t.Fatalf("清理后台账 = %+v, want 空", d.Entries)
	}
}

// TestForgetKeepsDetached 曾脱附的任务交付后保留（面板与 job_logs 还要查）；
// 未知任务静默。
func TestForgetKeepsDetached(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	m, err := New(dir, Options{})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	t.Cleanup(func() { m.Close() })
	spec := helperSpec(t, dir, "echo", "bg")
	spec.Detached = true
	job, err := m.Start(context.Background(), spec)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if _, err := m.Wait(context.Background(), job.ID); err != nil {
		t.Fatalf("wait: %v", err)
	}
	if err := m.Forget(context.Background(), job.ID); err != nil {
		t.Fatalf("forget: %v", err)
	}
	if list, _ := m.List(context.Background()); len(list) != 1 {
		t.Fatalf("曾脱附任务被清了: %+v", list)
	}
	if _, err := os.Stat(filepath.Join(dir, string(job.ID)+".log")); err != nil {
		t.Fatalf("曾脱附任务日志被删了: %v", err)
	}
	if d := readLedgerFile(t, dir); len(d.Entries) != 1 {
		t.Fatalf("曾脱附任务台账被抹了: %+v", d.Entries)
	}
	if err := m.Forget(context.Background(), "j999"); err != nil {
		t.Fatalf("未知任务 forget 应静默: %v", err)
	}
}

// TestStartSurvivesCallerCancel §10：后台任务不随调用方 ctx 取消——
// 启动后取消 ctx，任务照常跑完、状态收敛、日志可查。
func TestStartSurvivesCallerCancel(t *testing.T) {
	m, err := New(t.TempDir(), Options{})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	t.Cleanup(func() { m.Close() })
	ctx, cancel := context.WithCancel(context.Background())
	job, err := m.Start(ctx, helperSpec(t, t.TempDir(), "echo", "still-alive"))
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	cancel() // 启动后取消：不得影响任务
	waitFor(t, "任务完成", func() bool {
		j, serr := m.Status(context.Background(), job.ID)
		return serr == nil && j.Status == port.JobDone
	})
	logs, err := m.Logs(context.Background(), job.ID, 0)
	if err != nil || !strings.Contains(logs, "still-alive") {
		t.Fatalf("logs = %q, err = %v", logs, err)
	}
}

// TestLogsWindow 超出窗口的大日志只读末尾 1MB 并带前缀标注（含 tail 切行）。
func TestLogsWindow(t *testing.T) {
	t.Parallel()
	m, err := New(t.TempDir(), Options{})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	t.Cleanup(func() { m.Close() })
	job, err := m.Start(context.Background(),
		helperSpec(t, t.TempDir(), "fill", "2097152")) // 2MB > 1MB 窗口
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	waitFor(t, "任务完成", func() bool {
		j, serr := m.Status(context.Background(), job.ID)
		return serr == nil && j.Status == port.JobDone
	})
	logs, err := m.Logs(context.Background(), job.ID, 3)
	if err != nil {
		t.Fatalf("logs: %v", err)
	}
	if !strings.Contains(logs, "log exceeds the read window") {
		t.Fatalf("缺窗口标注: %.80q", logs)
	}
	if strings.Contains(logs, "-test.run=") {
		t.Fatal("头部命令行应在窗口之外被裁掉")
	}
	// tail=0：整窗口 + 标注。
	full, err := m.Logs(context.Background(), job.ID, 0)
	if err != nil || !strings.Contains(full, "log exceeds the read window") {
		t.Fatalf("full = %.80q, err = %v", full, err)
	}
	if len(full) > logWindow+120 {
		t.Fatalf("窗口读取长度 = %d，超 %d", len(full), logWindow)
	}
}

// TestNewValidation 空日志目录拒绝。
func TestNewValidation(t *testing.T) {
	t.Parallel()
	if _, err := New("  ", Options{}); err == nil {
		t.Fatal("空目录应报错")
	}
}
