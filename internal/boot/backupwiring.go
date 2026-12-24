package boot

// backupwiring.go 异机备份的装配根适配：配置校验、存储适配器工厂、服务启停，
// 以及命令面/设置窗共用的管理面实现。

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/adapter/backuplocal"
	"github.com/Tonyjh07/Aquarius/internal/adapter/backupwebdav"
	"github.com/Tonyjh07/Aquarius/internal/adapter/decorate"
	"github.com/Tonyjh07/Aquarius/internal/app/backup"
	"github.com/Tonyjh07/Aquarius/internal/boot/logging"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// parseBackupTargets 严格校验 backup.targets 并返回排序后的目标列表与明文 HTTP 告警。
func parseBackupTargets(cfg *fileConfig) ([]backup.TargetConfig, []string, error) {
	if cfg == nil || len(cfg.Backup.Targets) == 0 {
		return nil, nil, nil
	}
	names := make([]string, 0, len(cfg.Backup.Targets))
	for name := range cfg.Backup.Targets {
		names = append(names, name)
	}
	sort.Strings(names)
	var out []backup.TargetConfig
	var warns []string
	for _, name := range names {
		t, ws, err := validateBackupTarget(name, cfg.Backup.Targets[name])
		if err != nil {
			return nil, nil, err
		}
		out = append(out, t)
		warns = append(warns, ws...)
	}
	return out, warns, nil
}

func validateBackupTarget(name string, raw json.RawMessage) (backup.TargetConfig, []string, error) {
	t, err := backup.ParseTarget(name, raw)
	if err != nil {
		return t, nil, err
	}
	warns, err := validateTargetOptions(name, t)
	return t, warns, err
}

// validateTargetOptions 校验 kind 与适配器选项（备份目标和恢复目标共用）。
func validateTargetOptions(name string, t backup.TargetConfig) ([]string, error) {
	var warns []string
	switch t.Kind {
	case "local":
		if _, err := backuplocal.ParseOptions(t.Options); err != nil {
			return nil, fmt.Errorf("%s", i18n.Tf("backup.err.target_option", "name", name, "err", err))
		}
	case "webdav":
		o, err := backupwebdav.ParseOptions(t.Options)
		if err != nil {
			return nil, fmt.Errorf("%s", i18n.Tf("backup.err.target_option", "name", name, "err", err))
		}
		if backupwebdav.PrefersPlainHTTP(o) {
			warns = append(warns, name)
		}
	default:
		return nil, fmt.Errorf("%s", i18n.Tf("backup.err.target_kind", "name", name, "kind", t.Kind))
	}
	return warns, nil
}

func (w *wiring) resolveBackupSecret(ctx context.Context, ref string) (string, error) {
	name := strings.TrimPrefix(ref, "secret:")
	if name == "" || name == ref {
		return "", fmt.Errorf("%s", i18n.T("backup.err.secret_unresolved"))
	}
	if w.secrets == nil {
		return "", fmt.Errorf("%s", i18n.T("backup.err.secret_unresolved"))
	}
	return w.secrets.Get(ctx, name)
}

// newBackupStore 按 kind 构造适配器并叠加传输重试装饰器。
func (w *wiring) newBackupStore(ctx context.Context, target backup.TargetConfig) (port.BackupStore, error) {
	switch target.Kind {
	case "local":
		o, err := backuplocal.ParseOptions(target.Options)
		if err != nil {
			return nil, err
		}
		st, err := backuplocal.New(o)
		if err != nil {
			return nil, err
		}
		return decorate.NewBackupRetry(st, decorate.BackupRetryOptions{}), nil
	case "webdav":
		o, err := backupwebdav.ParseOptions(target.Options)
		if err != nil {
			return nil, err
		}
		var password string
		if o.Password != "" {
			password, err = w.resolveBackupSecret(ctx, o.Password)
			if err != nil {
				return nil, fmt.Errorf("%s", i18n.T("backup.err.secret_unresolved"))
			}
		}
		st, err := backupwebdav.New(o, password)
		if err != nil {
			return nil, err
		}
		return decorate.NewBackupRetry(st, decorate.BackupRetryOptions{}), nil
	default:
		return nil, fmt.Errorf("%s", i18n.Tf("backup.err.target_kind", "name", target.Name, "kind", target.Kind))
	}
}

func (w *wiring) backupEngine() *backup.Engine {
	return &backup.Engine{
		DataDir: w.dir, ProfileDir: w.profileDir, ProfileName: w.profileName,
		AppVersion: w.version, ResolveSecret: w.resolveBackupSecret,
		NewStore: w.newBackupStore, Log: w.logFrom,
	}
}

// startBackupService 在日志打开后启动备份服务（所有完成 profile 装配的角色都生效），返回停止函数。
func (w *wiring) startBackupService(ctx context.Context) func() {
	svc := backup.NewService(w.backupEngine(), w.backupTargets)
	if err := svc.LoadState(); err != nil {
		w.log.Warn(logging.Backup, "log.backup.state_corrupt", "log.act.backup_warned", "err", err)
	}
	w.backupSvc = svc
	svc.Start(ctx)
	return svc.Stop
}

// backupAdmin 把备份服务适配为 app.BackupAdmin（/backup 命令）。
type backupAdmin struct{ w *wiring }

func (a backupAdmin) Status(ctx context.Context, name string) ([]backup.TargetStatus, error) {
	if a.w == nil || a.w.backupSvc == nil {
		return nil, fmt.Errorf("%s", i18n.T("backup.err.store_unavailable"))
	}
	if name != "" {
		st, err := a.w.backupSvc.StatusOne(ctx, name)
		if err != nil {
			return nil, err
		}
		return []backup.TargetStatus{st}, nil
	}
	return a.w.backupSvc.Status(ctx), nil
}

func (a backupAdmin) Trigger(name string) error {
	if a.w == nil || a.w.backupSvc == nil {
		return fmt.Errorf("%s", i18n.T("backup.err.store_unavailable"))
	}
	if name == "" {
		return fmt.Errorf("%s", i18n.T("usage.backup"))
	}
	return a.w.backupSvc.Trigger(name)
}

func (a backupAdmin) List(ctx context.Context, name string) ([]backup.SnapshotInfo, error) {
	if a.w == nil || a.w.backupSvc == nil {
		return nil, fmt.Errorf("%s", i18n.T("backup.err.store_unavailable"))
	}
	if name == "" {
		return nil, fmt.Errorf("%s", i18n.T("usage.backup"))
	}
	return a.w.backupSvc.List(ctx, name)
}
