// Package replay 从会话历史里还原 AI 的工具操作，再交给一个执行面重演。
//
// 为什么需要：会话里记着每一次工具调用的**原始参数**与**当时的结果**（PartTool，D95），
// 这份记录本身就是一份可执行的操作日志。有三件事只靠它就能做，而且都不需要模型：
//
//   - 复盘：一次跑崩了/跑慢了，把当时的操作序列原样再走一遍，看是第几步、什么参数出的问题；
//   - 账本：这个会话到底写过、改过、删过哪些文件——误删之后先看账，再决定恢复哪些；
//   - 恢复：写类调用的参数里带着**完整内容**，被删掉的产物可以一字不差地重建。
//
// 两个执行面（本包刻意不选边，由调用方给）：
//
//   - 影子（Shadow）：不碰磁盘，把操作作用到内存文件树上。能推演出「跑完应该是什么样」，
//     也能在动手之前回答「这条 edit 还改得动吗」；
//   - 真执行（Executor）：由装配根注入的内置工具面，按原参数再跑一遍。会真的动磁盘，
//     所以路径必须先映射到一个空目录——恢复用影子，复现用真执行，两件事不混。
//
// 本包不 import adapter：真执行面是接口，工具实例由装配根造好传进来（分层铁律同 §2）。
package replay

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
)

// Op 一条从历史里还原出来的工具调用。
//
// 只读：Args 是 History 里那一份，重演时不改写（真执行面改的是映射后的副本，见 live.go）。
type Op struct {
	// N 序号（1 起，按消息创建时间）。报告里的 [#N] 与它对齐。
	N int
	// Node 所属 assistant 节点：多条调用可能落在同一个节点上（一轮里并发发起的）。
	Node conversation.MessageID
	// At 该节点的创建时间。分片本身没有独立时间戳，同节点的多条调用共用一个。
	At time.Time
	// CallID 节点内唯一（D95）；真执行面把它原样回填进结果，便于与历史对账。
	CallID string
	// Name 工具名。
	Name string
	// Args 模型当时发出的原始参数对象。
	Args json.RawMessage
	// Hist 当时记下的结果；Extract 只收有结果的调用，所以这里非 nil。
	//
	// 影子面用它区分「当时成功」与「当时失败」——失败的那条在推演里没有副作用，
	// 硬套参数会把一个本来没发生的事重演出来。
	Hist *tool.Result
	// Outcome 所在节点的终态（done / cancelled / error）。
	Outcome conversation.Outcome
}

// Skip 没有进入重放序列的分片，附带原因（报告里按原因归组计数）。
type Skip struct {
	Node   conversation.MessageID
	At     time.Time
	Name   string
	Reason string
}

// Filter 选取范围。零值 = 全部工具、全部时间。
type Filter struct {
	// Tools 白名单（精确名）；空 = 不筛。
	Tools []string
	// Since / Until 时间窗（含边界）；零值 = 不限。
	Since time.Time
	Until time.Time
}

func (f Filter) allow(name string) bool {
	if len(f.Tools) == 0 {
		return true
	}
	for _, n := range f.Tools {
		if n == name {
			return true
		}
	}
	return false
}

func (f Filter) inWindow(at time.Time) bool {
	if !f.Since.IsZero() && at.Before(f.Since) {
		return false
	}
	if !f.Until.IsZero() && at.After(f.Until) {
		return false
	}
	return true
}

// Extract 把会话里全部工具分片摊成一条按时间排序的调用序列。
//
// 用 Messages 而不是 Path：Path 是「这次推理看到什么」，被放弃的分支不在里面；但被放弃的
// 分支照样真跑过工具、真写过文件（与花费统计同一个理由）。误删的产物很可能就落在某条
// 已经切走的分支上，按 Path 取会看不见它。
func Extract(c *conversation.Conversation, f Filter) ([]Op, []Skip) {
	var (
		ops   []Op
		skips []Skip
	)
	for _, m := range c.Messages() {
		for _, p := range m.Content {
			if p.Kind != conversation.PartTool || p.Tool == nil {
				continue
			}
			tp := p.Tool
			if !f.allow(tp.Name) {
				skips = append(skips, Skip{Node: m.ID, At: m.CreatedAt, Name: tp.Name,
					Reason: "not in the tool filter"})
				continue
			}
			if !f.inWindow(m.CreatedAt) {
				skips = append(skips, Skip{Node: m.ID, At: m.CreatedAt, Name: tp.Name,
					Reason: "outside the time window"})
				continue
			}
			if tp.Result == nil {
				// 当时没填结果 = 被取消/被打断/还在跑（ToolPart.Result 的契约）。
				// 复原成「成功」会是凭空捏造，复原成「失败」也不对——只能跳过。
				skips = append(skips, Skip{Node: m.ID, At: m.CreatedAt, Name: tp.Name,
					Reason: "no recorded result"})
				continue
			}
			ops = append(ops, Op{
				Node: m.ID, At: m.CreatedAt, CallID: tp.CallID, Name: tp.Name,
				Args: tp.Args, Hist: tp.Result, Outcome: m.Outcome,
			})
		}
	}
	for i := range ops {
		ops[i].N = i + 1
	}
	return ops, skips
}

// ActionKind 对文件的三种动作。
type ActionKind string

const (
	ActionWrite  ActionKind = "write"
	ActionEdit   ActionKind = "edit"
	ActionDelete ActionKind = "delete"
)

// FileAction 一次调用对文件的作用（只认 file_write / file_edit / file_delete）。
//
// 这三种是唯一能凭参数复原产物的工具：写带完整内容、编辑带前后文、删除带路径。
// 其余工具（term_exec 里的 `rm`、job 里跑起来的脚本）改了什么，历史里只有一段输出文本，
// 复原它等于猜——账本会把这些名字列出来提醒「这里还有账外动作」。
type FileAction struct {
	Kind ActionKind
	// Path 参数里的绝对路径（原样，未映射）。
	Path string
	// Bytes 写入/替换文本的字节数（delete 为 0）。
	Bytes int
	// Content 完整内容（write）或替换后的文本（edit）——恢复与推演都靠它。
	Content string
	// Old 编辑的原文（edit 专用；影子面用它验证「这一段还在不在」）。
	Old string
	// ReplaceAll 是否允许替换多处（edit）。
	ReplaceAll bool
}

// ActionOf 把一条调用解析成文件动作；不是三种文件工具之一时 ok=false。
func ActionOf(op Op) (FileAction, bool) {
	var a struct {
		Path       string `json:"path"`
		Content    string `json:"content"`
		OldString  string `json:"old_string"`
		NewString  string `json:"new_string"`
		ReplaceAll bool   `json:"replace_all"`
	}
	switch op.Name {
	case "file_write", "file_edit", "file_delete":
	default:
		return FileAction{}, false
	}
	if len(op.Args) == 0 || json.Unmarshal(op.Args, &a) != nil || strings.TrimSpace(a.Path) == "" {
		return FileAction{}, false
	}
	switch op.Name {
	case "file_write":
		return FileAction{Kind: ActionWrite, Path: a.Path, Content: a.Content, Bytes: len(a.Content)}, true
	case "file_edit":
		return FileAction{Kind: ActionEdit, Path: a.Path, Content: a.NewString, Old: a.OldString,
			Bytes: len(a.NewString), ReplaceAll: a.ReplaceAll}, true
	default:
		return FileAction{Kind: ActionDelete, Path: a.Path}, true
	}
}

// isFileTool 三种能凭参数复原产物的工具（账本的记账口径；其余归账外动作）。
func isFileTool(name string) bool {
	switch name {
	case "file_write", "file_edit", "file_delete":
		return true
	}
	return false
}
