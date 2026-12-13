// Package draftfs 输入草稿的磁盘形式（DRAFT/D397）：`<profile>/drafts/<会话 ID>.txt`，
// 一个会话一份，内容就是输入框里的原文。
//
// 为什么一份一个文件、而不是一张总表：写一份不碰别的会话，崩也只会崩这一份；一张总表
// 每次保存都要重写全部会话的草稿，写到一半断电就是全丢。
//
// 四条规则：
//   - **原子写**（临时文件 + rename）：半截文件读出来会是半截 UTF-8，恢复进输入框就是
//     一堆乱码，比没有草稿更糟；
//   - **空即删**：发送成功、或者用户把字全删了，草稿文件就该消失，不留空文件；
//   - **ID 当不可信输入**：拼接路径的字符串一律先过白名单，越界即报错——草稿文件写到
//     profile 目录外面是最坏的一种事故；
//   - **启动清一遍**：超期（30 天没写过）与超量（超过 200 份）的丢掉。会话删了草稿不会
//     跟着删（那一层看不到这里），只能靠这条兜住。
package draftfs

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
)

const (
	// MaxBytes 单份草稿的落盘上限。再长的正文该走附件，而不是靠草稿抢救；把几兆的
	// 粘贴内容每停顿一次就写一遍盘，代价也不对等。
	MaxBytes = 256 << 10
	// keep 最多保留的份数（按最后写入时间，新的留）。
	keep = 200
	// stale 超过这个时长没写过的草稿，启动时丢掉。
	stale = 30 * 24 * time.Hour
	// suffix 草稿文件后缀。目录里只认这个后缀，别的文件不碰。
	suffix = ".txt"
)

// ErrBadID 会话 ID 不能当文件名用（空、过长、含路径分隔符或别的字符）。
var ErrBadID = errors.New("draftfs: invalid session id")

// ErrTooLarge 草稿超过 MaxBytes：不落盘，由调用方决定要不要告诉用户。
var ErrTooLarge = errors.New("draftfs: draft too large")

// Store 一个 profile 的草稿目录。并发安全：界面的保存与退出时的落盘在同一把锁下。
type Store struct {
	dir string
	mu  sync.Mutex
}

// Open 打开（并按需创建）草稿目录，顺手清一遍超期与超量的旧草稿。目录建不出来时
// 每次操作都报错，但不在这里挡启动——草稿丢了是小事，起不来才是大事。
func Open(dir string) *Store {
	s := &Store{dir: dir}
	s.prune()
	return s
}

// Load 读一份草稿。没有这份草稿返回空串而不是错误：那是常态，不是异常。
func (s *Store) Load(id conversation.ID) (string, error) {
	path, err := s.path(id)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	if len(data) > MaxBytes {
		return "", nil // 手改大过上限的文件当没有：读进来也存不回去
	}
	return string(data), nil
}

// Save 写一份草稿（原子替换）。空文本等价于 Clear。
func (s *Store) Save(id conversation.ID, text string) error {
	if strings.TrimSpace(text) == "" {
		return s.Clear(id)
	}
	if len(text) > MaxBytes {
		return ErrTooLarge
	}
	path, err := s.path(id)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	// 临时文件与正式文件同目录：跨盘 rename 不是原子操作，而这里要的正是原子。
	tmp, err := os.CreateTemp(s.dir, "*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.WriteString(text); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}

// Clear 删掉一份草稿。本来就没有也算成功（发送后清理会重复调到）。
func (s *Store) Clear(id conversation.ID) error {
	path, err := s.path(id)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// path 会话 ID → 磁盘路径；ID 必须是白名单字符（ULID 命中，别的挡在门外）。
func (s *Store) path(id conversation.ID) (string, error) {
	name := string(id)
	if name == "" || len(name) > 64 {
		return "", fmt.Errorf("%w: %q", ErrBadID, name)
	}
	for _, r := range name {
		ok := r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r == '-' || r == '_'
		if !ok {
			return "", fmt.Errorf("%w: %q", ErrBadID, name)
		}
	}
	return filepath.Join(s.dir, name+suffix), nil
}

// prune 启动时清旧草稿：超期的全丢；还超量就按最后写入时间从旧到新丢到 keep 份为止。
// 任何一步失败都算了——草稿目录里多几个文件不影响对话。
func (s *Store) prune() {
	ents, err := os.ReadDir(s.dir)
	if err != nil {
		return
	}
	type rec struct {
		name string
		mod  time.Time
	}
	var files []rec
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), suffix) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if now.Sub(info.ModTime()) > stale {
			_ = os.Remove(filepath.Join(s.dir, e.Name()))
			continue
		}
		files = append(files, rec{name: e.Name(), mod: info.ModTime()})
	}
	if len(files) <= keep {
		return
	}
	sort.Slice(files, func(i, j int) bool { return files[i].mod.After(files[j].mod) })
	for _, f := range files[keep:] {
		_ = os.Remove(filepath.Join(s.dir, f.name))
	}
}
