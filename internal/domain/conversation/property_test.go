package conversation

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"reflect"
	"sort"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
)

// useFixedClock 用递增的固定时钟替换 nowFunc：CreatedAt 确定，且与创建顺序一致。
func useFixedClock(t *testing.T) {
	t.Helper()
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var tick int64
	nowFunc = func() time.Time {
		return base.Add(time.Duration(atomic.AddInt64(&tick, 1)) * time.Second)
	}
	t.Cleanup(func() { nowFunc = time.Now })
}

func textParts(s string) []Part { return []Part{{Kind: PartText, Text: s}} }

func ids(ms []Message) []MessageID {
	out := make([]MessageID, len(ms))
	for i, m := range ms {
		out[i] = m.ID
	}
	return out
}

// sameContent 比较节点内容是否字节级一致；Parent 是结构边指针，不参与比较（D16）。
func sameContent(a, b Message) bool {
	x, y := a.Clone(), b.Clone()
	x.Parent, y.Parent = "", ""
	return reflect.DeepEqual(x, y)
}

// sameCopy 比较克隆体与原节点：ID/Parent 之外字节级一致（Clone 拷贝必换 ID，D96）。
func sameCopy(a, b Message) bool {
	x, y := a.Clone(), b.Clone()
	x.ID, y.ID = "", ""
	x.Parent, y.Parent = "", ""
	return reflect.DeepEqual(x, y)
}

// propDriver 随机操作序列驱动：覆盖 Append / AppendCommitted / Revise(Fresh|Carry|Clone) / Prune /
// Checkout / InsertBefore / 注入节点（D150），并混入必然失败的操作（违规工具分片形态，D95；
// 根前插入，D152；非 inject 节点带 Source/Trigger，D150），验证失败路径同样不破坏不变量。
type propDriver struct {
	rng     *rand.Rand
	callSeq int
}

// pickNode 从池中挑节点：includeRoot=false 排除 Root（Root 不可 Revise/Prune，D19）。
func (d *propDriver) pickNode(c *Conversation, includeRoot bool) MessageID {
	var pool []MessageID
	for nid, m := range c.nodes {
		if m.Role == RoleRoot && !includeRoot {
			continue
		}
		pool = append(pool, nid)
	}
	if len(pool) == 0 {
		return ""
	}
	sort.Slice(pool, func(i, j int) bool { return pool[i] < pool[j] })
	return pool[d.rng.Intn(len(pool))]
}

func (d *propDriver) parent(c *Conversation) MessageID {
	if d.rng.Intn(4) == 0 { // 偶尔挂到任意节点（含 Root=顶层），制造分支
		if nid := d.pickNode(c, true); nid != "" && d.rng.Intn(2) == 0 {
			return nid
		}
		if nid := d.pickNode(c, false); nid != "" {
			return nid
		}
	}
	return c.Head
}

// toolParts 生成 n 个工具分片（调用+结果同片，D95）：CallID 全局递增（节点内唯一即可），
// 结果按概率填充（含 nil = 未执行）。
func (d *propDriver) toolParts(n int) []Part {
	parts := make([]Part, 0, n)
	for i := 0; i < n; i++ {
		d.callSeq++
		tp := &ToolPart{
			CallID: fmt.Sprintf("call_%d", d.callSeq),
			Name:   "think",
			Args:   json.RawMessage(`{}`),
		}
		if d.rng.Intn(2) == 0 {
			tp.Result = &tool.Result{CallID: tool.CallID(tp.CallID), OK: true, Output: "ok"}
		}
		parts = append(parts, Part{Kind: PartTool, Tool: tp})
	}
	return parts
}

// step 执行一个随机操作并返回操作序号（8 = Prune；13/14 = 注入节点与误标拒绝；-1 = 跳过）。
func (d *propDriver) step(t *testing.T, c *Conversation) int {
	t.Helper()
	op := d.rng.Intn(15)
	switch op {
	case 0:
		if _, err := c.Append(RoleUser, textParts(fmt.Sprintf("u%d", d.rng.Int63()))); err != nil {
			t.Fatalf("append user: %v", err)
		}
	case 1:
		// D42：思考分片随 assistant 随机入树——形态校验与三不变量在同一批随机序列中受证。
		// D175：思考分片偶尔带签名（协议适配器写入的不透明串），同样受形态校验守护。
		content := textParts(fmt.Sprintf("a%d", d.rng.Int63()))
		if d.rng.Intn(3) == 0 {
			content = append([]Part{{Kind: PartInject, Inject: &InjectPart{
				Source: "job:j1", Trust: TrustHost, Parts: textParts(fmt.Sprintf("inj%d", d.rng.Int63())),
			}}}, content...)
		}
		if d.rng.Intn(2) == 0 {
			th := Part{Kind: PartThinking, Text: fmt.Sprintf("t%d", d.rng.Int63())}
			if d.rng.Intn(2) == 0 {
				th.Signature = fmt.Sprintf("sig:%d", d.rng.Int63())
			}
			content = append([]Part{th}, content...)
		}
		if _, err := c.Append(RoleAssistant, content); err != nil {
			t.Fatalf("append assistant: %v", err)
		}
	case 2:
		// D95：工具分片（调用+结果同片）随 assistant 随机入树——偶为纯工具轮。
		var content []Part
		if d.rng.Intn(2) == 0 {
			content = textParts(fmt.Sprintf("a%d", d.rng.Int63()))
		}
		content = append(content, d.toolParts(d.rng.Intn(2)+1)...)
		err := c.AppendCommitted(Message{
			ID: NewMessageID(), Parent: d.parent(c), Role: RoleAssistant,
			Content: content, Outcome: OutcomeDone, CreatedAt: nowFunc(),
		})
		if err != nil {
			t.Fatalf("commit assistant with tool parts: %v", err)
		}
	case 3: // 跨节点复用 CallID（D95 后仅节点内唯一）：必须被接受
		var callIDs []string
		for _, m := range c.nodes {
			for _, p := range m.Content {
				if p.Kind == PartTool && p.Tool != nil {
					callIDs = append(callIDs, p.Tool.CallID)
				}
			}
		}
		if len(callIDs) == 0 {
			return -1
		}
		sort.Strings(callIDs)
		reuse := callIDs[d.rng.Intn(len(callIDs))]
		err := c.AppendCommitted(Message{
			ID: NewMessageID(), Parent: d.parent(c), Role: RoleAssistant,
			Content: []Part{{Kind: PartTool, Tool: &ToolPart{
				CallID: reuse, Name: "think", Args: json.RawMessage(`{}`),
				Result: &tool.Result{CallID: tool.CallID(reuse), OK: true, Output: "ok"},
			}}},
			Outcome: OutcomeDone, CreatedAt: nowFunc(),
		})
		if err != nil {
			t.Fatalf("commit assistant reusing call id: %v", err)
		}
	case 4: // 工具分片形态违规：必须被拒绝（user/system 携带、节点内撞车、Result.CallID 不一致）
		bad := []Message{
			{ID: NewMessageID(), Parent: c.Head, Role: RoleUser,
				Content: []Part{{Kind: PartTool, Tool: &ToolPart{CallID: "bad", Name: "x"}}}, CreatedAt: nowFunc()},
			{ID: NewMessageID(), Parent: c.Head, Role: RoleAssistant,
				Content: []Part{
					{Kind: PartTool, Tool: &ToolPart{CallID: "dup", Name: "x"}},
					{Kind: PartTool, Tool: &ToolPart{CallID: "dup", Name: "x"}},
				}, CreatedAt: nowFunc()},
			{ID: NewMessageID(), Parent: c.Head, Role: RoleAssistant,
				Content: []Part{{Kind: PartTool, Tool: &ToolPart{CallID: "m1", Name: "x",
					Result: &tool.Result{CallID: "m2", OK: true}}}}, CreatedAt: nowFunc()},
		}
		for _, m := range bad {
			if err := c.AppendCommitted(m); err == nil {
				t.Fatalf("invalid tool part accepted: %+v", m)
			}
		}
	case 5, 6:
		target := d.pickNode(c, false)
		if target == "" {
			return -1
		}
		mode := Fresh
		if op == 6 {
			mode = Carry // D96：Clone 并入随机序列，三模式同受不变量守护
			if d.rng.Intn(2) == 0 {
				mode = Clone
			}
		}
		if _, err := c.Revise(target, textParts("revised"), mode); err != nil {
			t.Fatalf("revise(%s) %s: %v", mode, target, err)
		}
	case 7: // 空 CallID / 空工具名必须被拒
		tp := &ToolPart{CallID: "", Name: "x"}
		if d.rng.Intn(2) == 0 {
			tp = &ToolPart{CallID: "g1", Name: ""}
		}
		err := c.AppendCommitted(Message{
			ID: NewMessageID(), Parent: c.Head, Role: RoleAssistant,
			Content: []Part{{Kind: PartTool, Tool: tp}}, CreatedAt: nowFunc(),
		})
		if err == nil {
			t.Fatalf("invalid tool part accepted")
		}
	case 8:
		target := d.pickNode(c, false)
		if target == "" {
			return -1
		}
		if err := c.Prune(target); err != nil {
			t.Fatalf("prune %s: %v", target, err)
		}
	case 9:
		id := MessageID(c.ID) // 回 Root（无空串特例，D19）
		if d.rng.Intn(2) == 0 {
			if id = d.pickNode(c, true); id == "" {
				return -1
			}
		}
		if err := c.Checkout(id); err != nil {
			t.Fatalf("checkout %q: %v", id, err)
		}
	case 10: // system 节点（persona / 摘要形态）经 AppendCommitted 入树
		err := c.AppendCommitted(Message{
			ID: NewMessageID(), Parent: d.parent(c), Role: RoleSystem,
			Content: textParts(fmt.Sprintf("s%d", d.rng.Int63())), CreatedAt: nowFunc(),
		})
		if err != nil {
			t.Fatalf("commit system: %v", err)
		}
	case 11: // D19/D18 必然失败路径：root 不可 Append/Commit/Revise/Prune，空串特例已移除
		if _, err := c.Append(RoleSystem, textParts("x")); !errors.Is(err, ErrInvalidNode) {
			t.Fatalf("append(system) = %v, want ErrInvalidNode", err)
		}
		if _, err := c.Append(RoleRoot, nil); !errors.Is(err, ErrInvalidNode) {
			t.Fatalf("append(root) = %v, want ErrInvalidNode", err)
		}
		if err := c.AppendCommitted(Message{ID: NewMessageID(), Role: RoleRoot, CreatedAt: nowFunc()}); !errors.Is(err, ErrInvalidNode) {
			t.Fatalf("commit root = %v, want ErrInvalidNode", err)
		}
		if err := c.AppendCommitted(Message{ID: NewMessageID(), Role: RoleUser, CreatedAt: nowFunc()}); !errors.Is(err, ErrInvalidNode) {
			t.Fatalf("commit parentless user = %v, want ErrInvalidNode", err)
		}
		root := MessageID(c.ID)
		if _, err := c.Revise(root, textParts("x"), Fresh); !errors.Is(err, ErrInvalidNode) {
			t.Fatalf("revise(root) = %v, want ErrInvalidNode", err)
		}
		if err := c.Prune(root); !errors.Is(err, ErrInvalidNode) {
			t.Fatalf("prune(root) = %v, want ErrInvalidNode", err)
		}
		if err := c.Checkout(""); !errors.Is(err, ErrNotFound) {
			t.Fatalf("checkout empty = %v, want ErrNotFound", err)
		}
		if _, err := c.InsertBefore(root, RoleSystem, textParts("x")); !errors.Is(err, ErrInvalidNode) {
			t.Fatalf("insert before root = %v, want ErrInvalidNode", err)
		}
	case 12: // D152：衬垫插入（随机目标 + system 衬垫）——位置/边转移后不变量仍成立
		target := d.pickNode(c, false)
		if target == "" {
			return -1
		}
		if _, err := c.InsertBefore(target, RoleSystem, textParts(fmt.Sprintf("pad%d", d.rng.Int63()))); err != nil {
			t.Fatalf("insert before %s: %v", target, err)
		}
	case 13: // D150：注入节点（AppendCommitted / InsertBefore 两路）+ Source/Trigger 校验
		source := []string{"user", "tool:think", "plugin:demo", "job:j1", "poller:p1"}[d.rng.Intn(5)]
		trigger := d.rng.Intn(2) == 0
		body := textParts(fmt.Sprintf("inj%d", d.rng.Int63()))
		if d.rng.Intn(2) == 0 { // 衬垫路：插在某节点之前
			target := d.pickNode(c, false)
			if target == "" {
				return -1
			}
			if _, err := c.InsertCommitted(target, Message{
				ID: NewMessageID(), Role: RoleInject, Content: body,
				Source: source, Trigger: trigger, CreatedAt: nowFunc(),
			}); err != nil {
				t.Fatalf("insert inject before %s: %v", target, err)
			}
			return op
		}
		err := c.AppendCommitted(Message{
			ID: NewMessageID(), Parent: d.parent(c), Role: RoleInject,
			Content: body, Source: source, Trigger: trigger, CreatedAt: nowFunc(),
		})
		if err != nil {
			t.Fatalf("commit inject: %v", err)
		}
	case 14: // D150 必然失败路径：非 inject 节点带 Source/Trigger 必须被拒（防误标）
		bad := []Message{
			{ID: NewMessageID(), Parent: c.Head, Role: RoleUser,
				Content: textParts("x"), Source: "tool:x", CreatedAt: nowFunc()},
			{ID: NewMessageID(), Parent: c.Head, Role: RoleSystem,
				Content: textParts("x"), Trigger: true, CreatedAt: nowFunc()},
			{ID: NewMessageID(), Parent: c.Head, Role: RoleAssistant,
				Content: textParts("x"), Source: "job:j", CreatedAt: nowFunc()},
		}
		for _, m := range bad {
			if err := c.AppendCommitted(m); err == nil {
				t.Fatalf("non-inject node with source/trigger accepted: %+v", m)
			}
		}
	}
	return op
}

// checkInvariants 不变量 1–2（§4.1）：树合法由 Validate 证明；
// 节点不可变以快照比对证明——非 Prune 步骤节点只增不减，存留节点内容字节级不变。
func checkInvariants(t *testing.T, c *Conversation, snap map[MessageID]Message, allowRemoval bool) {
	t.Helper()
	if err := c.Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
	if !allowRemoval {
		for nid := range snap {
			if _, ok := c.nodes[nid]; !ok {
				t.Fatalf("node %s disappeared without Prune", nid)
			}
		}
	}
	for nid, m := range c.nodes {
		if want, ok := snap[nid]; ok && !sameContent(want, m) {
			t.Fatalf("node %s content mutated in place", nid)
		}
	}
	for nid, m := range c.nodes {
		if _, ok := snap[nid]; !ok {
			snap[nid] = m.Clone()
		}
	}
	for nid := range snap {
		if _, ok := c.nodes[nid]; !ok {
			delete(snap, nid)
		}
	}
}

// TestPropertyInvariants 随机操作序列下两条不变量恒成立（含失败路径）。
func TestPropertyInvariants(t *testing.T) {
	useFixedClock(t)
	for seed := int64(1); seed <= 40; seed++ {
		d := &propDriver{rng: rand.New(rand.NewSource(seed))}
		c := New(NewID(), "invariants")
		snap := map[MessageID]Message{}
		for step := 0; step < 30; step++ {
			op := d.step(t, c)
			checkInvariants(t, c, snap, op == 8)
		}
	}
}

// TestPropertyPathChain Path 恒为 Root→Head 的合法链；Branches 恒为同级分叉的完备划分。
func TestPropertyPathChain(t *testing.T) {
	useFixedClock(t)
	for seed := int64(1); seed <= 40; seed++ {
		d := &propDriver{rng: rand.New(rand.NewSource(seed))}
		c := New(NewID(), "path")
		for step := 0; step < 30; step++ {
			d.step(t, c)

			path := c.Path()
			if len(path) == 0 || path[len(path)-1].ID != c.Head {
				t.Fatalf("seed %d: path %v does not end at head %s", seed, ids(path), c.Head)
			}
			seen := map[MessageID]bool{}
			for i, m := range path {
				if seen[m.ID] {
					t.Fatalf("seed %d: duplicate node %s in path", seed, m.ID)
				}
				seen[m.ID] = true
				if i == 0 {
					if m.ID != MessageID(string(c.ID)) || m.Role != RoleRoot || m.Parent != "" {
						t.Fatalf("seed %d: path does not start at real root: %+v", seed, m)
					}
					continue
				}
				if m.Parent != path[i-1].ID {
					t.Fatalf("seed %d: broken path link %s -> %s", seed, path[i-1].ID, m.ID)
				}
			}

			for _, nid := range nodeIDs(c) {
				_, ok := c.Find(nid)
				if !ok {
					continue
				}
				got := map[MessageID]bool{}
				for _, m := range c.Branches(nid) {
					got[m.ID] = true
				}
				if got[nid] {
					t.Fatalf("seed %d: branches(%s) contains self", seed, nid)
				}
				for _, m := range c.Branches(nid) {
					if c.padNode(m.ID) {
						t.Fatalf("seed %d: branches(%s) 含衬垫 %s（衬垫不属于任何版本组）", seed, nid, m.ID)
					}
				}
				if c.padNode(nid) {
					// 衬垫透明：衬垫不进任何版本组，自然也没有"同级"。
					if br := c.Branches(nid); len(br) != 0 {
						t.Fatalf("seed %d: branches(衬垫 %s) = %v, want 空", seed, nid, ids(br))
					}
					continue
				}
				sibParent := c.versionOwner(nid)
				for _, sib := range c.children[sibParent] {
					if sib == nid || c.padNode(sib) {
						continue
					}
					if !got[sib] {
						t.Fatalf("seed %d: branches(%s) misses sibling %s", seed, nid, sib)
					}
				}
			}
		}
	}
}

func nodeIDs(c *Conversation) []MessageID {
	out := make([]MessageID, 0, len(c.nodes))
	for nid := range c.nodes {
		out = append(out, nid)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// TestPropertyReparent 随机树上的改父：只要目标合法就成功，且「全树仍合法、被搬子树内容
// 字节级不变、Head 一动不动（在子树内随行、在外不受影响）」恒成立；不合法的一律拒绝且不动树。
func TestPropertyReparent(t *testing.T) {
	useFixedClock(t)
	for seed := int64(1); seed <= 30; seed++ {
		d := &propDriver{rng: rand.New(rand.NewSource(seed))}
		c := New(NewID(), "reparent")
		for i := d.rng.Intn(6) + 4; i > 0; i-- {
			d.step(t, c)
		}
		for round := 0; round < 3; round++ {
			id := d.pickNode(c, false)
			if id == "" {
				continue
			}
			var targets []MessageID
			for _, cand := range nodeIDs(c) {
				if c.nodes[cand].Role == RoleRoot || cand == id {
					continue
				}
				if c.isStrictDescendant(id, cand) || c.nodes[id].Parent == cand {
					continue
				}
				targets = append(targets, cand)
			}
			if len(targets) == 0 {
				continue
			}
			into := targets[d.rng.Intn(len(targets))]

			sub := map[MessageID]bool{}
			c.collectSubtree(id, sub)
			before := map[MessageID]Message{}
			for nid := range sub {
				before[nid] = c.nodes[nid].Clone()
			}
			headBefore := c.Head

			res, err := c.Reparent(id, into)
			if err != nil {
				t.Fatalf("seed %d: reparent %s -> %s: %v", seed, id, into, err)
			}
			if res.Moved != len(sub) {
				t.Fatalf("seed %d: moved = %d, want %d", seed, res.Moved, len(sub))
			}
			if c.nodes[id].Parent != into {
				t.Fatalf("seed %d: %s parent = %s, want %s", seed, id, c.nodes[id].Parent, into)
			}
			if c.Head != headBefore {
				t.Fatalf("seed %d: head moved %s -> %s", seed, headBefore, c.Head)
			}
			for nid, want := range before {
				if !sameContent(want, c.nodes[nid]) {
					t.Fatalf("seed %d: moved node %s content changed", seed, nid)
				}
			}
			if err := c.Validate(); err != nil {
				t.Fatalf("seed %d: validate after reparent: %v", seed, err)
			}

			// 非法目标：Root 与自己/后代/当前父一律拒绝，且一条路牌都不多。
			countBefore := len(c.Detachments())
			bad := []MessageID{MessageID(c.ID), id}
			if kids := c.ChildIDs(id); len(kids) > 0 {
				bad = append(bad, kids[0])
			}
			bad = append(bad, c.nodes[id].Parent)
			for _, target := range bad {
				if _, err := c.Reparent(id, target); err == nil {
					t.Fatalf("seed %d: reparent %s -> illegal %s accepted", seed, id, target)
				}
			}
			if got := len(c.Detachments()); got != countBefore {
				t.Fatalf("seed %d: rejected reparents left %d extra detachments", seed, got-countBefore)
			}
			if err := c.Validate(); err != nil {
				t.Fatalf("seed %d: rejected path broke tree: %v", seed, err)
			}
		}
	}
}

// TestPropertyCarryEdgeTransfer Carry 边转移：被转移子树零拷贝、身份与内容不变，
// 仅直接孩子的 Parent 边指针改写；孙代及更深字节级不动（D2/D16）。
func TestPropertyCarryEdgeTransfer(t *testing.T) {
	useFixedClock(t)
	for seed := int64(1); seed <= 30; seed++ {
		d := &propDriver{rng: rand.New(rand.NewSource(seed))}
		c := New(NewID(), "carry")
		for i := d.rng.Intn(6) + 3; i > 0; i-- {
			d.step(t, c)
		}
		target := d.pickNode(c, false)
		if target == "" {
			continue
		}

		before := map[MessageID]Message{}
		for nid, m := range c.nodes {
			before[nid] = m.Clone()
		}
		direct := append([]MessageID{}, c.children[target]...)
		directSet := map[MessageID]bool{}
		moved := map[MessageID]bool{}
		for _, ch := range direct {
			directSet[ch] = true
			c.collectSubtree(ch, moved)
		}

		m, err := c.Revise(target, textParts("revised"), Carry)
		if err != nil {
			t.Fatalf("seed %d: revise carry: %v", seed, err)
		}

		// 路牌（D256）：搬了整批孩子就必有且只有一条，指向正确；没有孩子就一条也不该多。
		det := c.Detachments()
		if len(direct) == 0 {
			if len(det) != 0 {
				t.Fatalf("seed %d: carry without children recorded %d detachments", seed, len(det))
			}
		} else {
			if len(det) != 1 {
				t.Fatalf("seed %d: carry recorded %d detachments, want 1", seed, len(det))
			}
			d := det[0]
			if d.Anchor != target || d.NewHome != m.ID || d.Kind != DetachTransfer || d.Stale {
				t.Fatalf("seed %d: detachment = %+v, want %s -> %s (transfer, live)", seed, d, target, m.ID)
			}
			if !reflect.DeepEqual(d.Roots, direct) {
				t.Fatalf("seed %d: detachment roots = %v, want %v", seed, d.Roots, direct)
			}
		}

		// 零拷贝、身份不变：节点只多出新版本这一个。
		if len(c.nodes) != len(before)+1 {
			t.Fatalf("seed %d: nodes = %d, want %d (subtree copied or lost)", seed, len(c.nodes), len(before)+1)
		}
		for nid := range moved {
			got, ok := c.nodes[nid]
			if !ok {
				t.Fatalf("seed %d: moved node %s disappeared", seed, nid)
			}
			if !sameContent(before[nid], got) {
				t.Fatalf("seed %d: moved node %s content changed", seed, nid)
			}
			if directSet[nid] {
				if got.Parent != m.ID {
					t.Fatalf("seed %d: direct child %s parent = %s, want %s", seed, nid, got.Parent, m.ID)
				}
			} else if got.Parent != before[nid].Parent {
				t.Fatalf("seed %d: deep node %s re-parented", seed, nid)
			}
		}
		// 修订目标本身字节级不变（含 Parent）：成为旧版本叶子。
		if !reflect.DeepEqual(c.nodes[target], before[target]) {
			t.Fatalf("seed %d: revised target %s mutated", seed, target)
		}
		if err := c.Validate(); err != nil {
			t.Fatalf("seed %d: validate: %v", seed, err)
		}
	}
}

// TestPropertyCloneZeroSharing Clone 深拷贝性质（D96）：拷贝子树与原子树零共享——
// 全新 ID、内容与 CreatedAt 深相等、结构镜像；原子树（含 Parent 边）字节级不动。
func TestPropertyCloneZeroSharing(t *testing.T) {
	useFixedClock(t)
	for seed := int64(1); seed <= 30; seed++ {
		d := &propDriver{rng: rand.New(rand.NewSource(seed))}
		c := New(NewID(), "clone")
		for i := d.rng.Intn(6) + 3; i > 0; i-- {
			d.step(t, c)
		}
		target := d.pickNode(c, false)
		if target == "" {
			continue
		}

		before := map[MessageID]Message{}
		for nid, m := range c.nodes {
			before[nid] = m.Clone()
		}
		sub := map[MessageID]bool{}
		c.collectSubtree(target, sub)

		m, err := c.Revise(target, textParts("revised"), Clone)
		if err != nil {
			t.Fatalf("seed %d: revise clone: %v", seed, err)
		}

		// 原子树节点一个不少、一个不改（内容 + Parent 边）。
		for nid, want := range before {
			got, ok := c.nodes[nid]
			if !ok {
				t.Fatalf("seed %d: original node %s disappeared", seed, nid)
			}
			if got.Parent != want.Parent || !sameContent(want, got) {
				t.Fatalf("seed %d: original node %s rewritten", seed, nid)
			}
		}
		// 新增节点 = 新版本 + 子树拷贝（不含新版本自身恰为子树大小-1）；拷贝 ID 全新。
		copied := 0
		for nid := range c.nodes {
			if _, ok := before[nid]; !ok && nid != m.ID {
				if _, was := before[nid]; was {
					t.Fatalf("seed %d: copied node reuses old id %s", seed, nid)
				}
				copied++
			}
		}
		if copied != len(sub)-1 {
			t.Fatalf("seed %d: copied = %d, want %d", seed, copied, len(sub)-1)
		}
		// 并行遍历原子树与拷贝子树：结构镜像、内容与 CreatedAt 深相等（sameContent 覆盖）。
		var walk func(src, dst MessageID)
		walk = func(src, dst MessageID) {
			srcKids, dstKids := c.children[src], c.children[dst]
			if len(srcKids) != len(dstKids) {
				t.Fatalf("seed %d: copy fanout mismatch at %s (%d vs %d)", seed, src, len(srcKids), len(dstKids))
			}
			for i := range srcKids {
				if !sameCopy(c.nodes[srcKids[i]], c.nodes[dstKids[i]]) {
					t.Fatalf("seed %d: copied node %s content mismatch", seed, srcKids[i])
				}
				walk(srcKids[i], dstKids[i])
			}
		}
		walk(target, m.ID)

		if err := c.Validate(); err != nil {
			t.Fatalf("seed %d: validate: %v", seed, err)
		}
	}
}
