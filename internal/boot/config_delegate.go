package boot

// 外部代理转交的配置面（§5.18/D244）：`delegate.agents` 是**唯一事实源**——不内置各家
// 预设（registry 里四十多家代理的命令名、启动参数、登录方式都由各家代理自己决定，变得比
// 本程序发版快）。这里只做解析、归一与上限校验。

import (
	"fmt"
	"strings"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/adapter/acpgate"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// delegateConfig config.json 的 delegate 段。
type delegateConfig struct {
	// Agents 代理清单（按声明序；`default` 最多一条）。
	Agents []delegateAgentConfig `json:"agents"`
	// TimeoutSec 单次转交总闸（秒）。键缺失 = 缺省 1800；显式 0 = 不限。
	TimeoutSec *int `json:"timeout_sec,omitempty"`
	// MaxConcurrent / MaxTotal 每会话与全局的同时转交上限；0/省略 = 端口缺省（2/4）。
	MaxConcurrent int `json:"max_concurrent,omitempty"`
	MaxTotal      int `json:"max_total,omitempty"`
	// OutsideReadMax 越界读的询问次数（D284）：省略 = 8；-1 = 不限（每次都问）；
	// 0 = 一次都不问，直接拒并留档。
	OutsideReadMax *int `json:"outside_read_max,omitempty"`
	// Terminal 是否申报 terminal 能力（A3）：省略 = 申报；写 false 之后五个 terminal/*
	// 方法一律 -32601，代理只能自己起 shell——那条路看不见，也审不了。
	Terminal *bool `json:"terminal,omitempty"`
	// TerminalAskMax 命令确认的询问次数（A3）：省略 = 8；-1 = 不限；0 = 一次都不问，
	// 直接拒并留档。与 OutsideReadMax 同构，用户不必学第二套形状。
	TerminalAskMax *int `json:"terminal_ask_max,omitempty"`
}

// delegateAgentConfig 一个外部代理的声明（形状照 mcpServers：command + args + env）。
type delegateAgentConfig struct {
	Name    string            `json:"name"`
	Command string            `json:"command"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"` // 值支持 secret:<名>
	WorkDir string            `json:"workdir,omitempty"`
	// Enabled 键缺失 = 启用（写 false 才停用）：老配置没有这一段时不该把代理全关掉。
	Enabled *bool `json:"enabled,omitempty"`
	Default bool  `json:"default,omitempty"`
	// Options 建会话后要设上的会话选项（D287）：键是代理广告的配置项名（`model` /
	// `mode` / `thinking` 这类），值是代理广告的候选。解析期只查空键与空值——某项存不存在
	// 要等连上代理才知道，只能留到转交时报。
	Options map[string]string `json:"options,omitempty"`
}

// delegateOptions 解析成 acpgate.Options（含全部校验）。配置错误在启动期报，不拖到
// 第一次转交才暴露——那时用户已经等了十几分钟。
func (c *fileConfig) delegateOptions(secrets port.Secrets, confirmer port.Confirmer,
	current func() conversation.ID, log port.Log) (acpgate.Options, error) {
	opts := acpgate.Options{Secrets: secrets, Confirmer: confirmer, CurrentSession: current, Log: log}
	d := c.Delegate

	if n := d.TimeoutSec; n != nil {
		if *n < 0 {
			return opts, fmt.Errorf("%s", i18n.Tf("cmd.config.err.delegate_timeout_neg", "n", *n))
		}
		if time.Duration(*n)*time.Second > port.MaxDelegateTimeout {
			return opts, fmt.Errorf("%s", i18n.Tf("cmd.config.err.delegate_timeout_max",
				"max", int(port.MaxDelegateTimeout/time.Second), "n", *n))
		}
		opts.Timeout = time.Duration(*n) * time.Second
	} else {
		opts.Timeout = port.DefaultDelegateTimeout
	}
	if d.MaxConcurrent < 0 || d.MaxTotal < 0 {
		return opts, fmt.Errorf("%s", i18n.T("cmd.config.err.delegate_negative"))
	}
	opts.MaxConcurrent, opts.MaxTotal = d.MaxConcurrent, d.MaxTotal
	if n := d.OutsideReadMax; n != nil {
		if *n < port.DelegateOutsideReadUnlimited {
			return opts, fmt.Errorf("%s", i18n.Tf("cmd.config.err.delegate_outside_read",
				"n", *n, "min", port.DelegateOutsideReadUnlimited))
		}
		opts.OutsideReadAsks = n
	}
	if d.Terminal != nil {
		opts.Terminal = d.Terminal
	}
	if n := d.TerminalAskMax; n != nil {
		if *n < port.DelegateTerminalAskUnlimited {
			return opts, fmt.Errorf("%s", i18n.Tf("cmd.config.err.delegate_terminal_ask",
				"n", *n, "min", port.DelegateTerminalAskUnlimited))
		}
		opts.TerminalAsks = n
	}

	seen := map[string]bool{}
	defaults := 0
	for i, a := range d.Agents {
		name := strings.TrimSpace(a.Name)
		if name == "" {
			return opts, fmt.Errorf("%s", i18n.Tf("cmd.config.err.delegate_name_missing", "i", i))
		}
		if seen[name] {
			return opts, fmt.Errorf("%s", i18n.Tf("cmd.config.err.delegate_name_dup",
				"i", i, "name", name))
		}
		seen[name] = true
		cmd := strings.TrimSpace(a.Command)
		if cmd == "" {
			return opts, fmt.Errorf("%s", i18n.Tf("cmd.config.err.delegate_command_missing",
				"i", i, "name", name))
		}
		wd := strings.TrimSpace(a.WorkDir)
		if wd != "" && !isAbsPath(wd) {
			return opts, fmt.Errorf("%s", i18n.Tf("cmd.config.err.delegate_workdir",
				"i", i, "name", name, "workdir", a.WorkDir))
		}
		enabled := a.Enabled == nil || *a.Enabled
		if a.Default {
			defaults++
			if !enabled {
				return opts, fmt.Errorf("%s", i18n.Tf("cmd.config.err.delegate_default_disabled",
					"i", i, "name", name))
			}
		}
		var sessionOpts map[string]string
		for k, v := range a.Options {
			key, val := strings.TrimSpace(k), strings.TrimSpace(v)
			if key == "" || val == "" {
				return opts, fmt.Errorf("%s", i18n.Tf("cmd.config.err.delegate_option_empty",
					"i", i, "name", name))
			}
			if sessionOpts == nil {
				sessionOpts = make(map[string]string, len(a.Options))
			}
			sessionOpts[key] = val
		}
		opts.Agents = append(opts.Agents, acpgate.Agent{
			Name: name, Command: cmd, Args: a.Args, Env: a.Env,
			WorkDir: wd, Enabled: enabled, Default: a.Default, Options: sessionOpts,
		})
	}
	if defaults > 1 {
		return opts, fmt.Errorf("%s", i18n.Tf("cmd.config.err.delegate_default_multi", "n", defaults))
	}
	return opts, nil
}

// isAbsPath 绝对路径判定（共用 port 那一份：Windows 盘符、Unix 斜杠、UNC 简写都认）。
func isAbsPath(p string) bool { return port.AbsPath(p) }
