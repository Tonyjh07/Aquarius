package app

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/app/backup"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/common/schedule"
)

// BackupAdmin 异机备份管理面（装配根实现；/backup 与设置窗共用同一个服务）。
type BackupAdmin interface {
	// Status 查询目标状态；name 为空返回全部配置目标。
	Status(ctx context.Context, name string) ([]backup.TargetStatus, error)
	// Trigger 异步触发一次手动备份。
	Trigger(name string) error
	// List 解锁仓库并列出快照（最新在前）。
	List(ctx context.Context, name string) ([]backup.SnapshotInfo, error)
}

func (s *Session) execBackup(ctx context.Context, args []string) (string, error) {
	if len(args) == 0 {
		return "", fmt.Errorf("%s", i18n.T("usage.backup"))
	}
	if s.backup == nil {
		return "", fmt.Errorf("%s", i18n.T("backup.cmd.missing"))
	}
	sub := strings.ToLower(strings.TrimSpace(args[0]))
	target := ""
	if len(args) > 1 {
		target = strings.TrimSpace(args[1])
	}
	switch sub {
	case "status":
		list, err := s.backup.Status(ctx, target)
		if err != nil {
			return "", err
		}
		return formatBackupStatus(list), nil
	case "run":
		if target == "" {
			return "", fmt.Errorf("%s", i18n.T("usage.backup"))
		}
		if err := s.backup.Trigger(target); err != nil {
			return "", err
		}
		return i18n.Tf("backup.cmd.run.accepted", "name", target), nil
	case "list":
		if target == "" {
			return "", fmt.Errorf("%s", i18n.T("usage.backup"))
		}
		list, err := s.backup.List(ctx, target)
		if err != nil {
			return "", err
		}
		if len(list) == 0 {
			return i18n.Tf("backup.cmd.list.none", "name", target), nil
		}
		enc := backupEncText(list[0].Encryption)
		var b strings.Builder
		b.WriteString(i18n.Tf("backup.cmd.list.header", "name", target, "enc", enc))
		for _, it := range list {
			b.WriteString("\n")
			b.WriteString(i18n.Tf("backup.cmd.list.row",
				"id", it.ID, "time", formatBackupTime(it.CreatedAt),
				"conversations", it.Conversations, "files", it.Files,
				"bytes", it.Bytes, "profile", it.Profile))
			if it.Encryption == backup.EncryptionNone {
				b.WriteString(" ")
				b.WriteString(i18n.T("backup.enc.plain_mark"))
			}
		}
		return b.String(), nil
	default:
		return "", fmt.Errorf("%s", i18n.T("usage.backup"))
	}
}

func formatBackupTime(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return t.Local().Format("2006-01-02 15:04:05")
}

func enabledText(v bool) string {
	if v {
		return i18n.T("backup.cmd.enabled")
	}
	return i18n.T("backup.cmd.disabled")
}

func backupEncText(enc string) string {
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

func skipReasonText(code string) string {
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

func scheduleText(c *schedule.Config) string {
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

func formatBackupStatus(list []backup.TargetStatus) string {
	if len(list) == 0 {
		return i18n.T("backup.cmd.status.none")
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	var b strings.Builder
	for i, st := range list {
		if i > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString(i18n.Tf("backup.cmd.target", "name", st.Name, "kind", st.Kind, "enabled", enabledText(st.Enabled)))
		b.WriteString("\n" + i18n.Tf("backup.cmd.schedule", "desc", scheduleText(st.Schedule)))
		b.WriteString("\n" + i18n.Tf("backup.cmd.encryption", "mode", backupEncText(st.Encryption)))
		if st.LastAttemptAt.IsZero() {
			b.WriteString("\n" + i18n.T("backup.cmd.last_never"))
		} else {
			b.WriteString("\n" + i18n.Tf("backup.cmd.last",
				"status", backup.StatusText(st.LastStatus), "time", formatBackupTime(st.LastAttemptAt),
				"snapshot", st.LastSnapshot, "chunks", st.LastUploadedChunks, "bytes", st.LastUploadedBytes))
		}
		if st.LastError != "" {
			b.WriteString("\n" + i18n.Tf("backup.cmd.last_error", "err", st.LastError))
		}
		if len(st.LastSkipped) > 0 {
			parts := make([]string, 0, len(st.LastSkipped))
			for _, sk := range st.LastSkipped {
				parts = append(parts, sk.Conversation+": "+skipReasonText(sk.Reason))
			}
			b.WriteString("\n" + i18n.Tf("backup.cmd.skipped", "items", strings.Join(parts, "; ")))
		}
		if st.NextDueAt.IsZero() {
			b.WriteString("\n" + i18n.T("backup.cmd.next_none"))
		} else {
			b.WriteString("\n" + i18n.Tf("backup.cmd.next", "time", formatBackupTime(st.NextDueAt)))
		}
		if st.Running {
			if st.Progress != "" {
				b.WriteString("\n" + i18n.Tf("backup.cmd.progress", "progress", st.Progress))
			} else {
				b.WriteString("\n" + i18n.T("backup.cmd.running"))
			}
		}
	}
	return b.String()
}
