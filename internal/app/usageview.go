package app

// usageview.go 用量与成本视图的数据面（USAGEUI，P4-7）：port.UsageReader 的实现。
//
// 与 `/cost`（D302）的关系是**同一份算法两种呈现**，不是第二套统计：
//   - 会话行 = 当前路径上的用量，即 `/cost` 缺省视角与 `/usage` 的累计值；
//   - 本月行与分项 = 全部节点（含放弃分支），即 `/cost model` / `/cost day` 的口径。
// 两条口径的分工照抄存量：一条对话花了多少看路径，一笔钱花了多少看全部节点。
//
// **金额只读节点上已经记下的 `Usage.CostUSD`**（D205：写节点时由适配器按当时单价折算，
// 每百万 token）。不在这里再乘一遍 CostIn / CostOut：换价之后两边必然分家，而验收要求
// 界面与 `/cost` 的数字一致——同一笔钱不能有两个算法。
//
// 单价的缺省状态靠 `Uncosted` 表达：有 token 而金额为 0 = 那次生成时没有单价，展示侧写
// 「未折算」而不是 $0.0000（D205「没填不等于免费」）。

import (
	"context"
	"sort"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

var _ port.UsageReader = (*Session)(nil)

// ModelOwners 模型 → provider 名的离线映射（USAGEUI/P4-7；实现方是装配根）。
//
// 为什么不让 app 走 ModelCatalog.Models：那是一趟服务端 `/models` 往返，而分项只是把
// 已经记下的花费按商家归堆——离线可得的事不该依赖网络。表由启动期的
// `model.providers[].models[]` 建一次：认不出的模型（插件模型、运行中新写的 provider）
// 归到「未归属」，不猜。
type ModelOwners interface {
	// Owner 该模型的 provider 名；ok = false 表示这张表里没有它。
	Owner(model string) (name string, ok bool)
}

// usageMonth 本月窗口的起点（本地时区的当月 1 日零点）与标签（`2006-01`）。
//
// 用**本地时区**而不是 UTC：用户说「这个月花了多少」指的是他日历上的那个月；
// 与 `costByDay` 的本地日期分组同一条理由。
func usageMonth(now time.Time) (time.Time, string) {
	local := now.Local()
	start := time.Date(local.Year(), local.Month(), 1, 0, 0, 0, 0, local.Location())
	return start, local.Format("2006-01")
}

// Usage 实现 port.UsageReader：一次读盘汇总三块数。
//
// session 由调用方传（空 = 没有当前会话）：本方法跑在界面起的后台 goroutine 里，
// 读 `s.cur` 会与 `/switch` 换指针竞态（与 SearchConversations 同一条规矩）。
func (s *Session) Usage(ctx context.Context, session conversation.ID) (port.UsageSnapshot, error) {
	snap := port.UsageSnapshot{}
	if s.store == nil {
		return snap, nil
	}
	start, label := usageMonth(s.clock.Now())
	snap.MonthLabel = label
	sums, err := s.store.List(ctx)
	if err != nil {
		return snap, wrapSession("err.list_conversations", err)
	}
	cur := s.loadUsageConv(ctx, session)
	var sess, month costTally
	byOwner := map[string]*costTally{}
	seenCur := false
	for _, sm := range sums {
		// 本月一个节点都没有的会话不必读：UpdatedAt 是最后写入时刻，早于月初就不可能
		// 有落在本月的节点。当前会话单独载入过，窗口判断留给节点时间戳（本会话行不受限）。
		if sm.UpdatedAt.Before(start) && sm.ID != session {
			continue
		}
		c := cur
		if sm.ID != session {
			if c, err = s.store.Load(ctx, sm.ID); err != nil {
				continue // 单个会话读不出来不该让整份账失败（与 allMessages 同规则）
			}
		}
		if c == nil {
			continue
		}
		seenCur = seenCur || sm.ID == session
		usageAddMonth(start, c, &month, byOwner, s.ownerOf)
	}
	// 当前会话不在列表里（本次进程内新建、还没落盘）：它的本月部分仍要算进去，否则
	// 「本月」会漏掉正在说话的这段——用户看到的最刺眼的那种不一致。
	if cur != nil && !seenCur {
		usageAddMonth(start, cur, &month, byOwner, s.ownerOf)
	}
	if cur != nil {
		usageAddSession(cur, &sess)
	}
	snap.Session = usageGroupOf("", &sess)
	snap.Month = usageGroupOf("", &month)
	snap.Providers = usageSortedOwners(byOwner)
	return snap, nil
}

// loadUsageConv 按 ID 读当前会话；空 ID 或读不出来返回 nil（会话行退化为空账）。
func (s *Session) loadUsageConv(ctx context.Context, id conversation.ID) *conversation.Conversation {
	if id == "" {
		return nil
	}
	c, err := s.store.Load(ctx, id)
	if err != nil {
		return nil
	}
	return c
}

// usageAddSession 会话口径：只算**当前路径**上的节点（`/cost` 缺省视角）。
// 放弃分支上的花费不计入这一行——那是钱，不是这段对话。
func usageAddSession(c *conversation.Conversation, t *costTally) {
	for _, m := range c.Path() {
		t.add(m)
	}
}

// usageAddMonth 本月口径：全部节点（含放弃分支），只取落在窗口内的。
func usageAddMonth(start time.Time, c *conversation.Conversation, month *costTally,
	byOwner map[string]*costTally, ownerOf func(string) string) {
	for _, m := range c.Messages() {
		if m.CreatedAt.Before(start) || !hasUsage(m) {
			continue
		}
		month.add(m)
		key := ownerOf(m.Model)
		t := byOwner[key]
		if t == nil {
			t = &costTally{}
			byOwner[key] = t
		}
		t.add(m)
	}
}

// ownerOf 模型 → provider 名；没有映射表或表里没有它时返回空串（展示为「未归属」）。
func (s *Session) ownerOf(model string) string {
	if s.owners == nil {
		return ""
	}
	if name, ok := s.owners.Owner(model); ok {
		return name
	}
	return ""
}

// usageGroupOf tally → 端口值（Key 由调用方给）。
func usageGroupOf(key string, t *costTally) port.UsageGroup {
	return port.UsageGroup{
		Key: key, In: t.in, Out: t.out, CacheRead: t.cacheRead,
		CacheWrite: t.cacheWrite, CacheWrite5m: t.cacheWrite5m, CacheWrite1h: t.cacheWrite1h,
		Calls: t.calls, Money: moneyOf(t.money), Uncosted: t.uncosted,
	}
}

// usageSortedOwners 分项按花费降序（同额按输入降序），「未归属」垫底：分项表的用处是
// 「哪家最费钱」，第一行该是它；未归属是一个兜底桶，不是一家供应商。
//
// 多币种时「哪家最费钱」不可定义（见 sortCost），排序退到输入 token；「未归属」仍垫底。
func usageSortedOwners(byOwner map[string]*costTally) []port.UsageGroup {
	keys := make([]string, 0, len(byOwner))
	for k := range byOwner {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := byOwner[keys[i]], byOwner[keys[j]]
		if sa, sb := sortCost(a), sortCost(b); sa != sb {
			return sa > sb
		}
		if a.in != b.in {
			return a.in > b.in
		}
		if keys[i] == "" || keys[j] == "" {
			return keys[i] != "" // 空桶垫底
		}
		return keys[i] < keys[j]
	})
	out := make([]port.UsageGroup, 0, len(keys))
	for _, k := range keys {
		out = append(out, usageGroupOf(k, byOwner[k]))
	}
	return out
}
