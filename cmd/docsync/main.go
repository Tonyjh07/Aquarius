// Command docsync 维护文档头部的「更新日期 + 对应提交」标记行。
//
// 为什么需要这个工具：docs/ 各篇与 README 会随代码漂移，读者（与后续维护者）需要知道
// 「这份文档对应哪份代码」。手工改容易漏、也容易写错哈希，所以把这条信息做成
// 工具维护的单行标记，插在每个文件首个 H1 之后：
//
//	# 标题
//	<!-- docs-sync: 2026-10-21 @ f1b9ed1 -->
//
// 标记是 HTML 注释——源码里一眼可见、渲染后不打扰读者（用户手册与发布说明都是
// 面向用户的，不该出现提交号这类开发信息）。
//
// 用法：
//
//	go run ./cmd/docsync                  # 写：把工作区的文档校正成规范值
//	go run ./cmd/docsync -staged          # 验：索引里的文档（提交钩子用）
//	go run ./cmd/docsync -check           # 验：HEAD 里的文档（门禁）
//	go run ./cmd/docsync -commit <提交>    # 只刷新该提交改过的文档（事后补）
//
// 语义：标记里的提交是**该文档内容对应的代码基线**，值只有一个式子：
//
//		date(X) @ X      X = 该文档内容最近一次对齐的那笔提交
//
//	  - 内容相对 HEAD 改过（要提交的那一版）：X = HEAD——文档不改代码，它对齐的是这笔
//	    内容改动之前的基线，而这次提交的父提交正是 HEAD；
//	  - 内容与 HEAD 相同：X = 历史里最近一次内容改动提交的父提交。
//
// 两种情形是同一个式子的两个 X，所以「写」与「验」算的是同一件事。关键在**什么时候验**：
// 值是对「下一笔提交」的断言，只有提交那一刻能判定——`-staged` 就落在那里（钩子），
// 提交之后再靠 `-check` 从历史重算一遍，防止绕钩子溜进去。默认模式只写不判；判错了
// 由 `-staged` / `-check` 报出来，修法一律是「跑一次 docsync」再加一笔小提交。
//
// 历史扫描按「去掉标记行之后的内容」比对，只改标记的提交不算改动——否则一次批量补
// 标记的提交会把全仓日期都算成同一天。缺标记的文档也走同一条规则补齐。
//
// `-date`/`-rev` 只改默认模式写出的值（手工指定基线），`-staged` / `-check` 不接受
// 这两个开关：校验的答案必须来自仓库自身，不能由调用方指定。
//
// 覆盖范围：`docs/` 下全部 `*.md`（含子目录，如 `docs/releases/`）与仓库根的
// `README.md`。`AGENTS.md` 不参与——AGENTS.md 与代码同批修改，标记会立刻过时。
package main

import (
	"bufio"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// markerLineRe 匹配一整行标记。
var markerLineRe = regexp.MustCompile(`^<!-- docs-sync: [^\n]*-->$`)

// marker 生成标记行（不含换行）。
func marker(date, rev string) string {
	return "<!-- docs-sync: " + date + " @ " + rev + " -->"
}

// headerMarker 返回首个 H1 之后（跳过空行）的标记行下标；没有则 -1。
// 只认「标题下那一行」——正文里的同形示例（如开发指南的用法示例）不动。
func headerMarker(lines []string) int {
	for i, l := range lines {
		if !strings.HasPrefix(l, "# ") {
			continue
		}
		for j := i + 1; j < len(lines); j++ {
			if strings.TrimSpace(lines[j]) == "" {
				continue
			}
			if markerLineRe.MatchString(lines[j]) {
				return j
			}
			return -1
		}
		return -1
	}
	return -1
}

// syncText 返回带指定标记的文本。标记固定占「H1 后的第一段」：先摘掉原有的头部
// 标记与前导空行，再写入新标记。正文里出现的同形示例不受影响。
// 没有 H1 的文件原样返回（避免误改无标题的片段文件）。
// 行尾统一为 LF（仓库属性要求），CRLF 输入会被规范化。
func syncText(src, date, rev string) string {
	lines := strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n")
	at := headerMarker(lines)
	h := -1
	for i, l := range lines {
		if strings.HasPrefix(l, "# ") {
			h = i
			break
		}
	}
	if h < 0 {
		return src
	}
	rest := lines[h+1:]
	if at >= 0 {
		rest = append(append([]string{}, lines[h+1:at]...), lines[at+1:]...)
	}
	for len(rest) > 0 && strings.TrimSpace(rest[0]) == "" {
		rest = rest[1:]
	}
	out := make([]string, 0, len(lines)+2)
	out = append(out, lines[:h+1]...)
	out = append(out, marker(date, rev), "")
	out = append(out, rest...)
	return strings.Join(out, "\n")
}

// hasMarker 报告文件头部是否已带标记。
func hasMarker(src string) bool {
	return headerMarker(strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n")) >= 0
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run 主流程（测试可调）。返回进程退出码：0 = 一致/已同步，1 = 值对不上或出错。
func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("docsync", flag.ContinueOnError)
	fs.SetOutput(stderr)
	check := fs.Bool("check", false, "验 HEAD 里的标记是否等于历史推出的规范值（门禁）")
	staged := fs.Bool("staged", false, "验索引里的标记是否等于这次提交的规范值（提交钩子）")
	commit := fs.String("commit", "", "只刷新该提交改过的文档（哈希取它的父提交）")
	date := fs.String("date", "", "更新日期 YYYY-MM-DD（默认今天 / -commit 取该提交日期）")
	rev := fs.String("rev", "", "对应提交（默认 HEAD；-commit 取它的父提交）")
	root := fs.String("root", "", "仓库根目录（默认从当前目录向上找 go.mod）")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	base := *root
	if base == "" {
		var err error
		if base, err = repoRoot(); err != nil {
			return fail(stderr, err)
		}
	}
	files, err := targets(base)
	if err != nil {
		return fail(stderr, err)
	}

	if *check {
		return checkDocs(base, stdout, stderr)
	}
	if *staged {
		return checkStaged(base, stdout, stderr)
	}

	day := *date
	sha := *rev
	today := time.Now().Format("2006-01-02")
	picked := make(map[string]want, len(files))
	if *commit != "" {
		// 读该提交的变更清单，只挑文档；日期/基线取该提交和该提交的父提交。
		if day == "" {
			if day, err = commitDate(base, *commit); err != nil {
				return fail(stderr, err)
			}
		}
		if sha == "" {
			if sha, err = parentRev(base, *commit); err != nil {
				return fail(stderr, err)
			}
		}
		changed, err := commitDocs(base, *commit)
		if err != nil {
			return fail(stderr, err)
		}
		if len(changed) == 0 {
			fmt.Fprintf(stdout, "提交 %s 没有改动文档，无需同步\n", *commit)
			return 0
		}
		for _, rel := range changed {
			picked[rel] = want{day, sha}
		}
	} else {
		// 逐篇写：内容改过的用「今天 + HEAD」（这笔提交就是那笔内容改动），其余按历史。
		head := sha
		if head == "" {
			if head, err = gitRev(base); err != nil {
				return fail(stderr, err)
			}
		}
		td := day
		if td == "" {
			td = today
		}
		h, err := openHistory(base)
		if err != nil {
			return fail(stderr, err)
		}
		defer h.Close()
		for _, p := range files {
			rel := relOf(base, p)
			raw, err := os.ReadFile(p)
			if err != nil {
				return fail(stderr, err)
			}
			w, ok, err := wantFor(h, rel, string(raw), head, td)
			if err != nil {
				return fail(stderr, err)
			}
			if ok {
				picked[rel] = w
				continue
			}
			if !hasMarker(string(raw)) {
				return fail(stderr, fmt.Errorf("没有提交历史: %s", rel)) // 补不上
			}
			// 读不到历史时保持旧标记，不凭空猜。
		}
	}

	updated := 0
	for _, path := range files {
		rel := relOf(base, path)
		w, ok := picked[rel]
		if !ok {
			continue
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return fail(stderr, err)
		}
		next := syncText(string(raw), w.date, w.rev)
		if next == string(raw) {
			continue
		}
		if err := os.WriteFile(path, []byte(next), 0o644); err != nil {
			return fail(stderr, err)
		}
		fmt.Fprintf(stdout, "已更新 %s → %s @ %s\n", rel, w.date, w.rev)
		updated++
	}
	fmt.Fprintf(stdout, "完成：更新 %d 个（共 %d 个文档）\n", updated, len(files))
	return 0
}

// want 一篇文档这次应写的标记值。
type want struct {
	date string
	rev  string
}

// history 一次校验/写入要用到的仓库视图：路径 → 提交记录，外加一条 cat-file 会话。
// 三个模式共用同一份，免得各开一次 git log。
type history struct {
	idx map[string][]histEntry
	cf  *catFile
}

func openHistory(root string) (*history, error) {
	idx, err := loadHistory(root)
	if err != nil {
		return nil, err
	}
	cf, err := openCatFile(root)
	if err != nil {
		return nil, err
	}
	return &history{idx: idx, cf: cf}, nil
}

func (h *history) Close() { _ = h.cf.Close() }

// wantFor 一篇文档应写的标记：内容相对 base 改过 → 今天 @ base（这笔提交就是那笔内容
// 改动，它的父提交正是 base）；没改过 → 去历史里找最近一次内容改动。ok = false 表示
// 历史读不全或还没有 base，此时不判、不改。
func wantFor(h *history, rel, content, base, today string) (want, bool, error) {
	if base == "" {
		return want{}, false, nil
	}
	old, tracked, err := h.cf.get(base + ":" + rel)
	if err != nil {
		return want{}, false, err
	}
	if !tracked || stripMarker(content) != stripMarker(old) {
		return want{today, shortHash([]byte(base))}, true, nil
	}
	e, ok, err := lastContent(h.cf, rel, h.idx[rel])
	if err != nil || !ok {
		return want{}, false, err
	}
	return want{e.day, e.rev()}, true, nil
}

// markerValueRe 标记里的值与形式（syncText 写出来的那一种，收得比 markerLineRe 紧）。
var markerValueRe = regexp.MustCompile(`^<!-- docs-sync: (\d{4}-\d{2}-\d{2}) @ ([0-9a-f]{7,40}) -->$`)

// parseMarker 读头部标记的「日期 @ 基线」；没有标记或格式不对时 ok = false。
func parseMarker(src string) (want, bool) {
	at := headerMarker(strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n"))
	if at < 0 {
		return want{}, false
	}
	lines := strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n")
	m := markerValueRe.FindStringSubmatch(strings.TrimSpace(lines[at]))
	if m == nil {
		return want{}, false
	}
	return want{m[1], m[2]}, true
}

// checkDocs 门禁：每篇文档的标记必须等于规范值——即「此刻这份状态如果提交，值对不对」。
// 读工作区的文件（干净检出上与 HEAD 相同，所以门禁在 CI 与本机含义一致）；工作区里
// docsync 已写好但还没提交的标记也算数，否则「改完跑门禁再提交」的顺序会被自己卡住。
func checkDocs(base string, stdout, stderr io.Writer) int {
	files, err := targets(base)
	if err != nil {
		return fail(stderr, err)
	}
	head, _ := gitRev(base) // 首笔提交还没有 HEAD：只验标记有无与格式
	h, err := openHistory(base)
	if err != nil {
		return fail(stderr, err)
	}
	defer h.Close()
	today := time.Now().Format("2006-01-02")
	bad := 0
	for _, path := range files {
		rel := relOf(base, path)
		raw, err := os.ReadFile(path)
		if err != nil {
			return fail(stderr, err)
		}
		if !hasMarker(string(raw)) {
			fmt.Fprintf(stdout, "缺标记 %s\n", rel)
			bad++
			continue
		}
		if head == "" {
			continue
		}
		w, ok, err := wantFor(h, rel, string(raw), head, today)
		if err != nil {
			return fail(stderr, err)
		}
		if !ok {
			continue // 历史读不全（浅克隆之类）：不凭空判
		}
		got, parsed := parseMarker(string(raw))
		switch {
		case !parsed:
			fmt.Fprintf(stdout, "%s 的标记格式不对（应为 <!-- docs-sync: YYYY-MM-DD @ 7位哈希 -->）\n", rel)
			bad++
		case got != w:
			fmt.Fprintf(stdout, "%s 的标记与历史不符\n  期望  %s @ %s\n  实际  %s @ %s\n",
				rel, w.date, w.rev, got.date, got.rev)
			bad++
		}
	}
	if bad > 0 {
		fmt.Fprintf(stdout, "共 %d 处不符；运行 go run ./cmd/docsync 校正后提交\n", bad)
		return 1
	}
	fmt.Fprintf(stdout, "全部 %d 个文档的标记都与历史相符\n", len(files))
	return 0
}

// checkStaged 提交钩子：只看已进索引的文档，标记必须等于「这次提交」的规范值。
// 读索引里的那版（git show :path），不读工作区——工作区里可能还有没打算提交的改动。
func checkStaged(base string, stdout, stderr io.Writer) int {
	staged, err := stagedDocs(base)
	if err != nil {
		return fail(stderr, err)
	}
	if len(staged) == 0 {
		return 0 // 没有文档进索引，什么都不必验
	}
	head, _ := gitRev(base) // 首笔提交还没有 HEAD：只验标记有无与格式
	h, err := openHistory(base)
	if err != nil {
		return fail(stderr, err)
	}
	defer h.Close()
	today := time.Now().Format("2006-01-02")
	bad := 0
	for _, rel := range staged {
		content, ok, err := stagedContent(base, rel)
		if err != nil {
			return fail(stderr, err)
		}
		if !ok {
			continue
		}
		if !hasMarker(content) {
			fmt.Fprintf(stdout, "缺标记 %s（运行 go run ./cmd/docsync 补上）\n", rel)
			bad++
			continue
		}
		if head == "" {
			continue
		}
		w, ok, err := wantFor(h, rel, content, head, today)
		if err != nil {
			return fail(stderr, err)
		}
		if !ok {
			continue
		}
		got, parsed := parseMarker(content)
		switch {
		case !parsed:
			fmt.Fprintf(stdout, "%s 的标记格式不对（应为 <!-- docs-sync: YYYY-MM-DD @ 7位哈希 -->）\n", rel)
			bad++
		case got != w:
			fmt.Fprintf(stdout, "%s 的标记与这次提交对不上\n  期望  %s @ %s\n  实际  %s @ %s\n修法：go run ./cmd/docsync && git add %s\n",
				rel, w.date, w.rev, got.date, got.rev, rel)
			bad++
		}
	}
	if bad > 0 {
		fmt.Fprintf(stdout, "提交被拦下：%d 处标记与这次提交对不上\n", bad)
		return 1
	}
	fmt.Fprintf(stdout, "%d 个文档的标记与这次提交相符\n", len(staged))
	return 0
}

// stagedDocs 已进索引的文档（相对仓库根、斜杠分隔）。
func stagedDocs(base string) ([]string, error) {
	out, err := exec.Command("git", "-C", base, "diff", "--cached", "--name-only",
		"--diff-filter=ACMR").Output()
	if err != nil {
		return nil, fmt.Errorf("读索引变更失败: %w", err)
	}
	var docs []string
	for _, line := range strings.Split(string(out), "\n") {
		rel := filepath.ToSlash(strings.TrimSpace(line))
		if rel == "" || !isDocPath(rel) || !fileExists(filepath.Join(base, filepath.FromSlash(rel))) {
			continue
		}
		docs = append(docs, rel)
	}
	sort.Strings(docs)
	return docs, nil
}

// stagedContent 取索引里的那版内容（不读工作区）。
func stagedContent(base, rel string) (string, bool, error) {
	out, err := exec.Command("git", "-C", base, "show", ":"+rel).Output()
	if err != nil {
		return "", false, nil // 不在索引里（已删除等）
	}
	return string(out), true, nil
}

// stripMarker 去掉头部标记行，并抹平 H1 之后的前导空行——两侧都做才能对齐，
// 用于「内容是否真的改了」的比对（纯标记变化不算改动）。
func stripMarker(src string) string {
	lines := strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n")
	if at := headerMarker(lines); at >= 0 {
		lines = append(append([]string{}, lines[:at]...), lines[at+1:]...)
	}
	h := -1
	for i, l := range lines {
		if strings.HasPrefix(l, "# ") {
			h = i
			break
		}
	}
	if h < 0 {
		return strings.Join(lines, "\n")
	}
	rest := lines[h+1:]
	for len(rest) > 0 && strings.TrimSpace(rest[0]) == "" {
		rest = rest[1:]
	}
	out := append(append([]string{}, lines[:h+1]...), rest...)
	return strings.Join(out, "\n")
}

// histEntry 一条「这笔提交动过这篇文档」的记录。
// parent 是首父的短哈希，根提交为空；day 是该提交的日期。
type histEntry struct {
	sha    string // 完整哈希，用于取这一版的内容
	short  string // 短哈希，根提交拿短哈希当代码基线
	parent string
	day    string
}

// rev 标记里应写的提交：代码基线（父提交）；根提交没有父，用根提交自己。
func (e histEntry) rev() string {
	if e.parent == "" {
		return e.short
	}
	return shortHash([]byte(e.parent))
}

// loadHistory 一次读完 docs/ 与 README.md 的提交历史：路径 → 从新到旧的记录。
// 逐篇各起一次 git log 在 Windows 上要好几秒，所以这里合并成一次。
func loadHistory(root string) (map[string][]histEntry, error) {
	out, err := exec.Command("git", "-C", root, "log", "--format=%x1e%H%x1f%P%x1f%ad",
		"--date=short", "--name-only", "--", "docs", "README.md").Output()
	if err != nil {
		return nil, fmt.Errorf("读文档历史失败: %w", err)
	}
	idx := make(map[string][]histEntry)
	for _, rec := range strings.Split(string(out), "\x1e") {
		rec = strings.TrimLeft(rec, "\n")
		if rec == "" {
			continue
		}
		lines := strings.Split(rec, "\n")
		head := strings.SplitN(lines[0], "\x1f", 3)
		if len(head) != 3 {
			continue
		}
		sha, day := head[0], strings.TrimSpace(head[2])
		parent := ""
		if ps := strings.Fields(head[1]); len(ps) > 0 {
			parent = ps[0] // 合并提交取首父
		}
		short := shortHash([]byte(sha))
		for _, line := range lines[1:] {
			rel := filepath.ToSlash(strings.TrimSpace(line))
			if rel == "" {
				continue
			}
			idx[rel] = append(idx[rel], histEntry{sha: sha, short: short, parent: parent, day: day})
		}
	}
	return idx, nil
}

// lastContent 该文档**内容**最近一次改动：从新到旧比对「去掉标记后的内容」，
// 只改标记行的提交跳过——否则一次批量补标记的提交会把全仓日期都算成同一天。
func lastContent(cf *catFile, rel string, hist []histEntry) (histEntry, bool, error) {
	for _, e := range hist {
		now, ok, err := cf.get(e.sha + ":" + rel)
		if err != nil {
			return histEntry{}, false, err
		}
		if !ok {
			continue // 该提交里没有这个路径（改名前后），继续往前找
		}
		if e.parent != "" {
			before, has, err := cf.get(e.parent + ":" + rel)
			if err != nil {
				return histEntry{}, false, err
			}
			if has && stripMarker(now) == stripMarker(before) {
				continue // 只改了标记行
			}
		}
		return e, true, nil
	}
	return histEntry{}, false, nil
}

// catFile 一个 `git cat-file --batch` 会话：逐条取「提交:路径」的内容。
// 每篇文档要查好几份历史内容，各起一次 git show 太贵。
type catFile struct {
	cmd *exec.Cmd
	in  io.WriteCloser
	out *bufio.Reader
}

func openCatFile(root string) (*catFile, error) {
	cmd := exec.Command("git", "-C", root, "cat-file", "--batch")
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("启动 git cat-file: %w", err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("启动 git cat-file: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("启动 git cat-file: %w", err)
	}
	return &catFile{cmd: cmd, in: in, out: bufio.NewReader(out)}, nil
}

// get 取 rev:path 的内容；该提交里没有这个路径时 ok = false。
func (c *catFile) get(spec string) (string, bool, error) {
	if _, err := io.WriteString(c.in, spec+"\n"); err != nil {
		return "", false, fmt.Errorf("读 %s 失败: %w", spec, err)
	}
	head, err := c.out.ReadString('\n')
	if err != nil {
		return "", false, fmt.Errorf("读 %s 失败: %w", spec, err)
	}
	head = strings.TrimSuffix(head, "\n")
	if strings.HasSuffix(head, " missing") || strings.HasSuffix(head, " ambiguous") {
		return "", false, nil
	}
	// 应答形如「<oid> blob <字节数>」，内容另起一行。
	fields := strings.Fields(head)
	if len(fields) != 3 {
		return "", false, fmt.Errorf("读 %s 失败：看不懂的应答 %q", spec, head)
	}
	size, err := strconv.Atoi(fields[2])
	if err != nil {
		return "", false, fmt.Errorf("读 %s 失败：应答里的字节数 %q", spec, fields[2])
	}
	buf := make([]byte, size)
	if _, err := io.ReadFull(c.out, buf); err != nil {
		return "", false, fmt.Errorf("读 %s 失败: %w", spec, err)
	}
	if _, err := c.out.ReadByte(); err != nil { // 内容后的换行
		return "", false, fmt.Errorf("读 %s 失败: %w", spec, err)
	}
	return string(buf), true, nil
}

// Close 关闭会话并回收子进程。
func (c *catFile) Close() error {
	_ = c.in.Close()
	return c.cmd.Wait()
}

// targets 收集待维护的文件：docs/ 下全部 markdown（递归）+ 根 README.md。
func targets(root string) ([]string, error) {
	var files []string
	err := filepath.WalkDir(filepath.Join(root, "docs"), func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.EqualFold(filepath.Ext(path), ".md") {
			return nil
		}
		files = append(files, path)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("扫描 docs: %w", err)
	}
	if readme := filepath.Join(root, "README.md"); fileExists(readme) {
		files = append(files, readme)
	}
	sort.Strings(files)
	return files, nil
}

// commitDocs 该提交**内容真的改过**的文档（相对仓库根、斜杠分隔）。
// 只改了标记行的不算：与默认模式同规则，避免一次提交把顺带加标记的页面日期全刷掉。
func commitDocs(root, rev string) ([]string, error) {
	out, err := exec.Command("git", "-C", root, "show", "--name-only", "--pretty=format:", rev).Output()
	if err != nil {
		return nil, fmt.Errorf("读提交 %s 的变更清单失败: %w", rev, err)
	}
	var docs []string
	for _, line := range strings.Split(string(out), "\n") {
		rel := filepath.ToSlash(strings.TrimSpace(line))
		if rel == "" || !isDocPath(rel) {
			continue
		}
		if !fileExists(filepath.Join(root, filepath.FromSlash(rel))) {
			continue // 该提交里被删掉/改名的旧路径
		}
		now, err := revContent(root, rev, rel)
		if err != nil {
			return nil, err
		}
		before, err := revContent(root, rev+"^", rel)
		if err != nil {
			before = "" // 新增文件：一定算改动
		}
		if stripMarker(now) == stripMarker(before) {
			continue
		}
		docs = append(docs, rel)
	}
	sort.Strings(docs)
	return docs, nil
}

// revContent 取某提交里某路径的内容。
func revContent(root, rev, rel string) (string, error) {
	out, err := exec.Command("git", "-C", root, "show", rev+":"+rel).Output()
	if err != nil {
		return "", fmt.Errorf("读 %s:%s 失败: %w", rev, rel, err)
	}
	return string(out), nil
}

// isDocPath 与 targets 同一套规则：docs/ 下的 .md，或根 README.md。
func isDocPath(rel string) bool {
	if !strings.EqualFold(filepath.Ext(rel), ".md") {
		return false
	}
	if rel == "README.md" {
		return true
	}
	return strings.HasPrefix(rel, "docs/")
}

// commitDate 该提交的日期（YYYY-MM-DD）。
func commitDate(root, rev string) (string, error) {
	out, err := exec.Command("git", "-C", root, "log", "-1", "--format=%ad", "--date=short", rev).Output()
	if err != nil {
		return "", fmt.Errorf("读提交 %s 的日期失败: %w", rev, err)
	}
	day := strings.TrimSpace(string(out))
	if day == "" {
		return "", fmt.Errorf("读提交 %s 的日期失败：输出为空", rev)
	}
	return day, nil
}

// shortHash 固定 7 位短哈希。不用 `rev-parse --short`：它的位数随仓库增长自动变
// （7 → 8），标记会跟着来回翻转，每次全树刷一遍。
func shortHash(out []byte) string {
	sha := strings.TrimSpace(string(out))
	if len(sha) > 7 {
		sha = sha[:7]
	}
	return sha
}

// parentRev 该提交的父提交短哈希（根提交无父 → 用根提交自己）。
func parentRev(root, rev string) (string, error) {
	out, err := exec.Command("git", "-C", root, "rev-parse", rev+"^").Output()
	if err == nil {
		if sha := shortHash(out); sha != "" {
			return sha, nil
		}
	}
	// 根提交（没有父）或 rev 本身无效时回落到 rev。
	out, err = exec.Command("git", "-C", root, "rev-parse", rev).Output()
	if err != nil {
		return "", fmt.Errorf("解析提交 %s 失败: %w", rev, err)
	}
	sha := shortHash(out)
	if sha == "" {
		return "", fmt.Errorf("解析提交 %s 失败：输出为空", rev)
	}
	return sha, nil
}

// repoRoot 从当前目录向上找 go.mod。
func repoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if fileExists(filepath.Join(dir, "go.mod")) {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("找不到仓库根（向上未遇到 go.mod）")
		}
		dir = parent
	}
}

// gitRev 取 HEAD 的固定 7 位短哈希。
func gitRev(root string) (string, error) {
	out, err := exec.Command("git", "-C", root, "rev-parse", "HEAD").Output()
	if err != nil {
		return "", fmt.Errorf("读 HEAD 失败（仓库还没提交？）: %w", err)
	}
	rev := shortHash(out)
	if rev == "" {
		return "", fmt.Errorf("读 HEAD 失败：输出为空")
	}
	return rev, nil
}

func relOf(root, path string) string {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return filepath.ToSlash(path)
	}
	return filepath.ToSlash(rel)
}

func fileExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}

func fail(w io.Writer, err error) int {
	fmt.Fprintf(w, "docsync: %v\n", err)
	return 1
}
