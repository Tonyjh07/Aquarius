package uigui

// 「存储」页测试（BLOBGC）：自动扫一次 → 三段（总量 / 按会话 / 明细）行计划 → 清理要先
// 二次确认 → 确认后调一次 Sweep 并刷新报告。数据面是 port.AttachmentAdmin，扫描在后台
// goroutine 跑，故这里按帧推进直到回投落地（与生产同一路径）。

import (
	"context"
	"image"
	"strings"
	"sync"
	"testing"
	"time"

	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// fakeStorage port.AttachmentAdmin 的测试替身：记调用次数，返回预设报告。
type fakeStorage struct {
	mu      sync.Mutex
	usage   port.AttachmentUsage
	sweeps  int
	freed   port.AttachmentSweep
	scanErr error
}

func (s *fakeStorage) Usage(context.Context) (port.AttachmentUsage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.scanErr != nil {
		return port.AttachmentUsage{}, s.scanErr
	}
	return s.usage, nil
}

func (s *fakeStorage) Sweep(context.Context) (port.AttachmentSweep, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweeps++
	// 清理成功后库里的无引用部分就没了：报告跟着变（真实实现的语义）。
	s.usage.OrphanFiles, s.usage.OrphanBytes = 0, 0
	s.usage.Files -= s.freed.Files
	s.usage.Bytes -= s.freed.Bytes
	s.usage.Entries = s.usage.Entries[:len(s.usage.Entries)-s.freed.Files]
	return s.freed, nil
}

func (s *fakeStorage) sweepCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sweeps
}

// newStorageFixture 造一个「一个会话、两条明细、其中一个无引用」的报告。
func newStorageFixture() *fakeStorage {
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.Local)
	st := &fakeStorage{
		usage: port.AttachmentUsage{
			Bytes: 300, Files: 2, OrphanBytes: 100, OrphanFiles: 1,
			Sessions: []port.AttachmentUsageSession{
				{ID: "conv-a", Title: "会话 A", Files: 1, Bytes: 200},
			},
			Entries: []port.AttachmentUsageEntry{
				{AttachmentFile: port.AttachmentFile{Hash: fixedHash('a'), Size: 200}, Name: "photo.png", MIME: "image/png",
					Refs: 1, Sessions: 1, FirstRef: now},
				{AttachmentFile: port.AttachmentFile{Hash: fixedHash('b'), Size: 100}, MIME: "text/plain"},
			},
		},
		freed: port.AttachmentSweep{Files: 1, Bytes: 100},
	}
	return st
}

// fixedHash 造一个 64 位十六进制哈希（只用于展示与排序，不参与校验）。
func fixedHash(c byte) string { return strings.Repeat(string(c), 64) }

func storageUI(t *testing.T, admin port.AttachmentAdmin) (*UI, *settingsForm) {
	t.Helper()
	opts := Options{}
	if admin != nil {
		opts.Storage = admin
	}
	u := newHeadless(t, opts)
	f := newSettingsForm(u)
	f.page = pageStorage
	return u, f
}

// frame 画一帧设置窗（帧首会排空后台回投、触发本页的进入钩子）。
func storageFrame(t *testing.T, u *UI, f *settingsForm) {
	t.Helper()
	var ops op.Ops
	gtx := layout.Context{
		Ops:         &ops,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(600, 700)),
		Source:      new(input.Router).Source(),
	}
	settingsFrame(gtx, testTheme(), u, f)
}

// waitScan 推进若干帧直到后台扫描落地（生产里由 Invalidate 驱动下一帧）。
func waitScan(t *testing.T, u *UI, f *settingsForm) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		storageFrame(t, u, f)
		if f.stor.have && !f.stor.busy {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("扫描结果没有回投")
}

// TestStoragePageScansOnEnter 进入本页自动扫一次，三段行计划都铺出来；宽限期内那部分单列一行。
func TestStoragePageScansOnEnter(t *testing.T) {
	t.Parallel()
	st := newStorageFixture()
	st.usage.HeldFiles, st.usage.HeldBytes = 1, 50
	u, f := storageUI(t, st)
	waitScan(t, u, f)

	var sessions, entries, held int
	for _, r := range f.pageRows(pageStorage) {
		switch r.kind {
		case rowStorageSession:
			sessions++
		case rowStorageEntry:
			entries++
		case rowStorageHeld:
			held++
		}
	}
	if sessions != 1 || entries != 2 || held != 1 {
		t.Fatalf("行 = 会话 %d / 明细 %d / 宽限 %d, want 1 / 2 / 1", sessions, entries, held)
	}
	if got := f.stor.totalText(); got != i18n.Tf("ui.page.storage.value", "size", logFileSize(300), "n", 2) {
		t.Fatalf("总量 = %q", got)
	}
	if got := f.stor.orphanText(); got != i18n.Tf("ui.page.storage.value", "size", logFileSize(100), "n", 1) {
		t.Fatalf("可清理 = %q", got)
	}
}

// TestStoragePageBodyCoversRows 行渲染不 panic 且每一行都被本页认领（未认领由覆盖测试兜）。
func TestStoragePageBodyCoversRows(t *testing.T) {
	t.Parallel()
	st := newStorageFixture()
	st.usage.HeldFiles, st.usage.HeldBytes = 1, 50
	st.usage.Truncated = true
	u, f := storageUI(t, st)
	waitScan(t, u, f)
	storageFrame(t, u, f) // 整页真渲染一遍（含明细两行文字与按钮）
}

// TestStorageCleanNeedsConfirm 清理必须先过二次确认：点「清理」只展开确认块，点了「确认」
// 才真的调一次 Sweep，且反馈里报出释放的量。
func TestStorageCleanNeedsConfirm(t *testing.T) {
	t.Parallel()
	st := newStorageFixture()
	u, f := storageUI(t, st)
	waitScan(t, u, f)

	f.stor.clean.Click()
	storageFrame(t, u, f)
	if !f.stor.confirm {
		t.Fatal("点清理应先展开二次确认")
	}
	if st.sweepCount() != 0 {
		t.Fatal("确认之前不该删除任何东西")
	}

	f.stor.yes.Click()
	waitScan(t, u, f)
	if st.sweepCount() != 1 {
		t.Fatalf("Sweep 调用 %d 次, want 1", st.sweepCount())
	}
	if f.stor.confirm {
		t.Fatal("确认后应收起确认块")
	}
	want := i18n.Tf("ui.page.storage.done", "n", 1, "size", logFileSize(100))
	if f.stor.status != want {
		t.Fatalf("状态 = %q, want %q", f.stor.status, want)
	}
	if f.stor.usage.OrphanFiles != 0 {
		t.Fatalf("清理后报告应刷新: 无引用 %d 个", f.stor.usage.OrphanFiles)
	}
}

// TestStorageCleanCancelled 取消不动手。
func TestStorageCleanCancelled(t *testing.T) {
	t.Parallel()
	st := newStorageFixture()
	u, f := storageUI(t, st)
	waitScan(t, u, f)

	f.stor.clean.Click()
	storageFrame(t, u, f)
	f.stor.no.Click()
	storageFrame(t, u, f)
	if f.stor.confirm || st.sweepCount() != 0 {
		t.Fatalf("取消后 confirm = %v, sweeps = %d", f.stor.confirm, st.sweepCount())
	}
}

// TestStorageCleanNothingToDo 没有可清理项时点清理只给一句说明，不展开确认。
func TestStorageCleanNothingToDo(t *testing.T) {
	t.Parallel()
	st := newStorageFixture()
	st.usage.OrphanFiles, st.usage.OrphanBytes = 0, 0
	u, f := storageUI(t, st)
	waitScan(t, u, f)

	f.stor.clean.Click()
	storageFrame(t, u, f)
	if f.stor.confirm {
		t.Fatal("没有可清理项时不该展开确认")
	}
	if f.stor.status != i18n.T("ui.page.storage.clean_none") {
		t.Fatalf("状态 = %q", f.stor.status)
	}
}

// TestStorageUnwired 未接线：本页只给一行说明，帧照常画完。
func TestStorageUnwired(t *testing.T) {
	t.Parallel()
	u, f := storageUI(t, nil)
	storageFrame(t, u, f)
	got := false
	for _, r := range f.pageRows(pageStorage) {
		if r.kind == rowStorageEmpty && r.text == i18n.T("ui.common.unwired") {
			got = true
		}
	}
	if !got {
		t.Fatal("未接线时应有占位说明")
	}
	if f.stor.have {
		t.Fatal("未接线不应有报告")
	}
}
