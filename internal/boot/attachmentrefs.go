package boot

// attachmentrefs.go 全量会话的附件引用扫描（§4.2）：启动 GC 的 keep 集与设置窗「存储」页
// 的占用报告出自同一次扫描。
//
// 为什么只有这一份实现：漏扫一类引用（工具产出的图片就是一类）的后果不是数字不准，而是
// **下一次清理会把活附件删掉**——树里的引用还在，字节没了。两处各写一遍迟早只改一处，
// 所以「哪些算引用」在这里定死，别处只消费结果。

import (
	"context"
	"fmt"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// blobFact 一次引用带来的最小元数据（附件分片与工具产出的图片同形）。
type blobFact struct {
	Hash string
	MIME string
	Name string
	Size int64
}

// attachmentRef 一个哈希在本次扫描里的引用事实。
type attachmentRef struct {
	name  string
	mime  string
	size  int64
	refs  int
	first time.Time
	// users 引用它的会话；共享附件（同一张图被两个会话用过）在这里有两个成员。
	users map[conversation.ID]bool
}

// attachmentRefs 一次全量扫描的结果。
type attachmentRefs struct {
	byHash map[string]*attachmentRef
	titles map[conversation.ID]string
}

// keep 引用集合（启动 GC 与人工清理的 keep 集）。
func (r *attachmentRefs) keep() map[string]bool {
	out := make(map[string]bool, len(r.byHash))
	for h := range r.byHash {
		out[h] = true
	}
	return out
}

// scanAttachmentRefs 扫描全部会话树收集附件引用。
// 任一会话加载失败即返回错误——引用集不完整时清扫会误删活附件，调用方据此跳过。
func scanAttachmentRefs(ctx context.Context, store port.ConversationStore) (*attachmentRefs, error) {
	sums, err := store.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", i18n.T("cmd.asm.err.list_sessions"), err)
	}
	out := &attachmentRefs{
		byHash: make(map[string]*attachmentRef),
		titles: make(map[conversation.ID]string, len(sums)),
	}
	for _, sm := range sums {
		c, err := store.Load(ctx, sm.ID)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", i18n.Tf("cmd.asm.err.load_session", "id", sm.ID), err)
		}
		out.titles[sm.ID] = sm.Title
		for _, m := range c.Snapshot().Nodes {
			for _, p := range m.Content {
				if p.Ref != nil {
					out.add(blobFact{Hash: p.Ref.Hash, MIME: p.Ref.MIME, Name: p.Ref.Name, Size: p.Ref.Size},
						sm.ID, m.CreatedAt)
				}
				// 工具产出的图片（D169）：字节同样在附件库，引用挂在工具结果里。
				// 漏扫这里，下一次启动 GC 会把刚读过的图片删掉，而会话树里的
				// 引用还在——模型再被问起同一张图时会拿到「附件不存在」。
				if p.Tool != nil && p.Tool.Result != nil {
					for _, img := range p.Tool.Result.Images {
						out.add(blobFact{Hash: img.Hash, MIME: img.MIME, Name: img.Name, Size: img.Size},
							sm.ID, m.CreatedAt)
					}
				}
			}
		}
	}
	return out, nil
}

// add 记一次引用。同一哈希的多条引用里，名字与类型取第一个非空值——它们来自同一份字节，
// 只有「谁先写进树」的差别。
func (r *attachmentRefs) add(f blobFact, session conversation.ID, at time.Time) {
	if f.Hash == "" {
		return
	}
	ref := r.byHash[f.Hash]
	if ref == nil {
		ref = &attachmentRef{users: make(map[conversation.ID]bool, 1)}
		r.byHash[f.Hash] = ref
	}
	ref.refs++
	if ref.name == "" {
		ref.name = f.Name
	}
	if ref.mime == "" {
		ref.mime = f.MIME
	}
	if ref.size == 0 {
		ref.size = f.Size
	}
	// 首次引用时间 = 最早那一条引用它的节点时刻；零值时刻（旧节点没写）不参与取小，
	// 否则会显示成 0001 年。
	if !at.IsZero() && (ref.first.IsZero() || at.Before(ref.first)) {
		ref.first = at
	}
	ref.users[session] = true
}
