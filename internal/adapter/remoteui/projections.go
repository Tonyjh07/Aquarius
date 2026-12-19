package remoteui

import (
	"sort"

	"github.com/Tonyjh07/Aquarius/internal/adapter/httplink"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
	"github.com/Tonyjh07/Aquarius/internal/port/uiapi"
)

// Status 状态行/概览的只读投影（远程快照里的状态 + 本轮状态栏所需字段）。
func (c *Client) Status() uiapi.Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	var st uiapi.Status
	if c.status == nil {
		return st
	}
	s := c.status
	st.Model = s.Model
	st.Level = s.Level
	st.Effort = s.Effort
	st.Mode = s.Mode
	st.Unattended = s.Unattended
	st.Profile = s.Profile
	st.Facts = port.SessionFacts{
		Title:     s.Title,
		ConvID:    s.ConvID,
		CtxTokens: s.CtxTokens,
		CtxExact:  s.CtxExact,
		CtxMax:    s.CtxMax,
		SumIn:     s.SumIn,
		SumOut:    s.SumOut,
		LastIn:    s.LastIn,
		LastOut:   s.LastOut,
	}
	return st
}

// Settings 设置窗的只读快照（只填会话级只读值；写回回调在远程态不接）。
func (c *Client) Settings() uiapi.SettingsSnapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out uiapi.SettingsSnapshot
	if c.status != nil {
		out.Model = c.status.Model
		out.Effort = c.status.Effort
		out.Permission = c.status.Level
		out.Unattended = c.status.Unattended
		out.MaxContextTokens = c.status.CtxMax
	}
	if c.settings != nil {
		if c.settings.Model != "" {
			out.Model = c.settings.Model
		}
		if c.settings.Think != nil {
			out.Think = *c.settings.Think
		}
		if c.settings.Effort != "" {
			out.Effort = c.settings.Effort
		}
		if c.settings.Permission != "" {
			out.Permission = c.settings.Permission
		}
		out.Unattended = c.settings.Unattended
		if c.settings.MaxCtxTokens > 0 {
			out.MaxContextTokens = c.settings.MaxCtxTokens
		}
	}
	return out
}

// Activity 三态活动投影：当前订阅会话、各会话忙碌标记、完成计数与挂起确认数。
func (c *Client) Activity() (focus conversation.ID, sessions []SessionActivity) {
	c.mu.Lock()
	defer c.mu.Unlock()
	focus = conversation.ID(c.current)
	ids := map[string]bool{}
	for _, it := range c.sessions {
		ids[it.ID] = true
	}
	for id := range c.busy {
		ids[id] = true
	}
	for id := range c.done {
		ids[id] = true
	}
	for _, req := range c.pending {
		if req.Session != "" {
			ids[req.Session] = true
		}
	}
	pend := map[string]int{}
	for _, req := range c.pending {
		if req.Session != "" {
			pend[req.Session]++
		}
	}
	for id := range ids {
		sessions = append(sessions, SessionActivity{
			ID:      conversation.ID(id),
			Busy:    c.busy[id],
			Done:    c.done[id],
			Pending: pend[id],
		})
	}
	sort.Slice(sessions, func(i, j int) bool { return sessions[i].ID < sessions[j].ID })
	return focus, sessions
}

// SessionActivity 与 uigui.SessionActivity 同形（装配根翻一层，避免适配器互相依赖）。
type SessionActivity struct {
	ID      conversation.ID
	Busy    bool
	Done    uint64
	Pending int
}

// SessionsList 左栏只读列表（会话历史窗用）。
func (c *Client) SessionsList() []port.SessionSummary {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]port.SessionSummary, 0, len(c.sessions))
	for _, it := range c.sessions {
		out = append(out, port.SessionSummary{
			ID:        conversation.ID(it.ID),
			Title:     it.Title,
			UpdatedAt: it.UpdatedAt,
			Messages:  it.Messages,
			Current:   it.ID == c.current,
		})
	}
	return out
}

// Participants 当前会话参与者投影（概览/测试用）。
func (c *Client) Participants() []httplink.ParticipantInfo {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]httplink.ParticipantInfo(nil), c.participants...)
}

// Clients 在线界面端列表投影（概览/测试用）。
func (c *Client) Clients() []httplink.ClientInfo {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]httplink.ClientInfo(nil), c.clients...)
}

// Tree 实现 port.TreeView：只读当前会话的整树、版本组与节点正文缓存。
func (c *Client) Tree() port.TreeView { return treeAdapter{c: c} }

type treeAdapter struct{ c *Client }

func (t treeAdapter) snapshot() (port.TreeGraph, bool, map[conversation.MessageID]string, bool, int) {
	t.c.mu.Lock()
	defer t.c.mu.Unlock()
	g := t.c.tree
	g.Nodes = append([]port.GraphNode(nil), t.c.tree.Nodes...)
	texts := make(map[conversation.MessageID]string, len(t.c.nodeTexts))
	for k, v := range t.c.nodeTexts {
		texts[k] = v
	}
	return g, t.c.treeOK, texts, t.c.editActive, t.c.editCount
}

func (t treeAdapter) Graph() (port.TreeGraph, bool) {
	g, ok, _, _, _ := t.snapshot()
	return g, ok
}

func (t treeAdapter) Branches(id conversation.MessageID) (port.BranchInfo, bool) {
	g, ok, _, _, _ := t.snapshot()
	if !ok {
		return port.BranchInfo{}, false
	}
	var self *port.GraphNode
	for i := range g.Nodes {
		if g.Nodes[i].ID == id {
			self = &g.Nodes[i]
			break
		}
	}
	if self == nil || self.SiblingCount == 0 {
		return port.BranchInfo{}, false
	}
	var ids []conversation.MessageID
	for _, n := range g.Nodes {
		if n.Parent == self.Parent && n.SiblingCount == self.SiblingCount && n.Role == self.Role {
			ids = append(ids, n.ID)
		}
	}
	idx := -1
	for i, nid := range ids {
		if nid == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return port.BranchInfo{}, false
	}
	return port.BranchInfo{IDs: ids, Index: idx}, true
}

func (t treeAdapter) Tail(id conversation.MessageID) (conversation.MessageID, bool) {
	g, ok, _, _, _ := t.snapshot()
	if !ok {
		return "", false
	}
	byParent := map[conversation.MessageID][]port.GraphNode{}
	found := false
	for _, n := range g.Nodes {
		byParent[n.Parent] = append(byParent[n.Parent], n)
		if n.ID == id {
			found = true
		}
	}
	if !found {
		return "", false
	}
	best := id
	var bestAt int64
	var walk func(conversation.MessageID)
	walk = func(cur conversation.MessageID) {
		children := byParent[cur]
		if len(children) == 0 {
			for _, n := range g.Nodes {
				if n.ID == cur {
					at := n.CreatedAt.UnixNano()
					if best == id || at >= bestAt {
						best, bestAt = cur, at
					}
				}
			}
			return
		}
		for _, ch := range children {
			walk(ch.ID)
		}
	}
	walk(id)
	return best, true
}

func (t treeAdapter) NodeText(id conversation.MessageID) (string, bool) {
	_, _, texts, _, _ := t.snapshot()
	s, ok := texts[id]
	return s, ok
}

func (t treeAdapter) NodeAttachments(id conversation.MessageID) []port.AttachmentView { return nil }

func (t treeAdapter) NodeParts(id conversation.MessageID) []port.PartView { return nil }

func (t treeAdapter) TreeEditState() (bool, int) {
	_, _, _, active, edits := t.snapshot()
	return active, edits
}
