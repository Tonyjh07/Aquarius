package ctl

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

type runOptions struct {
	instance   string
	oneShot    string
	oneShotSet bool
	since      uint64
	sinceSet   bool
	wait       time.Duration
	help       bool
	rest       []string
}

func parseRunArgs(args []string) (runOptions, error) {
	o := runOptions{instance: DefaultInstance, wait: 5 * time.Second}
	i := 0
	for i < len(args) {
		a := args[i]
		if a == "--" {
			i++
			break
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			break
		}
		name, val, hasVal := a, "", false
		if k := strings.IndexByte(a, '='); k >= 0 {
			name, val, hasVal = a[:k], a[k+1:], true
		}
		take := func() (string, bool) {
			if hasVal {
				return val, true
			}
			if i+1 < len(args) {
				i++
				return args[i], true
			}
			return "", false
		}
		switch name {
		case "-i", "--instance":
			v, ok := take()
			if !ok {
				return o, fmt.Errorf("%s", i18n.Tf("cmd.ctl.err.arg", "err", "-i"))
			}
			o.instance = v
		case "-c":
			v, ok := take()
			if !ok {
				return o, fmt.Errorf("%s", i18n.Tf("cmd.ctl.err.arg", "err", "-c"))
			}
			o.oneShot, o.oneShotSet = v, true
		case "--since":
			v, ok := take()
			if !ok {
				return o, fmt.Errorf("%s", i18n.Tf("cmd.ctl.err.arg", "err", "--since"))
			}
			n, err := strconv.ParseUint(v, 10, 64)
			if err != nil {
				return o, fmt.Errorf("%s", i18n.Tf("cmd.ctl.err.arg", "err", err))
			}
			o.since, o.sinceSet = n, true
		case "--wait":
			v, ok := take()
			if !ok {
				return o, fmt.Errorf("%s", i18n.Tf("cmd.ctl.err.arg", "err", "--wait"))
			}
			d, err := parseWait(v)
			if err != nil {
				return o, err
			}
			o.wait = d
		case "-h", "--help":
			o.help = true
		default:
			return o, fmt.Errorf("%s", i18n.Tf("cmd.ctl.err.unknown_flag", "flag", a))
		}
		i++
	}
	o.rest = args[i:]
	return o, nil
}

// Run 执行 `aquarius ctl` 子命令：默认交互模式，`watch` 只收事件，`-c` 单条命令后退出。
// 只有流式增量不经过控制台；其他命令都直接调用运行实例的控制面。
func Run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	o, err := parseRunArgs(args)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	out := newConsoleWriter(stdout)
	if o.help {
		fmt.Fprintln(out, i18n.T("cmd.ctl.usage"))
		return 0
	}
	client, err := NewClient(o.instance)
	if err != nil {
		fmt.Fprintln(out, err)
		return 1
	}
	ctx, stopSig := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stopSig()

	if len(o.rest) > 0 && strings.EqualFold(o.rest[0], "watch") {
		return runWatch(ctx, client, o.rest[1:], o.since, o.sinceSet, o.wait, out)
	}
	if o.oneShotSet {
		if _, err := runCommand(ctx, client, o.oneShot, out); err != nil {
			fmt.Fprintln(out, err)
			return 1
		}
		return 0
	}
	return runREPL(ctx, client, stdin, stdout, out)
}

func parseWait(s string) (time.Duration, error) {
	if n, err := strconv.Atoi(s); err == nil {
		if n < 0 {
			return 0, fmt.Errorf("%s", i18n.Tf("cmd.ctl.err.arg", "err", s))
		}
		return time.Duration(n) * time.Second, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, err
	}
	if d < 0 {
		d = 0
	}
	return d, nil
}

func runREPL(ctx context.Context, client *Client, stdin io.Reader, rawOut, out io.Writer) int {
	isConsoleIn := stdinIsConsole(stdin)
	var st Status
	if err := client.Do(ctx, "status", Args{}, &st); err != nil {
		fmt.Fprintln(out, err)
		return 1
	}
	rd := bufio.NewReader(stdin)
	for {
		printSummary(out, st)
		fmt.Fprint(out, i18n.T("cmd.ctl.prompt"))
		line, rerr := rd.ReadBytes('\n')
		text := strings.TrimSpace(decodeConsoleBytes(line, isConsoleIn))
		if text != "" {
			if text == "quit" || text == "exit" {
				return 0
			}
			stop, err := runCommand(ctx, client, text, out)
			if err != nil {
				fmt.Fprintln(out, err)
			}
			if stop {
				return 0
			}
		}
		if rerr != nil {
			if !errors.Is(rerr, io.EOF) {
				fmt.Fprintln(out, rerr)
			}
			return 0
		}
		if err := client.Do(ctx, "status", Args{}, &st); err != nil {
			fmt.Fprintln(out, err)
			return 1
		}
	}
}

func runWatch(ctx context.Context, client *Client, args []string, since uint64, sinceSet bool, wait time.Duration, out io.Writer) int {
	for i := 0; i < len(args); i++ {
		a := args[i]
		name, val, hasVal := a, "", false
		if k := strings.IndexByte(a, '='); k >= 0 {
			name, val, hasVal = a[:k], a[k+1:], true
		}
		take := func() (string, bool) {
			if hasVal {
				return val, true
			}
			if i+1 < len(args) {
				i++
				return args[i], true
			}
			return "", false
		}
		switch name {
		case "--since":
			v, ok := take()
			if !ok {
				fmt.Fprintln(out, i18n.Tf("cmd.ctl.err.arg", "err", "--since"))
				return 2
			}
			n, err := strconv.ParseUint(v, 10, 64)
			if err != nil {
				fmt.Fprintln(out, i18n.Tf("cmd.ctl.err.arg", "err", err))
				return 2
			}
			since, sinceSet = n, true
		case "--wait":
			v, ok := take()
			if !ok {
				fmt.Fprintln(out, i18n.Tf("cmd.ctl.err.arg", "err", "--wait"))
				return 2
			}
			d, err := parseWait(v)
			if err != nil {
				fmt.Fprintln(out, i18n.Tf("cmd.ctl.err.arg", "err", err))
				return 2
			}
			wait = d
		default:
			fmt.Fprintln(out, i18n.Tf("cmd.ctl.err.unknown_flag", "flag", a))
			return 2
		}
	}
	if !sinceSet {
		var st Status
		if err := client.Do(ctx, "status", Args{}, &st); err != nil {
			fmt.Fprintln(out, err)
			return 1
		}
		since = st.Cursor
	}
	waitMS := wait.Milliseconds()
	for {
		var res EventsResult
		if err := client.Do(ctx, "events", Args{Since: since, WaitMS: waitMS}, &res); err != nil {
			if ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) {
				return 0
			}
			fmt.Fprintln(out, err)
			return 1
		}
		if res.Gap > 0 {
			fmt.Fprintln(out, i18n.Tf("cmd.ctl.events.gap", "gap", res.Gap))
		}
		for _, ev := range res.Events {
			printEvent(out, ev)
		}
		since = res.Cursor
	}
}

func printSummary(out io.Writer, st Status) {
	session := st.Session
	if session == "" {
		session = "-"
	}
	model := st.Model
	if model == "" {
		model = "-"
	}
	fmt.Fprintln(out, i18n.Tf("cmd.ctl.summary",
		"sessions", st.Sessions, "session", shortID(session), "pending", st.Pending, "model", model))
}

func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

func runCommand(ctx context.Context, client *Client, line string, out io.Writer) (bool, error) {
	cmd, rest := splitFirst(strings.TrimSpace(line))
	if cmd == "" {
		return false, nil
	}
	switch strings.ToLower(cmd) {
	case "help", "?":
		fmt.Fprintln(out, i18n.T("cmd.ctl.usage"))
		return false, nil
	case "status":
		return false, showStatus(ctx, client, out)
	case "sessions":
		return false, showSessions(ctx, client, out)
	case "session":
		return false, showSession(ctx, client, rest, out)
	case "pending":
		return false, showPending(ctx, client, out)
	case "confirm":
		return false, confirmPending(ctx, client, rest, out)
	case "deny":
		return false, denyPending(ctx, client, rest, out)
	case "send":
		return false, sendText(ctx, client, rest, out)
	case "goal", "agent":
		return false, sendNamed(ctx, client, strings.ToLower(cmd), rest, out)
	case "task":
		return false, taskCommand(ctx, client, strings.Fields(rest), out)
	case "cancel":
		return false, cancelTurn(ctx, client, rest, out)
	case "events", "trace":
		return false, showEvents(ctx, client, strings.ToLower(cmd), rest, out)
	case "reload":
		return false, reloadPlugins(ctx, client, out)
	case "stop":
		return true, stopInstance(ctx, client, out)
	case "quota":
		return false, showQuota(ctx, client, out)
	case "env":
		return false, showEnv(ctx, client, out)
	case "schedules", "deadletter":
		return false, showEmptyList(ctx, client, strings.ToLower(cmd), out)
	case "watch":
		return false, errors.New(i18n.T("cmd.ctl.watch_in_repl"))
	case "version":
		fmt.Fprintln(out, i18n.Tf("cmd.ctl.version", "protocol", 1))
		return false, nil
	default:
		return false, errors.New(i18n.Tf("cmd.ctl.err.unknown_cmd", "cmd", cmd))
	}
}

// taskCommand ctl task 动词组：解析子命令与三个开关后交给后端任务服务。
func taskCommand(ctx context.Context, client *Client, rest []string, out io.Writer) error {
	var req Args
	var pos []string
	for i := 0; i < len(rest); i++ {
		a := rest[i]
		switch a {
		case "--dry-run":
			req.DryRun = true
		case "--session":
			if i+1 >= len(rest) {
				return errors.New(i18n.Tf("task.cmd.missing_value", "flag", a))
			}
			i++
			req.Session = rest[i]
		case "--limit":
			if i+1 >= len(rest) {
				return errors.New(i18n.Tf("task.cmd.missing_value", "flag", a))
			}
			i++
			n, err := strconv.Atoi(rest[i])
			if err != nil || n <= 0 {
				return errors.New(i18n.T("task.cmd.limit"))
			}
			req.Limit = n
		default:
			pos = append(pos, a)
		}
	}
	if len(pos) == 0 {
		return errors.New(i18n.T("usage.task"))
	}
	if len(pos) > 2 {
		return errors.New(i18n.Tf("task.cmd.unknown_arg", "arg", pos[2]))
	}
	req.Sub = strings.ToLower(pos[0])
	if len(pos) == 2 {
		req.ID = pos[1]
	}
	var text string
	if err := client.Do(ctx, "task", req, &text); err != nil {
		return err
	}
	fmt.Fprintln(out, text)
	return nil
}

func showStatus(ctx context.Context, client *Client, out io.Writer) error {
	var st Status
	if err := client.Do(ctx, "status", Args{}, &st); err != nil {
		return err
	}
	fmt.Fprint(out, renderStatus(st))
	return nil
}

func showSessions(ctx context.Context, client *Client, out io.Writer) error {
	var res SessionsResult
	if err := client.Do(ctx, "sessions", Args{}, &res); err != nil {
		return err
	}
	fmt.Fprintln(out, i18n.Tf("cmd.ctl.sessions.head", "session", shortID(res.Current)))
	for _, s := range res.Sessions {
		mark := " "
		if s.Current {
			mark = "*"
		}
		title := s.Title
		if title == "" {
			title = i18n.T("cmd.ctl.untitled")
		}
		fmt.Fprintln(out, i18n.Tf("cmd.ctl.sessions.line",
			"mark", mark, "id", shortID(s.ID), "messages", s.Messages, "title", title, "busy", busyMark(s.Busy)))
	}
	return nil
}

func showSession(ctx context.Context, client *Client, rest string, out io.Writer) error {
	var res SessionResult
	if err := client.Do(ctx, "session", Args{ID: strings.TrimSpace(rest)}, &res); err != nil {
		return err
	}
	fmt.Fprint(out, renderSession(res))
	return nil
}

func showPending(ctx context.Context, client *Client, out io.Writer) error {
	var res PendingResult
	if err := client.Do(ctx, "pending", Args{}, &res); err != nil {
		return err
	}
	if len(res.Pending) == 0 {
		fmt.Fprintln(out, i18n.T("cmd.ctl.pending.none"))
		return nil
	}
	for _, p := range res.Pending {
		fmt.Fprintln(out, renderPending(p))
	}
	return nil
}

func confirmPending(ctx context.Context, client *Client, rest string, out io.Writer) error {
	id, opts := splitFirst(strings.TrimSpace(rest))
	persist := false
	for _, tok := range strings.Fields(opts) {
		if tok == "--persist" {
			persist = true
		}
	}
	if id == "" {
		return errors.New(i18n.T("cmd.ctl.err.confirm_id"))
	}
	if err := client.Do(ctx, "confirm", Args{ID: id, Persist: persist}, nil); err != nil {
		return err
	}
	fmt.Fprintln(out, i18n.Tf("cmd.ctl.confirm.ok", "id", id))
	return nil
}

func denyPending(ctx context.Context, client *Client, rest string, out io.Writer) error {
	id, reason := splitFirst(strings.TrimSpace(rest))
	if id == "" {
		return errors.New(i18n.T("cmd.ctl.err.confirm_id"))
	}
	if err := client.Do(ctx, "deny", Args{ID: id, Reason: strings.TrimSpace(reason)}, nil); err != nil {
		return err
	}
	fmt.Fprintln(out, i18n.Tf("cmd.ctl.deny.ok", "id", id))
	return nil
}

func sendText(ctx context.Context, client *Client, rest string, out io.Writer) error {
	if strings.TrimSpace(rest) == "" {
		return errors.New(i18n.T("cmd.ctl.err.send_text"))
	}
	var res SendResult
	if err := client.Do(ctx, "send", Args{Text: rest}, &res); err != nil {
		return err
	}
	fmt.Fprintln(out, i18n.Tf("cmd.ctl.send.ok", "session", shortID(res.Session), "queued", res.Queued))
	return nil
}

func sendNamed(ctx context.Context, client *Client, name, rest string, out io.Writer) error {
	if strings.TrimSpace(rest) == "" {
		return errors.New(i18n.Tf("cmd.ctl.err.need_text", "cmd", name))
	}
	var res SendResult
	if err := client.Do(ctx, name, Args{Text: rest}, &res); err != nil {
		return err
	}
	fmt.Fprintln(out, i18n.Tf("cmd.ctl.send.ok", "session", shortID(res.Session), "queued", res.Queued))
	return nil
}

func cancelTurn(ctx context.Context, client *Client, rest string, out io.Writer) error {
	var res CancelResult
	if err := client.Do(ctx, "cancel", Args{Session: strings.TrimSpace(rest)}, &res); err != nil {
		return err
	}
	if res.Cancelled {
		fmt.Fprintln(out, i18n.Tf("cmd.ctl.cancel.ok", "session", shortID(res.Session)))
	} else {
		fmt.Fprintln(out, i18n.Tf("cmd.ctl.cancel.none", "session", shortID(res.Session)))
	}
	return nil
}

func showEvents(ctx context.Context, client *Client, cmd, rest string, out io.Writer) error {
	since, wait, err := parseEventFlags(rest)
	if err != nil {
		return err
	}
	if cmd == "trace" {
		wait = 0
	}
	var res EventsResult
	if err := client.Do(ctx, cmd, Args{Since: since, WaitMS: wait.Milliseconds()}, &res); err != nil {
		return err
	}
	if res.Gap > 0 {
		fmt.Fprintln(out, i18n.Tf("cmd.ctl.events.gap", "gap", res.Gap))
	}
	if len(res.Events) == 0 {
		fmt.Fprintln(out, i18n.T("cmd.ctl.events.none"))
	}
	for _, ev := range res.Events {
		printEvent(out, ev)
	}
	fmt.Fprintln(out, i18n.Tf("cmd.ctl.events.cursor", "cursor", res.Cursor))
	return nil
}

func reloadPlugins(ctx context.Context, client *Client, out io.Writer) error {
	var res ReloadResult
	if err := client.Do(ctx, "reload", Args{}, &res); err != nil {
		return err
	}
	fmt.Fprintln(out, i18n.Tf("cmd.ctl.reload.ok", "message", res.Message))
	return nil
}

func stopInstance(ctx context.Context, client *Client, out io.Writer) error {
	var res StopResult
	if err := client.Do(ctx, "stop", Args{}, &res); err != nil {
		return err
	}
	if res.Stopping {
		fmt.Fprintln(out, i18n.T("cmd.ctl.stop.ok"))
	}
	return nil
}

func showQuota(ctx context.Context, client *Client, out io.Writer) error {
	var res QuotaResult
	if err := client.Do(ctx, "quota", Args{}, &res); err != nil {
		return err
	}
	exact := i18n.T("cmd.ctl.no")
	if res.Exact {
		exact = i18n.T("cmd.ctl.yes")
	}
	fmt.Fprintln(out, i18n.Tf("cmd.ctl.quota",
		"ctx", res.ContextTokens, "max", res.ContextMax, "exact", exact,
		"sum_in", res.SumIn, "sum_out", res.SumOut, "last_in", res.LastIn, "last_out", res.LastOut))
	return nil
}

func showEnv(ctx context.Context, client *Client, out io.Writer) error {
	var res EnvResult
	if err := client.Do(ctx, "env", Args{}, &res); err != nil {
		return err
	}
	fmt.Fprintln(out, i18n.Tf("cmd.ctl.env",
		"version", res.Version, "goos", res.GOOS, "goarch", res.GOARCH,
		"profile", res.Profile, "data_dir", res.DataDir, "socket", res.Socket))
	return nil
}

func showEmptyList(ctx context.Context, client *Client, cmd string, out io.Writer) error {
	var res struct {
		Items []any `json:"items"`
	}
	if err := client.Do(ctx, cmd, Args{}, &res); err != nil {
		return err
	}
	if len(res.Items) == 0 {
		fmt.Fprintln(out, i18n.T("cmd.ctl.empty"))
	}
	return nil
}

func parseEventFlags(rest string) (uint64, time.Duration, error) {
	var since uint64
	var wait time.Duration
	toks := strings.Fields(rest)
	for i := 0; i < len(toks); i++ {
		tok := toks[i]
		name, val, hasVal := tok, "", false
		if k := strings.IndexByte(tok, '='); k >= 0 {
			name, val, hasVal = tok[:k], tok[k+1:], true
		}
		take := func() (string, error) {
			if hasVal {
				return val, nil
			}
			if i+1 >= len(toks) {
				return "", fmt.Errorf("%s", i18n.Tf("cmd.ctl.err.arg", "err", tok))
			}
			i++
			return toks[i], nil
		}
		switch name {
		case "--since":
			v, err := take()
			if err != nil {
				return 0, 0, err
			}
			n, err := strconv.ParseUint(v, 10, 64)
			if err != nil {
				return 0, 0, fmt.Errorf("%s", i18n.Tf("cmd.ctl.err.arg", "err", err))
			}
			since = n
		case "--wait":
			v, err := take()
			if err != nil {
				return 0, 0, err
			}
			d, err := parseWait(v)
			if err != nil {
				return 0, 0, err
			}
			wait = d
		default:
			return 0, 0, fmt.Errorf("%s", i18n.Tf("cmd.ctl.err.unknown_flag", "flag", tok))
		}
	}
	return since, wait, nil
}

func splitFirst(s string) (string, string) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", ""
	}
	if k := strings.IndexAny(s, " \t\r\n"); k >= 0 {
		return s[:k], strings.TrimSpace(s[k+1:])
	}
	return s, ""
}

func busyMark(b bool) string {
	if b {
		return "*"
	}
	return ""
}

func renderStatus(st Status) string {
	model := st.Model
	if model == "" {
		model = "-"
	}
	level := st.Level
	if level == "" {
		level = "-"
	}
	busy := i18n.T("cmd.ctl.no")
	if st.Busy {
		busy = i18n.T("cmd.ctl.yes")
	}
	title := st.Title
	if title == "" {
		title = i18n.T("cmd.ctl.untitled")
	}
	return i18n.Tf("cmd.ctl.status",
		"version", st.Version, "role", st.Role, "profile", st.Profile,
		"session", st.Session, "title", title, "model", model, "level", level,
		"busy", busy, "pending", st.Pending, "sessions", st.Sessions, "cursor", st.Cursor, "socket", st.Socket) + "\n"
}

func renderSession(res SessionResult) string {
	title := res.Title
	if title == "" {
		title = i18n.T("cmd.ctl.untitled")
	}
	yes := i18n.T("cmd.ctl.no")
	current, busy := yes, yes
	if res.Current {
		current = i18n.T("cmd.ctl.yes")
	}
	if res.Busy {
		busy = i18n.T("cmd.ctl.yes")
	}
	return i18n.Tf("cmd.ctl.session.detail",
		"id", res.ID, "title", title, "messages", res.Messages,
		"updated", res.UpdatedAt.Format(time.RFC3339), "current", current, "busy", busy,
		"model", res.Model, "level", res.Level, "ctx", res.ContextTokens, "max", res.ContextMax) + "\n"
}

func renderPending(p Pending) string {
	extra := ""
	if p.CanPersist {
		extra = " --persist"
	}
	return i18n.Tf("cmd.ctl.pending.line",
		"id", p.ID, "tool", p.Tool, "target", p.Target, "prompt", p.Prompt, "extra", extra)
}

func printEvent(out io.Writer, ev Event) {
	var b strings.Builder
	fmt.Fprintf(&b, "#%d %s %s", ev.Seq, ev.Time.Format("15:04:05"), ev.Kind)
	if ev.Session != "" {
		fmt.Fprintf(&b, " session=%s", shortID(ev.Session))
	}
	if ev.Role != "" {
		fmt.Fprintf(&b, " role=%s", ev.Role)
	}
	if ev.Tool != "" {
		fmt.Fprintf(&b, " tool=%s", ev.Tool)
	}
	if ev.Status != "" {
		fmt.Fprintf(&b, " status=%s", ev.Status)
	}
	if ev.Text != "" {
		text := strings.ReplaceAll(ev.Text, "\r\n", "\n")
		text = strings.ReplaceAll(text, "\n", "\n    ")
		fmt.Fprintf(&b, " | %s", text)
	}
	fmt.Fprintln(out, b.String())
}
