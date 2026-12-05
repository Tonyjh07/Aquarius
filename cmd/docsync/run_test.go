package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// gitRepo 建一个临时仓库（有 go.mod，便于 repoRoot 与 targets 工作），返回根目录。
func gitRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("环境无 git")
	}
	dir := t.TempDir()
	write := func(name, body string) {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module example.com/tmp\n\ngo 1.21\n")
	write("README.md", "# T\n\n正文\n")
	write("docs/a.md", "# A\n\n正文\n")
	write("AGENTS.md", "# A\n\n正文\n")
	for _, args := range [][]string{
		{"init"},
		{"config", "user.email", "t@example.com"},
		{"config", "user.name", "t"},
		{"add", "-A"},
		{"commit", "-m", "init"},
	} {
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return dir
}

// TestRunCommitModeOnlyTouchesThatCommit 只刷新该提交改过的文档，其余保持原标记。
func TestRunCommitModeOnlyTouchesThatCommit(t *testing.T) {
	dir := gitRepo(t)

	// 第二次提交：只改 docs/a.md 与 README.md（AGENTS.md 不参与）。
	for _, f := range []string{"docs/a.md", "README.md"} {
		path := filepath.Join(dir, filepath.FromSlash(f))
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, append(raw, []byte("新增一行\n")...), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-m", "docs"}} {
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}

	var out, errBuf bytes.Buffer
	if code := run([]string{"-root", dir, "-commit", "HEAD"}, &out, &errBuf); code != 0 {
		t.Fatalf("code = %d, stderr = %s", code, errBuf.String())
	}
	for _, f := range []string{"docs/a.md", "README.md"} {
		raw, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(f)))
		if err != nil {
			t.Fatal(err)
		}
		if !hasMarker(string(raw)) {
			t.Fatalf("%s 缺标记:\n%s", f, raw)
		}
	}
	// 未改动的 docs/b.md 不产生标记，根上不在覆盖范围的 AGENTS.md 也不该被动。
	if _, err := os.Stat(filepath.Join(dir, "docs", "b.md")); err == nil {
		t.Fatal("测试前提：不应存在 docs/b.md")
	}
	agents, err := os.ReadFile(filepath.Join(dir, "AGENTS.md"))
	if err != nil {
		t.Fatal(err)
	}
	if hasMarker(string(agents)) {
		t.Fatalf("AGENTS.md 不该有标记:\n%s", agents)
	}
	// 标记的哈希是父提交（代码基线），不是本提交自身。
	head, err := exec.Command("git", "-C", dir, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	parent, err := exec.Command("git", "-C", dir, "rev-parse", "HEAD^").Output()
	if err != nil {
		t.Fatal(err)
	}
	a, err := os.ReadFile(filepath.Join(dir, "docs", "a.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(a), "@ "+short7(parent)) {
		t.Fatalf("标记应指向父提交 %s:\n%s", parent, a)
	}
	if strings.Contains(string(a), "@ "+short7(head)) {
		t.Fatalf("标记不该指向本提交自身:\n%s", a)
	}
}

// TestRunCommitModeSkipsMarkerOnlyCommit 只改了标记行的提交不刷新日期（否则一次
// 提交会把顺带加标记的页面日期全刷成同一天）。
func TestRunCommitModeSkipsMarkerOnlyCommit(t *testing.T) {
	dir := gitRepo(t)

	// 先给 docs/a.md 补标记并提交（这一步是「只动标记」）。
	var out, errBuf bytes.Buffer
	if code := run([]string{"-root", dir}, &out, &errBuf); code != 0 {
		t.Fatalf("code = %d, stderr = %s", code, errBuf.String())
	}
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-m", "markers"}} {
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		if cmdErr := cmd.Run(); cmdErr != nil {
			t.Fatalf("git %v: %v", args, cmdErr)
		}
	}
	before, err := os.ReadFile(filepath.Join(dir, "docs", "a.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !hasMarker(string(before)) {
		t.Fatalf("测试前提：docs/a.md 应已带标记:\n%s", before)
	}
	// 用 -commit 处理那笔「只动标记」的提交：应报「没有改动文档」，标记一字不动。
	out.Reset()
	if code := run([]string{"-root", dir, "-commit", "HEAD"}, &out, &errBuf); code != 0 {
		t.Fatalf("code = %d, stderr = %s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "没有改动文档") {
		t.Fatalf("只改标记的提交不该被刷新:\n%s", out.String())
	}
	after, err := os.ReadFile(filepath.Join(dir, "docs", "a.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatalf("标记被无谓改动:\nbefore %s\nafter  %s", before, after)
	}
}

// TestRunCheckReportsMissing 缺标记 → 退出 1；补齐后 → 退出 0。
func TestRunCheckReportsMissing(t *testing.T) {
	dir := gitRepo(t)
	var out, errBuf bytes.Buffer
	if code := run([]string{"-root", dir, "-check"}, &out, &errBuf); code != 1 {
		t.Fatalf("缺标记时 code = %d，应为 1", code)
	}
	out.Reset()
	if code := run([]string{"-root", dir}, &out, &errBuf); code != 0 {
		t.Fatalf("补齐时 code = %d, stderr = %s", code, errBuf.String())
	}
	out.Reset()
	if code := run([]string{"-root", dir, "-check"}, &out, &errBuf); code != 0 {
		t.Fatalf("补齐后 code = %d, stdout = %s", code, out.String())
	}
}

// git 在 dir 里执行一条命令，返回去空白输出。
// short7 与 main.go 的 shortHash 同口径：固定 7 位，`--short` 的位数随仓库增长会变。
func short7(b []byte) string {
	v := strings.TrimSpace(string(b))
	if len(v) > 7 {
		v = v[:7]
	}
	return v
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).Output()
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return strings.TrimSpace(string(out))
}

// appendTo 往仓库里的文件追加一行。
func appendTo(t *testing.T, dir, name, line string) {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(name))
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(raw, []byte(line)...), 0o644); err != nil {
		t.Fatal(err)
	}
}

// read 读仓库里的文件。
func read(t *testing.T, dir, name string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// TestRunHistoryFillsCommittedDoc 工作区干净的文档也要按历史补标记：
// 日期/基线取该文档最近一次内容改动的那笔提交，而不是「今天 + HEAD」。
func TestRunHistoryFillsCommittedDoc(t *testing.T) {
	dir := gitRepo(t)

	// 第二笔提交改 docs/a.md；之后再提交一笔只动代码的提交，让 HEAD 与内容提交分开。
	appendTo(t, dir, "docs/a.md", "补充一段\n")
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-m", "docs: a")
	contentDay := git(t, dir, "log", "-1", "--format=%ad", "--date=short", "HEAD")
	parent := short7([]byte(git(t, dir, "rev-parse", "HEAD^")))

	appendTo(t, dir, "go.mod", "\n// touch\n")
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-m", "chore: touch code")
	head := short7([]byte(git(t, dir, "rev-parse", "HEAD")))

	var out, errBuf bytes.Buffer
	if code := run([]string{"-root", dir}, &out, &errBuf); code != 0 {
		t.Fatalf("code = %d, stderr = %s", code, errBuf.String())
	}
	got := read(t, dir, "docs/a.md")
	if !strings.Contains(got, contentDay+" @ "+parent) {
		t.Fatalf("标记应为内容提交的日期 @ 它的父提交 %s @ %s:\n%s", contentDay, parent, got)
	}
	if strings.Contains(got, "@ "+head) {
		t.Fatalf("标记不该指向只改代码的 HEAD:\n%s", got)
	}
	if today := time.Now().Format("2006-01-02"); contentDay != today && strings.Contains(got, today+" @") {
		t.Fatalf("干净文档不该被刷成今天:\n%s", got)
	}
}

// TestRunHistorySkipsMarkerOnlyCommit 只改标记行的提交不算内容改动：历史要往回找，
// 顺带保证重复跑幂等（第二次不写任何文件）。
func TestRunHistorySkipsMarkerOnlyCommit(t *testing.T) {
	dir := gitRepo(t)

	appendTo(t, dir, "docs/a.md", "补充一段\n")
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-m", "docs: a")
	contentDay := git(t, dir, "log", "-1", "--format=%ad", "--date=short", "HEAD")
	parent := short7([]byte(git(t, dir, "rev-parse", "HEAD^")))

	// 手工塞一个错误的标记并单独提交（模拟「补标记」那类提交）。
	body := read(t, dir, "docs/a.md")
	body = strings.Replace(body, "# A\n", "# A\n<!-- docs-sync: 2020-01-01 @ deadbee -->\n", 1)
	if err := os.WriteFile(filepath.Join(dir, "docs", "a.md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-m", "docs: markers")

	var out, errBuf bytes.Buffer
	if code := run([]string{"-root", dir}, &out, &errBuf); code != 0 {
		t.Fatalf("code = %d, stderr = %s", code, errBuf.String())
	}
	got := read(t, dir, "docs/a.md")
	if !strings.Contains(got, contentDay+" @ "+parent) {
		t.Fatalf("应跳过只改标记的提交，回到内容提交 %s @ %s:\n%s", contentDay, parent, got)
	}

	// 再跑一次：标记已是历史值，不该再动。
	out.Reset()
	if code := run([]string{"-root", dir}, &out, &errBuf); code != 0 {
		t.Fatalf("code = %d, stderr = %s", code, errBuf.String())
	}
	if again := read(t, dir, "docs/a.md"); again != got {
		t.Fatalf("重复跑改了文件:\nbefore %s\nafter  %s", got, again)
	}
}

// setMarker 把文档头标记整行替换成给定值（不带包裹注释）。
func setMarker(t *testing.T, dir, name, val string) {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(name))
	lines := strings.Split(read(t, dir, name), "\n")
	hit := false
	for i, l := range lines {
		if strings.HasPrefix(l, "<!-- docs-sync: ") {
			lines[i] = "<!-- docs-sync: " + val + " -->"
			hit = true
		}
	}
	if !hit {
		t.Fatalf("%s 里找不到标记行:\n%s", name, lines)
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestStagedRejectsMarkerFromEarlierHead 复刻真实事故：docsync 在 HEAD=P 时写入
// 「今天 @ P」，之后先提交一笔纯代码把 HEAD 推走，再提交文档——标记就差了一笔。
// `-staged` 是防这一笔的唯一闸：进索引时必须拒，跑一次 docsync 后放行。
func TestStagedRejectsMarkerFromEarlierHead(t *testing.T) {
	dir := gitRepo(t)
	var out, errBuf bytes.Buffer

	// 第一轮：改文档 → docsync 写「今天 @ init」→ 提交。此刻值是对的。
	appendTo(t, dir, "docs/a.md", "补充一段\n")
	if code := run([]string{"-root", dir}, &out, &errBuf); code != 0 {
		t.Fatalf("code = %d, stderr = %s", code, errBuf.String())
	}
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-m", "docs: a")

	// 中间插一笔纯代码提交，把 HEAD 推走。
	appendTo(t, dir, "go.mod", "\n// touch\n")
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-m", "chore: touch")
	head := short7([]byte(git(t, dir, "rev-parse", "HEAD")))

	// 再改文档但不重跑 docsync：标记还指着上一笔。
	appendTo(t, dir, "docs/a.md", "再一段\n")
	git(t, dir, "add", "-A")
	out.Reset()
	if code := run([]string{"-root", dir, "-staged"}, &out, &errBuf); code != 1 {
		t.Fatalf("code = %d，应为 1\n%s", code, out.String())
	}
	if !strings.Contains(out.String(), "对不上") || !strings.Contains(out.String(), "@ "+head) {
		t.Fatalf("应报「对不上」并给出这次提交的基线 %s:\n%s", head, out.String())
	}

	// 跑一次 docsync、重新进索引就修好：同一个 `-staged` 应放行。
	out.Reset()
	if code := run([]string{"-root", dir}, &out, &errBuf); code != 0 {
		t.Fatalf("code = %d, stderr = %s", code, errBuf.String())
	}
	git(t, dir, "add", "-A")
	if code := run([]string{"-root", dir, "-staged"}, &out, &errBuf); code != 0 {
		t.Fatalf("修好后应放行:\n%s", out.String())
	}
}

// TestStagedAllowsRepairingDrift 只改标记的提交不再一概拒绝：改成规范值是修，放行；
// 改成别的值是空刷，拒。
func TestStagedAllowsRepairingDrift(t *testing.T) {
	dir := gitRepo(t)
	var out, errBuf bytes.Buffer

	// 一笔内容改动 + 一笔补标记提交：此后该文档的规范值就是「内容提交的日期 @ 其父提交」。
	appendTo(t, dir, "docs/a.md", "补充一段\n")
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-m", "docs: a")
	if code := run([]string{"-root", dir}, &out, &errBuf); code != 0 {
		t.Fatalf("code = %d, stderr = %s", code, errBuf.String())
	}
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-m", "docs: markers")
	good := read(t, dir, "docs/a.md")

	// 手工把标记弄坏并进索引 → 拒。
	setMarker(t, dir, "docs/a.md", "2020-01-01 @ deadbee")
	git(t, dir, "add", "-A")
	out.Reset()
	if code := run([]string{"-root", dir, "-staged"}, &out, &errBuf); code != 1 {
		t.Fatalf("坏值应拒，code = %d\n%s", code, out.String())
	}

	// 跑 docsync 修回规范值 → 放行。旧钩子恰恰会在这笔「只改标记」上拦下修复。
	if code := run([]string{"-root", dir}, &out, &errBuf); code != 0 {
		t.Fatalf("code = %d, stderr = %s", code, errBuf.String())
	}
	git(t, dir, "add", "-A")
	if code := run([]string{"-root", dir, "-staged"}, &out, &errBuf); code != 0 {
		t.Fatalf("修回规范值应放行:\n%s", out.String())
	}
	if got := read(t, dir, "docs/a.md"); got != good {
		t.Fatalf("修复后应回到规范值:\nwant %s\ngot  %s", good, got)
	}
}

// TestStagedRejectsMissingMarker 新增文档没带标记，进索引就该被点名。
func TestStagedRejectsMissingMarker(t *testing.T) {
	dir := gitRepo(t)
	var out, errBuf bytes.Buffer
	if err := os.WriteFile(filepath.Join(dir, "docs", "new.md"), []byte("# N\n\n正文\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "add", "-A")
	out.Reset()
	if code := run([]string{"-root", dir, "-staged"}, &out, &errBuf); code != 1 {
		t.Fatalf("code = %d，应为 1\n%s", code, out.String())
	}
	if !strings.Contains(out.String(), "缺标记") {
		t.Fatalf("应点名缺标记:\n%s", out.String())
	}
	if code := run([]string{"-root", dir}, &out, &errBuf); code != 0 {
		t.Fatalf("code = %d, stderr = %s", code, errBuf.String())
	}
	git(t, dir, "add", "-A")
	if code := run([]string{"-root", dir, "-staged"}, &out, &errBuf); code != 0 {
		t.Fatalf("补上后应放行:\n%s", out.String())
	}
}

// TestCheckComparesValuesNotPresence `-check` 从「有没有标记」升级为「值对不对」：
// 工作区脏不影响结论（它只看 HEAD 的 blob），错误值进了提交就必被点名。
func TestCheckComparesValuesNotPresence(t *testing.T) {
	dir := gitRepo(t)
	var out, errBuf bytes.Buffer
	if code := run([]string{"-root", dir}, &out, &errBuf); code != 0 {
		t.Fatalf("code = %d, stderr = %s", code, errBuf.String())
	}
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-m", "docs: markers")

	out.Reset()
	if code := run([]string{"-root", dir, "-check"}, &out, &errBuf); code != 0 {
		t.Fatalf("一致时应为 0:\n%s", out.String())
	}

	// 工作区弄出一个坏值：门禁判的是「此刻这份状态若提交对不对」，所以要点名——
	// 这正是「改完就跑门禁」想要拦下的东西。
	setMarker(t, dir, "docs/a.md", "2020-01-01 @ deadbee")
	out.Reset()
	if code := run([]string{"-root", dir, "-check"}, &out, &errBuf); code != 1 {
		t.Fatalf("工作区的坏值应被点名:\n%s", out.String())
	}

	// 把错值提交进去（临时仓库没装钩子）→ 门禁必须点出来。
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-m", "docs: bad")
	out.Reset()
	if code := run([]string{"-root", dir, "-check"}, &out, &errBuf); code != 1 {
		t.Fatalf("漂移后应为 1:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "与历史不符") || !strings.Contains(out.String(), "docs/a.md") {
		t.Fatalf("应点名文件:\n%s", out.String())
	}
}

// TestPreCommitHook 钩子脚本本身也要过测试：DOCSYNC 指向构建出的可执行文件，
// 在临时仓库里真走一遍 git commit——该拒的拒，修好放行。
func TestPreCommitHook(t *testing.T) {
	hookSrc, err := os.ReadFile(filepath.Join("..", "..", ".githooks", "pre-commit"))
	if err != nil {
		t.Skipf("读不到钩子脚本: %v", err)
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("环境无 git")
	}
	bin := filepath.Join(t.TempDir(), "docsync-bin")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	build := exec.Command("go", "build", "-o", bin, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Skipf("构建 docsync 失败: %v\n%s", err, out)
	}

	dir := gitRepo(t)
	hookDir := filepath.Join(dir, ".githooks")
	if err := os.MkdirAll(hookDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hookDir, "pre-commit"), hookSrc, 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "config", "core.hooksPath", ".githooks")

	// commit 走一次真实提交；钩子跑不起来时会退回普通失败，靠输出区分后跳过。
	commit := func(msg string) (string, error) {
		cmd := exec.Command("git", "-C", dir, "commit", "-m", msg)
		cmd.Env = append(os.Environ(), "DOCSYNC="+bin)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	// commit2 绕过钩子（--no-verify）：门禁与下一笔修复要靠它先造出「HEAD 里有坏值」。
	commit2 := func(msg string) (string, error) {
		cmd := exec.Command("git", "-C", dir, "commit", "--no-verify", "-m", msg)
		cmd.Env = append(os.Environ(), "DOCSYNC="+bin)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}

	// 缺标记的文档 → 提交失败，钩子点名。
	if err := os.WriteFile(filepath.Join(dir, "docs", "new.md"), []byte("# N\n\n正文\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "add", "-A")
	out, err := commit("docs: no marker")
	if err == nil {
		t.Fatalf("缺标记应被钩子拦下:\n%s", out)
	}
	if !strings.Contains(out, "缺标记") {
		t.Skipf("钩子未执行（输出 %q）", out)
	}

	// 修好 → 放行。
	if code := run([]string{"-root", dir}, &bytes.Buffer{}, &bytes.Buffer{}); code != 0 {
		t.Fatalf("docsync 失败")
	}
	git(t, dir, "add", "-A")
	if out, err = commit("docs: fixed"); err != nil {
		t.Fatalf("修好后应放行:\n%s", out)
	}

	// 正文照旧、把标记写坏 → 拦（空刷判的是值）。
	setMarker(t, dir, "docs/new.md", "2020-01-01 @ deadbee")
	git(t, dir, "add", "-A")
	if out, err = commit("docs: stamp"); err == nil {
		t.Fatalf("坏值应被钩子拦下:\n%s", out)
	}
	if !strings.Contains(out, "对不上") {
		t.Fatalf("应报「对不上」:\n%s", out)
	}

	// 绕过钩子把坏值提交进去（模拟 --no-verify），下一笔修复该被放行。
	if out, err = commit2("docs: stamp"); err != nil {
		t.Fatalf("绕钩子提交应成功: %s", out)
	}

	// 修回规范值（这笔只改标记）→ 钩子放行：修复不是空刷。
	if code := run([]string{"-root", dir}, &bytes.Buffer{}, &bytes.Buffer{}); code != 0 {
		t.Fatalf("docsync 失败")
	}
	git(t, dir, "add", "-A")
	if out, err = commit("docs: repair"); err != nil {
		t.Fatalf("修复应放行:\n%s", out)
	}
}
