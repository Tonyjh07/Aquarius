package boot

// blobadmin.go 附件库占用与人工清理的装配实现（port.AttachmentAdmin，设置窗「存储」页）。
//
// 为什么在装配根而不是 blobfs：报告要有「谁在引用」，只有这一层同时拿得到会话树与附件
// 目录。blobfs 只管字节与文件名，不知道会话；会话树不知道文件在磁盘上占多少。
//
// 清理是**唯一一处用户点的删除**（启动 GC 自动跑，用户看不见）。两条纪律写在这里：
// 扫描与删除紧挨着做（中间不接用户操作），且不动最近写入的文件（见 blobSweepGrace）。

import (
	"context"
	"errors"
	"io"
	"net/http"
	"sort"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

const (
	// blobSweepGrace 人工清理不动写入时刻在这之内的文件。
	//
	// 刚入库的字节可能属于一条还没提交的消息（粘贴进来的图、正在上传的附件）：那一刻它
	// 确实没有任何会话引用，删掉会让那条消息发不出去。宽限期内宁可漏清，用户过一会儿
	// 再点一次即可。取值与 blobfs 里「临时文件视为残留」的门槛同一小时。
	blobSweepGrace = time.Hour
	// blobUsageEntries 明细表最多列多少条（按字节降序）。库里有几千个小文件时，这一页
	// 也不该变成一张列不完的表；总数与无引用数仍按全量算。
	blobUsageEntries = 50
	// blobUsageSessions 按会话排行最多列多少行（同上，多出来的只影响展示）。
	blobUsageSessions = 20
	// blobSniffBytes 无引用文件的类型靠首块字节嗅探；512 字节是 http.DetectContentType 的窗口。
	blobSniffBytes = 512
)

// blobFiles 附件库的磁盘面（blobfs.Store 实现）：列文件，以及按 keep 集与宽限期清理。
// 不进 port.AttachmentStore——只需要读写附件字节的适配器（识别、合成、摄取）不该被迫
// 实现目录巡检。
type blobFiles interface {
	Get(ctx context.Context, ref conversation.BlobRef) (io.ReadCloser, error)
	Files(ctx context.Context) ([]port.AttachmentFile, error)
	Sweep(ctx context.Context, keep map[string]bool, minAge time.Duration) (port.AttachmentSweep, error)
}

// blobAdmin 附件库占用与清理的装配实现。
type blobAdmin struct {
	store port.ConversationStore
	blobs blobFiles
}

var _ port.AttachmentAdmin = blobAdmin{}

// Usage 扫一遍全量会话 + 附件目录，合成占用报告。
func (a blobAdmin) Usage(ctx context.Context) (port.AttachmentUsage, error) {
	files, err := a.blobs.Files(ctx)
	if err != nil {
		return port.AttachmentUsage{}, err
	}
	refs, err := scanAttachmentRefs(ctx, a.store)
	if err != nil {
		return port.AttachmentUsage{}, err
	}
	disk := make(map[string]int64, len(files))
	usage := port.AttachmentUsage{Files: len(files)}
	entries := make([]port.AttachmentUsageEntry, 0, len(files))
	for _, f := range files {
		disk[f.Hash] = f.Size
		usage.Bytes += f.Size
		e := port.AttachmentUsageEntry{AttachmentFile: f}
		if ref, ok := refs.byHash[f.Hash]; ok {
			e.Name, e.MIME, e.Refs, e.FirstRef = ref.name, ref.mime, ref.refs, ref.first
			e.Sessions = len(ref.users)
		} else {
			// 无引用：宽限期内的另计——它们这次不会被删，混进「可清理」会让确认框说谎。
			if time.Since(f.Mod) < blobSweepGrace {
				usage.HeldFiles++
				usage.HeldBytes += f.Size
			} else {
				usage.OrphanFiles++
				usage.OrphanBytes += f.Size
			}
		}
		entries = append(entries, e)
	}
	// 树上有引用、盘上没有的文件（被手工删过 / 同步工具吃掉）：不计入库内总量，
	// 但仍出现在报告里——它是「引用完好、字节不在」的故障现场，藏起来就等于没发生。
	for h, ref := range refs.byHash {
		if _, ok := disk[h]; ok {
			continue
		}
		entries = append(entries, port.AttachmentUsageEntry{
			AttachmentFile: port.AttachmentFile{Hash: h, Size: ref.size},
			Name:           ref.name,
			MIME:           ref.mime,
			Refs:           ref.refs,
			Sessions:       len(ref.users),
			FirstRef:       ref.first,
		})
	}
	usage.Sessions = sumBySession(refs, disk)
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Size != entries[j].Size {
			return entries[i].Size > entries[j].Size
		}
		return entries[i].Hash < entries[j].Hash
	})
	if len(entries) > blobUsageEntries {
		entries = entries[:blobUsageEntries]
		usage.Truncated = true
	}
	for i := range entries {
		if entries[i].MIME == "" && entries[i].Sessions == 0 {
			entries[i].MIME = sniffMIME(a.blobs, entries[i].Hash)
		}
	}
	usage.Entries = entries
	return usage, nil
}

// Sweep 现扫现删：keep 集在删除之前一刻重算，不用页面上那份（可能已经旧了）。
func (a blobAdmin) Sweep(ctx context.Context) (port.AttachmentSweep, error) {
	refs, err := scanAttachmentRefs(ctx, a.store)
	if err != nil {
		return port.AttachmentSweep{}, err
	}
	return a.blobs.Sweep(ctx, refs.keep(), blobSweepGrace)
}

// sumBySession 按会话汇总引用到的字节（共享附件在每个会话里各计一次，按内容哈希去重）。
// 排序：字节降序，同额按标题。
func sumBySession(refs *attachmentRefs, disk map[string]int64) []port.AttachmentUsageSession {
	acc := make(map[conversation.ID]*port.AttachmentUsageSession)
	for h, ref := range refs.byHash {
		size := ref.size
		if size == 0 {
			size = disk[h]
		}
		for id := range ref.users {
			u := acc[id]
			if u == nil {
				u = &port.AttachmentUsageSession{ID: id, Title: refs.titles[id]}
				acc[id] = u
			}
			u.Files++
			u.Bytes += size
		}
	}
	out := make([]port.AttachmentUsageSession, 0, len(acc))
	for _, u := range acc {
		out = append(out, *u)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Bytes != out[j].Bytes {
			return out[i].Bytes > out[j].Bytes
		}
		return out[i].Title < out[j].Title
	})
	if len(out) > blobUsageSessions {
		out = out[:blobUsageSessions]
	}
	return out
}

// sniffMIME 无引用文件没有树上的类型，读首块字节判一次（只读 512 字节，不整份载入）。
// 读不出来就是空的——展示成「未知」比猜一个类型好。
func sniffMIME(blobs blobFiles, hash string) string {
	rc, err := blobs.Get(context.Background(), conversation.BlobRef{Hash: hash})
	if err != nil {
		return ""
	}
	defer rc.Close()
	buf := make([]byte, blobSniffBytes)
	n, err := io.ReadFull(rc, buf)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return ""
	}
	return http.DetectContentType(buf[:n])
}
