package toolbuiltin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/common/modeltext"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/secretref"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// maxJobOut 任务执行回执的保头尾上限（§4.3"输出截断保头尾"）：头尾各半，
// 总量略小于常见 tool_output_chars（20000），Runner 的统一裁剪通常不再二次截断。
const maxJobOut = 16000

// defaultJobWait limits.tool_timeout_sec 缺省时的等待上限（与配置缺省 60s 一致）。
const defaultJobWait = 60 * time.Second

// jobRun 唯一命令运行入口：一条 shell 行对应一个任务，前台阻塞等待或后台立即返回。
// 执行类工具（D22 两列分工：Risk=Confirm，仅 full-access 免确认）。
type jobRun struct {
	jobs           port.JobManager
	secrets        port.ModelSecrets
	waitLimit      time.Duration
	autoBackground *bool
	onCall         func(tool.CallID, port.Job)
	onWait         func(conversation.ID, tool.CallID, port.Job, bool)
}

// autoBackgroundOn tasks.auto_background（nil = 开）。
func (t *jobRun) autoBackgroundOn() bool {
	return t.autoBackground == nil || *t.autoBackground
}

var (
	_ port.Tool        = (*jobRun)(nil)
	_ port.Interactive = (*jobRun)(nil)
)

// Interactive 等待上限自己管（到点解除挂接、任务转后台），不吃 Runner 缺省超时。
func (t *jobRun) Interactive() bool { return true }

func (t *jobRun) Spec() tool.Spec {
	return tool.Spec{
		Name: "job_run",
		Description: "Run a shell command line as a task. " +
			"Windows runs via cmd /c, others via sh -c; a non-zero exit is treated as failure and brings back the output. " +
			"Output is truncated head-and-tail and transcoded to UTF-8, so there is no need to switch the console code page with chcp. " +
			"The call waits up to wait_sec (default: the per-call tool time limit); if the command is still running when the limit is reached, " +
			"the task is detached to the background and the running receipt with its task ID is returned (use job_wait to collect it later), " +
			"unless auto-background is disabled in config, in which case the task is stopped and its final receipt is returned. " +
			"wait_sec=0 leaves the task running in the background and returns immediately. " +
			"Pass background=true to start detached and return immediately; background and wait_sec cannot be combined. " +
			"timeout_sec is the task's own timeout (0/omitted = no limit), not the tool-call wait limit. " +
			"workdir sets the process working directory (absolute path; defaults to the home directory). " +
			"To use a stored secret, either write @@secret:NAME@@ where the value should go or name it in env. " +
			"The command keeps the placeholder and env keeps secret:NAME, so neither the stored value nor the transcript reveals it; " +
			"env is the preferred form because it also stays out of the command line and the process list. " +
			"A reference in double quotes works on both platforms; on POSIX a reference inside single quotes is refused, " +
			"and on Windows a reference outside double quotes is refused. " +
			"job_wait, job_list, job_logs and job_kill manage the task after it starts.",
		Schema: jsonSchema(fmt.Sprintf(`{
			"type": "object",
			"properties": {
				"command": {"type": "string", "description": "the full shell command line to run"},
				"env": {"type": "object", "additionalProperties": {"type": "string"},
					"description": "environment variables for this command; a value of the form secret:NAME is replaced by that stored secret"},
				"workdir": {"type": "string", "description": "working directory (absolute path; defaults to the home directory)"},
				"background": {"type": "boolean", "description": "start detached and return a running receipt immediately (default false); cannot be combined with wait_sec"},
				"timeout_sec": {"type": "integer", "minimum": 0, "maximum": %d, "description": "the task's own timeout in seconds (0/omitted = no limit, at most %d); this is not the tool-call wait limit"},
				"wait_sec": {"type": "integer", "minimum": 0, "maximum": %d, "description": "how long this call may wait for the task to finish, in seconds (omitted = limits.tool_timeout_sec; 0 = leave the task running and return immediately; at most %d)"}
			},
			"required": ["command"]
		}`, maxJobTimeoutSec, maxJobTimeoutSec, maxJobTimeoutSec, maxJobTimeoutSec)),
		Risk:     tool.Confirm,
		Describe: jobRunDescribe,
	}
}

// jobRunParams job_run 的已校验参数（解析与执行拆开，函数各守百行闸门）。
type jobRunParams struct {
	command    string
	env        map[string]string
	workdir    string
	background bool
	timeoutSec int
	waitSec    *int
}

// parseJobRunArgs 解码并校验 job_run 参数：互斥、边界与绝对路径。
func parseJobRunArgs(call tool.Call) (jobRunParams, error) {
	var a struct {
		Command    string            `json:"command"`
		Env        map[string]string `json:"env"`
		WorkDir    string            `json:"workdir"`
		Background bool              `json:"background"`
		TimeoutSec int               `json:"timeout_sec"`
		WaitSec    *int              `json:"wait_sec"`
	}
	if err := decodeArgs(call, &a); err != nil {
		return jobRunParams{}, err
	}
	p := jobRunParams{
		command: strings.TrimSpace(a.Command), env: a.Env, background: a.Background,
		timeoutSec: a.TimeoutSec, waitSec: a.WaitSec,
	}
	if p.command == "" {
		return jobRunParams{}, fmt.Errorf("missing command")
	}
	if p.background && p.waitSec != nil {
		return jobRunParams{}, fmt.Errorf("background and wait_sec cannot be used together")
	}
	if p.timeoutSec < 0 {
		return jobRunParams{}, fmt.Errorf("timeout_sec must be non-negative (0/omitted = no limit), got %d", p.timeoutSec)
	}
	if p.timeoutSec > maxJobTimeoutSec {
		return jobRunParams{}, fmt.Errorf("timeout_sec exceeds the upper bound (<= %d seconds), got %d", maxJobTimeoutSec, p.timeoutSec)
	}
	if p.waitSec != nil {
		w := *p.waitSec
		if w < 0 {
			return jobRunParams{}, fmt.Errorf("wait_sec must be non-negative, got %d", w)
		}
		if w > maxJobTimeoutSec {
			return jobRunParams{}, fmt.Errorf("wait_sec exceeds the upper bound (<= %d seconds), got %d", maxJobTimeoutSec, w)
		}
	}
	p.workdir = strings.TrimSpace(a.WorkDir)
	if p.workdir != "" && !absWorkDir(p.workdir) {
		return jobRunParams{}, fmt.Errorf("workdir must be an absolute path (defaults to the home directory), got %q", a.WorkDir)
	}
	return p, nil
}

// buildSpec 把已校验参数变成任务规格：展开命令里的内联密钥引用，包平台 shell。
func (t *jobRun) buildSpec(ctx context.Context, p jobRunParams) (port.JobSpec, error) {
	env := p.env
	line := p.command
	// 有引用才动命令；没有时逐字节保持原样（绝大多数命令走这条路）。
	if secretref.HasRef(line) {
		r, err := secretref.ResolveLine(ctx, line, secretref.PlatformStyle(), t.getter())
		if err != nil {
			return port.JobSpec{}, err // 已经点名到具体密钥与原因，整条不执行
		}
		line = r.Text
		// Windows 内联通道把值放在 AQ_n 里：这里补进 Env，写在用户 env 之后，
		// 同名的 AQ_n 由我们覆盖（那是我们自己的变量名）。
		for k, v := range r.Env {
			if env == nil {
				env = make(map[string]string, len(r.Env))
			}
			env[k] = v
		}
	}
	spec := shellSpec(line)
	if len(env) > 0 {
		// env 里的 `secret:NAME` 不在这一层展开：任务管理器统一解析（SEC-4），
		// spec 交给下层时仍是占位符。
		spec.Env = env
	}
	spec.WorkDir = p.workdir // 用校验过的 trim 值（尾空格的路径校验通过却启动失败）
	spec.Timeout = time.Duration(p.timeoutSec) * time.Second
	spec.Detached = p.background
	return spec, nil
}

func (t *jobRun) Execute(ctx context.Context, call tool.Call) (tool.Result, error) {
	if err := ctx.Err(); err != nil {
		return tool.Result{}, err // 入口即响应取消（§10）
	}
	jobs, err := requireJobs(t.jobs, "job_run")
	if err != nil {
		return tool.Result{}, err
	}
	p, err := parseJobRunArgs(call)
	if err != nil {
		return tool.Result{}, err
	}
	spec, err := t.buildSpec(ctx, p)
	if err != nil {
		return tool.Result{}, err
	}
	job, err := jobs.Start(ctx, spec)
	if err != nil {
		if ctx.Err() != nil {
			return tool.Result{}, ctx.Err()
		}
		return tool.Result{}, fmt.Errorf("start: %w", err) // 启动失败/引用用不了：模型可纠正或点名的错误
	}
	// 绑定先于任何提前返回：background=true 也要让工具卡认到这个任务。
	if t.onCall != nil {
		t.onCall(call.ID, job)
	}
	if p.background {
		return jobRunningResult(call.ID, job, modeltext.JobStarted(job.PID)), nil
	}
	limit := t.waitLimit
	autoBackground := t.autoBackgroundOn()
	if policy, ok := port.EnvJobPolicyFrom(ctx); ok {
		if policy.WaitLimit > 0 {
			limit = policy.WaitLimit
		}
		if policy.AutoBackground != nil {
			autoBackground = *policy.AutoBackground
		}
	}
	if limit <= 0 {
		limit = defaultJobWait
	}
	if p.waitSec != nil {
		limit = time.Duration(*p.waitSec) * time.Second
	}
	// 显式 wait_sec:0 是调用方明确要求立即脱附（任务留后台），不受 auto_background=false 影响。
	immediate := p.waitSec != nil && *p.waitSec == 0
	if immediate {
		autoBackground = true
	}
	if t.onWait != nil && !immediate {
		sid, _ := port.SessionIDFrom(ctx)
		t.onWait(sid, call.ID, job, true)
		defer t.onWait(sid, call.ID, job, false)
	}
	return waitRunJob(ctx, jobs, call.ID, job.ID, limit, autoBackground)
}

// waitRunJob 同步等待 job_run 启动的任务：到点默认解除挂接回运行回执，完成则回终态回执；
// autoBackground=false 时到点由挂接层终止任务并回终态回执。
func waitRunJob(ctx context.Context, jobs port.JobManager, callID tool.CallID, id port.JobID, limit time.Duration, autoBackground bool) (tool.Result, error) {
	// 同步只是「有等待方挂着」：等上限到点由挂接层决定脱附或终止。
	wctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	j, err := jobs.Wait(wctx, id)
	if err != nil {
		switch {
		case errors.Is(err, port.ErrJobDetached):
			// 等待上限到点或界面解除挂接：任务已落后台，回带任务 ID 的运行回执。
			return jobRunningResult(callID, j, modeltext.JobDetachedDetail), nil
		case ctx.Err() != nil:
			return tool.Result{}, ctx.Err() // 本轮中止（结果随取消不回填；挂接层已处理任务去留）
		case errors.Is(wctx.Err(), context.DeadlineExceeded):
			return detachAfterWait(ctx, jobs, callID, id, limit, autoBackground)
		default:
			return tool.Result{}, fmt.Errorf("wait for task: %w", err)
		}
	}
	// 输出已从日志读出：终态记录与日志留作历史（按保留规则淘汰），不再立即清理。
	return jobTerminalResult(ctx, jobs, j, callID), nil
}

// detachAfterWait 未套挂接装饰器（测试/重放）时自管等待上限：默认标曾脱附、不杀进程；
// autoBackground=false 时终止任务并按终态交付。
func detachAfterWait(ctx context.Context, jobs port.JobManager, callID tool.CallID, id port.JobID, limit time.Duration, autoBackground bool) (tool.Result, error) {
	bg := context.Background()
	if !autoBackground {
		if kerr := jobs.Kill(bg, id); kerr != nil {
			if snap, serr := jobs.Status(bg, id); serr != nil || snap.Status == port.JobRunning {
				return tool.Result{}, fmt.Errorf("stop task at wait limit: %w", kerr)
			}
		}
		snap, err := jobs.Status(bg, id)
		if err != nil {
			return tool.Result{}, fmt.Errorf("wait for task: %w", err)
		}
		if snap.Status == port.JobRunning {
			wctx, cancel := context.WithTimeout(bg, 2*time.Second)
			defer cancel()
			if done, werr := jobs.Wait(wctx, id); werr == nil {
				snap = done
			}
		}
		return jobTerminalResult(ctx, jobs, snap, callID), nil
	}
	_ = jobs.Detach(bg, id)
	snap, err := jobs.Status(bg, id)
	if err != nil {
		return tool.Result{}, fmt.Errorf("wait for task: %w", err)
	}
	if snap.Status == port.JobRunning {
		return jobRunningResult(callID, snap, runningAfterWait(limit)), nil
	}
	return jobTerminalResult(ctx, jobs, snap, callID), nil // 到点瞬间刚好结束：按终态回填
}

// getter 模型侧取值。nil 库 = 取值一律失败（工具照样可用，只是引用用不了）。
func (t *jobRun) getter() secretref.Getter {
	if t.secrets == nil {
		return nil
	}
	return t.secrets.GetForModel
}

// jobRunArgs job_run 的参数形态（确认摘要与权限位共用一次解析）。
type jobRunArgs struct {
	Command string            `json:"command"`
	Env     map[string]string `json:"env"`
}

// secretNames 本次调用引用的密钥名（不含值）：命令里的 @@secret:NAME@@ 与 env 里的
// `secret:NAME`。env 的名字后附变量名，好让用户认出「这把钥匙进哪个变量」。
func (a jobRunArgs) secretNames() []string {
	keys := make([]string, 0, len(a.Env))
	for k, v := range a.Env {
		if name, ok := strings.CutPrefix(v, "secret:"); ok {
			keys = append(keys, name+" ("+k+")")
		}
	}
	sort.Strings(keys)
	return append(secretref.Collect(a.Command), keys...)
}

// SecretRefs 权限层申报引用（SEC-6）：只从原始参数扫名字，不读库。
func (t *jobRun) SecretRefs(_ context.Context, call tool.Call) []string {
	var a jobRunArgs
	if err := json.Unmarshal(call.Args, &a); err != nil {
		return nil
	}
	return a.secretNames()
}

// JobRunPolicy 服务器侧有效等待上限与自动转后台策略（SRV4b）：代理层随调用下发运行端。
func (t *jobRun) JobRunPolicy() (time.Duration, bool) {
	limit := t.waitLimit
	if limit <= 0 {
		limit = defaultJobWait
	}
	return limit, t.autoBackgroundOn()
}

// PrepareEnvArgs 在转发给运行端前解析服务器密钥库里的引用（SRV4b）：
// 命令按远端 shell 方言（remoteWindows = cmd）替换，env 的 `secret:NAME` 换成真值。
// 没有引用时原字节返回；取值失败整条调用不发出——真值随调用下发，运行端不再读本地库。
func (t *jobRun) PrepareEnvArgs(ctx context.Context, raw json.RawMessage, remoteWindows bool) (json.RawMessage, error) {
	if len(raw) == 0 {
		return raw, nil
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		return raw, nil // 参数形态错由运行端/解码器报，不改原文
	}
	changed := false
	var env map[string]string
	if rawEnv, ok := top["env"]; ok && len(rawEnv) > 0 {
		_ = json.Unmarshal(rawEnv, &env)
	}
	envChanged, err := t.resolveEnvSecrets(ctx, env)
	if err != nil {
		return nil, err
	}
	if rawCmd, ok := top["command"]; ok {
		var cmd string
		if err := json.Unmarshal(rawCmd, &cmd); err == nil && secretref.HasRef(cmd) {
			style := secretref.StylePOSIX
			if remoteWindows {
				style = secretref.StyleWindows
			}
			r, err := secretref.ResolveLine(ctx, cmd, style, t.getter())
			if err != nil {
				return nil, err
			}
			b, err := json.Marshal(r.Text)
			if err != nil {
				return nil, err
			}
			top["command"] = b
			changed = true
			if len(r.Env) > 0 {
				if env == nil {
					env = make(map[string]string, len(r.Env))
				}
				for k, v := range r.Env {
					env[k] = v
				}
				envChanged = true
			}
		}
	}
	if envChanged {
		b, err := json.Marshal(env)
		if err != nil {
			return nil, err
		}
		top["env"] = b
		changed = true
	}
	if !changed {
		return raw, nil
	}
	return json.Marshal(top)
}

// resolveEnvSecrets 把 env 里 secret:NAME 的值在服务器侧取成真值；键序稳定，先失败的可预期。
func (t *jobRun) resolveEnvSecrets(ctx context.Context, env map[string]string) (bool, error) {
	if len(env) == 0 {
		return false, nil
	}
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	changed := false
	for _, k := range keys {
		name, ok := strings.CutPrefix(env[k], "secret:")
		if !ok {
			continue
		}
		if err := secretref.CheckName(name); err != nil {
			return false, fmt.Errorf("env %q: %w", k, err)
		}
		if t.secrets == nil {
			return false, fmt.Errorf("env %q: %w", k, &secretref.Error{Name: name, Reason: secretref.ReasonMissing})
		}
		val, err := t.secrets.GetForModel(ctx, name)
		if err != nil {
			return false, fmt.Errorf("env %q: %w", k, &secretref.Error{Name: name, Reason: secretref.ReasonMissing, Err: err})
		}
		env[k] = val
		changed = true
	}
	return changed, nil
}

// jobRunDescribe 确认摘要：命令一行 + 要注入的密钥名（不含值）。
//
// 引用在命令里是 @@secret:NAME@@、在 env 里是 secret:NAME，两者都只是占位符，
// 所以这里能放心把名字念出来——用户判断的正是「这条命令要用哪几把钥匙」。
func jobRunDescribe(args json.RawMessage) string {
	var a jobRunArgs
	if err := json.Unmarshal(args, &a); err != nil {
		return "" // 参数读不懂就交给默认提示，别编一句半截的
	}
	return describeCommand(clipCommand(strings.TrimSpace(a.Command), 200), a.secretNames())
}

// describeCommand 命令类工具的确认摘要：命令行一行 + 要注入的密钥名（不含值）。
func describeCommand(line string, names []string) string {
	if line == "" {
		return "" // 读不懂参数就交给默认提示，别编一句半截的
	}
	if len(names) == 0 {
		return i18n.Tf("tool.cmd.describe.line", "command", line)
	}
	return i18n.Tf("tool.cmd.describe.with_refs", "command", line,
		"count", len(names), "names", strings.Join(names, i18n.T("tool.cmd.describe.sep")))
}

// clipCommand 摘要里的命令截断：只在超长时折成一行，不改变短命令的样子。
func clipCommand(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > max {
		return string(r[:max]) + "..."
	}
	return s
}

// shellSpec 平台 shell 包装。
func shellSpec(command string) port.JobSpec {
	if runtime.GOOS == "windows" {
		return port.JobSpec{Command: "cmd", Args: []string{"/c", command}}
	}
	return port.JobSpec{Command: "/bin/sh", Args: []string{"-c", command}}
}

// trimHeadTail 保头尾截断：头尾各 keep/2，中段以标注代替并给出原长。
// 省略数按实际保留量（2×keep）计——max 为奇数时 keep*2 = max-1，
// 若按 len-max 会少报 1（§14 M3 遗留）。
func trimHeadTail(s string, max int) string {
	if max <= 0 {
		return s
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	keep := max / 2
	return string(r[:keep]) +
		modeltext.TrimHeadTailNote(len(r)-2*keep, len(r)) +
		string(r[len(r)-keep:])
}
