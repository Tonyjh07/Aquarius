package app

// session_cmd_search.go `/search`：跨会话搜索（D322）。扫描本体与 GUI 只读端口
// （port.SessionSearcher，P4-4）共用一份，命令面只在结果格式上不同。
//
// 逐树扫、不建索引（决策否决全文索引：当前量级逐树扫即可）：标题与节点正文（text/doc
// 分片）作命中来源，思考分片不搜、工具分片不作命中来源——与 nodeSummary 的正文规则同一
// 套口径。命中行给会话 ID + 节点 ID，跳转走 `/switch <会话ID>`；上限 100 行防刷屏，单个
// 会话载入失败只计数继续。GUI 左栏的过滤框是另一件事（对已发布快照的客户端过滤），不走这里。

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// searchHitLimit 命中行上限（D322）：搜全库不能把回执写成另一堵墙，超出截断并记数。
const searchHitLimit = 100

// searchSnippetRunes 结果片段的长度上限（rune）：左栏一行放不下更多，再长也只是省略号。
const searchSnippetRunes = 60

// searchFlags /search 认识的 flag：--tag <名>（可重复，与 /list --tag 同一交集口径）、
// --regex（把查询当正则）。选项写在查询前后任意位置（flagsAnywhere）。
var searchFlags = []flagDecl{
	{name: "--tag", value: true},
	{name: "--regex"},
}

// searchMatcher 按旗标组出匹配函数：缺省子串、不分大小写；--regex 编成正则（不分大小写），
// 非法正则报用法错、不搜。
func searchMatcher(flags []cmdFlag, query string) (func(string) bool, error) {
	for _, f := range flags {
		if f.name == "--regex" {
			re, err := regexp.Compile("(?i)" + query)
			if err != nil {
				return nil, errors.New(i18n.T("usage.search"))
			}
			return re.MatchString, nil
		}
	}
	q := strings.ToLower(query)
	return func(s string) bool { return strings.Contains(strings.ToLower(s), q) }, nil
}

// searchNodeText 节点参与匹配的文本：正文（text/doc）分片拼起来；思考不搜、工具分片不搜
// （D322 否决项：工具输出是运行痕迹，正文命中已够定位）。
func searchNodeText(m conversation.Message) string {
	var parts []string
	for _, p := range m.Content {
		if p.Kind == conversation.PartText || p.Kind == conversation.PartDoc {
			if s := strings.TrimSpace(p.Text); s != "" {
				parts = append(parts, s)
			}
		}
	}
	return strings.Join(parts, "\n")
}

// searchSnippet 截取命中处的一段上下文：命中词之前留一小截、整体不超过
// searchSnippetRunes 个字符，两端被裁处补「…」。找不到关键词时退回开头一段——
// 结果行总要有一行可读的字。
func searchSnippet(text, q string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	start := 0
	if q != "" {
		if i := strings.Index(strings.ToLower(text), strings.ToLower(q)); i >= 0 {
			start = utf8.RuneCountInString(text[:i])
			if start > 12 {
				start -= 12 // 命中词前面留几个字，读得起因
			} else {
				start = 0
			}
		}
	}
	r := []rune(text)
	if start >= len(r) {
		start = 0
	}
	end := start + searchSnippetRunes
	if end > len(r) {
		end = len(r)
	}
	out := string(r[start:end])
	if start > 0 {
		out = "…" + out
	}
	if end < len(r) {
		out += "…"
	}
	return out
}

// searchScanHit 扫描命中（命令面与只读端口共用）：标题命中时 msg 为零值、title=true。
type searchScanHit struct {
	conv  port.ConversationSummary
	msg   conversation.Message
	title bool
	text  string // 命中来源文本（标题或节点正文），片段由调用方按需截取
}

// searchScan 逐会话扫描——`/search` 与 `port.SessionSearcher` 的唯一实现处：
//   - sums 已按 --tag 之类预筛过（端口不限标签）；
//   - load 由调用方给：命令面对当前会话读活树，端口一律读盘（它在别的 goroutine 里跑，
//     碰 s.cur 会与切换会话竞态）；
//   - match 是命中判定（子串或正则），limit 是命中上限；
//   - emit 每命中一条调一次，返回 false 表示到此为止。
//
// 单个会话载入失败只计数继续（D322④）。返回失败数与截断标记（more>0 即「还有」）。
func (s *Session) searchScan(ctx context.Context, sums []port.ConversationSummary,
	load func(context.Context, conversation.ID) (*conversation.Conversation, error),
	match func(string) bool, limit int, emit func(searchScanHit) bool) (failed, more int) {
	hits := 0
	for _, sm := range sums {
		if ctx.Err() != nil {
			break
		}
		c, err := load(ctx, sm.ID)
		if err != nil {
			failed++ // 单个会话坏了不中断：坏了多少行要说，剩下的照搜
			continue
		}
		take := func(h searchScanHit) bool {
			if hits >= limit {
				more++
				return false
			}
			if !emit(h) {
				return false
			}
			hits++
			return true
		}
		if match(sm.Title) {
			if !take(searchScanHit{conv: sm, title: true, text: sm.Title}) {
				return failed, more
			}
		}
		for _, m := range c.Messages() {
			if m.Role == conversation.RoleRoot {
				continue
			}
			text := searchNodeText(m)
			if !match(text) {
				continue
			}
			if !take(searchScanHit{conv: sm, msg: m, text: text}) {
				return failed, more
			}
		}
	}
	return failed, more
}

// execSearch 实现 /search：逐会话扫标题与正文，命中行 = 会话 ID · 标题 · 节点 ID · 预览。
func (s *Session) execSearch(ctx context.Context, cmd port.Command) (string, error) {
	flags, rest, err := scanFlags(cmd.Args, flagScan{pos: flagsAnywhere}, searchFlags)
	if err != nil || len(rest) == 0 {
		return "", errors.New(i18n.T("usage.search"))
	}
	match, err := searchMatcher(flags, strings.Join(rest, " "))
	if err != nil {
		return "", err
	}
	sums, err := s.store.List(ctx)
	if err != nil {
		return "", wrapSession("err.list_conversations", err)
	}
	// --tag 的取值单独收（tagFilter 收全部 flag 的值，会把不带值的 --regex 收成空串）。
	var want []string
	for _, f := range flags {
		if f.name == "--tag" {
			want = append(want, f.value)
		}
	}
	if len(want) > 0 {
		filtered := sums[:0]
		for _, sm := range sums {
			if hasAllTags(sm.Tags, want) {
				filtered = append(filtered, sm)
			}
		}
		sums = filtered
	}
	// 当前会话读活树、其余读盘（生产里活树就是权威）。
	load := func(ctx context.Context, id conversation.ID) (*conversation.Conversation, error) {
		if s.cur != nil && s.cur.ID == id {
			return s.cur, nil
		}
		return s.store.Load(ctx, id)
	}
	var (
		b    strings.Builder
		hits int
	)
	failed, more := s.searchScan(ctx, sums, load, match, searchHitLimit, func(h searchScanHit) bool {
		if h.title {
			fmt.Fprintf(&b, "%s  %s\n", h.conv.ID, h.conv.Title)
		} else {
			fmt.Fprintf(&b, "%s  %s  %s [%s] %s\n",
				h.conv.ID, h.conv.Title, h.msg.ID, h.msg.Role, nodeSummary(h.msg))
		}
		hits++
		return true
	})
	if hits == 0 && failed == 0 {
		return i18n.T("tree.search.no_match"), nil
	}
	if more > 0 {
		fmt.Fprintf(&b, "%s\n", i18n.Tf("tree.search.truncated", "n", more))
	}
	if failed > 0 {
		fmt.Fprintf(&b, "%s\n", i18n.Tf("tree.search.failed", "n", failed))
	}
	return strings.TrimRight(b.String(), "\n"), nil
}
