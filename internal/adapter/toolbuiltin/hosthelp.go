package toolbuiltin

import (
	"context"
	"fmt"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// HostFacts 宿主说明工具的事实来源（HOST-2）：装配根把给 `@host` 的同一份事实传进来，
// 说明页因此不会与常驻块各说一套。DataDir 为空 = 本构建没有可说的（工具不注册）。
type HostFacts struct {
	Surface  string              // 界面形态的一句话（@host.surface）
	Render   []string            // 本构建实际能渲染什么（@host.render）
	DataDir  string              // 数据目录绝对路径（@host.storage）
	Sandbox  string              // 特权沙盒目录（相对路径被拒时的可行动替代）
	Commands port.CommandCatalog // 命令清单（与 /help 同源）
}

// hostPageLimit 单页上限（4 KiB）。超了就按行截断并提示换页：一页塞进上下文之前，
// 先保证不会因为某页变长而悄悄吃掉预算。
const hostPageLimit = 4096

// hostTopics 五个主题页（索引与错误提示共用一份，不另抄）。
var hostTopics = []struct{ name, desc string }{
	{"commands", "slash commands the user can type, with arguments"},
	{"render", "what Markdown, math and diagram fences become in this build"},
	{"storage", "where sessions, config, attachments and skills live"},
	{"export", "exchange formats and what each one drops"},
	{"limits", "what this build deliberately cannot do"},
}

// hostHelp 宿主说明（HOST-2）：把「这条构建是什么」讲清楚，而不是让模型猜或承诺做不到的事。
//
// 与 `@host` 的分工：常驻块只有几行事实（每轮都付成本），细节按需在这里展开。所以本工具
// 不重复常驻块的措辞，只补足它放不下的部分——命令清单、目录树、格式损失、能力边界。
// 内容全是英文（进模型上下文，D36）；命令与格式的描述取界面语言的同一份文案，不为模型
// 另译一份（那会立刻变成第二权威，改了 /help 忘了这里）。
type hostHelp struct{ d HostFacts }

func (t *hostHelp) Spec() tool.Spec {
	return tool.Spec{
		Name: "host_help",
		Description: "Facts about the app hosting you: which slash commands exist, what Markdown/math/diagram " +
			"fences are rendered into, where the data directory keeps sessions and attachments, what each " +
			"exchange format drops, and what this build cannot do. Call with no arguments for the index, " +
			"then with one of the topics it lists. Read this before promising a capability the user asked for.",
		Schema: jsonSchema(`{
			"type": "object",
			"properties": {
				"topic": {
					"type": "string",
					"enum": ["commands", "render", "storage", "export", "limits"],
					"description": "which page to read; omit for the index"
				}
			}
		}`),
		Risk: tool.Safe,
	}
}

func (t *hostHelp) Execute(ctx context.Context, call tool.Call) (tool.Result, error) {
	if err := ctx.Err(); err != nil {
		return tool.Result{}, err
	}
	var a struct {
		Topic string `json:"topic"`
	}
	if err := decodeArgs(call, &a); err != nil {
		return tool.Result{}, err
	}
	switch topic := strings.ToLower(strings.TrimSpace(a.Topic)); topic {
	case "":
		return okResult(t.index()), nil
	case "commands":
		return okResult(hostClip(t.commandsPage())), nil
	case "render":
		return okResult(hostClip(t.renderPage())), nil
	case "storage":
		return okResult(hostClip(t.storagePage())), nil
	case "export":
		return okResult(hostClip(t.exportPage())), nil
	case "limits":
		return okResult(hostClip(t.limitsPage())), nil
	default:
		return tool.Result{}, fmt.Errorf("unknown topic %q; available topics: %s",
			topic, hostTopicNames())
	}
}

// index 无参给索引：一页一句，别把五页全塞进来（那等于没有分页）。
func (t *hostHelp) index() string {
	lines := []string{"Pages of facts about this build. Call host_help again with a topic.", ""}
	for _, tp := range hostTopics {
		lines = append(lines, fmt.Sprintf("  %-9s %s", tp.name, tp.desc))
	}
	lines = append(lines, "")
	if d := strings.TrimSpace(t.d.DataDir); d != "" {
		lines = append(lines, fmt.Sprintf("Data directory: %s", d))
	}
	return strings.Join(lines, "\n") + "\n"
}

func hostTopicNames() string {
	names := make([]string, len(hostTopics))
	for i, tp := range hostTopics {
		names[i] = tp.name
	}
	return strings.Join(names, ", ")
}

// commandsPage 命令清单：直接渲染 port.CommandInfo（与 /help 同一张表）。
//
// 为什么值得一页：模型常被要求「告诉用户怎么做某件事」，而做法往往就是一条斜杠命令。
// 凭印象编一个 /memory 出来，用户照着打只会得到「未知命令」。
//
// **不搬 Desc**：那是按界面语言渲染的文案，搬进来就把中文塞进模型上下文（违 D36），
// 另译一份又成了第二权威。名字与参数用例是纯语法，本来就是英文，够模型拼出正确的命令；
// 一句话描述让它读 /help 或回执。
func (t *hostHelp) commandsPage() string {
	var cis []port.CommandInfo
	if t.d.Commands != nil {
		cis = t.d.Commands.Commands()
	}
	lines := []string{
		"Slash commands in this build (the same table /help prints), with their arguments.",
		"The model cannot run them: the user types one at the start of a message.",
		"One-line descriptions are shown by /help in the interface language, not repeated here.",
		"",
	}
	if len(cis) == 0 {
		return strings.Join(append(lines, "(no commands)"), "\n") + "\n"
	}
	labels := make([]string, len(cis))
	for i, ci := range cis {
		labels[i] = hostCommandLabel(ci)
	}
	for _, l := range labels {
		if l == "" {
			continue
		}
		lines = append(lines, "  "+l)
	}
	return strings.Join(lines, "\n") + "\n"
}

// hostCommandLabel `/主名 (别名) 参数用例`；`host:` 全名（D358 的内部身份）不列——
// 那是补全浮层的地址，不是给人读的名字。
func hostCommandLabel(ci port.CommandInfo) string {
	main, aliases := "", []string(nil)
	for _, n := range ci.Names {
		if strings.HasPrefix(n, "host:") {
			continue
		}
		if main == "" {
			main = n
			continue
		}
		aliases = append(aliases, n)
	}
	if main == "" {
		return ""
	}
	s := "/" + main
	if len(aliases) > 0 {
		s += " (" + strings.Join(aliases, ", ") + ")"
	}
	if u := strings.TrimSpace(ci.Usage); u != "" {
		s += " " + u
	}
	return s
}

// renderPage 渲染约定：表面事实来自 @host（同一份值），后面是模型据此要做出的选择。
func (t *hostHelp) renderPage() string {
	lines := []string{"How replies render in this build."}
	if s := strings.TrimSpace(t.d.Surface); s != "" {
		lines = append(lines, "", "- Surface: "+s)
	}
	for _, r := range t.d.Render {
		lines = append(lines, "- "+r)
	}
	lines = append(lines,
		"",
		"Diagram fences - write one when a picture is clearer than a paragraph:",
		"- The fence language must be `mermaid` (alias `mmd`); a fence tagged `flowchart` or",
		"  `sequence` is plain code and will not be drawn.",
		"- Drawn: flowchart, sequenceDiagram, classDiagram, erDiagram, stateDiagram-v2.",
		"- Not drawn: mindmap, gantt, pie, journey, timeline, quadrantChart, gitGraph and anything",
		"  newer. They are valid Mermaid, so they are not errors: they stay a code block with a",
		"  note saying the type is not rendered. Do not rewrite them into another type just to get",
		"  a picture - say in words what the diagram would have shown.",
		"- A parse error also stays a code block. The host then sends you the block number, the",
		"  diagram keyword and the parser's line and reason: fix that block, do not repost it.",
		"- Wide diagrams are scaled down to 60% and then cropped, so keep labels short and the",
		"  graph narrow (about 8-10 nodes across) to stay inside a chat bubble.",
		"- Do not draw two boxes and one arrow; a sentence is shorter and reads faster.",
		"",
		"Good:",
		"```mermaid",
		"flowchart TD",
		"  A[Read config] --> B{Valid?}",
		"  B -- yes --> C[Start]",
		"  B -- no --> D[Show error]",
		"```",
		"",
		"Not worth a picture:",
		"```mermaid",
		"flowchart LR",
		"  A --> B",
		"```",
	)
	return strings.Join(lines, "\n") + "\n"
}

// storagePage 目录树与「哪些能删」：模型最常被问「我的对话存哪了」「能删吗」。
func (t *hostHelp) storagePage() string {
	dir := strings.TrimSpace(t.d.DataDir)
	lines := []string{
		"Everything this build writes lives under one data directory (one directory per profile):",
		"",
		"  " + dir,
		"",
		"  config.json         settings; may hold inline API keys - treat it as a secret",
		"  secrets.bin/.key    encrypted credentials - never copy them out or delete them",
		"  memories.md         global memory shared by all sessions",
		"  conversations/      one directory per session: the tree, plus <id>.memory.md (its memory)",
		"  characters/         character cards",
		"  skills/             installed skills (these are user files, not build output)",
		"  skill-cache/, plugin-tmp/   caches; rebuilt on demand",
		"  plugins/            installed plugins (Tier-1/2/3)",
		"  attachments/        files referenced by messages - deleting one breaks that message",
		"  exports/            default destination of /export",
		"  import-sources/     copies kept from imports",
		"  jobs/               task records",
		"  logs/               crash logs and diagnostics",
		"  trash/              deleted sessions (recoverable until purged)",
		"  audit.log           tool-call audit trail",
		"  gui_pos.json, input_history.jsonl   window position and input history",
		"",
		"Safe to delete (rebuilt or history only): logs/, trash/, exports/, import-sources/,",
		"skill-cache/, plugin-tmp/, gui_pos.json, input_history.jsonl.",
		"",
		"Never delete by hand: config.json, secrets.*, conversations/, attachments/, memories.md,",
		"plugins/, skills/, characters/ - nothing else can rebuild them. Use the app's own commands",
		"(/delete, /export, /import) so references stay consistent.",
		"",
		"File tools take absolute paths only: there is no working directory or workspace concept.",
	}
	if sb := strings.TrimSpace(t.d.Sandbox); sb != "" {
		lines = append(lines, "Writes under "+sb+" need no approval unless the session is read-only; use it for scratch files.")
	}
	return strings.Join(lines, "\n") + "\n"
}

// exportPage 交换格式逐档说方向与无损性：模型据此回答「导出的对话还有分支吗」。
//
// 逐档的**丢什么**（LossNote）是界面语言的文案，搬进来就违 D36，另译一份又是第二权威。
// 所以这里只给表里的结构性事实（方向、Lossy），再用一句自己的英文概括这类格式的通病，
// 细节留给导入导出回执。
func (t *hostHelp) exportPage() string {
	lines := []string{
		"Exchange formats for /export and /import. Exports land in <dataDir>/exports unless a path",
		"is given; imports always create new sessions with new ids.",
		"",
	}
	for _, f := range port.ExchangeFormats() {
		dir := "import + export"
		switch {
		case f.NoExport:
			dir = "import only"
		case f.Name == "md" || f.Name == "html":
			dir = "export only (readable output, not a way back)"
		}
		loss := "lossless - the whole tree survives the round trip"
		if f.Lossy {
			loss = "lossy - parts of the tree are dropped"
		}
		lines = append(lines, fmt.Sprintf("  %-12s %-7s %s; %s", f.Name, f.Ext, dir, loss))
	}
	lines = append(lines,
		"",
		"Only aqx round-trips: it is this app's own format and keeps the branch structure. Every",
		"other format is someone else's schema, so importing one can only rebuild a linear view",
		"and the tree side facts (other branches, thinking, tool calls, injected nodes, attachment",
		"files) do not survive. The import/export receipt lists exactly what a given format dropped;",
		"read it before promising a user that nothing was lost.",
		"",
		"Attachments are referenced by id; an export carries the messages, not the files. If a",
		"conversation must survive intact, move the data directory or use aqx.",
	)
	return strings.Join(lines, "\n") + "\n"
}

// limitsPage 这个构建做不到什么（plan 里点名的重点：模型最爱承诺做不到的事）。
//
// 只写代码里有依据的：写宽了会让模型少做本来能做对的事，与写错一样有害。
func (t *hostHelp) limitsPage() string {
	lines := []string{
		"Things this build cannot do. Say so plainly instead of promising them.",
		"",
		"- No workspace or project concept. Every file path is absolute; relative paths are",
		"  rejected with an error saying exactly that. There is no per-project context to assume.",
		"- MCP servers cannot ask this host for anything: the client declares no sampling,",
		"  elicitation and no roots. A tool that needs one of them fails with \"needs an extra",
		"  interaction, which this host does not support\" - pass the missing values as arguments",
		"  and call again, or tell the user this tool cannot run here.",
		"- ACP delegate sessions cannot be resumed. Closing a delegate ends it; there is no",
		"  session/load, so a later call starts a fresh process with no memory of the last one.",
		"- Tier-3 dynamic plugins are loaded by a Go interpreter at runtime and are experimental:",
		"  their API surface may change between builds, and on Windows they cannot start named-pipe",
		"  services (a pipe client works, a pipe server does not exist in the sandbox).",
		"- No cron or reminder scheduler. For change-driven work declare watch_*, for long-running",
		"  commands use job_*; neither survives a restart of the app, and neither can wake the model",
		"  while it is idle by itself.",
		"- Secrets are not hidden from you once they pass through the conversation. secret_put stores",
		"  the value in the local vault under an m/ name and later calls pass @@secret:NAME@@ instead,",
		"  but the value you typed stays in the transcript, in every later request and in exports -",
		"  the vault only encrypts at rest and resolves by name. Never echo a value to the user, and",
		"  prefer asking them to store it from Settings so it never enters the conversation at all.",
		"- Your history is not guaranteed complete. To fit the model's context window the host may",
		"  replace older turns with a summary (a user message starting \"[Conversation summary of",
		"  earlier turns\") or drop the oldest messages (a \"[Host note: N earlier messages are not",
		"  shown\") line in the system prompt). When either is present, the missing part still",
		"  happened: do not deny it and do not invent it - ask the user when it matters.",
		"",
		"If a request needs one of these, describe the closest thing that does work rather than",
		"inventing a capability.",
	}
	return strings.Join(lines, "\n") + "\n"
}

// hostClip 按行截到上限：切在换行处，绝不劈开多字节字符（页里可能有用户路径）。
func hostClip(page string) string {
	if len(page) <= hostPageLimit {
		return page
	}
	cut := page[:hostPageLimit]
	if i := strings.LastIndexByte(cut, '\n'); i > 0 {
		cut = cut[:i]
	}
	return cut + "\n(page cut at 4 KiB; ask for a narrower topic)\n"
}
