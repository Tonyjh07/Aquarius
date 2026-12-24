package boot

// backup_cli.go 空机/无头恢复入口：`aquarius backup restore --target-file ... --into ...`。
// 与设置窗恢复向导共用 backup.Engine.Restore。

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/term"

	"github.com/Tonyjh07/Aquarius/internal/adapter/backuplocal"
	"github.com/Tonyjh07/Aquarius/internal/adapter/backupwebdav"
	"github.com/Tonyjh07/Aquarius/internal/adapter/decorate"
	"github.com/Tonyjh07/Aquarius/internal/adapter/secretbin"
	"github.com/Tonyjh07/Aquarius/internal/app/backup"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

func isBackupCmd(args []string) bool {
	return len(args) > 0 && args[0] == "backup"
}

func runBackupCLI(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "restore" {
		fmt.Fprintln(stderr, i18n.T("usage.backup.cli"))
		return 2
	}
	fs := flag.NewFlagSet("aquarius backup restore", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var targetFile, snapshot, into, dataDir string
	fs.StringVar(&targetFile, "target-file", "", i18n.T("cmd.backup.flag.target_file"))
	fs.StringVar(&snapshot, "snapshot", "", i18n.T("cmd.backup.flag.snapshot"))
	fs.StringVar(&into, "into", "", i18n.T("cmd.backup.flag.into"))
	fs.StringVar(&dataDir, "data", "", i18n.T("cmd.boot.flag.data"))
	if err := fs.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() > 0 || strings.TrimSpace(targetFile) == "" || strings.TrimSpace(into) == "" {
		fmt.Fprintln(stderr, i18n.T("usage.backup.cli"))
		return 2
	}
	dir, err := resolveDataDir(dataDir)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	raw, err := os.ReadFile(targetFile)
	if err != nil {
		fmt.Fprintln(stderr, i18n.Tf("cmd.backup.err.read_target", "path", targetFile, "err", err))
		return 1
	}
	target, err := backup.ParseRestoreTarget("restore", raw)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if _, err := validateTargetOptions("restore", target); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	resolver := newCLISecretResolver(dir, target, stdin, stderr)
	eng := &backup.Engine{
		DataDir: dir, AppVersion: version,
		ResolveSecret: resolver.resolve,
		NewStore:      cliBackupStore(resolver.resolve),
	}
	rec, err := eng.Restore(context.Background(), target, backup.RestoreOptions{
		SnapshotID: snapshot, Into: into,
		Progress: func(stage string, done, total int) {
			if total > 0 && stage == "download" {
				fmt.Fprintf(stderr, "%s\n", i18n.Tf("cmd.backup.progress", "done", done, "total", total))
			}
		},
	})
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	printRestoreReceipt(stdout, rec)
	return 0
}

func printRestoreReceipt(w io.Writer, rec *backup.RestoreReceipt) {
	fmt.Fprintln(w, i18n.Tf("cmd.backup.restore.done", "profile", rec.NewProfile))
	fmt.Fprintln(w, i18n.Tf("cmd.backup.restore.meta",
		"snapshot", rec.SnapshotID, "time", rec.SnapshotTime.Local().Format("2006-01-02 15:04:05"),
		"mode", restoreEncText(rec.Encryption)))
	fmt.Fprintln(w, i18n.Tf("cmd.backup.restore.stats",
		"conversations", rec.Conversations, "files", rec.Files, "bytes", rec.Bytes))
	if len(rec.SecretRefs) > 0 {
		fmt.Fprintln(w, i18n.Tf("cmd.backup.restore.secrets", "names", strings.Join(rec.SecretRefs, ", ")))
	}
	fmt.Fprintln(w, i18n.Tf("cmd.backup.restore.switch", "profile", rec.NewProfile))
}

func restoreEncText(enc string) string {
	if enc == backup.EncryptionAES {
		return i18n.T("backup.enc.encrypted")
	}
	return i18n.T("backup.enc.plain")
}

type cliSecretResolver struct {
	dataDir   string
	target    backup.TargetConfig
	stdin     io.Reader
	stderr    io.Writer
	prompted  bool
	promptVal string
}

func newCLISecretResolver(dataDir string, target backup.TargetConfig, stdin io.Reader, stderr io.Writer) *cliSecretResolver {
	return &cliSecretResolver{dataDir: dataDir, target: target, stdin: stdin, stderr: stderr}
}

func (r *cliSecretResolver) lookup(name string) (string, bool) {
	if v := os.Getenv(name); v != "" {
		return v, true
	}
	raw, err := os.ReadFile(filepath.Join(r.dataDir, "config.json"))
	if err != nil {
		return "", false
	}
	var ptr struct {
		Profile string `json:"profile"`
	}
	if json.Unmarshal(raw, &ptr) != nil || ptr.Profile == "" {
		return "", false
	}
	profileDir := filepath.Join(r.dataDir, "profiles", ptr.Profile)
	if _, err := os.Stat(profileDir); err != nil {
		return "", false
	}
	bin, err := secretbin.New(profileDir)
	if err != nil {
		return "", false
	}
	v, err := bin.Get(context.Background(), name)
	if err != nil || v == "" {
		return "", false
	}
	return v, true
}

func (r *cliSecretResolver) resolve(ctx context.Context, ref string) (string, error) {
	name := strings.TrimPrefix(ref, "secret:")
	if name == "" || name == ref {
		return "", fmt.Errorf("%s", i18n.T("backup.err.secret_unresolved"))
	}
	if v, ok := r.lookup(name); ok {
		return v, nil
	}
	// 只有备份口令允许在终端交互输入；WebDAV 密码必须由环境变量或密钥库提供。
	if ref == r.target.Passphrase && r.prompted {
		return r.promptVal, nil
	}
	if ref == r.target.Passphrase {
		f, ok := r.stdin.(*os.File)
		if ok && term.IsTerminal(int(f.Fd())) {
			fmt.Fprint(r.stderr, i18n.Tf("cmd.backup.prompt.passphrase", "name", name))
			b, perr := term.ReadPassword(int(f.Fd()))
			fmt.Fprintln(r.stderr)
			if perr == nil && len(b) > 0 {
				r.prompted = true
				r.promptVal = string(b)
				return r.promptVal, nil
			}
		}
	}
	return "", fmt.Errorf("%s", i18n.Tf("cmd.backup.err.secret_missing", "name", name))
}

func cliBackupStore(resolve func(context.Context, string) (string, error)) func(context.Context, backup.TargetConfig) (port.BackupStore, error) {
	return func(ctx context.Context, target backup.TargetConfig) (port.BackupStore, error) {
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
				password, err = resolve(ctx, o.Password)
				if err != nil {
					return nil, err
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
}
