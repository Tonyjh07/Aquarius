// Command modelsurface 生成并校验模型面文案披露文档。
//
// 进入模型上下文的内置英文文案登记在 internal/common/modeltext；它给出稳定 key 与原文，
// 中文参考译文与可选说明（何时写入、为何写入）维护在
// docs/model-surface/annotations.zh.yaml。本命令把两者与内置工具声明合成
// docs/model-surface/texts.md，并在 -check 下拦住漂移：
//
//   - 固定文案缺中文译文、原文指纹不符、占位符不一致、旁表里多出目录没有的键；
//   - 工具描述缺译文或原文指纹不符；
//   - 生成的 texts.md 与磁盘上那份不一致。
//
// `-ack <key>` 只把该键的原文指纹刷新为当前值的 SHA-256（其余条目不动），
// 用于承认一段改过的英文；改完原文后同步更新译文再执行。
//
// 工具声明仍留在各自包（toolbuiltin 的 Spec() 与 app 的 context_compact），
// 这里构造代表性依赖把它们全部列出来，原文始终从真实注册结果读取。
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Tonyjh07/Aquarius/internal/adapter/toolbuiltin"
	"github.com/Tonyjh07/Aquarius/internal/app"
	"github.com/Tonyjh07/Aquarius/internal/common/modeltext"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

const (
	annRel = "docs/model-surface/annotations.zh.yaml"
	outRel = "docs/model-surface/texts.md"
)

// annotation 旁表里一条模型面文案的注解。
type annotation struct {
	Source string `yaml:"source"`
	ZH     string `yaml:"zh"`
	When   string `yaml:"when,omitempty"`
	Why    string `yaml:"why,omitempty"`
}

type annotationFile struct {
	Entries map[string]annotation `yaml:"entries"`
}

// toolDoc 一条内置工具的披露信息（只取进入模型声明的字段）。
type toolDoc struct {
	Name   string
	Risk   string
	Desc   string
	Schema string
}

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("modelsurface", flag.ContinueOnError)
	fs.SetOutput(stderr)
	check := fs.Bool("check", false, "校验旁表与生成文档（门禁）")
	ack := fs.String("ack", "", "只刷新该 key 的原文指纹")
	rootFlag := fs.String("root", "", "仓库根目录（默认向上找 go.mod）")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	root := *rootFlag
	if root == "" {
		var err error
		if root, err = repoRoot(); err != nil {
			return fail(stderr, err)
		}
	}
	entries := modeltext.Catalog()
	tools := collectTools()
	annPath := filepath.Join(root, annRel)

	if *ack != "" {
		return runAck(annPath, entries, tools, *ack, stdout, stderr)
	}
	anns, err := loadAnnotations(annPath)
	if err != nil {
		fmt.Fprintf(stderr, "读取 %s 失败：%v\n", annRel, err)
		return 1
	}
	errs := validate(entries, tools, anns)
	if len(errs) > 0 {
		fmt.Fprintln(stderr, "模型面文案校验失败：")
		for _, e := range errs {
			fmt.Fprintf(stderr, "  - %s\n", e)
		}
		return 1
	}
	content := render(entries, tools, anns)
	outPath := filepath.Join(root, outRel)
	old, _ := os.ReadFile(outPath)
	want := withExistingMarker(content, string(old))
	if *check {
		bad := false
		if stripMarker(string(old)) != stripMarker(want) {
			fmt.Fprintf(stderr, "%s 与生成结果不一致，运行 go run ./cmd/modelsurface 更新\n", outRel)
			bad = true
		}
		if bad {
			return 1
		}
		fmt.Fprintf(stdout, "模型面文案校验通过：%d 条固定文案、%d 个工具声明\n", len(entries), len(tools))
		return 0
	}
	if string(old) == want {
		fmt.Fprintf(stdout, "%s 已是最新\n", outRel)
		return 0
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		fmt.Fprintf(stderr, "创建目录失败：%v\n", err)
		return 1
	}
	if err := os.WriteFile(outPath, []byte(want), 0o644); err != nil {
		fmt.Fprintf(stderr, "写出 %s 失败：%v\n", outRel, err)
		return 1
	}
	fmt.Fprintf(stdout, "已更新 %s\n", outRel)
	return 0
}

func fail(w io.Writer, err error) int {
	fmt.Fprintln(w, err)
	return 1
}

func repoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("找不到仓库根（go.mod）")
		}
		dir = parent
	}
}

// collectTools 从真实注册入口取全部内置工具声明。
//
// 装配条件（桌面、宿主事实、转交）用最小桩全部打开，使按配置才注册的
// 工具也进入披露；其中 delegate 的 Available agents 段由运行期配置决定，
// 这里以一个占位代理让该段形状可见。
func collectTools() []toolDoc {
	deps := toolbuiltin.Deps{
		Computer:      docComputer{},
		Host:          toolbuiltin.HostFacts{DataDir: "/data"},
		Delegates:     docDelegate{},
		Skills:        docSkills{},
		SignalHistory: docSignal{},
		DelegateAgents: []port.DelegateInfo{
			{Name: "example-agent", Title: "Example ACP agent"},
		},
	}
	seen := make(map[string]bool)
	var out []toolDoc
	add := func(s toolSpecLike) {
		if seen[s.Name] {
			return
		}
		seen[s.Name] = true
		out = append(out, toolDoc{Name: s.Name, Risk: s.Risk, Desc: s.Description, Schema: string(s.Schema)})
	}
	for _, t := range toolbuiltin.New(deps) {
		s := t.Spec()
		add(toolSpecLike{Name: s.Name, Risk: s.Risk.String(), Description: s.Description, Schema: s.Schema})
	}
	cs := app.CompactTool(nil).Spec()
	add(toolSpecLike{Name: cs.Name, Risk: cs.Risk.String(), Description: cs.Description, Schema: cs.Schema})
	return out
}

// docSignal 信号流水查询面的占位（BUS）：仅为了让 signal_history 的声明进入披露清单。
type docSignal struct{}

func (docSignal) History(context.Context, port.SignalQuery) ([]port.SignalRecord, error) {
	return nil, nil
}

func (docSignal) DeadLetters(context.Context, int) ([]port.SignalDeadLetter, error) {
	return nil, nil
}

// toolSpecLike 把 tool.Spec 压成披露所需字段，避免本文件依赖 domain/tool 的类型名。
type toolSpecLike struct {
	Name        string
	Risk        string
	Description string
	Schema      []byte
}

func loadAnnotations(path string) (map[string]annotation, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	var f annotationFile
	if err := dec.Decode(&f); err != nil {
		return nil, err
	}
	if f.Entries == nil {
		return nil, fmt.Errorf("缺少 entries 段")
	}
	return f.Entries, nil
}

func sourceHash(text string) string {
	h := sha256.Sum256([]byte(text))
	return "sha256:" + hex.EncodeToString(h[:])
}

func toolKey(name string) string { return "tool_spec." + name + ".description" }

func validate(entries []modeltext.Entry, tools []toolDoc, anns map[string]annotation) []string {
	var errs []string
	known := make(map[string]bool)
	for _, e := range entries {
		if known[e.Key] {
			errs = append(errs, fmt.Sprintf("catalog 键重复：%s", e.Key))
			continue
		}
		known[e.Key] = true
		a, ok := anns[e.Key]
		if !ok {
			errs = append(errs, fmt.Sprintf("%s：旁表缺这条，补上 zh 后运行 go run ./cmd/modelsurface -ack %s", e.Key, e.Key))
			continue
		}
		if strings.TrimSpace(a.ZH) == "" {
			errs = append(errs, fmt.Sprintf("%s：zh 为空", e.Key))
		}
		want := sourceHash(e.Text)
		if a.Source != want {
			errs = append(errs, fmt.Sprintf("%s：原文指纹不符（旁表 %q，当前 %q）；先更新 zh，再运行 go run ./cmd/modelsurface -ack %s", e.Key, a.Source, want, e.Key))
		}
		if e.Format {
			gotPH := placeholders(a.ZH)
			wantPH := placeholders(e.Text)
			if strings.Join(gotPH, ",") != strings.Join(wantPH, ",") {
				errs = append(errs, fmt.Sprintf("%s：zh 占位符与原文不一致（原文 [%s]，译文 [%s]）", e.Key, strings.Join(wantPH, ", "), strings.Join(gotPH, ", ")))
			}
		}
		for _, ln := range hardWrapLines(e.Text) {
			errs = append(errs, fmt.Sprintf("%s：第 %d 行句中断行（上一行未以句末标点、冒号、分号或右括号收尾，下一行以小写字母开头；把整句并成一行）", e.Key, ln))
		}
	}
	for _, t := range tools {
		k := toolKey(t.Name)
		known[k] = true
		a, ok := anns[k]
		if !ok {
			errs = append(errs, fmt.Sprintf("%s：旁表缺这条，补上 zh 后运行 go run ./cmd/modelsurface -ack %s", k, k))
			continue
		}
		if strings.TrimSpace(a.ZH) == "" {
			errs = append(errs, fmt.Sprintf("%s：zh 为空", k))
		}
		if a.Source != sourceHash(t.Desc) {
			errs = append(errs, fmt.Sprintf("%s：原文指纹不符；先更新 zh，再运行 go run ./cmd/modelsurface -ack %s", k, k))
		}
		for _, ln := range hardWrapLines(t.Desc) {
			errs = append(errs, fmt.Sprintf("%s：第 %d 行句中断行（上一行未以句末标点、冒号、分号或右括号收尾，下一行以小写字母开头；把整句并成一行）", k, ln))
		}
	}
	orphans := make([]string, 0)
	for k := range anns {
		if !known[k] {
			orphans = append(orphans, k)
		}
	}
	sort.Strings(orphans)
	for _, k := range orphans {
		errs = append(errs, fmt.Sprintf("%s：旁表里的键不在 catalog 或工具清单里", k))
	}
	return errs
}

// hardWrapLines 找出模型面文本里的句中断行：上一行不以句末标点、冒号、分号或右括号收尾，
// 下一行又从小写字母开头。源码里为了行宽把英文句子用换行拆开会把半句喂给模型，
// 这种折行由本检查拦住；列表项、小节与结果字段的换行不在此列。
func hardWrapLines(text string) []int {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	var bad []int
	for i := 0; i+1 < len(lines); i++ {
		cur := strings.TrimRight(lines[i], " \t\r")
		next := strings.TrimLeft(lines[i+1], " \t")
		if cur == "" || next == "" {
			continue
		}
		// 句末引号不改变上一行已经收句的事实。
		cur = strings.TrimRight(cur, "\"'”’")
		curRunes := []rune(cur)
		nextRunes := []rune(next)
		if len(curRunes) == 0 || len(nextRunes) == 0 {
			continue
		}
		last := curRunes[len(curRunes)-1]
		if strings.ContainsRune(".!?:;)]}", last) {
			continue
		}
		first := nextRunes[0]
		if first >= 'a' && first <= 'z' {
			bad = append(bad, i+1)
		}
	}
	return bad
}

// placeholders 抽取一条格式串里的占位符，按「实参序号:格式」，排序后便于比较。
// 显式序号（%[2]s）与隐式序号都折算到实参槽位，中文译文可以调整语序。
func placeholders(s string) []string {
	var out []string
	next := 1
	for i := 0; i < len(s); {
		if s[i] != '%' {
			i++
			continue
		}
		if i+1 < len(s) && s[i+1] == '%' {
			i += 2
			continue
		}
		j := i + 1
		arg := -1
		if j < len(s) && s[j] == '[' {
			if k := strings.IndexByte(s[j:], ']'); k > 0 {
				if n, err := atoi(s[j+1 : j+k]); err == nil {
					arg = n
				}
				j += k + 1
			}
		}
		specStart := j
		for j < len(s) && strings.ContainsRune("+-# 0", rune(s[j])) {
			j++
		}
		for j < len(s) && s[j] >= '0' && s[j] <= '9' {
			j++
		}
		if j < len(s) && s[j] == '.' {
			j++
			for j < len(s) && s[j] >= '0' && s[j] <= '9' {
				j++
			}
		}
		if j < len(s) && s[j] == '[' {
			if k := strings.IndexByte(s[j:], ']'); k > 0 {
				if n, err := atoi(s[j+1 : j+k]); err == nil {
					arg = n
				}
				j += k + 1
			}
		}
		if j >= len(s) {
			break
		}
		verb := s[j]
		if verb >= 'a' && verb <= 'z' || verb >= 'A' && verb <= 'Z' {
			if arg < 0 {
				arg = next
			}
			next = arg + 1
			out = append(out, fmt.Sprintf("%d:%s%c", arg, s[specStart:j], verb))
			j++
		} else {
			j++
		}
		i = j
	}
	sort.Strings(out)
	return out
}

func atoi(s string) (int, error) {
	n := 0
	if s == "" {
		return 0, fmt.Errorf("空")
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, fmt.Errorf("非数字")
		}
		n = n*10 + int(c-'0')
	}
	return n, nil
}

var markerRe = regexp.MustCompile(`(?m)^<!-- docs-sync: [^\n]*-->$`)

func stripMarker(s string) string {
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		if markerRe.MatchString(l) {
			continue
		}
		out = append(out, l)
	}
	return strings.Join(out, "\n")
}

// withExistingMarker 生成内容不含文档标记；写出时沿用磁盘上原有的标记行（docsync 维护）。
func withExistingMarker(content, old string) string {
	m := markerRe.FindString(old)
	if m == "" {
		return content
	}
	lines := strings.Split(content, "\n")
	if len(lines) == 0 || !strings.HasPrefix(lines[0], "# ") {
		return content
	}
	out := make([]string, 0, len(lines)+1)
	out = append(out, lines[0], m)
	out = append(out, lines[1:]...)
	return strings.Join(out, "\n")
}

func runAck(path string, entries []modeltext.Entry, tools []toolDoc, key string, stdout, stderr io.Writer) int {
	var text string
	found := false
	for _, e := range entries {
		if e.Key == key {
			text = e.Text
			found = true
			break
		}
	}
	if !found {
		for _, t := range tools {
			if toolKey(t.Name) == key {
				text = t.Desc
				found = true
				break
			}
		}
	}
	if !found {
		fmt.Fprintf(stderr, "未知的模型面文案键：%q\n", key)
		return 1
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintf(stderr, "读取 %s 失败：%v\n", annRel, err)
		return 1
	}
	hash := sourceHash(text)
	next, ok := ackLine(string(raw), key, hash)
	if !ok {
		fmt.Fprintf(stderr, "%s 里找不到键 %s 的条目\n", annRel, key)
		return 1
	}
	if err := os.WriteFile(path, []byte(next), 0o644); err != nil {
		fmt.Fprintf(stderr, "写回 %s 失败：%v\n", annRel, err)
		return 1
	}
	fmt.Fprintf(stdout, "ack %s -> %s\n", key, hash)
	return 0
}

// ackLine 按行改一条的 source 字段：只动目标键块内的那一行，保留其余注释与排版。
func ackLine(src, key, hash string) (string, bool) {
	lines := strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n")
	header := "  " + key + ":"
	start := -1
	for i, l := range lines {
		if l == header {
			start = i
			break
		}
	}
	if start < 0 {
		return src, false
	}
	for i := start + 1; i < len(lines); i++ {
		l := lines[i]
		if l != "" && !strings.HasPrefix(l, "   ") && !strings.HasPrefix(l, "#") {
			break
		}
		if strings.HasPrefix(l, "    source:") {
			lines[i] = "    source: \"" + hash + "\""
			return strings.Join(lines, "\n"), true
		}
	}
	// 没有 source 行：插在键行之后。
	out := append([]string{}, lines[:start+1]...)
	out = append(out, "    source: \""+hash+"\"")
	out = append(out, lines[start+1:]...)
	return strings.Join(out, "\n"), true
}
