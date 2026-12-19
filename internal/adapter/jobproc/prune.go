package jobproc

// prune.go 任务日志滚动清理（TASK）：任务日志按份数与天数保留，避免 jobs 目录
// 随长期使用无限增长。清理只在启动建表时与任务收尾后做，跳过仍在跑的任务与
// 台账里尚未收尾的日志（那些还要给对账报告读尾部）。

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

const (
	// defaultLogMaxFiles 默认保留最近多少份任务日志。
	defaultLogMaxFiles = 200
	// defaultLogMaxAge 默认保留多少天内的任务日志。
	defaultLogMaxAge = 7 * 24 * time.Hour
)

// logPruneCandidate 一份可清理候选（含受保护标记，排序按修改时间新→旧）。
type logPruneCandidate struct {
	path      string
	mod       time.Time
	protected bool
}

// pruneLogs 清理超过份数上限或天数上限的旧任务日志；保护运行中任务与台账条目的
// 日志（那些还要给对账报告与实时输出读）。已终态任务的日志不保护——过旧或超份数
// 即删，并同步移除其任务记录、通知任务表变更（历史保留到此为止）。
// 失败静默（清理是维护动作，不该影响任务）。
func (m *Manager) pruneLogs() {
	m.pruneMu.Lock()
	defer m.pruneMu.Unlock()
	protected := map[string]bool{}
	m.mu.Lock()
	for _, r := range m.byID {
		if r.logPath != "" && r.job.Status == port.JobRunning {
			protected[filepath.Clean(r.logPath)] = true
		}
	}
	m.mu.Unlock()
	m.ledgerMu.Lock()
	if d, err := m.readLedger(); err == nil {
		for _, e := range d.Entries {
			if e.LogPath != "" {
				protected[filepath.Clean(e.LogPath)] = true
			}
		}
	}
	m.ledgerMu.Unlock()
	entries, err := os.ReadDir(m.logDir)
	if err != nil {
		return
	}
	list := make([]logPruneCandidate, 0, len(entries))
	for _, de := range entries {
		if de.IsDir() || !isJobLogName(de.Name()) {
			continue
		}
		info, ierr := de.Info()
		if ierr != nil {
			continue
		}
		p := filepath.Join(m.logDir, de.Name())
		list = append(list, logPruneCandidate{
			path: p, mod: info.ModTime(), protected: protected[filepath.Clean(p)],
		})
	}
	sort.Slice(list, func(i, j int) bool {
		if !list[i].mod.Equal(list[j].mod) {
			return list[i].mod.After(list[j].mod)
		}
		return list[i].path > list[j].path
	})
	maxFiles := m.logMaxFiles
	if maxFiles <= 0 {
		maxFiles = defaultLogMaxFiles
	}
	maxAge := m.logMaxAge
	if maxAge <= 0 {
		maxAge = defaultLogMaxAge
	}
	now := time.Now()
	var removed []string
	for i, c := range list {
		if c.protected {
			continue
		}
		tooOld := now.Sub(c.mod) > maxAge
		tooMany := i >= maxFiles
		if !tooOld && !tooMany {
			continue
		}
		if os.Remove(c.path) == nil {
			removed = append(removed, filepath.Clean(c.path))
		}
	}
	m.dropPrunedRecords(removed)
}

// dropPrunedRecords 日志被滚动清理后，一并移除对应已终态任务的内存记录并通知
// 任务表变更：记录指向一份已删的日志，留着只会让界面读到失败。运行中任务不在此列。
func (m *Manager) dropPrunedRecords(paths []string) {
	if len(paths) == 0 {
		return
	}
	gone := make(map[string]bool, len(paths))
	for _, p := range paths {
		gone[p] = true
	}
	changed := false
	m.mu.Lock()
	for id, r := range m.byID {
		if r.job.Status == port.JobRunning {
			continue
		}
		if r.logPath != "" && gone[filepath.Clean(r.logPath)] {
			delete(m.byID, id)
			changed = true
		}
	}
	m.mu.Unlock()
	if changed {
		m.notify()
	}
}

// isJobLogName 判定是否为任务日志文件（j000.log / j1234.log），不碰目录里的其它文件。
func isJobLogName(name string) bool {
	if !strings.HasPrefix(name, "j") || !strings.HasSuffix(name, ".log") {
		return false
	}
	mid := name[1 : len(name)-len(".log")]
	if mid == "" {
		return false
	}
	for _, r := range mid {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
