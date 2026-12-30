package task

// edit.go 任务文件的编辑读写：读取草稿、源码渲染/解析、校验后原子写盘并重新加载、删除。
//
// 写盘前一律走与重载相同的检查（Parse + checkEnv），不会写出会被重载判无效的文件；
// 失败时原文件不动。

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// taskPath 某任务文件的磁盘路径。
func (s *Service) taskPath(id string) string {
	return filepath.Join(s.opts.Dir, id+TaskFileSuffix)
}

// Edit 读取任务文件用于编辑。文件不存在时 Exists=false（新建）；读取或解析失败时
// Valid=false、Error 给原因（解析错误带 文件:行:列）。
func (s *Service) Edit(id string) port.TaskEditView {
	id = strings.TrimSpace(id)
	if !ValidTaskID(id) {
		return port.TaskEditView{ID: id, Error: i18n.Tf("task.err.id_invalid", "id", id)}
	}
	raw, err := os.ReadFile(s.taskPath(id))
	if errors.Is(err, os.ErrNotExist) {
		return port.TaskEditView{ID: id}
	}
	if err != nil {
		return port.TaskEditView{ID: id, Error: i18n.Tf("task.err.file_read", "err", err)}
	}
	view := s.ParseDraft(id, string(raw))
	view.Exists = true
	return view
}

// ParseDraft 把内存文本解析成结构化草稿（不读盘、不落盘）。只做语法/结构解析，
// 环境检查（模型声明、脚本存在）留给保存时。
func (s *Service) ParseDraft(id, text string) port.TaskEditView {
	id = strings.TrimSpace(id)
	view := port.TaskEditView{ID: id, Text: text}
	display := id
	if !ValidTaskID(display) {
		display = "task" // 文件名只用于错误定位；ID 合法性在保存时另查
	}
	t, err := Parse(display+TaskFileSuffix, []byte(text))
	if err != nil {
		view.Error = err.Error()
		return view
	}
	exts := extractExtensionsRaw(text)
	view.Valid = true
	view.ExtensionsRaw = exts
	view.Draft = DraftFromTask(t, exts)
	return view
}

// RenderDraft 把结构化草稿渲染成标准 `.aqt` 文本。
func (s *Service) RenderDraft(d port.TaskDraft) string {
	return string(RenderDraft(d))
}

// SaveDraft 渲染草稿后保存（校验 + 原子写盘 + 重新加载）。
func (s *Service) SaveDraft(id string, d port.TaskDraft, create bool) error {
	return s.SaveText(id, string(RenderDraft(d)), create)
}

// SaveText 校验源码文本后写盘并重新加载；create=true 时同名文件已存在报错，不覆盖。
func (s *Service) SaveText(id, text string, create bool) error {
	id = strings.TrimSpace(id)
	if !ValidTaskID(id) {
		return errors.New(i18n.Tf("task.err.id_invalid", "id", id))
	}
	if err := s.validateTaskText(id, text); err != nil {
		return err
	}
	if err := s.writeTaskFile(id, []byte(text), create); err != nil {
		return err
	}
	s.Reload()
	return nil
}

// validateTaskText 与重载同一套检查：解析（带 文件:行:列）+ 模型声明与 script/gate 解析。
func (s *Service) validateTaskText(id, text string) error {
	t, err := Parse(id+TaskFileSuffix, []byte(text))
	if err != nil {
		return err
	}
	t.ID = id
	if _, _, cerr := s.checkEnv(t); cerr != nil {
		return cerr
	}
	return nil
}

// writeTaskFile 写任务文件：新建用独占创建，覆盖走临时文件 + 原子换入（先校验后写，
// 失败不动原文件）。
func (s *Service) writeTaskFile(id string, raw []byte, create bool) error {
	if strings.TrimSpace(s.opts.Dir) == "" {
		return errors.New(i18n.T("task.err.dir_unset"))
	}
	if err := os.MkdirAll(s.opts.Dir, 0o755); err != nil {
		return err
	}
	path := s.taskPath(id)
	if create {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if errors.Is(err, os.ErrExist) {
			return errors.New(i18n.Tf("task.err.exists", "id", id))
		}
		if err != nil {
			return err
		}
		_, werr := f.Write(raw)
		cerr := f.Close()
		if werr != nil {
			return werr
		}
		return cerr
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		// Windows 的 rename 不覆盖既有文件：删旧再换入（与任务状态保存同一做法）。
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

// Delete 删除任务文件并重新加载（运行记录与 data 目录保留；运行态条目清掉，同名重建
// 不会继承旧的暂停/失败计数）。正在跑的那一轮不打断，之后不再调度。
func (s *Service) Delete(id string) error {
	id = strings.TrimSpace(id)
	if !ValidTaskID(id) {
		return errors.New(i18n.Tf("task.err.id_invalid", "id", id))
	}
	if err := os.Remove(s.taskPath(id)); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return errors.New(i18n.Tf("task.err.unknown", "id", id))
		}
		return err
	}
	s.Reload()
	s.mu.Lock()
	delete(s.state.Tasks, id)
	s.stateDirty = true
	s.saveStateLocked()
	s.mu.Unlock()
	return nil
}
