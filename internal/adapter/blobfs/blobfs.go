// Package blobfs 实现 port.AttachmentStore（§4.2）：
//   - sha256 内容寻址，同内容只存一份（Put 去重）；
//   - 布局 <dir>/<hash>：磁盘只存内容字节，Name/MIME/Size 随 Part.Ref
//     存在于会话树（D17），无需元数据侧文件；
//   - GC 按 keep 引用集清扫（Prune 会话不立即删附件；装配根在启动时
//     扫描全部会话收集引用后调用）；
//   - 巡检面（Files / Sweep）供设置窗「存储」页列占用与人工清理：与启动 GC 同一套
//     判据，多两条前提——现列现删、不动写入不到一小时的字节（可能属于未发出的消息）。
package blobfs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

var _ port.AttachmentStore = (*Store)(nil)

// staleTemp 临时文件（Put 中断残留）视为可清扫的最长存活时间。
const staleTemp = time.Hour

// Store 附件库。
type Store struct {
	dir string
}

// New 创建附件库并确保目录存在。
func New(dir string) (*Store, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, errors.New("attachment directory must not be empty")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create attachment directory %s: %w", dir, err)
	}
	return &Store{dir: dir}, nil
}

// Put 流式写入并计算 sha256：同内容已存在则复用（去重），返回引用。
// ctx 取消即中断并清理临时文件。
func (s *Store) Put(ctx context.Context, r io.Reader, mime, name string) (conversation.BlobRef, error) {
	if err := ctx.Err(); err != nil {
		return conversation.BlobRef{}, err
	}
	tmp, err := os.CreateTemp(s.dir, ".put-*.tmp")
	if err != nil {
		return conversation.BlobRef{}, fmt.Errorf("create temporary file: %w", err)
	}
	tmpName := tmp.Name()
	drop := true
	defer func() {
		if drop {
			_ = os.Remove(tmpName)
		}
	}()

	h := sha256.New()
	buf := make([]byte, 32<<10)
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			_ = tmp.Close()
			return conversation.BlobRef{}, err
		}
		n, rerr := r.Read(buf)
		if n > 0 {
			if _, werr := tmp.Write(buf[:n]); werr != nil {
				_ = tmp.Close()
				return conversation.BlobRef{}, fmt.Errorf("write attachment: %w", werr)
			}
			_, _ = h.Write(buf[:n])
			total += int64(n)
		}
		if errors.Is(rerr, io.EOF) {
			break
		}
		if rerr != nil {
			_ = tmp.Close()
			return conversation.BlobRef{}, fmt.Errorf("read attachment input: %w", rerr)
		}
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		// 崩溃安全：不 Sync 就 rename 可能留下"哈希名与内容不符"的损坏文件
		//（Put 的去重与 Get 都不会再校验内容），宁可失败。
		return conversation.BlobRef{}, fmt.Errorf("flush attachment: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return conversation.BlobRef{}, fmt.Errorf("close temporary file: %w", err)
	}

	ref := conversation.BlobRef{
		Hash: hex.EncodeToString(h.Sum(nil)),
		MIME: mime,
		Name: name,
		Size: total,
	}
	final := filepath.Join(s.dir, ref.Hash)
	if _, err := os.Stat(final); err == nil {
		return ref, nil // 已存在同内容：去重，临时文件由 defer 清理
	}
	if err := os.Rename(tmpName, final); err != nil {
		// 并发 Put 同内容竞态：目标已在则视为成功。
		if _, serr := os.Stat(final); serr != nil {
			return conversation.BlobRef{}, fmt.Errorf("store attachment %s: %w", ref.Hash, err)
		}
		return ref, nil
	}
	drop = false
	return ref, nil
}

// Get 按引用打开附件内容（调用方负责 Close）。
func (s *Store) Get(_ context.Context, ref conversation.BlobRef) (io.ReadCloser, error) {
	p, err := s.pathOf(ref)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("attachment %.12s... (%s) does not exist", ref.Hash, ref.Name)
	}
	if err != nil {
		return nil, fmt.Errorf("open attachment: %w", err)
	}
	return f, nil
}

// Stat 附件是否存在；非法哈希报错（防路径穿越）。
func (s *Store) Stat(_ context.Context, ref conversation.BlobRef) (bool, error) {
	p, err := s.pathOf(ref)
	if err != nil {
		return false, err
	}
	if _, err := os.Stat(p); err == nil {
		return true, nil
	} else if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return false, fmt.Errorf("stat attachment: %w", err)
}

// GC 清扫 keep 之外的附件与过期临时文件。keep 的键为内容哈希（BlobRef.Hash）。
// 任一输入为 keep 未覆盖的活引用由调用方负责（装配根收集全量会话后才调用）。
func (s *Store) GC(_ context.Context, keep map[string]bool) error {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return fmt.Errorf("list attachment directory: %w", err)
	}
	var firstErr error
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if keep[name] {
			continue
		}
		p := filepath.Join(s.dir, name)
		if isHash(name) {
			if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) && firstErr == nil {
				firstErr = fmt.Errorf("remove stale attachment %s: %w", name, err)
			}
			continue
		}
		// 非哈希名 = Put 残留临时文件：只清过期的，避免误删进行中的写入。
		if fi, err := e.Info(); err == nil && time.Since(fi.ModTime()) > staleTemp {
			_ = os.Remove(p)
		}
	}
	return firstErr
}

// Files 列出库内已落盘的附件（只认哈希名；Put 进行中的临时文件不在内）。
// 设置窗「存储」页按它算总量与明细，界面拿到的是哈希与字节数，目录布局留在本层。
func (s *Store) Files(_ context.Context) ([]port.AttachmentFile, error) {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, fmt.Errorf("list attachment directory: %w", err)
	}
	out := make([]port.AttachmentFile, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !isHash(e.Name()) {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue // 列目录与取信息之间被删（并发清理），跳过
			}
			return nil, fmt.Errorf("stat attachment %s: %w", e.Name(), err)
		}
		out = append(out, port.AttachmentFile{Hash: e.Name(), Size: fi.Size(), Mod: fi.ModTime()})
	}
	return out, nil
}

// Sweep 人工清理（BLOBGC）：删 keep 之外、且写入时刻早于 minAge 的附件。
//
// 与启动时的 GC 两处不同，都是为了「进程正在跑」这个前提：
//   - **现列现删**，不接收外部传来的清单——扫描与删除之间用户可能又发了消息；
//   - **minAge 之内的不动**：刚入库的字节可能属于一条还没提交的消息（粘贴的图、正在
//     上传的附件），那一刻它确实没有引用，删掉就会让那条消息发不出去。
//
// 返回删掉的条数与字节（失败的逐个跳过，只报第一个错误）。
func (s *Store) Sweep(_ context.Context, keep map[string]bool, minAge time.Duration) (port.AttachmentSweep, error) {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return port.AttachmentSweep{}, fmt.Errorf("list attachment directory: %w", err)
	}
	var out port.AttachmentSweep
	var firstErr error
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !isHash(name) || keep[name] {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if firstErr == nil {
				firstErr = fmt.Errorf("stat stale attachment %s: %w", name, err)
			}
			continue
		}
		if minAge > 0 && time.Since(fi.ModTime()) < minAge {
			continue
		}
		if err := os.Remove(filepath.Join(s.dir, name)); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if firstErr == nil {
				firstErr = fmt.Errorf("remove stale attachment %s: %w", name, err)
			}
			continue
		}
		out.Files++
		out.Bytes += fi.Size()
	}
	return out, firstErr
}

// pathOf 引用 → 磁盘路径；哈希必须是 64 位小写 hex（防路径穿越）。
func (s *Store) pathOf(ref conversation.BlobRef) (string, error) {
	if !isHash(ref.Hash) {
		return "", fmt.Errorf("invalid attachment hash %q", ref.Hash)
	}
	return filepath.Join(s.dir, ref.Hash), nil
}

// isHash 判定 sha256 十六进制小写哈希。
func isHash(name string) bool {
	if len(name) != 64 {
		return false
	}
	_, err := hex.DecodeString(name)
	return err == nil && !strings.ContainsAny(name, "ABCDEF")
}
