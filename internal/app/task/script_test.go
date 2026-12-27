package task

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

type fakeSink struct {
	sends   []string
	cmds    []string
	notifs  []string
	sendRet string
	sendErr error
	execRet string
	execErr error
}

func (s *fakeSink) Send(_ context.Context, text string) (string, error) {
	s.sends = append(s.sends, text)
	return s.sendRet, s.sendErr
}

func (s *fakeSink) Exec(_ context.Context, name string, args []string) (string, error) {
	s.cmds = append(s.cmds, name+" "+strings.Join(args, " "))
	return s.execRet, s.execErr
}

func (s *fakeSink) Notify(_ context.Context, text string) error {
	s.notifs = append(s.notifs, text)
	return nil
}

func TestParseScript(t *testing.T) {
	raw := "# comment\n\nset who world\necho \"hello $who\"\nsend 'hi $who' --var reply --on-error continue\nnotify done\nsession new --timeout 5s\n"
	lines, err := ParseScript(raw)
	if err != nil {
		t.Fatalf("ParseScript: %v", err)
	}
	if len(lines) != 5 {
		t.Fatalf("lines = %d: %+v", len(lines), lines)
	}
	if lines[0].LineNo != 3 || lines[0].Name != "set" || strings.Join(lines[0].Args, " ") != "who world" {
		t.Fatalf("line0 = %+v", lines[0])
	}
	if lines[2].Name != "send" || lines[2].CaptureVar != "reply" || lines[2].OnError != "continue" || len(lines[2].Args) != 1 || lines[2].Args[0] != "hi $who" {
		t.Fatalf("line2 = %+v", lines[2])
	}
	if lines[3].Name != "notify" || lines[3].Args[0] != "done" {
		t.Fatalf("line3 = %+v", lines[3])
	}
	if lines[4].Name != "session" || len(lines[4].Args) != 1 || lines[4].Args[0] != "new" {
		t.Fatalf("line4 = %+v", lines[4])
	}
}

func TestParseScriptErrors(t *testing.T) {
	if _, err := ParseScript("echo \"unterminated\n"); err == nil {
		t.Fatalf("expected unterminated quote error")
	}
	if _, err := ParseScript("send hi --on-error\n"); err == nil {
		t.Fatalf("expected missing value error")
	}
	if _, err := ParseScript("send hi --on-error maybe\n"); err == nil {
		t.Fatalf("expected bad enum error")
	}
}

func TestRunScriptBuiltins(t *testing.T) {
	raw := "set who world\necho \"hello $who\"\nnotify done ${who}\nsend ask --var reply\necho got-${reply}\ncmd arg1 arg2\n"
	lines, err := ParseScript(raw)
	if err != nil {
		t.Fatalf("ParseScript: %v", err)
	}
	sink := &fakeSink{sendRet: "answer", execRet: "cmd-out"}
	vars := map[string]string{"who": "x"}
	res := RunScript(context.Background(), lines, vars, sink)
	if res.Err != nil {
		t.Fatalf("RunScript: %v", res.Err)
	}
	if vars["who"] != "world" {
		t.Fatalf("vars[who] = %q", vars["who"])
	}
	if vars["reply"] != "answer" {
		t.Fatalf("vars[reply] = %q", vars["reply"])
	}
	if len(sink.notifs) != 1 || sink.notifs[0] != "done world" {
		t.Fatalf("notifs = %+v", sink.notifs)
	}
	if len(sink.sends) != 1 || sink.sends[0] != "ask" {
		t.Fatalf("sends = %+v", sink.sends)
	}
	if len(sink.cmds) != 1 || sink.cmds[0] != "cmd arg1 arg2" {
		t.Fatalf("cmds = %+v", sink.cmds)
	}
	for _, want := range []string{"hello world", "got-answer", "cmd-out"} {
		if !strings.Contains(res.Output, want) {
			t.Fatalf("output %q missing %q", res.Output, want)
		}
	}
}

func TestRunScriptOnErrorContinue(t *testing.T) {
	lines, err := ParseScript("send one --on-error continue\necho after\n")
	if err != nil {
		t.Fatal(err)
	}
	sink := &fakeSink{sendErr: errors.New("boom")}
	res := RunScript(context.Background(), lines, nil, sink)
	if res.Err != nil {
		t.Fatalf("continue should not fail: %v", res.Err)
	}
	if !strings.Contains(res.Output, "error: boom") || !strings.Contains(res.Output, "after") {
		t.Fatalf("output = %q", res.Output)
	}
}

func TestRunScriptFailureStops(t *testing.T) {
	lines, err := ParseScript("echo before\nsend boom\necho after\n")
	if err != nil {
		t.Fatal(err)
	}
	sink := &fakeSink{sendErr: errors.New("boom")}
	res := RunScript(context.Background(), lines, nil, sink)
	if res.Err == nil || res.FailedAt != 2 {
		t.Fatalf("res = %+v", res)
	}
	if !strings.Contains(res.Err.Error(), "2") {
		t.Fatalf("err = %v", res.Err)
	}
	if strings.Contains(res.Output, "after") || !strings.Contains(res.Output, "before") {
		t.Fatalf("output = %q", res.Output)
	}
}

func TestRunScriptSleepCanceled(t *testing.T) {
	lines, err := ParseScript("sleep 5s\n")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	start := time.Now()
	res := RunScript(ctx, lines, nil, &fakeSink{})
	if res.Err == nil || time.Since(start) > 2*time.Second {
		t.Fatalf("sleep should stop on cancel: %v (%v)", res.Err, time.Since(start))
	}
}

func TestScriptVars(t *testing.T) {
	vars := ScriptVars(Vars{Date: "d", Time: "t", Profile: "p", Task: "k", Trigger: "g", Run: "r", Signal: "s", TaskDir: "dir"}, "a.aqs")
	for k, want := range map[string]string{
		"date": "d", "time": "t", "profile": "p", "task": "k", "trigger": "g",
		"run": "r", "signal": "s", "task_dir": "dir", "script": "a.aqs",
	} {
		if vars[k] != want {
			t.Fatalf("vars[%q] = %q want %q", k, vars[k], want)
		}
	}
	if got := expandShell("$task-${run}-$$x-$missing", map[string]string{"task": "T", "run": "R"}); got != "T-R-$x-$missing" {
		t.Fatalf("expandShell = %q", got)
	}
}
