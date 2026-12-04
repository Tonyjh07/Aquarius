package app

import (
	"context"
	"fmt"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// diagramRepairLimit 连续自动重写的上限（MERMAID-2）。
//
// 为什么要有上限：回写的内容是「你这段图解析不了」，模型的回应很可能还是同一张图。
// 没有闸门时「写错 → 回写 → 再写错」能一直转下去，转的不是用户的 token 就是等待时间。
// 两次足够覆盖「第一次漏了括号、第二次改对」这种正常节奏；两次都不成，问题不在措辞上，
// 继续追问只会把同一段代码来回改。
const diagramRepairLimit = 2

// repairDiagrams 扫本轮新提交的 assistant 文本，把解析不了的 mermaid 块写成一条注入。
// 返回是否真的注入了（调用方据此敲一次空闲唤醒，让下一轮真的跑起来）。
//
// 只看**本轮新增**的 assistant 节点：用户自己手写的图不该被宿主改写，历史里那些旧图
// 也不该每轮重扫一遍。
func (s *Session) repairDiagrams(ctx context.Context, before int) bool {
	if s.diagLint == nil || s.diagRepairOff {
		return false
	}
	path := s.cur.Path()
	if before < 0 || before > len(path) {
		before = 0
	}
	bad := s.badDiagrams(path[before:])
	if len(bad) == 0 {
		// 图恢复正常（或这轮压根没画图）：连续计数归零，下一张错图重新有两次机会。
		s.diagAttempts = 0
		return false
	}
	if s.diagAttempts >= diagramRepairLimit {
		return false
	}
	s.diagAttempts++
	trigger := true
	err := s.Inject(ctx, port.Injection{
		Source:  "diagram",
		Trust:   port.TrustHost, // 解析结果与行号是宿主事实（D170），不是外部内容
		Trigger: &trigger,
		Parts:   []conversation.Part{{Kind: conversation.PartText, Text: diagramRepairText(bad)}},
	})
	if err != nil {
		// 注入失败不该让这一轮失败：图仍然是坏的，但用户看到的回答本身没错。
		s.logf(port.LogWarn, "log.session.diagram_repair", "log.act.skip", "err", err)
		return false
	}
	return true
}

// badDiagram 一处解析不了的图块（位置信息是给模型看的）。
type badDiagram struct {
	index int    // 本轮回答里的第几个 mermaid 块（1 起）
	line  int    // 围栏起始行（1 起，按整条消息文本计）
	kind  string // 首关键字（flowchart / sequenceDiagram …）；空 = 读不出
	code  string // 围栏内部源码
	err   error  // 解析器给的原因
}

// badDiagrams 遍历节点里的文本分片，挑出解析失败的 mermaid 围栏。
func (s *Session) badDiagrams(nodes []conversation.Message) []badDiagram {
	var out []badDiagram
	for _, m := range nodes {
		if m.Role != conversation.RoleAssistant {
			continue
		}
		var text strings.Builder
		for _, p := range m.Content {
			if p.Kind == conversation.PartText {
				text.WriteString(p.Text)
			}
		}
		for _, f := range mermaidFences(text.String()) {
			if err := s.diagLint.Lint(f.src); err != nil {
				out = append(out, badDiagram{index: f.index, line: f.open, kind: f.kind, code: f.src, err: err})
			}
		}
	}
	return out
}

// diagramRepairText 回写正文：够模型定位、够它知道该改成什么，不解释渲染原理。
func diagramRepairText(bad []badDiagram) string {
	var b strings.Builder
	b.WriteString("Diagram parse failure in your last reply")
	if len(bad) > 1 {
		fmt.Fprintf(&b, " (%d blocks)", len(bad))
	}
	b.WriteString(":\n")
	for _, d := range bad {
		fmt.Fprintf(&b, "- block %d, starts at line %d", d.index, d.line)
		if d.kind != "" {
			fmt.Fprintf(&b, " (%s)", d.kind)
		}
		fmt.Fprintf(&b, ": %v\n", d.err)
	}
	b.WriteString("Rewrite only those fenced blocks so they parse: use flowchart, sequenceDiagram, " +
		"classDiagram, erDiagram or stateDiagram-v2; if the relationship is easier to describe " +
		"in words, drop the fence instead.")
	return b.String()
}

// diagramFence 一段 mermaid 围栏（围栏本身不含在 src 里）。
type diagramFence struct {
	index int    // 同一条消息里第几个 mermaid 块（1 起）
	open  int    // 起始行号（1 起）
	kind  string // 源码首行的首词
	src   string
}

// mermaidFences 从 Markdown 文本里挑出标了 mermaid 的围栏代码块。
//
// 自己写而不是引 Markdown 库：需要的规则只有「≤3 空格缩进、``` 或 ~~~ 至少三个、
// 信息串首词是 mermaid、要找到同字符同长度的闭合行」这几条，引一个解析器只为了这四条
// 不划算。认不准的形态（未闭合、缩进过深）一律当作「不是我们的块」，交给渲染层：
// 那边有完整的解析器，本来就会把它们当普通代码卡处理。
func mermaidFences(text string) []diagramFence {
	lines := strings.Split(text, "\n")
	var out []diagramFence
	idx := 0
	for i := 0; i < len(lines); i++ {
		body := strings.TrimLeft(lines[i], " ")
		if len(lines[i])-len(body) > 3 {
			continue
		}
		ch, n := fenceRun(body)
		if n < 3 {
			continue
		}
		info := strings.TrimSpace(body[n:])
		if info == "" { // 空信息串是闭合行，不是开围栏
			continue
		}
		end := -1
		for j := i + 1; j < len(lines); j++ {
			t := strings.TrimLeft(lines[j], " ")
			if len(lines[j])-len(t) > 3 {
				continue
			}
			if c, k := fenceRun(t); c == ch && k >= n && strings.TrimSpace(t[k:]) == "" {
				end = j
				break
			}
		}
		if end < 0 {
			break // 未闭合：整段后面都不再是围栏
		}
		if isMermaidInfo(info) {
			idx++
			src := strings.Join(lines[i+1:end], "\n")
			out = append(out, diagramFence{index: idx, open: i + 1, kind: firstWord(src), src: src})
		}
		i = end
	}
	return out
}

// fenceRun 数开头连续的同一种围栏字符，返回字符与长度。
func fenceRun(s string) (byte, int) {
	if s == "" {
		return 0, 0
	}
	c := s[0]
	if c != '`' && c != '~' {
		return 0, 0
	}
	n := 0
	for n < len(s) && s[n] == c {
		n++
	}
	return c, n
}

// firstWord 取首行的首个词（跳过空行与缩进）。
func firstWord(s string) string {
	for _, line := range strings.Split(s, "\n") {
		f := strings.Fields(line)
		if len(f) > 0 {
			return f[0]
		}
	}
	return ""
}

// isMermaidInfo 围栏信息串是否标了 mermaid（首词，`mmd` 是常用简写）。与界面侧的
// mdMermaidLang 同一口径：两边对「哪些围栏算一张图」的判定必须一致，否则图块按钮传的
// 序号与 /redraw 的序号会错开（一条消息里混有不支持的图类型时尤其明显）。
func isMermaidInfo(info string) bool {
	switch strings.ToLower(firstWord(info)) {
	case "mermaid", "mmd":
		return true
	}
	return false
}
