package boot

import (
	"context"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/adapter/envclient"
	"github.com/Tonyjh07/Aquarius/internal/adapter/jobproc"
	"github.com/Tonyjh07/Aquarius/internal/adapter/toolbuiltin"
	"github.com/Tonyjh07/Aquarius/internal/boot/logging"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
	"github.com/Tonyjh07/Aquarius/internal/port/envwire"
)

// runRuntimeSignal 给运行端接上信号上下文再进入反向连接循环。
func (w *wiring) runRuntimeSignal() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return w.runRuntime(ctx)
}

// runRuntime 运行端装配：只装环境工具与所需依赖，不装 LLM、会话、记忆、界面。
func (w *wiring) runRuntime(ctx context.Context) int {
	if strings.TrimSpace(w.connect) == "" {
		w.noteText(logging.LevelError, logging.Boot, "log.boot.runtime_connect_required", "log.act.fail", i18n.T("cmd.boot.err.runtime_connect"))
		return 2
	}
	jobs, err := jobproc.New(filepath.Join(w.profileDir, "jobs"), jobproc.Options{Secrets: w.modelSecrets()})
	if err != nil {
		w.noteText(logging.LevelError, logging.Boot, "log.boot.runtime_jobs_failed", "log.act.fail", err.Error())
		return 1
	}
	defer jobs.Close()
	toolTimeout := time.Duration(w.cfg.Limits.ToolTimeoutSec) * time.Second
	if w.cfg.Limits.ToolTimeoutSec <= 0 {
		toolTimeout = 60 * time.Second
	}
	all := toolbuiltin.New(toolbuiltin.Deps{
		Jobs:           jobs,
		ToolTimeout:    toolTimeout,
		AutoBackground: w.cfg.Tasks.AutoBackground,
		Secrets:        w.modelSecrets(),
		Sandbox:        w.sandboxDir,
	})
	var envTools []port.Tool
	var names []string
	for _, t := range all {
		name := t.Spec().Name
		if toolbuiltin.IsEnvTool(name) {
			envTools = append(envTools, t)
			names = append(names, name)
		}
	}
	ident, err := envclient.EnsureIdentity(filepath.Join(w.profileDir, "runtime_identity.json"), w.devName, runtime.GOOS)
	if err != nil {
		w.noteText(logging.LevelError, logging.Boot, "log.boot.runtime_identity_failed", "log.act.fail", err.Error())
		return 1
	}
	workdir, _ := os.Getwd()
	pathStyle := "posix"
	if runtime.GOOS == "windows" {
		pathStyle = "windows"
	}
	cli := envclient.New(envclient.Options{
		BaseURL: w.connect,
		Token:   w.token,
		Info: envwire.RegisterRequest{
			Protocol:  envwire.Version,
			Build:     w.version,
			EnvID:     ident.EnvID,
			Name:      ident.Name,
			Platform:  ident.Platform,
			WorkDir:   workdir,
			PathStyle: pathStyle,
			Tools:     names,
		},
		Tools: envTools,
		Log:   w.envLogf,
	})
	if err := cli.Run(ctx); err != nil {
		w.noteText(logging.LevelError, logging.Boot, "log.boot.runtime_exit", "log.act.fail", err.Error())
		return 1
	}
	return 0
}
