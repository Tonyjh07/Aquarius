package port

import (
	"context"
	"io"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
)

// AttachmentStore 附件库端口：sha256 内容寻址、同内容只存一份、GC 按引用清扫（§4.2）。
// 引用值对象为 domain/conversation.BlobRef（D17）。
type AttachmentStore interface {
	Put(ctx context.Context, r io.Reader, mime, name string) (conversation.BlobRef, error)
	Get(ctx context.Context, ref conversation.BlobRef) (io.ReadCloser, error)
	Stat(ctx context.Context, ref conversation.BlobRef) (bool, error)
	GC(ctx context.Context, keep map[string]bool) error
}

// AttachmentFile 附件库里的一个文件（磁盘侧事实）：内容哈希、字节数、写入时刻。
type AttachmentFile struct {
	Hash string
	Size int64
	Mod  time.Time
}

// AttachmentUsageSession 占用排行的一行：一个会话引用到的附件合计。
// 共享附件在每个引用它的会话里各算一次，故各行之和可以大于库内总量。
type AttachmentUsageSession struct {
	ID    conversation.ID
	Title string
	Files int
	Bytes int64
}

// AttachmentUsageEntry 明细表的一行：一个附件文件加上它在树上的引用情况。
type AttachmentUsageEntry struct {
	AttachmentFile
	Name string // 树上的文件名；无引用 = 空
	MIME string // 树上的类型；无引用时由字节嗅探给出
	Refs int    // 树上的引用次数（附件分片与工具产出的图片各算一次）
	// Sessions 引用它的会话数（0 = 无引用，可清理）。
	Sessions int
	// FirstRef 最早一次引用的节点时刻；零值 = 从未被引用。
	FirstRef time.Time
}

// AttachmentUsage 附件库占用报告。Bytes/Files 是库内总量，OrphanBytes/OrphanFiles
// 是其中没有任何引用的部分（清理能释放的就是这一块）。
type AttachmentUsage struct {
	Bytes       int64
	Files       int
	OrphanBytes int64
	OrphanFiles int
	// HeldBytes/HeldFiles 同为无引用、但写入时刻在清理宽限期之内的部分：它们这次不会被
	// 删（可能属于一条还没发出的消息），故不计入上面两个数。
	HeldBytes int64
	HeldFiles int
	Sessions  []AttachmentUsageSession // 按字节降序
	Entries   []AttachmentUsageEntry   // 按字节降序，只给最大的前若干条
	// Truncated Entries 之外还有文件没列出来：只影响明细，不影响上面两个总量。
	Truncated bool
}

// AttachmentSweep 一次人工清理的结果。
type AttachmentSweep struct {
	Files int
	Bytes int64
}

// AttachmentAdmin 附件库的占用与人工清理面（设置窗「存储」页）。
//
// 与 AttachmentStore 分开：巡检要扫全量会话，而只读写附件字节的适配器（ASR、TTS、摄取）
// 不该被迫实现扫会话。用法见 §4.2、§5.5。
type AttachmentAdmin interface {
	// Usage 扫一遍全量会话与附件目录，给出占用与引用报告。
	Usage(ctx context.Context) (AttachmentUsage, error)
	// Sweep 删除当前没有任何引用的附件，返回释放的条数与字节。不可逆，调用方负责
	// 事前确认与事后告知；本方法只执行。
	Sweep(ctx context.Context) (AttachmentSweep, error)
}
