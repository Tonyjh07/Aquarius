package task

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

// store.go 任务持久化：state.json（系统独占运行态）、runs/<id>/<日期>.jsonl（保留 30 天）
// 与 data/<id>/（任务私有数据）。状态文件损坏按空状态起步并返回错误供告警。

const stateVersion = 1

func loadState(path string) (State, error) {
	st := State{Version: stateVersion, Tasks: map[string]*TaskState{}}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	var got State
	if err := json.Unmarshal(data, &got); err != nil || got.Version != stateVersion {
		return st, errors.New(i18n.T("task.err.state_corrupt"))
	}
	if got.Tasks == nil {
		got.Tasks = map[string]*TaskState{}
	}
	return got, nil
}

func saveState(path string, st State) error {
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	st.Version = stateVersion
	if st.Tasks == nil {
		st.Tasks = map[string]*TaskState{}
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		// Windows 的 rename 不覆盖既有文件：删旧再换入（与备份状态同一做法）。
		if rmErr := os.Remove(path); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			_ = os.Remove(tmp)
			return err
		}
		if err := os.Rename(tmp, path); err != nil {
			_ = os.Remove(tmp)
			return err
		}
	}
	return nil
}

// runsDirFor 某个任务的运行记录目录。
func runsDirFor(tasksDir, id string) string {
	return filepath.Join(tasksDir, RunsDirName, id)
}

// dataDirFor 某个任务的私有数据目录（${task_dir}）。
func dataDirFor(tasksDir, id string) string {
	return filepath.Join(tasksDir, DataDirName, id)
}

// appendRun 追加一行 JSON 记录到 runs/<id>/<日期>.jsonl（日期按任务时区）。
func appendRun(tasksDir, id string, rec RunRecord, now time.Time, loc *time.Location) error {
	if loc == nil {
		loc = time.Local
	}
	dir := runsDirFor(tasksDir, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	path := filepath.Join(dir, now.In(loc).Format("2006-01-02")+".jsonl")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.Write(append(raw, '\n')); err != nil {
		return err
	}
	return nil
}

// readRuns 读某任务最近的记录（跨日文件按文件名倒序，行倒序取前 limit 条，最新在前）。
func readRuns(tasksDir, id string, limit int) ([]RunRecord, error) {
	if limit <= 0 {
		limit = 20
	}
	dir := runsDirFor(tasksDir, id)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var files []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".jsonl") {
			files = append(files, e.Name())
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(files)))
	out := make([]RunRecord, 0, limit)
	for _, name := range files {
		if len(out) >= limit {
			break
		}
		f, oerr := os.Open(filepath.Join(dir, name))
		if oerr != nil {
			continue
		}
		var lines []string
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
		for sc.Scan() {
			if strings.TrimSpace(sc.Text()) != "" {
				lines = append(lines, sc.Text())
			}
		}
		_ = f.Close()
		for i := len(lines) - 1; i >= 0 && len(out) < limit; i-- {
			var rec RunRecord
			if json.Unmarshal([]byte(lines[i]), &rec) == nil {
				out = append(out, rec)
			}
		}
	}
	return out, nil
}

// pruneRuns 清理超过保留期的运行记录文件（文件名 YYYY-MM-DD.jsonl；启动时调用）。
func pruneRuns(tasksDir string, now time.Time, retainDays int) {
	if retainDays <= 0 {
		retainDays = RunsRetainDays
	}
	cutoff := now.AddDate(0, 0, -retainDays).Format("2006-01-02")
	root := filepath.Join(tasksDir, RunsDirName)
	ids, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, idDir := range ids {
		if !idDir.IsDir() {
			continue
		}
		dir := filepath.Join(root, idDir.Name())
		files, ferr := os.ReadDir(dir)
		if ferr != nil {
			continue
		}
		for _, f := range files {
			name := f.Name()
			if f.IsDir() || !strings.HasSuffix(name, ".jsonl") {
				continue
			}
			day := strings.TrimSuffix(name, ".jsonl")
			if len(day) == 10 && day < cutoff {
				_ = os.Remove(filepath.Join(dir, name))
			}
		}
	}
}

// ensureDataDir 创建 ${task_dir} 并返回路径。
func ensureDataDir(tasksDir, id string) (string, error) {
	dir := dataDirFor(tasksDir, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("%s", i18n.Tf("task.err.data_dir", "id", id, "err", err))
	}
	return dir, nil
}
