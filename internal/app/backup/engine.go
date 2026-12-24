package backup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// Engine 备份引擎：拥有 profile 数据目录视图、存储工厂与口令解析入口。
type Engine struct {
	DataDir       string // <data> 根，恢复时在其 profiles/ 下新建
	ProfileDir    string // 当前 profile 根
	ProfileName   string
	AppVersion    string
	ResolveSecret func(ctx context.Context, ref string) (string, error)
	NewStore      func(ctx context.Context, target TargetConfig) (port.BackupStore, error)
	Log           port.Log
	Now           func() time.Time
}

func (e *Engine) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

func (e *Engine) store(ctx context.Context, t TargetConfig) (port.BackupStore, error) {
	if e.NewStore == nil {
		return nil, fmt.Errorf("%s", i18n.T("backup.err.store_unavailable"))
	}
	return e.NewStore(ctx, t)
}

func (e *Engine) logf(lv port.LogLevel, event, action string, kv ...any) {
	if e.Log != nil {
		e.Log(lv, "backup", event, action, kv...)
	}
}

func boolBit(v bool) int {
	if v {
		return 1
	}
	return 0
}

// RunResult 一次备份运行的结果。
type RunResult struct {
	SnapshotID     string
	Status         string // ok / partial / failed
	Encryption     string
	UploadedChunks int
	UploadedBytes  int64
	Skipped        []SkippedConversation
	Conversations  int
	Files          int
	Bytes          int64
	Warning        string
	StartedAt      time.Time
	FinishedAt     time.Time
}

// Run 执行一次完整备份：解锁/初始化仓库、扫描、分块去重上传、提交清单、保留与 GC。
func (e *Engine) Run(ctx context.Context, target TargetConfig) (*RunResult, error) {
	start := e.now()
	res := &RunResult{Status: "failed", StartedAt: start, Encryption: EncryptionNone}
	e.logf(port.LogInfo, "log.backup.started", "log.act.backup_started",
		"target", target.Name, "encrypted", boolBit(target.Passphrase != ""))
	store, err := e.store(ctx, target)
	if err != nil {
		return res, err
	}
	selectors, err := parseTargetSelectors(target.Items)
	if err != nil {
		return res, err
	}
	scan, err := scanProfile(e.ProfileDir, selectors)
	if err != nil {
		return res, err
	}
	if err := e.reportScan(target, scan, res); err != nil {
		return res, err
	}
	// 确认有可备份内容后才打开或初始化仓库：只读路径与空选择都不会在目标上写 repo.json。
	sess, found, err := openRepo(ctx, store, e.ProfileName, target.Passphrase, e.ResolveSecret, true)
	if err != nil {
		res.FinishedAt = e.now()
		e.logf(port.LogError, "log.backup.failed", "log.act.backup_failed", "target", target.Name, "err", err)
		return res, err
	}
	if !found {
		sess, err = createRepo(ctx, store, e.ProfileName, target.Passphrase, e.ResolveSecret)
		if err != nil {
			res.FinishedAt = e.now()
			e.logf(port.LogError, "log.backup.failed", "log.act.backup_failed", "target", target.Name, "err", err)
			return res, err
		}
	}
	res.Encryption = sess.repo.Encryption
	existing := map[string]bool{}
	objs, err := store.List(ctx, "objects/")
	if err != nil {
		res.FinishedAt = e.now()
		e.logf(port.LogError, "log.backup.failed", "log.act.backup_failed", "target", target.Name, "err", err)
		return res, err
	}
	for _, o := range objs {
		if id, ok := objectIDFromKey(o.Key); ok {
			existing[id] = true
		}
	}
	uploaded := map[string]bool{}
	files, err := e.uploadFiles(ctx, store, sess, scan, existing, uploaded, res)
	if err != nil {
		res.FinishedAt = e.now()
		e.logf(port.LogError, "log.backup.failed", "log.act.backup_failed", "target", target.Name, "err", err)
		return res, err
	}
	snapID, err := e.newSnapshotID(start)
	if err != nil {
		return res, err
	}
	now := e.now()
	if err := e.commitManifest(ctx, store, sess, target, scan, files, snapID, now); err != nil {
		res.FinishedAt = e.now()
		e.logf(port.LogError, "log.backup.failed", "log.act.backup_failed", "target", target.Name, "err", err)
		return res, err
	}
	res.SnapshotID = snapID
	res.Conversations = len(scan.conversations)
	res.Files = len(files)
	for _, f := range files {
		res.Bytes += f.Size
	}
	var warns []string
	if werr := e.retention(ctx, store, target); werr != "" {
		warns = append(warns, werr)
	}
	if werr := e.gc(ctx, store, sess, target, start); werr != "" {
		warns = append(warns, werr)
	}
	if len(warns) > 0 {
		res.Warning = strings.Join(warns, "; ")
	}
	if len(scan.skipped) > 0 {
		res.Status = "partial"
	} else {
		res.Status = "ok"
	}
	res.FinishedAt = e.now()
	e.logf(port.LogInfo, "log.backup.completed", "log.act.backup_completed",
		"target", target.Name, "snapshot", snapID, "status", res.Status,
		"chunks", res.UploadedChunks, "bytes", res.UploadedBytes)
	return res, nil
}

func parseTargetSelectors(items []string) ([]Selector, error) {
	selectors := make([]Selector, 0, len(items))
	for _, raw := range items {
		s, err := ParseSelector(raw)
		if err != nil {
			return nil, err
		}
		selectors = append(selectors, s)
	}
	return selectors, nil
}

func (e *Engine) reportScan(target TargetConfig, scan *scanResult, res *RunResult) error {
	res.Skipped = scan.skipped
	for _, sk := range scan.skipped {
		e.logf(port.LogWarn, "log.backup.conversation_skipped", "log.act.backup_skipped",
			"target", target.Name, "conversation", sk.Conversation, "reason", sk.Reason)
	}
	if scan.symlinks > 0 {
		e.logf(port.LogInfo, "log.backup.symlinks_skipped", "log.act.backup_skipped",
			"target", target.Name, "n", scan.symlinks)
	}
	if len(scan.files) > 0 {
		return nil
	}
	err := fmt.Errorf("%s", i18n.T("backup.err.no_files"))
	e.logf(port.LogError, "log.backup.failed", "log.act.backup_failed", "target", target.Name, "err", err)
	res.FinishedAt = e.now()
	return err
}

func (e *Engine) uploadFiles(ctx context.Context, store port.BackupStore, sess *repoSession, scan *scanResult,
	existing, uploaded map[string]bool, res *RunResult) ([]ManifestFile, error) {
	paths := make([]string, 0, len(scan.files))
	for p := range scan.files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	files := make([]ManifestFile, 0, len(paths))
	for _, p := range paths {
		mf, err := e.chunkAndUpload(ctx, store, sess, scan.files[p], existing, uploaded, res)
		if err != nil {
			return nil, err
		}
		files = append(files, mf)
	}
	return files, nil
}

func (e *Engine) commitManifest(ctx context.Context, store port.BackupStore, sess *repoSession, target TargetConfig,
	scan *scanResult, files []ManifestFile, snapID string, now time.Time) error {
	manifest := Manifest{
		Format: ManifestFormat, Version: FormatVersion, SnapshotID: snapID,
		CreatedAt: nowText(now), AppVersion: e.AppVersion, Selectors: target.Items,
		Conversations: scan.conversations, Files: files,
	}
	if manifest.Conversations == nil {
		manifest.Conversations = []ManifestConversation{}
	}
	raw, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	blob, err := encodeManifest(sess.repo.Encryption, sess.keys, snapID, raw)
	if err != nil {
		return err
	}
	key := "snapshots/" + snapID + ".aqb"
	if err := store.Put(ctx, key, bytes.NewReader(blob), int64(len(blob))); err != nil {
		return fmt.Errorf("%s", i18n.Tf("backup.err.commit", "err", err))
	}
	return nil
}

func objectIDFromKey(key string) (string, bool) {
	rest, ok := strings.CutPrefix(key, "objects/")
	if !ok {
		return "", false
	}
	parts := strings.Split(rest, "/")
	if len(parts) != 2 || len(parts[0]) != 2 || !hashRe.MatchString(parts[1]) || parts[1][:2] != parts[0] {
		return "", false
	}
	return parts[1], true
}

func (e *Engine) chunkAndUpload(ctx context.Context, store port.BackupStore, sess *repoSession, in *inputFile,
	existing, uploaded map[string]bool, res *RunResult) (ManifestFile, error) {
	var src io.Reader
	if in.Data != nil {
		src = bytes.NewReader(in.Data)
	} else {
		f, err := os.Open(in.Source)
		if err != nil {
			return ManifestFile{}, fmt.Errorf("%s", i18n.Tf("backup.err.read_file", "path", in.Source, "err", err))
		}
		defer f.Close()
		src = f
	}
	ch := newChunker(src, sess.repo.Chunking)
	whole := sha256.New()
	mf := ManifestFile{Path: in.Path, Chunks: []ManifestChunk{}}
	for {
		plain, nerr := ch.next()
		if nerr == io.EOF {
			break
		}
		if nerr != nil {
			return ManifestFile{}, fmt.Errorf("%s", i18n.Tf("backup.err.read_file", "path", in.Source, "err", nerr))
		}
		_, _ = whole.Write(plain)
		id := chunkID(sess.repo.Encryption, sess.keys, plain)
		mf.Chunks = append(mf.Chunks, ManifestChunk{ID: id, Size: int64(len(plain))})
		mf.Size += int64(len(plain))
		if existing[id] || uploaded[id] {
			continue
		}
		blob, eerr := encodeChunk(sess.repo.Encryption, sess.keys, id, plain)
		if eerr != nil {
			return ManifestFile{}, eerr
		}
		key := "objects/" + id[:2] + "/" + id
		if perr := store.Put(ctx, key, bytes.NewReader(blob), int64(len(blob))); perr != nil {
			return ManifestFile{}, fmt.Errorf("%s", i18n.Tf("backup.err.upload_chunk", "id", id, "err", perr))
		}
		uploaded[id] = true
		existing[id] = true
		res.UploadedChunks++
		res.UploadedBytes += int64(len(blob))
	}
	mf.SHA256 = hex.EncodeToString(whole.Sum(nil))
	if in.WantSHA != "" && mf.SHA256 != in.WantSHA {
		return ManifestFile{}, fmt.Errorf("%s", i18n.Tf("backup.err.file_changed", "path", in.Path))
	}
	return mf, nil
}

func (e *Engine) newSnapshotID(now time.Time) (string, error) {
	for i := 0; i < 8; i++ {
		rand, err := randomHex(3)
		if err != nil {
			return "", err
		}
		id := now.UTC().Format("20060102T150405Z") + "-" + rand
		if snapshotIDRe.MatchString(id) {
			return id, nil
		}
	}
	return "", fmt.Errorf("%s", i18n.T("backup.err.snapshot_id"))
}

func snapshotKeys(objs []port.BackupObject) []string {
	var ids []string
	for _, o := range objs {
		rest, ok := strings.CutPrefix(o.Key, "snapshots/")
		if !ok || !strings.HasSuffix(rest, ".aqb") {
			continue
		}
		id := strings.TrimSuffix(rest, ".aqb")
		if snapshotIDRe.MatchString(id) {
			ids = append(ids, id)
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(ids)))
	return ids
}

func (e *Engine) retention(ctx context.Context, store port.BackupStore, target TargetConfig) string {
	objs, err := store.List(ctx, "snapshots/")
	if err != nil {
		return i18n.Tf("backup.warn.retention", "err", err)
	}
	ids := snapshotKeys(objs)
	keep := target.EffectiveKeep()
	for i := keep; i < len(ids); i++ {
		id := ids[i]
		key := "snapshots/" + id + ".aqb"
		if derr := store.Delete(ctx, key); derr != nil && !errors.Is(derr, port.ErrBackupNotFound) {
			return i18n.Tf("backup.warn.retention", "err", derr)
		}
		e.logf(port.LogInfo, "log.backup.retention_deleted", "log.act.backup_deleted",
			"target", target.Name, "snapshot", id)
	}
	return ""
}

func (e *Engine) gc(ctx context.Context, store port.BackupStore, sess *repoSession, target TargetConfig, now time.Time) string {
	objs, err := store.List(ctx, "snapshots/")
	if err != nil {
		return i18n.Tf("backup.warn.gc", "err", err)
	}
	marked := map[string]bool{}
	for _, id := range snapshotKeys(objs) {
		blob, rerr := readAll(ctx, store, "snapshots/"+id+".aqb", 256<<20)
		if rerr != nil {
			return i18n.Tf("backup.warn.gc", "err", rerr)
		}
		raw, derr := decodeManifest(sess.repo.Encryption, sess.keys, id, blob)
		if derr != nil {
			return i18n.Tf("backup.warn.gc", "err", derr)
		}
		m, perr := decodeManifestJSON(raw)
		if perr != nil || m.SnapshotID != id {
			return i18n.Tf("backup.warn.gc", "err", i18n.T("backup.err.manifest_corrupt"))
		}
		for _, f := range m.Files {
			for _, ch := range f.Chunks {
				marked[ch.ID] = true
			}
		}
	}
	all, err := store.List(ctx, "objects/")
	if err != nil {
		return i18n.Tf("backup.warn.gc", "err", err)
	}
	deleted := 0
	for _, o := range all {
		id, ok := objectIDFromKey(o.Key)
		if !ok || marked[id] || o.ModTime.IsZero() || now.Sub(o.ModTime) < 24*time.Hour {
			continue
		}
		if derr := store.Delete(ctx, o.Key); derr != nil && !errors.Is(derr, port.ErrBackupNotFound) {
			return i18n.Tf("backup.warn.gc", "err", derr)
		}
		deleted++
	}
	e.logf(port.LogInfo, "log.backup.gc_completed", "log.act.backup_gc_completed",
		"target", target.Name, "deleted", deleted)
	return ""
}

// ListSnapshots 解锁仓库并列出快照（按快照 ID 降序，最新在前）。
func (e *Engine) ListSnapshots(ctx context.Context, target TargetConfig) ([]SnapshotInfo, error) {
	store, err := e.store(ctx, target)
	if err != nil {
		return nil, err
	}
	sess, found, err := openRepo(ctx, store, "", target.Passphrase, e.ResolveSecret, false)
	if err != nil {
		return nil, err
	}
	if !found {
		return []SnapshotInfo{}, nil
	}
	objs, err := store.List(ctx, "snapshots/")
	if err != nil {
		return nil, err
	}
	sizeByKey := map[string]int64{}
	for _, o := range objs {
		sizeByKey[o.Key] = o.Size
	}
	ids := snapshotKeys(objs)
	out := make([]SnapshotInfo, 0, len(ids))
	for _, id := range ids {
		key := "snapshots/" + id + ".aqb"
		blob, rerr := readAll(ctx, store, key, 256<<20)
		if rerr != nil {
			return nil, rerr
		}
		raw, derr := decodeManifest(sess.repo.Encryption, sess.keys, id, blob)
		if derr != nil {
			return nil, derr
		}
		m, perr := decodeManifestJSON(raw)
		if perr != nil {
			return nil, perr
		}
		if m.SnapshotID != id {
			return nil, fmt.Errorf("%s", i18n.T("backup.err.manifest_corrupt"))
		}
		created, _ := time.Parse(time.RFC3339, m.CreatedAt)
		info := SnapshotInfo{
			ID: id, Key: key, CreatedAt: created, AppVersion: m.AppVersion,
			Profile: sess.repo.Profile, Encryption: sess.repo.Encryption,
			Conversations: len(m.Conversations), Files: len(m.Files), Size: sizeByKey[key],
		}
		for _, f := range m.Files {
			info.Bytes += f.Size
		}
		out = append(out, info)
	}
	return out, nil
}

// RestoreOptions 恢复参数。
type RestoreOptions struct {
	SnapshotID string // 空 = 最新
	Into       string // 新 profile 名
	Progress   func(stage string, done, total int)
}

// Restore 把整份快照恢复到新 profile（不覆盖、不合并）。
func (e *Engine) Restore(ctx context.Context, target TargetConfig, opts RestoreOptions) (*RestoreReceipt, error) {
	if err := validNewProfileName(opts.Into); err != nil {
		return nil, err
	}
	store, err := e.store(ctx, target)
	if err != nil {
		return nil, err
	}
	e.logf(port.LogInfo, "log.backup.restore_started", "log.act.backup_started",
		"target", target.Name, "snapshot", opts.SnapshotID, "into", opts.Into)
	if opts.Progress != nil {
		opts.Progress("open_repo", 0, 1)
	}
	sess, found, err := openRepo(ctx, store, "", target.Passphrase, e.ResolveSecret, false)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("%s", i18n.T("backup.err.restore_empty_repo"))
	}
	id, m, err := loadRestoreManifest(ctx, store, sess, opts)
	if err != nil {
		return nil, err
	}
	profilesDir := filepath.Join(e.DataDir, "profiles")
	if err := os.MkdirAll(profilesDir, 0o700); err != nil {
		return nil, fmt.Errorf("%s", i18n.Tf("backup.err.restore_mkdir", "err", err))
	}
	finalDir := filepath.Join(profilesDir, opts.Into)
	if _, serr := os.Stat(finalDir); serr == nil {
		return nil, fmt.Errorf("%s", i18n.Tf("cmd.profile.err.exists", "name", opts.Into))
	} else if !errors.Is(serr, os.ErrNotExist) {
		return nil, serr
	}
	rand, err := randomHex(6)
	if err != nil {
		return nil, err
	}
	stage := filepath.Join(profilesDir, ".restore-"+rand)
	if err := os.Mkdir(stage, 0o700); err != nil {
		return nil, err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(stage)
		}
	}()
	for i, f := range m.Files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if opts.Progress != nil {
			opts.Progress("download", i, len(m.Files))
		}
		if err := restoreFile(ctx, store, sess, stage, f); err != nil {
			return nil, err
		}
	}
	if opts.Progress != nil {
		opts.Progress("finalize", len(m.Files), len(m.Files))
	}
	secretRefs := scanSecretRefs(filepath.Join(stage, "config.json"))
	if err := os.Rename(stage, finalDir); err != nil {
		return nil, fmt.Errorf("%s", i18n.Tf("backup.err.restore_rename", "err", err))
	}
	cleanup = false
	created, _ := time.Parse(time.RFC3339, m.CreatedAt)
	rec := &RestoreReceipt{
		SnapshotID: id, SnapshotTime: created, Encryption: sess.repo.Encryption,
		Profile: sess.repo.Profile, Conversations: len(m.Conversations), Files: len(m.Files),
		Bytes: func() int64 {
			var n int64
			for _, f := range m.Files {
				n += f.Size
			}
			return n
		}(),
		NewProfile: opts.Into, SecretRefs: secretRefs,
	}
	e.logf(port.LogInfo, "log.backup.restore_completed", "log.act.backup_completed",
		"snapshot", id, "profile", opts.Into, "files", rec.Files)
	return rec, nil
}

func loadRestoreManifest(ctx context.Context, store port.BackupStore, sess *repoSession, opts RestoreOptions) (string, *Manifest, error) {
	objs, err := store.List(ctx, "snapshots/")
	if err != nil {
		return "", nil, err
	}
	ids := snapshotKeys(objs)
	if len(ids) == 0 {
		return "", nil, fmt.Errorf("%s", i18n.T("backup.err.restore_no_snapshots"))
	}
	id := opts.SnapshotID
	if id == "" {
		id = ids[0]
	} else {
		found := false
		for _, x := range ids {
			if x == id {
				found = true
				break
			}
		}
		if !found {
			return "", nil, fmt.Errorf("%s", i18n.Tf("backup.err.restore_snapshot_missing", "id", id))
		}
	}
	if opts.Progress != nil {
		opts.Progress("read_manifest", 0, 1)
	}
	blob, err := readAll(ctx, store, "snapshots/"+id+".aqb", 256<<20)
	if err != nil {
		return "", nil, err
	}
	raw, err := decodeManifest(sess.repo.Encryption, sess.keys, id, blob)
	if err != nil {
		return "", nil, err
	}
	m, err := decodeManifestJSON(raw)
	if err != nil {
		return "", nil, err
	}
	if m.SnapshotID != id {
		return "", nil, fmt.Errorf("%s", i18n.T("backup.err.manifest_corrupt"))
	}
	return id, m, nil
}

func restoreFile(ctx context.Context, store port.BackupStore, sess *repoSession, stage string, f ManifestFile) error {
	p := filepath.Join(stage, filepath.FromSlash(f.Path))
	rel, err := filepath.Rel(stage, p)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("%s", i18n.Tf("backup.err.manifest_path", "path", f.Path))
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	out, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	whole := sha256.New()
	var total int64
	ok := false
	defer func() {
		_ = out.Close()
		if !ok {
			_ = os.Remove(p)
		}
	}()
	for _, ch := range f.Chunks {
		key := "objects/" + ch.ID[:2] + "/" + ch.ID
		blob, rerr := readAll(ctx, store, key, 64<<20)
		if rerr != nil {
			return fmt.Errorf("%s", i18n.Tf("backup.err.restore_chunk", "id", ch.ID, "err", rerr))
		}
		plain, derr := decodeChunk(sess.repo.Encryption, sess.keys, ch.ID, blob, ch.Size)
		if derr != nil {
			return derr
		}
		if _, werr := out.Write(plain); werr != nil {
			return werr
		}
		_, _ = whole.Write(plain)
		total += int64(len(plain))
	}
	if err := out.Close(); err != nil {
		return err
	}
	if total != f.Size || hex.EncodeToString(whole.Sum(nil)) != f.SHA256 {
		return fmt.Errorf("%s", i18n.Tf("backup.err.restore_file_mismatch", "path", f.Path))
	}
	ok = true
	return nil
}

func validNewProfileName(name string) error {
	if name == "" || name != strings.TrimSpace(name) || name == "." || name == ".." ||
		strings.ContainsAny(name, `/\:`) || len(name) > 64 || controlRe.MatchString(name) {
		return fmt.Errorf("%s", i18n.Tf("backup.err.restore_profile_name", "name", name))
	}
	return nil
}

func scanSecretRefs(configPath string) []string {
	data, err := os.ReadFile(configPath)
	if err != nil {
		return nil
	}
	var v any
	if json.Unmarshal(data, &v) != nil {
		return nil
	}
	seen := map[string]bool{}
	var walk func(any)
	walk = func(x any) {
		switch t := x.(type) {
		case string:
			if strings.HasPrefix(t, "secret:") && len(strings.TrimPrefix(t, "secret:")) > 0 {
				seen[strings.TrimPrefix(t, "secret:")] = true
			}
		case []any:
			for _, e := range t {
				walk(e)
			}
		case map[string]any:
			for _, e := range t {
				walk(e)
			}
		}
	}
	walk(v)
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
