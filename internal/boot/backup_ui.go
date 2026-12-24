package boot

// backup_ui.go 设置窗「备份」页的管理面：读 config.json 的目标清单并写回（保留未知
// 字段），把启动期备份服务的状态投影为界面 DTO，并提供恢复向导的探测与异步恢复。

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/adapter/backuplocal"
	"github.com/Tonyjh07/Aquarius/internal/adapter/backupwebdav"
	"github.com/Tonyjh07/Aquarius/internal/app/backup"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/common/schedule"
	"github.com/Tonyjh07/Aquarius/internal/port/uiapi"
)

const restoreRawPassPrefix = "__ui_restore_pass_"

type backupUIAdmin struct {
	w       *wiring
	mu      sync.Mutex
	restore uiapi.BackupRestoreState
}

var _ uiapi.BackupManager = (*backupUIAdmin)(nil)

// optionsFromView 把界面结构化选项编成适配器严格解码的 JSON。
func optionsFromView(kind string, o uiapi.BackupOptionsView) (json.RawMessage, error) {
	switch kind {
	case "local":
		return json.Marshal(struct {
			Dir string `json:"dir"`
		}{Dir: strings.TrimSpace(o.Dir)})
	case "webdav":
		return json.Marshal(struct {
			URL       string `json:"url"`
			AllowHTTP bool   `json:"allow_http,omitempty"`
			Username  string `json:"username,omitempty"`
			Password  string `json:"password,omitempty"`
			Prefix    string `json:"prefix,omitempty"`
		}{URL: strings.TrimSpace(o.URL), AllowHTTP: o.AllowHTTP, Username: strings.TrimSpace(o.Username),
			Password: strings.TrimSpace(o.Password), Prefix: strings.TrimSpace(o.Prefix)})
	default:
		return nil, fmt.Errorf("%s", i18n.Tf("backup.err.target_kind", "name", "", "kind", kind))
	}
}

// scheduleRaw 调度视图转配置对象；Preset 为空 = 不调度（nil）。
func scheduleRaw(v *uiapi.BackupScheduleView) *schedule.Config {
	if v == nil || strings.TrimSpace(v.Preset) == "" && strings.TrimSpace(v.Cron) == "" && strings.TrimSpace(v.Every) == "" {
		return nil
	}
	day := ""
	if v.Day > 0 {
		day = strconv.Itoa(v.Day)
	}
	return &schedule.Config{Preset: strings.TrimSpace(v.Preset), Every: strings.TrimSpace(v.Every),
		Day: day, At: strings.TrimSpace(v.At), Cron: strings.TrimSpace(v.Cron),
		TZ: strings.TrimSpace(v.TZ), Jitter: strings.TrimSpace(v.Jitter)}
}

func scheduleView(c *schedule.Config) *uiapi.BackupScheduleView {
	if c == nil {
		return nil
	}
	day, _ := strconv.Atoi(strings.TrimSpace(c.Day))
	return &uiapi.BackupScheduleView{Preset: c.Preset, Every: c.Every, Day: day, At: c.At, Cron: c.Cron, TZ: c.TZ, Jitter: c.Jitter}
}

func optionsView(kind string, raw json.RawMessage) uiapi.BackupOptionsView {
	switch kind {
	case "local":
		if o, err := backuplocal.ParseOptions(raw); err == nil {
			return uiapi.BackupOptionsView{Dir: o.Dir}
		}
	case "webdav":
		if o, err := backupwebdav.ParseOptions(raw); err == nil {
			return uiapi.BackupOptionsView{URL: o.URL, AllowHTTP: o.AllowHTTP, Username: o.Username, Password: o.Password, Prefix: o.Prefix}
		}
	}
	return uiapi.BackupOptionsView{}
}

// targetEntryRaw 把界面提交编成 config.json 的一个目标对象。
func targetEntryRaw(in uiapi.BackupTargetInput) (json.RawMessage, error) {
	opts, err := optionsFromView(in.Kind, in.Options)
	if err != nil {
		return nil, err
	}
	entry := map[string]any{
		"kind":    in.Kind,
		"enabled": in.Enabled,
		"items":   in.Items,
		"options": json.RawMessage(opts),
	}
	if s := scheduleRaw(in.Schedule); s != nil {
		entry["schedule"] = s
	}
	if in.Keep > 0 {
		entry["keep"] = in.Keep
	}
	if strings.TrimSpace(in.Passphrase) != "" {
		entry["passphrase"] = strings.TrimSpace(in.Passphrase)
	}
	return json.Marshal(entry)
}

func backupEncLabel(enc string) string {
	switch enc {
	case backup.EncryptionAES:
		return i18n.T("backup.enc.encrypted")
	case backup.EncryptionNone:
		return i18n.T("backup.enc.plain")
	case "uninitialized":
		return i18n.T("backup.enc.uninitialized")
	default:
		return i18n.T("backup.enc.unknown")
	}
}

func backupSchedLabel(c *schedule.Config) string {
	if c == nil {
		return i18n.T("backup.cmd.schedule.manual")
	}
	var base string
	switch strings.ToLower(strings.TrimSpace(c.Preset)) {
	case "every":
		base = i18n.Tf("backup.sched.every", "every", c.Every)
	case "hourly":
		if strings.TrimSpace(c.At) == "" {
			base = i18n.T("backup.sched.hourly")
		} else {
			base = i18n.Tf("backup.sched.hourly_at", "min", c.At)
		}
	case "daily":
		base = i18n.Tf("backup.sched.daily", "at", c.At)
	case "weekly":
		base = i18n.Tf("backup.sched.weekly", "day", c.Day, "at", c.At)
	case "monthly":
		base = i18n.Tf("backup.sched.monthly", "day", c.Day, "at", c.At)
	case "cron":
		base = i18n.Tf("backup.sched.cron", "cron", c.Cron)
	default:
		if strings.TrimSpace(c.Cron) != "" {
			base = i18n.Tf("backup.sched.cron", "cron", c.Cron)
		} else {
			base = c.Preset
		}
	}
	if tz := strings.TrimSpace(c.TZ); tz != "" && !strings.EqualFold(tz, "local") {
		base += i18n.Tf("backup.sched.tz", "tz", tz)
	}
	if j := strings.TrimSpace(c.Jitter); j != "" {
		base += i18n.Tf("backup.sched.jitter", "jitter", j)
	}
	return base
}

func skipLabel(code string) string {
	switch code {
	case "missing":
		return i18n.T("backup.skip.missing")
	case "parse":
		return i18n.T("backup.skip.parse")
	case "attachment_missing":
		return i18n.T("backup.skip.attachment_missing")
	case "attachment_corrupt":
		return i18n.T("backup.skip.attachment_corrupt")
	case "attachment_read":
		return i18n.T("backup.skip.attachment_read")
	case "memory_read":
		return i18n.T("backup.skip.memory_read")
	case "tree_read":
		return i18n.T("backup.skip.tree_read")
	default:
		return code
	}
}

func backupTimeLabel(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return t.Local().Format("2006-01-02 15:04:05")
}

func statusView(st backup.TargetStatus) uiapi.BackupTargetStatusView {
	v := uiapi.BackupTargetStatusView{
		Encryption: st.Encryption, LastSnapshot: st.LastSnapshot, LastStatus: st.LastStatus,
		LastError: st.LastError, LastUploadedChunks: st.LastUploadedChunks, LastUploadedBytes: st.LastUploadedBytes,
		Running: st.Running, Progress: st.Progress,
		EncryptionText: backupEncLabel(st.Encryption),
		ScheduleText:   backupSchedLabel(st.Schedule),
	}
	if !st.LastAttemptAt.IsZero() {
		v.LastAttemptAt = st.LastAttemptAt.UTC().Format(time.RFC3339)
	}
	if !st.LastSuccessAt.IsZero() {
		v.LastSuccessAt = st.LastSuccessAt.UTC().Format(time.RFC3339)
	}
	if !st.NextDueAt.IsZero() {
		v.NextDueAt = st.NextDueAt.UTC().Format(time.RFC3339)
	}
	for _, sk := range st.LastSkipped {
		v.LastSkipped = append(v.LastSkipped, uiapi.BackupSkippedView{Conversation: sk.Conversation, Reason: skipLabel(sk.Reason)})
	}
	var lines []string
	if st.LastAttemptAt.IsZero() {
		lines = append(lines, i18n.T("backup.cmd.last_never"))
	} else {
		lines = append(lines, i18n.Tf("backup.cmd.last", "status", backup.StatusText(st.LastStatus), "time", backupTimeLabel(st.LastAttemptAt),
			"snapshot", st.LastSnapshot, "chunks", st.LastUploadedChunks, "bytes", st.LastUploadedBytes))
	}
	if st.LastError != "" {
		lines = append(lines, i18n.Tf("backup.cmd.last_error", "err", st.LastError))
	}
	if len(st.LastSkipped) > 0 {
		parts := make([]string, 0, len(st.LastSkipped))
		for _, sk := range st.LastSkipped {
			parts = append(parts, sk.Conversation+": "+skipLabel(sk.Reason))
		}
		lines = append(lines, i18n.Tf("backup.cmd.skipped", "items", strings.Join(parts, "; ")))
	}
	if st.NextDueAt.IsZero() {
		lines = append(lines, i18n.T("backup.cmd.next_none"))
	} else {
		lines = append(lines, i18n.Tf("backup.cmd.next", "time", backupTimeLabel(st.NextDueAt)))
	}
	if st.Running {
		if st.Progress != "" {
			lines = append(lines, i18n.Tf("backup.cmd.progress", "progress", st.Progress))
		} else {
			lines = append(lines, i18n.T("backup.cmd.running"))
		}
	}
	v.StatusText = strings.Join(lines, "\n")
	return v
}

func snapshotViews(list []backup.SnapshotInfo) []uiapi.BackupSnapshotView {
	out := make([]uiapi.BackupSnapshotView, 0, len(list))
	for _, s := range list {
		out = append(out, uiapi.BackupSnapshotView{
			ID: s.ID, CreatedAt: s.CreatedAt.Local().Format("2006-01-02 15:04:05"), AppVersion: s.AppVersion,
			Profile: s.Profile, Conversations: s.Conversations, Files: s.Files, Bytes: s.Bytes, Size: s.Size,
		})
	}
	return out
}

// currentBackupConfig 读盘上当前配置（设置窗可能刚保存过）。
func (a *backupUIAdmin) currentBackupConfig() *fileConfig {
	cfg := a.w.cfg
	if a.w.cfgPath != "" {
		if fresh, err := loadConfig(a.w.cfgPath); err == nil {
			cfg = fresh
		}
	}
	return cfg
}

func (a *backupUIAdmin) activeStatus() map[string]backup.TargetStatus {
	out := map[string]backup.TargetStatus{}
	if a.w == nil || a.w.backupSvc == nil {
		return out
	}
	for _, st := range a.w.backupSvc.StatusCached() {
		out[st.Name] = st
	}
	return out
}

func (a *backupUIAdmin) Snapshot() uiapi.BackupSnapshot {
	var out uiapi.BackupSnapshot
	cfg := a.currentBackupConfig()
	statuses := a.activeStatus()
	if cfg != nil && len(cfg.Backup.Targets) > 0 {
		names := make([]string, 0, len(cfg.Backup.Targets))
		for name := range cfg.Backup.Targets {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			t, _, err := validateBackupTarget(name, cfg.Backup.Targets[name])
			if err != nil {
				continue
			}
			v := uiapi.BackupTargetView{
				Name: name, Kind: t.Kind, Enabled: t.IsEnabled(), Items: append([]string(nil), t.Items...),
				Schedule: scheduleView(t.Schedule), Keep: t.EffectiveKeep(), Passphrase: t.Passphrase,
				Options: optionsView(t.Kind, t.Options),
			}
			if st, ok := statuses[name]; ok {
				v.Active = true
				v.Status = statusView(st)
			} else {
				v.Status.Encryption = ""
				v.Status.EncryptionText = ""
				v.Status.ScheduleText = backupSchedLabel(t.Schedule)
				v.Status.StatusText = i18n.T("backup.ui.restart_pending")
			}
			out.Targets = append(out.Targets, v)
		}
	}
	if a.w != nil && a.w.store != nil {
		if list, err := a.w.store.List(context.Background()); err == nil {
			sort.Slice(list, func(i, j int) bool { return list[i].UpdatedAt.After(list[j].UpdatedAt) })
			for _, s := range list {
				title := strings.TrimSpace(s.Title)
				if title == "" {
					title = i18n.T("session.default_title")
				}
				out.Conversations = append(out.Conversations, uiapi.BackupConversationView{ID: string(s.ID), Title: title})
			}
		}
	}
	out.Restore = a.RestoreState()
	return out
}

func (a *backupUIAdmin) SaveTarget(in uiapi.BackupTargetInput) error {
	name := strings.TrimSpace(in.Name)
	orig := strings.TrimSpace(in.OriginalName)
	if !backup.ValidTargetName(name) {
		return fmt.Errorf("%s", i18n.T("backup.ui.err.name"))
	}
	raw, err := targetEntryRaw(in)
	if err != nil {
		return err
	}
	t, _, err := validateBackupTarget(name, raw)
	if err != nil {
		return err
	}
	cfg := a.currentBackupConfig()
	if cfg == nil {
		return fmt.Errorf("%s", i18n.T("backup.err.store_unavailable"))
	}
	if orig != name {
		if _, exists := cfg.Backup.Targets[name]; exists {
			return fmt.Errorf("%s", i18n.Tf("backup.ui.err.exists", "name", name))
		}
	}
	// 已有仓库的加密模式不可通过改配置静默切换：用启动期服务缓存的状态判断，
	// 不在界面线程同步访问远端；未知模式留给运行时 openRepo 再拦。
	if a.w != nil && a.w.backupSvc != nil {
		if st, perr := a.w.backupSvc.CachedStatusOne(name); perr == nil {
			if st.Encryption == backup.EncryptionNone && t.Passphrase != "" {
				return fmt.Errorf("%s", i18n.T("backup.err.mode_conflict_plain"))
			}
			if st.Encryption == backup.EncryptionAES && t.Passphrase == "" {
				return fmt.Errorf("%s", i18n.T("backup.err.mode_conflict_aes"))
			}
		}
	}
	err = persistConfig(a.w.cfgPath, func(generic map[string]any) {
		bSec := ensureSection(generic, "backup")
		targets := ensureSection(bSec, "targets")
		if orig != "" && orig != name {
			delete(targets, orig)
		}
		var obj map[string]any
		if json.Unmarshal(raw, &obj) == nil {
			targets[name] = obj
		}
	})
	if err != nil {
		return err
	}
	return nil
}

func (a *backupUIAdmin) DeleteTarget(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("%s", i18n.T("backup.err.target_name_empty"))
	}
	cfg := a.currentBackupConfig()
	if cfg == nil {
		return fmt.Errorf("%s", i18n.T("backup.err.store_unavailable"))
	}
	if _, ok := cfg.Backup.Targets[name]; !ok {
		return fmt.Errorf("%s", i18n.Tf("backup.err.target_unknown", "name", name))
	}
	return persistConfig(a.w.cfgPath, func(generic map[string]any) {
		bSec := ensureSection(generic, "backup")
		targets := ensureSection(bSec, "targets")
		delete(targets, name)
	})
}

// RefreshStatus 显式刷新：状态查询会读远端 repo.json 并把加密模式写回状态缓存，
// 供设置窗「刷新」异步调用（界面打开本身只读缓存，不访问网络）。
func (a *backupUIAdmin) RefreshStatus() error {
	if a.w == nil || a.w.backupSvc == nil {
		return fmt.Errorf("%s", i18n.T("backup.err.store_unavailable"))
	}
	a.w.backupSvc.Status(context.Background())
	return nil
}

func (a *backupUIAdmin) CheckTarget(name string) error {
	if a.w == nil || a.w.backupSvc == nil {
		return fmt.Errorf("%s", i18n.T("backup.err.store_unavailable"))
	}
	return a.w.backupSvc.Check(context.Background(), name)
}

func (a *backupUIAdmin) RunTarget(name string) error {
	if a.w == nil || a.w.backupSvc == nil {
		return fmt.Errorf("%s", i18n.T("backup.err.store_unavailable"))
	}
	return a.w.backupSvc.Trigger(name)
}

func (a *backupUIAdmin) Snapshots(name string) ([]uiapi.BackupSnapshotView, error) {
	if a.w == nil || a.w.backupSvc == nil {
		return nil, fmt.Errorf("%s", i18n.T("backup.err.store_unavailable"))
	}
	list, err := a.w.backupSvc.List(context.Background(), name)
	if err != nil {
		return nil, err
	}
	return snapshotViews(list), nil
}

// restoreTargetAndEngine 把向导输入编成恢复目标与临时引擎。直接输入的口令原文通过
// 特殊 secret 名交给本次引擎解析，不写配置、不进日志。
func (a *backupUIAdmin) restoreTargetAndEngine(in uiapi.BackupRestoreInput) (backup.TargetConfig, *backup.Engine, error) {
	opts, err := optionsFromView(in.Kind, in.Options)
	if err != nil {
		return backup.TargetConfig{}, nil, err
	}
	t := backup.TargetConfig{Name: "restore", Kind: in.Kind, Options: opts}
	pass := strings.TrimSpace(in.Passphrase)
	rawPass := ""
	if pass != "" {
		if strings.HasPrefix(pass, "secret:") {
			t.Passphrase = pass
		} else {
			rawPass = pass
			t.Passphrase = "secret:" + restoreRawPassPrefix
		}
	}
	if _, err := validateTargetOptions(t.Name, t); err != nil {
		return backup.TargetConfig{}, nil, err
	}
	eng := a.w.backupEngine()
	if rawPass != "" {
		eng.ResolveSecret = func(ctx context.Context, ref string) (string, error) {
			if ref == t.Passphrase {
				return rawPass, nil
			}
			return a.w.resolveBackupSecret(ctx, ref)
		}
	}
	return t, eng, nil
}

func (a *backupUIAdmin) ProbeRestore(in uiapi.BackupRestoreInput) (uiapi.BackupRestoreProbeResult, error) {
	t, eng, err := a.restoreTargetAndEngine(in)
	if err != nil {
		return uiapi.BackupRestoreProbeResult{}, err
	}
	ctx := context.Background()
	enc := ""
	if a.w != nil && a.w.backupSvc != nil {
		probe := backup.NewService(eng, []backup.TargetConfig{t})
		if st, err := probe.StatusOne(ctx, t.Name); err == nil {
			enc = st.Encryption
		}
	}
	if enc == backup.EncryptionAES && strings.TrimSpace(in.Passphrase) == "" {
		return uiapi.BackupRestoreProbeResult{NeedsPassphrase: true, Encryption: enc}, nil
	}
	list, err := eng.ListSnapshots(ctx, t)
	if err != nil {
		return uiapi.BackupRestoreProbeResult{Encryption: enc}, err
	}
	return uiapi.BackupRestoreProbeResult{Encryption: enc, Snapshots: snapshotViews(list)}, nil
}

func (a *backupUIAdmin) StartRestore(req uiapi.BackupRestoreRequest) error {
	into := strings.TrimSpace(req.Into)
	if into == "" {
		return fmt.Errorf("%s", i18n.T("backup.ui.err.restore_name"))
	}
	t, eng, err := a.restoreTargetAndEngine(req.Input)
	if err != nil {
		return err
	}
	a.mu.Lock()
	if a.restore.Running {
		a.mu.Unlock()
		return fmt.Errorf("%s", i18n.T("backup.ui.err.restore_busy"))
	}
	a.restore = uiapi.BackupRestoreState{Running: true, Stage: "open_repo", Total: 1}
	a.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Hour)
		defer cancel()
		rec, rerr := eng.Restore(ctx, t, backup.RestoreOptions{
			SnapshotID: strings.TrimSpace(req.SnapshotID), Into: into,
			Progress: func(stage string, done, total int) {
				a.mu.Lock()
				a.restore.Stage = stage
				a.restore.Done = done
				a.restore.Total = total
				a.mu.Unlock()
			},
		})
		a.mu.Lock()
		defer a.mu.Unlock()
		a.restore.Running = false
		if rerr != nil {
			a.restore.Stage = "failed"
			a.restore.Error = rerr.Error()
			return
		}
		a.restore.Stage = "finished"
		a.restore.Receipt = &uiapi.BackupRestoreReceiptView{
			SnapshotID: rec.SnapshotID, SnapshotTime: rec.SnapshotTime.Local().Format("2006-01-02 15:04:05"),
			Encryption: rec.Encryption, Conversations: rec.Conversations, Files: rec.Files,
			Bytes: rec.Bytes, NewProfile: rec.NewProfile, SecretRefs: append([]string(nil), rec.SecretRefs...),
		}
	}()
	return nil
}

func (a *backupUIAdmin) RestoreState() uiapi.BackupRestoreState {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.restore
}

func (a *backupUIAdmin) ResetRestore() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.restore.Running {
		return fmt.Errorf("%s", i18n.T("backup.ui.err.restore_busy"))
	}
	a.restore = uiapi.BackupRestoreState{}
	return nil
}
