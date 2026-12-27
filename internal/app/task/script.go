package task

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

// script.go `.aqs` 脚本核心（与 SCRIPT 批共用的最小执行器）：一行一条不带斜杠的命令，
// 内置 set / echo / sleep / notify / send / wait / cancel，其余交给装配根的会话命令；
// `$名` / `${名}` 插值；通用步骤选项 `--on-error continue` 与 `--var`。
//
// AUTO 的 action: script 与 gate 走这一份核心；完整两入口（ctl/一次性实例）由 SCRIPT 批补。

// ScriptSink 脚本执行宿主：`send` 起一轮、`Exec` 执行会话命令、`Notify` 发通知。
type ScriptSink interface {
	Send(ctx context.Context, text string) (string, error)
	Exec(ctx context.Context, name string, args []string) (string, error)
	Notify(ctx context.Context, text string) error
}

// ScriptLine 一条已切分的脚本步骤。
type ScriptLine struct {
	LineNo     int
	Name       string
	Args       []string
	OnError    string // "" / "continue"
	CaptureVar string // --var 变量名
}

// ScriptResult 一次脚本执行的结果（Output 为 echo/send/命令输出拼接，最多截断）。
type ScriptResult struct {
	Output   string
	FailedAt int
	Err      error
}

const scriptOutputLimit = 16 << 10

// ParseScript 解析 `.aqs` 文本：忽略空行与 # 开头注释；行号从 1 起（便于报错定位）。
func ParseScript(raw string) ([]ScriptLine, error) {
	s := strings.ReplaceAll(raw, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.TrimPrefix(s, "\ufeff")
	lines := strings.Split(s, "\n")
	out := make([]ScriptLine, 0, len(lines))
	for i, text := range lines {
		trimmed := strings.TrimSpace(text)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		toks, err := splitScriptTokens(trimmed)
		if err != nil {
			return nil, &ParseError{Line: i + 1, Col: 1, Msg: err.Error()}
		}
		if len(toks) == 0 {
			continue
		}
		line := ScriptLine{LineNo: i + 1, Name: toks[0]}
		args := toks[1:]
		for j := 0; j < len(args); j++ {
			switch args[j] {
			case "--on-error":
				if j+1 >= len(args) {
					return nil, &ParseError{Line: i + 1, Col: 1, Msg: i18n.T("task.err.script_on_error_value")}
				}
				v := strings.ToLower(strings.TrimSpace(args[j+1]))
				if v != "continue" && v != "fail" {
					return nil, &ParseError{Line: i + 1, Col: 1, Msg: i18n.T("task.err.script_on_error_mode")}
				}
				line.OnError = v
				j++
			case "--var":
				if j+1 >= len(args) {
					return nil, &ParseError{Line: i + 1, Col: 1, Msg: i18n.T("task.err.script_var_name")}
				}
				line.CaptureVar = strings.TrimSpace(args[j+1])
				j++
			case "--timeout":
				if j+1 < len(args) {
					j++
				}
			default:
				line.Args = append(line.Args, args[j])
			}
		}
		out = append(out, line)
	}
	return out, nil
}

// splitScriptTokens 按空白切 token，支持单/双引号（引号内的空白不断词，引号本身不进值）。
func splitScriptTokens(s string) ([]string, error) {
	var toks []string
	var cur strings.Builder
	inTok := false
	quote := rune(0)
	for _, r := range s {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
				continue
			}
			cur.WriteRune(r)
		case r == '\'' || r == '"':
			quote = r
			inTok = true
		case unicode.IsSpace(r):
			if inTok {
				toks = append(toks, cur.String())
				cur.Reset()
				inTok = false
			}
		default:
			cur.WriteRune(r)
			inTok = true
		}
	}
	if quote != 0 {
		return nil, errors.New(i18n.T("task.err.script_unterminated"))
	}
	if inTok {
		toks = append(toks, cur.String())
	}
	return toks, nil
}

// expandShell 展开 `$name` / `${name}`（未知变量原样保留；`$$` 转义为 `$`）。
func expandShell(s string, vars map[string]string) string {
	if !strings.ContainsRune(s, '$') {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] != '$' {
			b.WriteByte(s[i])
			i++
			continue
		}
		if i+1 < len(s) && s[i+1] == '$' {
			b.WriteByte('$')
			i += 2
			continue
		}
		if i+1 < len(s) && s[i+1] == '{' {
			end := strings.IndexByte(s[i+2:], '}')
			if end >= 0 {
				name := s[i+2 : i+2+end]
				if val, ok := vars[name]; ok {
					b.WriteString(val)
				} else {
					b.WriteString(s[i : i+2+end+1])
				}
				i += 2 + end + 1
				continue
			}
		}
		j := i + 1
		for j < len(s) && (s[j] == '_' || s[j] >= '0' && s[j] <= '9' || s[j] >= 'a' && s[j] <= 'z' || s[j] >= 'A' && s[j] <= 'Z') {
			j++
		}
		if j > i+1 {
			name := s[i+1 : j]
			if val, ok := vars[name]; ok {
				b.WriteString(val)
			} else {
				b.WriteString(s[i:j])
			}
			i = j
			continue
		}
		b.WriteByte('$')
		i++
	}
	return b.String()
}

// ScriptVars 从 AUTO 插值变量构造脚本初始变量表（与 SCRIPT 的 date/time/profile 同口径）。
func ScriptVars(v Vars, scriptName string) map[string]string {
	return map[string]string{
		"date": v.Date, "time": v.Time, "profile": v.Profile,
		"task": v.Task, "trigger": v.Trigger, "run": v.Run, "signal": v.Signal,
		"task_dir": v.TaskDir, "script": scriptName,
	}
}

// RunScript 执行脚本：内置命令与宿主回调；步骤失败即停（该步带 --on-error continue 时继续）。
func RunScript(ctx context.Context, lines []ScriptLine, vars map[string]string, sink ScriptSink) ScriptResult {
	if vars == nil {
		vars = map[string]string{}
	}
	var out strings.Builder
	appendOut := func(s string) {
		if s == "" {
			return
		}
		if out.Len() >= scriptOutputLimit {
			return
		}
		if out.Len() > 0 {
			out.WriteByte('\n')
		}
		remaining := scriptOutputLimit - out.Len()
		if len(s) > remaining {
			s = s[:remaining]
		}
		out.WriteString(s)
	}
	for _, line := range lines {
		if err := ctx.Err(); err != nil {
			return ScriptResult{Output: out.String(), FailedAt: line.LineNo, Err: err}
		}
		args := make([]string, len(line.Args))
		for i, a := range line.Args {
			args[i] = expandShell(a, vars)
		}
		stepOut, err := runScriptStep(ctx, line, args, vars, sink)
		if stepOut != "" && (strings.EqualFold(line.Name, "echo") || line.CaptureVar == "") {
			appendOut(stepOut)
		}
		if line.CaptureVar != "" {
			if validVarName(line.CaptureVar) {
				vars[line.CaptureVar] = stepOut
			}
		}
		if err != nil {
			if line.OnError == "continue" {
				appendOut("error: " + err.Error())
				continue
			}
			return ScriptResult{Output: out.String(), FailedAt: line.LineNo,
				Err: errors.New(i18n.Tf("task.err.script_line", "line", line.LineNo, "err", err))}
		}
	}
	return ScriptResult{Output: out.String()}
}

// runScriptStep 执行一行脚本：内置命令按语义处理，其余交宿主 Exec。
func runScriptStep(ctx context.Context, line ScriptLine, args []string, vars map[string]string, sink ScriptSink) (string, error) {
	var (
		stepOut string
		err     error
	)
	switch strings.ToLower(line.Name) {
	case "set":
		if len(args) == 0 || !validVarName(args[0]) {
			err = errors.New(i18n.T("task.err.script_set_name"))
		} else {
			vars[args[0]] = strings.Join(args[1:], " ")
		}
	case "echo":
		stepOut = strings.Join(args, " ")
	case "sleep":
		if len(args) != 1 {
			err = errors.New(i18n.T("task.err.script_sleep_arg"))
		} else {
			var d time.Duration
			d, err = ParseDuration(args[0], true)
			if err == nil && d > 0 {
				t := time.NewTimer(d)
				select {
				case <-ctx.Done():
					t.Stop()
					err = ctx.Err()
				case <-t.C:
				}
			}
		}
	case "notify":
		text := strings.Join(args, " ")
		if sink == nil {
			err = errors.New(i18n.T("task.err.script_notify_unavailable"))
		} else {
			err = sink.Notify(ctx, text)
		}
	case "send":
		text := strings.Join(args, " ")
		if sink == nil {
			err = errors.New(i18n.T("task.err.script_send_unavailable"))
		} else {
			stepOut, err = sink.Send(ctx, text)
		}
	case "wait", "cancel":
		// send 是同步等这一轮落树；wait/cancel 保留为无操作，不报未知命令。
	default:
		if sink == nil {
			err = errors.New(i18n.T("task.err.script_cmd_unavailable"))
		} else {
			stepOut, err = sink.Exec(ctx, line.Name, args)
		}
	}
	return stepOut, err
}

func validVarName(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		if i == 0 && !(r == '_' || unicode.IsLetter(r)) {
			return false
		}
		if !(r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r)) {
			return false
		}
	}
	return true
}
