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
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
	"github.com/Tonyjh07/Aquarius/internal/port/envwire"
)

// runRuntimeSignal 给运行端接上信号上下文再进入反向连接循环。
func (w *wiring) runRuntimeSignal() int {
	ctx, stop := signal.NotifyContext(context.Background(), stopSignals()...)
	defer stop()
	return w.runRuntime(ctx)
}

// runRuntime 运行端装配：只装环境工具与所需依赖，不装 LLM、会话、记忆、界面。
func (w *wiring) runRuntime(ctx context.Context) int {
	if strings.TrimSpace(w.connect) == "" {
		return w.abort("%s", i18n.T("cmd.boot.err.runtime_connect"))
	}
	// 运行端不持有本地密钥库：服务器解析密钥引用后随调用下发，
	// 未解析的引用在这里按取不到失败，不能落到运行端本地库。
	jobs, err := jobproc.New(filepath.Join(w.profileDir, "jobs"), jobproc.Options{})
	if err != nil {
		return w.abort("%s: %v", i18n.T("cmd.boot.err.runtime_jobs"), err)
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
		return w.abort("%s: %v", i18n.T("cmd.boot.err.runtime_identity"), err)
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
		return w.abort("%s: %v", i18n.T("cmd.boot.err.runtime_exit"), err)
	}
	return 0
}
