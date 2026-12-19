package conversation

import (
	"errors"
	"fmt"
	"sort"

	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
)

// checkNodeShape 校验单个节点的形态约束（与树无关）：
// 空 ID、Root/非 Root 的 Parent 规则、思考/工具分片仅 assistant 可携带（D42/D95）、
// 工具分片 CallID 非空且节点内唯一、Result.CallID 与分片一致（D95）、
// Source/Trust/Trigger 仅 inject 节点可携带（D150/D170）。
// D95 后无跨节点引用检查——调用与结果同片，不存在失联。
func checkNodeShape(m Message) error {
	if m.ID == "" {
		return fmt.Errorf("%w: empty id", ErrInvalidNode)
	}
	// D150/D170：Source/Trust/Trigger 是注入节点专有字段，防未来某条路径把这三个字段写到别的角色上。
	if m.Role != RoleInject && (m.Source != "" || m.Trigger || m.Trust != TrustExternal) {
		return fmt.Errorf("node %q: %w: source/trust/trigger only allowed on inject message", m.ID, ErrInvalidNode)
	}
	if m.Role == RoleRoot {
		// Root 即会话（D19）：唯一空 Parent、空内容、无生成痕迹节点。
		if m.Parent != "" {
			return fmt.Errorf("node %q: %w: root must have empty parent", m.ID, ErrInvalidNode)
		}
		if len(m.Content) > 0 || m.Model != "" || m.Outcome != "" || m.Usage != (Usage{}) {
			return fmt.Errorf("node %q: %w: root must be an empty message", m.ID, ErrInvalidNode)
		}
		return nil
	}
	if m.Parent == "" {
		return fmt.Errorf("node %q: %w: non-root node requires a parent", m.ID, ErrInvalidNode)
	}
	if m.Role != RoleUser && m.Role != RoleAssistant && m.Role != RoleSystem && m.Role != RoleInject {
		return fmt.Errorf("node %q: %w: unknown role %q", m.ID, ErrInvalidNode, m.Role)
	}
	if err := validateContentParts(m); err != nil {
		return err
	}
	// 思考块签名（D175）只属于思考分片：写错位置（如文本分片带上签名）说明适配器接线有误，
	// 静默忽略会让「签名明明写了却没生效」变成难以定位的问题。
	for _, p := range m.Content {
		if p.Signature != "" && p.Kind != PartThinking {
			return fmt.Errorf("node %q: %w: signature only allowed on thinking part (kind %q)", m.ID, ErrInvalidNode, p.Kind)
		}
	}
	// 工具分片：CallID 节点内唯一且非空、工具名非空、Result.CallID 与分片一致（D95）。
	seen := map[string]bool{}
	for _, p := range m.Content {
		if p.Kind != PartTool {
			continue
		}
		tp := p.Tool
		if tp == nil {
			return fmt.Errorf("node %q: %w: tool part missing payload", m.ID, ErrInvalidNode)
		}
		if tp.CallID == "" {
			return fmt.Errorf("node %q: %w: empty tool call id", m.ID, ErrInvalidNode)
		}
		if tp.Name == "" {
			return fmt.Errorf("node %q: %w: empty tool name", m.ID, ErrInvalidNode)
		}
		if seen[tp.CallID] {
			return fmt.Errorf("node %q: %w: duplicate tool call id %q", m.ID, ErrInvalidNode, tp.CallID)
		}
		seen[tp.CallID] = true
		if tp.Result != nil && tp.Result.CallID != tool.CallID(tp.CallID) {
			return fmt.Errorf("node %q: %w: tool result call id %q does not match part %q",
				m.ID, ErrInvalidNode, tp.Result.CallID, tp.CallID)
		}
	}
	// 服务端工具块（D310）：载荷不能空、原文不能空。原文是回传的唯一依据——空原文
	// 传出去就是一具空壳，服务端只会当作没读过，问题要到下一轮才发现。
	for _, p := range m.Content {
		if p.Kind != PartServer {
			continue
		}
		if p.Server == nil {
			return fmt.Errorf("node %q: %w: server part missing payload", m.ID, ErrInvalidNode)
		}
		if len(p.Server.Raw) == 0 {
			return fmt.Errorf("node %q: %w: server part missing raw block", m.ID, ErrInvalidNode)
		}
	}
	return nil
}

// validateContentParts 校验分片种类与角色、注入载荷的归属（D42/D95/D310/INJECT）：
// 思考、工具、服务端工具块与轮内注入分片仅 assistant 可携带；注入节点正文与轮内注入分片
// 内层走同一份 ValidateInjectParts；assistant 节点至少要有一个非注入分片。
func validateContentParts(m Message) error {
	if m.Role != RoleAssistant {
		for _, p := range m.Content {
			switch p.Kind {
			case PartThinking:
				return fmt.Errorf("node %q: %w: thinking part only allowed on assistant message", m.ID, ErrInvalidNode)
			case PartTool:
				return fmt.Errorf("node %q: %w: tool part only allowed on assistant message", m.ID, ErrInvalidNode)
			case PartServer:
				return fmt.Errorf("node %q: %w: server part only allowed on assistant message", m.ID, ErrInvalidNode)
			case PartInject:
				return fmt.Errorf("node %q: %w: inject part only allowed on assistant message", m.ID, ErrInvalidNode)
			}
		}
		if m.Role == RoleInject {
			if err := ValidateInjectParts(m.Content); err != nil {
				return fmt.Errorf("node %q: %w: %v", m.ID, ErrInvalidNode, err)
			}
		}
		for _, p := range m.Content {
			if p.Inject != nil && p.Kind != PartInject {
				return fmt.Errorf("node %q: %w: inject payload only allowed on inject part", m.ID, ErrInvalidNode)
			}
		}
		return nil
	}
	hasNonInject := false
	for _, p := range m.Content {
		if p.Kind == PartInject {
			if err := validateInjectPartPayload(m.ID, p); err != nil {
				return err
			}
			continue
		}
		if p.Inject != nil {
			return fmt.Errorf("node %q: %w: inject payload only allowed on inject part", m.ID, ErrInvalidNode)
		}
		hasNonInject = true
	}
	if !hasNonInject && hasInjectPart(m.Content) {
		return fmt.Errorf("node %q: %w: assistant message with only inject parts", m.ID, ErrInvalidNode)
	}
	return nil
}

// ValidateInjectParts 校验一组待注入内容分片的形态（D150/INJECT）：只允许
// text/image/audio/doc，禁 thinking/tool/server/inject；供外部生产者（工具/MCP/轮询器）
// 在**入队前**当场拒掉坏包——不必先改树再回滚。空包由调用方按语义拒，此处不判空。
func ValidateInjectParts(parts []Part) error {
	for _, p := range parts {
		if !validInjectContentKind(p.Kind) {
			return fmt.Errorf("%w: inject content kind %q not allowed", ErrInvalidNode, p.Kind)
		}
		if p.Signature != "" {
			return fmt.Errorf("%w: signature not allowed on inject content (kind %q)", ErrInvalidNode, p.Kind)
		}
		if p.Inject != nil {
			return fmt.Errorf("%w: nested inject part not allowed", ErrInvalidNode)
		}
	}
	return nil
}

// validInjectContentKind 注入内容（RoleInject 节点正文与 PartInject 内层分片）允许的分片种类。
func validInjectContentKind(k PartKind) bool {
	switch k {
	case PartText, PartImage, PartAudio, PartDoc:
		return true
	}
	return false
}

func hasInjectPart(parts []Part) bool {
	for _, p := range parts {
		if p.Kind == PartInject {
			return true
		}
	}
	return false
}

// validateInjectPartPayload 校验 assistant 节点里的单个注入分片：载荷非空、内层分片合法且非空。
func validateInjectPartPayload(id MessageID, p Part) error {
	if p.Inject == nil {
		return fmt.Errorf("node %q: %w: inject part missing payload", id, ErrInvalidNode)
	}
	if len(p.Inject.Parts) == 0 {
		return fmt.Errorf("node %q: %w: inject part has no content", id, ErrInvalidNode)
	}
	if err := ValidateInjectParts(p.Inject.Parts); err != nil {
		return fmt.Errorf("node %q: %w: %v", id, ErrInvalidNode, err)
	}
	return nil
}

// Validate 整树自检：不变量 1（树合法：唯一实根、双向一致、无环、Head 在树）必须恒成立，
// 另查结构元数据一致性（RevisedFrom 两端存在且无环、Detachments 三端存在、Children 父节点存在）。
// 不变量 2（节点不可变）由操作 API 保证，性质测试以快照比对守护（§11）。
// 旧不变量 2"存在性引用"随 D95 Tool as Part 取消：调用与结果同片，无跨节点引用。
func (c *Conversation) Validate() error {
	var errs []error

	kidsOf := map[MessageID]map[MessageID]bool{}
	for pid, kids := range c.children {
		set := map[MessageID]bool{}
		for _, k := range kids {
			if set[k] {
				errs = append(errs, fmt.Errorf("invariant tree: duplicate child edge %q -> %q", pid, k))
			}
			set[k] = true
		}
		kidsOf[pid] = set
		if pid != "" {
			if _, ok := c.nodes[pid]; !ok {
				errs = append(errs, fmt.Errorf("invariant tree: children key %q not in tree", pid))
			}
		}
	}

	// 不变量 1：唯一实根（D19）——Root 即会话：ID = 会话 ID、Role = root、Parent = ""。
	rootID := MessageID(c.ID)
	if root, ok := c.nodes[rootID]; !ok {
		errs = append(errs, fmt.Errorf("invariant tree: root %q missing", rootID))
	} else if root.Role != RoleRoot {
		errs = append(errs, fmt.Errorf("invariant tree: node %q must have role root, got %q", rootID, root.Role))
	}
	for nid, m := range c.nodes {
		if m.Role == RoleRoot && nid != rootID {
			errs = append(errs, fmt.Errorf("invariant tree: stray root-role node %q", nid))
		}
		if m.Parent == "" && nid != rootID {
			errs = append(errs, fmt.Errorf("invariant tree: node %q has empty parent but is not root", nid))
		}
	}
	if top := c.children[""]; len(top) != 1 || top[0] != rootID {
		errs = append(errs, fmt.Errorf("invariant tree: children[\"\"] = %v, want exactly [%q]", top, rootID))
	}

	for nid, m := range c.nodes {
		if m.ID != nid {
			errs = append(errs, fmt.Errorf("invariant immutable: node key %q holds message %q", nid, m.ID))
		}
		errs = append(errs, c.nodeInvariantErrors(nid, m, kidsOf)...)
	}

	// 不变量 1：Head 属于树（初始 = Root；空串即旧格式残留，D19 无空串特例）。
	if c.Head == "" {
		errs = append(errs, errors.New("invariant tree: empty head (legacy format)"))
	} else if _, ok := c.nodes[c.Head]; !ok {
		errs = append(errs, fmt.Errorf("invariant tree: head %q not in tree", c.Head))
	}

	// 版本链元数据：两端都在树中。
	for newID, oldID := range c.revisedFrom {
		if _, ok := c.nodes[newID]; !ok {
			errs = append(errs, fmt.Errorf("metadata: revised_from key %q not in tree", newID))
		}
		if _, ok := c.nodes[oldID]; !ok {
			errs = append(errs, fmt.Errorf("metadata: revised_from %q -> %q: old node not in tree", newID, oldID))
		}
	}
	errs = append(errs, c.editionCycleErrors()...)

	// 溯源路牌元数据：锚点、新位置、每个被搬的子树根都必须在树中。陈旧（根已不在新位置下）
	// 不在这里报——那是记录过时，不是树坏，Detachments() 现算 Stale。
	for i, d := range c.detached {
		if _, ok := c.nodes[d.Anchor]; !ok {
			errs = append(errs, fmt.Errorf("metadata: detachment %d anchor %q not in tree", i, d.Anchor))
		}
		if _, ok := c.nodes[d.NewHome]; !ok {
			errs = append(errs, fmt.Errorf("metadata: detachment %d new home %q not in tree", i, d.NewHome))
		}
		for _, r := range d.Roots {
			if _, ok := c.nodes[r]; !ok {
				errs = append(errs, fmt.Errorf("metadata: detachment %d root %q not in tree", i, r))
			}
		}
	}

	return errors.Join(errs...)
}

// nodeInvariantErrors 校验单个节点的形态与结构边：形态不过时直接返回，不再查边。
func (c *Conversation) nodeInvariantErrors(nid MessageID, m Message, kidsOf map[MessageID]map[MessageID]bool) []error {
	if err := checkNodeShape(m); err != nil {
		return []error{err}
	}
	var errs []error
	// 不变量 1：Parent/Children 双向一致。
	if !kidsOf[m.Parent][nid] {
		errs = append(errs, fmt.Errorf("invariant tree: missing child edge %q -> %q", m.Parent, nid))
	}
	for k := range kidsOf[nid] {
		km, ok := c.nodes[k]
		if !ok {
			errs = append(errs, fmt.Errorf("invariant tree: edge %q -> %q points outside tree", nid, k))
			continue
		}
		if km.Parent != nid {
			errs = append(errs, fmt.Errorf("invariant tree: edge %q -> %q but child parent is %q", nid, k, km.Parent))
		}
	}
	// 不变量 1：无环（沿 Parent 上溯）。
	seen := map[MessageID]bool{nid: true}
	for cur := m.Parent; cur != ""; {
		if seen[cur] {
			errs = append(errs, fmt.Errorf("invariant tree: cycle through node %q", nid))
			break
		}
		seen[cur] = true
		p, ok := c.nodes[cur]
		if !ok {
			errs = append(errs, fmt.Errorf("invariant tree: node %q has dangling parent %q", nid, cur))
			break
		}
		cur = p.Parent
	}
	return errs
}

// editionCycleErrors 校验版本链无环（D255）：`revisedFrom` 是「新 → 旧」的单出边函数图，
// 沿链上溯要么落到一个非修订节点（链尾）、要么停在树外（已由端点检查报过），要么绕回自己。
// 绕回就是环——「A 是 B 的新版本、B 又是 A 的新版本」，两端都在树里、结构边也完全合法，
// 只有链本身是坏的。
//
// `Revise` 自己造不出环（新节点 ID 全新、旧节点必然更早存在），但两条路径能把环带进来：
// 读盘时文件被手工改过，以及改父之后跨父版本链与结构边不再同父（D255 允许并存）。成环的链
// 会让「沿版本链找上游」永远走不到头，所以在此兜住。
//
// 同一个环只报一次：从环上最小 ID 起步排序遍历，报过就把整条路径标记为已检查。
func (c *Conversation) editionCycleErrors() []error {
	if len(c.revisedFrom) == 0 {
		return nil
	}
	starts := make([]MessageID, 0, len(c.revisedFrom))
	for id := range c.revisedFrom {
		starts = append(starts, id)
	}
	sort.Slice(starts, func(i, j int) bool { return starts[i] < starts[j] })

	done := make(map[MessageID]bool, len(starts))
	var errs []error
	for _, start := range starts {
		if done[start] {
			continue
		}
		onPath := map[MessageID]bool{}
		cur := start
		for {
			old, ok := c.revisedFrom[cur]
			if !ok {
				break
			}
			if old == cur || onPath[old] {
				errs = append(errs, fmt.Errorf("metadata: revised_from cycle through %q -> %q", cur, old))
				break
			}
			onPath[cur] = true
			cur = old
		}
		done[start] = true
		done[cur] = true // 断在环上时 cur 是环的入口，下一轮从环的入口起步会重复报同一个环
		for id := range onPath {
			done[id] = true
		}
	}
	return errs
}
