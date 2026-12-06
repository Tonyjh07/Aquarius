package toolbuiltin

import (
	"context"
	"encoding/json"
	"fmt"
	"runtime"
	"sort"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/domain/secretref"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// maxTermOut term_exec 输出的保头尾上限（§4.3"输出截断保头尾"）：
// 头尾各半，总量略小于常见 tool_output_chars（20000），Runner 的统一裁剪
// 通常不再二次截断；用户调小限额时由 Runner 兜底。
const maxTermOut = 16000

// termExec 终端命令同步执行。执行类工具：不实现 FileTarget，
// 按工具列判定（D22 两列分工：Risk=Confirm，仅 full-access 免确认）。
type termExec struct {
	jobs    port.JobRunner
	secrets port.ModelSecrets
}

var _ port.Tool = (*termExec)(nil)

func (t *termExec) Spec() tool.Spec {
	return tool.Spec{
		Name: "term_exec",
		Description: "Run a terminal command line synchronously (timeout is governed by the run limits; output is truncated head-and-tail " +
			"and transcoded to UTF-8, so there is no need to switch the console code page with chcp). " +
			"Windows runs via cmd /c, others via sh -c; a non-zero exit is treated as failure and brings back the output. " +
			"To use a stored secret, either write @@secret:NAME@@ where the value should go or name it in env. " +
			"The command keeps the placeholder and env keeps secret:NAME, so neither the stored value nor the transcript reveals it; " +
			"env is the preferred form because it also stays out of the command line and the process list. " +
			"A reference in double quotes works on both platforms; on POSIX a reference inside single quotes is refused, " +
			"and on Windows a reference outside double quotes is refused. " +
			"For long-running work use job_start, then job_wait if you need the result in this turn.",
		Schema: jsonSchema(`{
			"type": "object",
			"properties": {
				"command": {"type": "string", "description": "the full command line to run"},
				"env": {"type": "object", "additionalProperties": {"type": "string"},
					"description": "environment variables for this command; a value of the form secret:NAME is replaced by that stored secret"}
			},
			"required": ["command"]
		}`),
		Risk:     tool.Confirm,
		Describe: termDescribe,
	}
}

func (t *termExec) Execute(ctx context.Context, call tool.Call) (tool.Result, error) {
	if err := ctx.Err(); err != nil {
		return tool.Result{}, err // 入口即响应取消（§10）
	}
	jobs, err := requireJobs(t.jobs, "term_exec")
	if err != nil {
		return tool.Result{}, err
	}
	var a struct {
		Command string            `json:"command"`
		Env     map[string]string `json:"env"`
	}
	if err := decodeArgs(call, &a); err != nil {
		return tool.Result{}, err
	}
	command := strings.TrimSpace(a.Command)
	if command == "" {
		return tool.Result{}, fmt.Errorf("missing command")
	}
	env := a.Env
	line := command
	// 有引用才动命令；没有时逐字节保持原样（绝大多数命令走这条路）。
	if secretref.HasRef(line) {
		r, err := secretref.ResolveLine(ctx, line, secretref.PlatformStyle(), t.getter())
		if err != nil {
			return tool.Result{}, err // 已经点名到具体密钥与原因，整条不执行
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
		// 这样 term_exec 与 job_start 走同一份规则，spec 交给下层时仍是占位符。
		spec.Env = env
	}
	// 模型给出的是完整命令行字符串：包一层平台 shell 执行（不做分词，
	// 引号/管道/重定向语义交给 shell，用户经 Confirmer 逐次过目）。
	res, err := jobs.Run(ctx, spec)
	if err != nil {
		return tool.Result{}, err // ctx 取消等装配级错误由 Runner 归类上抛
	}
	if res.CallID == "" {
		res.CallID = call.ID
	}
	res.Output = trimHeadTail(res.Output, maxTermOut)
	return res, nil
}

// getter 模型侧取值。nil 库 = 取值一律失败（工具照样可用，只是引用用不了）。
func (t *termExec) getter() secretref.Getter {
	if t.secrets == nil {
		return nil
	}
	return t.secrets.GetForModel
}

// termArgs term_exec 的参数形态（确认摘要与权限位共用一次解析）。
type termArgs struct {
	Command string            `json:"command"`
	Env     map[string]string `json:"env"`
}

// secretNames 本次调用引用的密钥名（不含值）：命令里的 @@secret:NAME@@ 与 env 里的
// `secret:NAME`。env 的名字后附变量名，好让用户认出「这把钥匙进哪个变量」。
func (a termArgs) secretNames() []string {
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
func (t *termExec) SecretRefs(_ context.Context, call tool.Call) []string {
	var a termArgs
	if err := json.Unmarshal(call.Args, &a); err != nil {
		return nil
	}
	return a.secretNames()
}

// termDescribe 确认摘要：命令一行 + 要注入的密钥名（不含值）。
//
// 引用在命令里是 @@secret:NAME@@、在 env 里是 secret:NAME，两者都只是占位符，
// 所以这里能放心把名字念出来——用户判断的正是「这条命令要用哪几把钥匙」。
func termDescribe(args json.RawMessage) string {
	var a termArgs
	if err := json.Unmarshal(args, &a); err != nil {
		return "" // 参数读不懂就交给默认提示，别编一句半截的
	}
	return describeCommand(clipCommand(strings.TrimSpace(a.Command), 200), a.secretNames())
}

// describeCommand 命令类工具的确认摘要：命令行一行 + 要注入的密钥名（不含值）。
//
// term_exec 与 job_start 共用同一句话——用户面对的是同一件事：这条命令/这个任务
// 会用到哪几把钥匙。名字可以随便念，值从不出现。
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
		fmt.Sprintf("\n...[output too long: middle %d chars omitted, %d chars total]\n", len(r)-2*keep, len(r)) +
		string(r[len(r)-keep:])
}
