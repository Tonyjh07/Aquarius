package app

// rewind.go 回退提示（REWIND）：会话树能任意跳转，工作区不能。
//
// `/goto`、`/regen`、`/edit`、`/respond`、`/fork` 之后，上下文退回到某个更早的节点，而磁盘上的
// 文件、跑过的命令、远端状态都停在后面——模型手里是过去的世界，动手时按过去的世界做。本仓没有
// 沙箱、没有文件回退，也没有工作区概念；工具全在另一侧，宿主既不知道谁写了什么，也无法回滚，
// 所以这里只做「告知」。
//
// 判据按工具调用分档，不按命令逐个特判：被放弃的那段路径里没有工具调用就静默（纯文字分叉没改过
// 工作区，提示是噪音）。`/fork` 与 `/goto` 是同一件事的两种规模，只在判定对象上不同——前者拿
// 源会话算，后者拿当前会话算。
//
// 落节点的时机收在一处（`landRewindNote`），入口只记一笔：`/goto` 这种不发言的移动当场写节点会
// 改树形状、以兄弟身份出现在 `/branch` 里，让「看历史」变成有副作用的动作。

import (
	"context"

	"github.com/Tonyjh07/Aquarius/internal/common/modeltext"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// branchNoteSource 回退提示节点的来源（展示用）：不匹配触发默认表里的任何前缀，所以该来源
// 只写入、不会自己起一轮。
const branchNoteSource = "branch"

// hasToolPart 节点里是否带工具分片（回退判据：这段历史真的动过工作区）。
func hasToolPart(m conversation.Message) bool {
	for _, p := range m.Content {
		if p.Kind == conversation.PartTool {
			return true
		}
	}
	return false
}

// abandonedHasTool 报告「旧 Head → 新 Head 之间被放弃的那一段」里有没有工具调用。
//
// 判据是路径集合差：新路径（Root→newHead）之外的旧路径节点就是被放弃的部分。方向不能反——
// 退回祖先（最常见的 `/goto`）时新 Head **在**旧 Head 的祖先链上，按「新 Head 不在旧链上」判
// 会漏掉这一类；真正的条件是「旧 Head 不在新路径上」，即这次移动把它丢在了后面。
//
// `/fork` 传的是源会话与分叉点：源 Head 到分叉点之间那段正是新会话拿不到的部分，算法一样，
// 只是节点 ID 属于源会话（新会话的 ID 全是新生成的，拿它比没有意义）。旧路径取不到（节点已被
// 剪掉）时返回 false：提示是辅助信息，判不出来就静默，不猜。
func abandonedHasTool(c *conversation.Conversation, oldHead, newHead conversation.MessageID) bool {
	if c == nil || oldHead == "" || newHead == "" || oldHead == newHead {
		return false
	}
	keep := make(map[conversation.MessageID]bool)
	for cur := newHead; cur != ""; {
		m, ok := c.Find(cur)
		if !ok {
			break
		}
		keep[m.ID] = true
		cur = m.Parent
	}
	if keep[oldHead] {
		return false // 旧 Head 仍在新路径上：这是往前走，上下文只增不减
	}
	for cur := oldHead; cur != ""; {
		m, ok := c.Find(cur)
		if !ok {
			return false
		}
		if keep[m.ID] {
			return false // 走到分叉点，被放弃的那段没有工具调用
		}
		if hasToolPart(m) {
			return true
		}
		cur = m.Parent
	}
	return false
}

// markRewind 记下这次移动的起点，判据等落地时再算。
//
// 不在这里定案：`/goto` 之后用户可能又跳回原处，被放弃的那段又回到路径上了，那时提示就该消失。
// 落地时按「起点 → 当时的 Head」重算一次，这类来回自然收敛；判据本身很便宜（两次父链遍历），
// 不必缓存。
func (s *Session) markRewind(oldHead, newHead conversation.MessageID) {
	if oldHead == newHead {
		return // 没动：连起点都不必记
	}
	s.rewindFrom = oldHead
}

// setRewind 记一条不用重算的提示（`/fork` 用：判定在源会话上做完，节点落到新会话里，
// 两边节点 ID 不同，落地时没法再比）。
func (s *Session) setRewind() { s.rewindFixed = true }

// clearRewind 丢掉待落提示（切会话时：那条提示说的是上一个会话的树）。
func (s *Session) clearRewind() { s.rewindFrom, s.rewindFixed = "", false }

// landRewindNote 把待落的回退提示写成节点（只写一次）。
//
// 位置：挂当前 Head、生成之前落，所以它排在回退后那条新消息之后、回答之前。不插到新消息之前是
// 为了不动树形——`/edit` 与 `/regen` 新建的 user 节点必须还是旧节点的同父兄弟（「修订自」与
// `/branch` 的版本对比靠这条边），`/goto` 之后轮到用户开口，这条自然落在用户那句话之前。
//
// 失败一律吞掉：这条是辅助信息，为它挡下这一轮不划算。
func (s *Session) landRewindNote(ctx context.Context) {
	from, fixed := s.rewindFrom, s.rewindFixed
	if from == "" && !fixed {
		return
	}
	s.rewindFrom, s.rewindFixed = "", false // 一次性的：落不落都清，免得下一轮再试一次
	if s.agent.cfg.ContextOff.BranchNote {
		return
	}
	if !fixed && !abandonedHasTool(s.cur, from, s.cur.Head) {
		return
	}
	node := conversation.Message{
		ID:        s.ids.MessageID(),
		Parent:    s.cur.Head,
		Role:      conversation.RoleInject,
		Content:   []conversation.Part{{Kind: conversation.PartText, Text: modeltext.BranchNote}},
		Source:    branchNoteSource,
		Trust:     conversation.TrustHost,
		CreatedAt: s.clock.Now(),
	}
	if err := s.cur.AppendCommitted(node); err != nil {
		return
	}
	// HistoryEvent 而不是 CommittedEvent：与日期说明同一个呈现面（往转写区补一块记录），
	// 不是一次「有节点定稿」的信号（输出装饰器不响应，与注入排空同一个规则）。
	if s.ui != nil {
		_ = s.ui.Emit(ctx, port.HistoryEvent{Message: node})
	}
}
