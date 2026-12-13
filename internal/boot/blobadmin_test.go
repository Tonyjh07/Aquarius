package boot

// blobadmin_test.go 附件库占用与人工清理（BLOBGC）：报告口径（总量 / 无引用 / 宽限期 /
// 按会话去重 / 首次引用时间）与清理边界（只删无引用、被引用的一个不少）。

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/adapter/blobfs"
	"github.com/Tonyjh07/Aquarius/internal/adapter/storejson"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// blobFixture 一套临时库：两个会话、两张图（其中一张两会话共用）、两个孤儿。
type blobFixture struct {
	admin   port.AttachmentAdmin
	blobs   *blobfs.Store
	shared  conversation.BlobRef
	private conversation.BlobRef
	old     conversation.BlobRef
	fresh   conversation.BlobRef
	entry   time.Time // 最早一次引用的时刻
}

func newBlobFixture(t *testing.T) blobFixture {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	store, err := storejson.New(filepath.Join(dir, "conversations"))
	if err != nil {
		t.Fatalf("storejson: %v", err)
	}
	blobs, err := blobfs.New(filepath.Join(dir, "attachments"))
	if err != nil {
		t.Fatalf("blobfs: %v", err)
	}
	f := blobFixture{admin: blobAdmin{store: store, blobs: blobs}, blobs: blobs}
	f.shared = mustBlob(t, blobs, "shared shot")
	f.private = mustBlob(t, blobs, "private shot")
	f.old = mustBlob(t, blobs, "old orphan")
	f.fresh = mustBlob(t, blobs, "fresh orphan")
	// 孤儿之一推到宽限期之外（真实运行时靠时间自然产生）。
	before := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(filepath.Join(dir, "attachments", f.old.Hash), before, before); err != nil {
		t.Fatalf("chtimes: %v", err)
	}

	f.entry = time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)
	// 会话 A：先引用共用图，再在更晚的节点上引用私有图。
	a := conversation.New("conv-a", "会话 A")
	appendPart(t, a, "a1", "conv-a", conversation.PartImage, &f.shared, f.entry)
	appendPart(t, a, "a2", "a1", conversation.PartImage, &f.private, f.entry.Add(time.Hour))
	if err := store.Save(ctx, a); err != nil {
		t.Fatalf("save a: %v", err)
	}
	// 会话 B：只引用共用图（同一张图两会话共用，去重后各算一次）。
	b := conversation.New("conv-b", "会话 B")
	appendPart(t, b, "b1", "conv-b", conversation.PartImage, &f.shared, f.entry.Add(2*time.Hour))
	if err := store.Save(ctx, b); err != nil {
		t.Fatalf("save b: %v", err)
	}
	return f
}

// TestBlobUsageReport 报告口径：总量含孤儿；无引用与宽限期分开计；按会话去重排行；
// 首次引用时间取最早那条。
func TestBlobUsageReport(t *testing.T) {
	t.Parallel()
	f := newBlobFixture(t)
	usage, err := f.admin.Usage(context.Background())
	if err != nil {
		t.Fatalf("usage: %v", err)
	}
	wantBytes := int64(len("shared shot") + len("private shot") + len("old orphan") + len("fresh orphan"))
	if usage.Files != 4 || usage.Bytes != wantBytes {
		t.Fatalf("总量 = %d 个 / %d 字节, want 4 个 / %d 字节", usage.Files, usage.Bytes, wantBytes)
	}
	if usage.OrphanFiles != 1 || usage.OrphanBytes != int64(len("old orphan")) {
		t.Fatalf("可清理 = %d 个 / %d 字节, want 1 个（宽限期内那个不算）", usage.OrphanFiles, usage.OrphanBytes)
	}
	if usage.HeldFiles != 1 || usage.HeldBytes != int64(len("fresh orphan")) {
		t.Fatalf("宽限期 = %d 个 / %d 字节, want 1 个", usage.HeldFiles, usage.HeldBytes)
	}
	// 会话 A 引用两张、会话 B 引用一张；A 排在前面。
	if len(usage.Sessions) != 2 {
		t.Fatalf("Sessions = %d 行, want 2", len(usage.Sessions))
	}
	a, b := usage.Sessions[0], usage.Sessions[1]
	if a.ID != "conv-a" || a.Files != 2 || b.ID != "conv-b" || b.Files != 1 {
		t.Fatalf("排行 = %+v", usage.Sessions)
	}
	if want := int64(len("shared shot") + len("private shot")); a.Bytes != want {
		t.Fatalf("会话 A 占用 = %d, want %d", a.Bytes, want)
	}
	if want := int64(len("shared shot")); b.Bytes != want {
		t.Fatalf("会话 B 占用 = %d, want %d（共享附件各算一次）", b.Bytes, want)
	}
	// 明细按字节降序；共用图的首次引用时间 = 最早那条，被两个会话共享。
	if len(usage.Entries) != 4 {
		t.Fatalf("Entries = %d 条, want 4", len(usage.Entries))
	}
	for i := 1; i < len(usage.Entries); i++ {
		if usage.Entries[i-1].Size < usage.Entries[i].Size {
			t.Fatalf("Entries 未按大小降序: %+v", usage.Entries)
		}
	}
	var shared port.AttachmentUsageEntry
	for _, e := range usage.Entries {
		if e.Hash == f.shared.Hash {
			shared = e
		}
	}
	if shared.Sessions != 2 || !shared.FirstRef.Equal(f.entry) {
		t.Fatalf("共用图 = %+v, want 2 个会话 / 首次引用 %v", shared, f.entry)
	}
	// 孤儿没有树上的名字与类型：类型靠字节嗅探补上，名字留空。
	for _, e := range usage.Entries {
		if e.Hash == f.old.Hash {
			if e.Name != "" || e.Sessions != 0 {
				t.Fatalf("孤儿条目 = %+v, want 无名无引用", e)
			}
			if e.MIME == "" {
				t.Fatal("孤儿条目应嗅探出类型")
			}
		}
	}
}

// TestBlobUsageCountsToolImages 工具产出的图片与附件分片同属引用：漏扫会让它被当成孤儿删掉。
func TestBlobUsageCountsToolImages(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	store, err := storejson.New(filepath.Join(dir, "conversations"))
	if err != nil {
		t.Fatalf("storejson: %v", err)
	}
	blobs, err := blobfs.New(filepath.Join(dir, "attachments"))
	if err != nil {
		t.Fatalf("blobfs: %v", err)
	}
	shot := mustBlob(t, blobs, "screen shot")
	c := conversation.New("conv-a", "会话 A")
	if err := c.AppendCommitted(conversation.Message{
		ID: "a1", Parent: "conv-a", Role: conversation.RoleAssistant,
		Content: []conversation.Part{{Kind: conversation.PartTool, Tool: &conversation.ToolPart{
			CallID: "c1", Name: "screen_capture",
			Result: &tool.Result{CallID: "c1", OK: true, Output: "shot",
				Images: []tool.ImageRef{{Hash: shot.Hash, MIME: shot.MIME, Name: shot.Name, Size: shot.Size}}},
		}}},
		CreatedAt: time.Now(),
	}); err != nil {
		t.Fatalf("append: %v", err)
	}
	if err := store.Save(ctx, c); err != nil {
		t.Fatalf("save: %v", err)
	}
	admin := blobAdmin{store: store, blobs: blobs}
	usage, err := admin.Usage(ctx)
	if err != nil {
		t.Fatalf("usage: %v", err)
	}
	if usage.OrphanFiles != 0 || usage.HeldFiles != 0 {
		t.Fatalf("工具图片应算被引用: %+v", usage)
	}
	if _, err := admin.Sweep(ctx); err != nil {
		t.Fatalf("sweep: %v", err)
	}
	if ok, _ := blobs.Stat(ctx, shot); !ok {
		t.Fatal("工具结果引用的图片被清理删掉了")
	}
}

// TestBlobSweepKeepsReferenced 清理只删无引用的旧文件；清理后报告跟着变。
func TestBlobSweepKeepsReferenced(t *testing.T) {
	t.Parallel()
	f := newBlobFixture(t)
	res, err := f.admin.Sweep(context.Background())
	if err != nil {
		t.Fatalf("sweep: %v", err)
	}
	if res.Files != 1 || res.Bytes != int64(len("old orphan")) {
		t.Fatalf("Sweep = %+v, want 1 个 / %d 字节", res, len("old orphan"))
	}
	for _, ref := range []conversation.BlobRef{f.shared, f.private} {
		if ok, _ := f.blobs.Stat(context.Background(), ref); !ok {
			t.Fatalf("被引用的附件 %s 被删了", ref.Name)
		}
	}
	if ok, _ := f.blobs.Stat(context.Background(), f.old); ok {
		t.Fatal("无引用的旧附件应删掉")
	}
	if ok, _ := f.blobs.Stat(context.Background(), f.fresh); !ok {
		t.Fatal("宽限期内的附件不该删")
	}
	usage, err := f.admin.Usage(context.Background())
	if err != nil {
		t.Fatalf("usage: %v", err)
	}
	if usage.OrphanFiles != 0 || usage.Files != 3 {
		t.Fatalf("清理后 = %d 个（无引用 %d）, want 3 个 / 0", usage.Files, usage.OrphanFiles)
	}
}

// TestBlobUsageReportsMissingBytes 树上有引用、盘上没有字节：仍出现在明细里（那是故障现场），
// 但不进库内总量。
func TestBlobUsageReportsMissingBytes(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	store, err := storejson.New(filepath.Join(dir, "conversations"))
	if err != nil {
		t.Fatalf("storejson: %v", err)
	}
	blobs, err := blobfs.New(filepath.Join(dir, "attachments"))
	if err != nil {
		t.Fatalf("blobfs: %v", err)
	}
	ref := mustBlob(t, blobs, "vanished")
	c := conversation.New("conv-a", "会话 A")
	appendPart(t, c, "a1", "conv-a", conversation.PartDoc, &ref, time.Now())
	if err := store.Save(ctx, c); err != nil {
		t.Fatalf("save: %v", err)
	}
	if err := os.Remove(filepath.Join(dir, "attachments", ref.Hash)); err != nil {
		t.Fatalf("remove: %v", err)
	}
	usage, err := (blobAdmin{store: store, blobs: blobs}).Usage(ctx)
	if err != nil {
		t.Fatalf("usage: %v", err)
	}
	if usage.Files != 0 || usage.Bytes != 0 {
		t.Fatalf("库内总量 = %d 个 / %d 字节, want 0", usage.Files, usage.Bytes)
	}
	if len(usage.Entries) != 1 || usage.Entries[0].Hash != ref.Hash || usage.Entries[0].Refs != 1 {
		t.Fatalf("缺字节的引用应出现在明细里: %+v", usage.Entries)
	}
	if usage.Entries[0].Size != ref.Size {
		t.Fatalf("明细大小取树上声明值 = %d, want %d", usage.Entries[0].Size, ref.Size)
	}
}

func mustBlob(t *testing.T, blobs *blobfs.Store, body string) conversation.BlobRef {
	t.Helper()
	ref, err := blobs.Put(context.Background(), bytes.NewReader([]byte(body)), "image/png", body+".png")
	if err != nil {
		t.Fatalf("put %s: %v", body, err)
	}
	return ref
}

func appendPart(t *testing.T, c *conversation.Conversation, id, parent string, kind conversation.PartKind,
	ref *conversation.BlobRef, at time.Time) {
	t.Helper()
	if err := c.AppendCommitted(conversation.Message{
		ID: conversation.MessageID(id), Parent: conversation.MessageID(parent), Role: conversation.RoleUser,
		Content:   []conversation.Part{{Kind: kind, Ref: ref}},
		CreatedAt: at,
	}); err != nil {
		t.Fatalf("append %s: %v", id, err)
	}
}
