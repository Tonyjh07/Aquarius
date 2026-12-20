// Package confirmjournal 待确认标记的文件 sidecar（SRV4b）。
//
// 一个 JSON 文件、每次写整份覆盖（临时文件 + rename）：确认是低频动作，写放大不是问题；
// 原子替换保证进程在任何时刻死掉，留下的都是「上一次完整状态」而不是半截 JSON。
// 不保存确认请求本身——重启后不恢复等待，只据标记给丢失的那一轮写收尾节点。
package confirmjournal

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

// Journal 文件实现的确认等待标记库；并发安全。
type Journal struct {
	mu      sync.Mutex
	path    string
	pending map[string]port.ConfirmMarker
	now     func() time.Time
}

type fileData struct {
	Version int                           `json:"version"`
	Pending map[string]port.ConfirmMarker `json:"pending,omitempty"`
}

var (
	_ port.ConfirmJournal         = (*Journal)(nil)
	_ port.ConfirmRecoveryJournal = (*Journal)(nil)
)

// Open 读取既有 sidecar（不存在视为空）；目录不存在会创建。
func Open(path string) (*Journal, error) {
	if path == "" {
		return nil, errors.New("confirmjournal: empty path")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	j := &Journal{path: path, pending: map[string]port.ConfirmMarker{}, now: time.Now}
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return j, nil
		}
		return nil, err
	}
	if len(raw) == 0 {
		return j, nil
	}
	var data fileData
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, err
	}
	if data.Pending != nil {
		j.pending = data.Pending
	}
	return j, nil
}

func (j *Journal) flushLocked() error {
	data := fileData{Version: 1, Pending: j.pending}
	raw, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	tmp := j.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, j.path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// Mark 记录某会话正在等待确认（head 为等待前的会话 Head）。
func (j *Journal) Mark(sessionID, head string) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.pending[sessionID] = port.ConfirmMarker{Session: sessionID, Head: head, At: j.now().UTC()}
	return j.flushLocked()
}

// Clear 确认已经返回：清掉该会话的标记。
func (j *Journal) Clear(sessionID string) error {
	return j.Remove(sessionID)
}

// Remove 删除某会话的标记（不存在是幂等成功）。
func (j *Journal) Remove(sessionID string) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if _, ok := j.pending[sessionID]; !ok {
		return nil
	}
	delete(j.pending, sessionID)
	return j.flushLocked()
}

// Pending 当前全部标记（按会话 ID 排序，便于测试与诊断稳定）。
func (j *Journal) Pending() []port.ConfirmMarker {
	j.mu.Lock()
	defer j.mu.Unlock()
	out := make([]port.ConfirmMarker, 0, len(j.pending))
	for _, m := range j.pending {
		out = append(out, m)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Session < out[b].Session })
	return out
}
