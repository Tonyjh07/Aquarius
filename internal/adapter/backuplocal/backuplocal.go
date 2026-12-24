// Package backuplocal 是备份仓库的本地目录适配器（契约基线）。
package backuplocal

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/common/backupkey"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// Options local 适配器选项。
type Options struct {
	Dir string `json:"dir"`
}

// ParseOptions 严格解码选项并校验必填字段。
func ParseOptions(raw json.RawMessage) (Options, error) {
	var o Options
	if len(bytes.TrimSpace(raw)) == 0 {
		return o, fmt.Errorf("%s", i18n.T("backup.local.err.options_missing"))
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&o); err != nil {
		return o, fmt.Errorf("%s", i18n.Tf("backup.local.err.options", "err", err))
	}
	if strings.TrimSpace(o.Dir) == "" {
		return o, fmt.Errorf("%s", i18n.T("backup.local.err.dir_required"))
	}
	if !filepath.IsAbs(o.Dir) {
		return o, fmt.Errorf("%s", i18n.Tf("backup.local.err.dir_abs", "dir", o.Dir))
	}
	o.Dir = filepath.Clean(o.Dir)
	return o, nil
}

// Store local 目录存储实现。
type Store struct {
	root string
}

var _ port.BackupStore = (*Store)(nil)

// New 构造本地目录存储；目录在首次写入或 Check 时创建。
func New(opts Options) (*Store, error) {
	if strings.TrimSpace(opts.Dir) == "" || !filepath.IsAbs(opts.Dir) {
		return nil, fmt.Errorf("%s", i18n.Tf("backup.local.err.dir_abs", "dir", opts.Dir))
	}
	return &Store{root: filepath.Clean(opts.Dir)}, nil
}

func (s *Store) path(key string) (string, error) {
	if !backupkey.Valid(key) {
		return "", fmt.Errorf("%s", i18n.Tf("backup.err.invalid_key", "key", key))
	}
	p := filepath.Join(s.root, filepath.FromSlash(key))
	rel, err := filepath.Rel(s.root, p)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("%s", i18n.Tf("backup.err.invalid_key", "key", key))
	}
	return p, nil
}

func (s *Store) Put(ctx context.Context, key string, r io.Reader, size int64) error {
	p, err := s.path(key)
	if err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}
	dir := filepath.Dir(p)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("%s: %w", i18n.Tf("backup.local.err.mkdir", "path", dir), err)
	}
	tmp, err := os.CreateTemp(dir, ".aq-upload-*")
	if err != nil {
		return fmt.Errorf("%s: %w", i18n.Tf("backup.local.err.temp", "path", dir), err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	_ = tmp.Chmod(0o600)
	n, copyErr := io.Copy(tmp, r)
	closeErr := tmp.Close()
	if copyErr != nil {
		return fmt.Errorf("%s: %w", i18n.Tf("backup.local.err.write", "key", key), copyErr)
	}
	if closeErr != nil {
		return fmt.Errorf("%s: %w", i18n.Tf("backup.local.err.write", "key", key), closeErr)
	}
	if size >= 0 && n != size {
		return fmt.Errorf("%s", i18n.Tf("backup.local.err.size", "key", key, "want", size, "got", n))
	}
	if err := os.Rename(tmpName, p); err == nil {
		return nil
	}
	// 目标已存在时 Windows 的 rename 会失败：内容寻址对象同键同内容，删旧再换入。
	if _, statErr := os.Lstat(p); statErr == nil {
		if rmErr := os.Remove(p); rmErr != nil {
			return fmt.Errorf("%s: %w", i18n.Tf("backup.local.err.rename", "key", key), rmErr)
		}
		if err := os.Rename(tmpName, p); err == nil {
			return nil
		}
	}
	return fmt.Errorf("%s", i18n.Tf("backup.local.err.rename", "key", key))
}

func (s *Store) Get(ctx context.Context, key string) (io.ReadCloser, int64, error) {
	p, err := s.path(key)
	if err != nil {
		return nil, 0, err
	}
	info, err := os.Lstat(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, 0, port.ErrBackupNotFound
	}
	if err != nil {
		return nil, 0, err
	}
	if !info.Mode().IsRegular() {
		return nil, 0, fmt.Errorf("%s", i18n.Tf("backup.local.err.not_regular", "key", key))
	}
	f, err := os.Open(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, 0, port.ErrBackupNotFound
		}
		return nil, 0, err
	}
	return f, info.Size(), nil
}

func (s *Store) Stat(ctx context.Context, key string) (port.BackupObject, error) {
	p, err := s.path(key)
	if err != nil {
		return port.BackupObject{}, err
	}
	info, err := os.Lstat(p)
	if errors.Is(err, os.ErrNotExist) {
		return port.BackupObject{}, port.ErrBackupNotFound
	}
	if err != nil {
		return port.BackupObject{}, err
	}
	if !info.Mode().IsRegular() {
		return port.BackupObject{}, fmt.Errorf("%s", i18n.Tf("backup.local.err.not_regular", "key", key))
	}
	return port.BackupObject{Key: key, Size: info.Size(), ModTime: info.ModTime()}, nil
}

func (s *Store) List(ctx context.Context, prefix string) ([]port.BackupObject, error) {
	if _, err := os.Stat(s.root); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	var out []port.BackupObject
	err := filepath.WalkDir(s.root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		if d.IsDir() {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil {
			return ierr
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		rel, rerr := filepath.Rel(s.root, path)
		if rerr != nil {
			return rerr
		}
		key := filepath.ToSlash(rel)
		if strings.HasPrefix(filepath.Base(key), ".aq-upload-") || strings.HasPrefix(filepath.Base(key), ".aq-check-") {
			return nil
		}
		if prefix != "" && !strings.HasPrefix(key, prefix) {
			return nil
		}
		out = append(out, port.BackupObject{Key: key, Size: info.Size(), ModTime: info.ModTime()})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out, nil
}

func (s *Store) Delete(ctx context.Context, key string) error {
	p, err := s.path(key)
	if err != nil {
		return err
	}
	info, err := os.Lstat(p)
	if errors.Is(err, os.ErrNotExist) {
		return port.ErrBackupNotFound
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s", i18n.Tf("backup.local.err.not_regular", "key", key))
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func (s *Store) Check(ctx context.Context) error {
	if err := os.MkdirAll(s.root, 0o700); err != nil {
		return fmt.Errorf("%s: %w", i18n.Tf("backup.local.err.mkdir", "path", s.root), err)
	}
	probe := fmt.Sprintf(".aq-check-%d", time.Now().UnixNano())
	body := []byte("aquarius backup check")
	if err := s.Put(ctx, probe, bytes.NewReader(body), int64(len(body))); err != nil {
		return err
	}
	defer s.Delete(context.Background(), probe)
	rc, _, err := s.Get(ctx, probe)
	if err != nil {
		return err
	}
	got, err := io.ReadAll(rc)
	_ = rc.Close()
	if err != nil {
		return err
	}
	if !bytes.Equal(got, body) {
		return fmt.Errorf("%s", i18n.T("backup.local.err.check_mismatch"))
	}
	return s.Delete(ctx, probe)
}
