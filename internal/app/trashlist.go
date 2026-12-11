package app

// trashlist.go 回收站只读快照（TRASHUI/D389）：与 sessionlist.go 同款反向端口与发布点。
//
// 为什么也做快照而不是让界面直接读盘：历史窗的帧循环不做 store I/O（D120§6.1），而且
// 回收站视图每帧要读一遍条目——目录里 0 条时 ReadDir 很便宜，条目多时会解码每个会话
// JSON，放帧里就是让滚动跟着读盘卡。

import (
	"context"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

var _ port.TrashLister = (*Session)(nil)

// trashSnapshot 回收站列表只读快照：一次整体重建、整体发布的**不可变**值。
type trashSnapshot struct {
	items []port.TrashEntry
}

// publishTrash 重建并原子发布回收站快照：由 ListTrash 汇总。
//
// 读失败保留上一版（与 sessions 同规则：宁可显示上一次的真实，也不空转）；
// 未接入回收站时发布空表——界面区分「未接入」靠的是端口为 nil，不是空表。
func (s *Session) publishTrash(ctx context.Context) {
	ts := s.trashStore()
	if ts == nil {
		s.trashSnap.Store(&trashSnapshot{})
		return
	}
	entries, err := ts.ListTrash(ctx, s.trashDir)
	if err != nil {
		return
	}
	s.trashSnap.Store(&trashSnapshot{items: entries})
}

// Trash 实现 port.TrashLister：读已发布的不可变快照，无锁——UI 每帧可调。
// 返回切片为快照内部数据，调用方只读、不得改写；尚未发布时返回 nil。
func (s *Session) Trash() []port.TrashEntry {
	snap := s.trashSnap.Load()
	if snap == nil {
		return nil
	}
	return snap.items
}
