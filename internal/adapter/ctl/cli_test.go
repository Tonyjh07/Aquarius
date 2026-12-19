package ctl

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

func withTestInstance(t *testing.T, fb *fakeBackend) (instance string, closeFn func()) {
	t.Helper()
	base := shortTempDir(t)
	t.Setenv("LOCALAPPDATA", base)
	t.Setenv("XDG_RUNTIME_DIR", base)
	dir, err := SocketDir()
	if err != nil {
		t.Fatal(err)
	}
	srv, err := ListenIn(dir, "demo", fb)
	if err != nil {
		t.Fatal(err)
	}
	return "demo", func() { _ = srv.Close() }
}

func TestRunOneShotPendingConfirmSend(t *testing.T) {
	fb := &fakeBackend{
		pending: PendingResult{Pending: []Pending{{ID: "c7", Tool: "shell", Target: "rm -rf x", Prompt: "run command?"}}},
		status:  Status{Sessions: 2, Pending: 1, Session: "abcdef123456"},
	}
	_, closeFn := withTestInstance(t, fb)
	defer closeFn()

	var out, errb bytes.Buffer
	code := Run([]string{"-i", "demo", "-c", "pending"}, strings.NewReader(""), &out, &errb)
	if code != 0 {
		t.Fatalf("pending code=%d out=%s err=%s", code, out.String(), errb.String())
	}
	for _, want := range []string{"c7", "confirm c7"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("pending output missing %q: %s", want, out.String())
		}
	}

	out.Reset()
	code = Run([]string{"-i", "demo", "-c", "confirm c7 --persist"}, strings.NewReader(""), &out, &errb)
	if code != 0 || fb.confirmID != "c7" || !fb.persist {
		t.Fatalf("confirm code=%d id=%q persist=%v out=%s", code, fb.confirmID, fb.persist, out.String())
	}

	out.Reset()
	code = Run([]string{"-i", "demo", "-c", "send hello there"}, strings.NewReader(""), &out, &errb)
	if code != 0 || fb.sendText != "hello there" {
		t.Fatalf("send code=%d text=%q out=%s", code, fb.sendText, out.String())
	}

	out.Reset()
	code = Run([]string{"-i", "demo", "-c", "deny c7 nope"}, strings.NewReader(""), &out, &errb)
	if code != 0 || fb.denyID != "c7" {
		t.Fatalf("deny code=%d id=%q", code, fb.denyID)
	}
}

func TestRunEventsAndErrors(t *testing.T) {
	fb := &fakeBackend{events: EventsResult{
		Cursor: 5,
		Events: []Event{{Seq: 5, Time: time.Unix(0, 0), Kind: "notice", Text: "ready"}},
	}}
	_, closeFn := withTestInstance(t, fb)
	defer closeFn()

	var out, errb bytes.Buffer
	code := Run([]string{"-i", "demo", "-c", "events --since 4"}, strings.NewReader(""), &out, &errb)
	if code != 0 || fb.lastSince != 4 {
		t.Fatalf("events code=%d since=%d out=%s", code, fb.lastSince, out.String())
	}
	if !strings.Contains(out.String(), "#5") || !strings.Contains(out.String(), "cursor=5") {
		t.Fatalf("events output = %s", out.String())
	}

	out.Reset()
	code = Run([]string{"-i", "missing", "-c", "status"}, strings.NewReader(""), &out, &errb)
	if code != 1 {
		t.Fatalf("missing instance code = %d", code)
	}
	if !strings.Contains(out.String(), "demo.sock") {
		t.Fatalf("missing error should list available sockets: %s", out.String())
	}

	out.Reset()
	code = Run([]string{"-badflag"}, strings.NewReader(""), &out, &errb)
	if code != 2 || !strings.Contains(errb.String(), "-badflag") {
		t.Fatalf("bad flag code=%d err=%s", code, errb.String())
	}
}

func TestRunREPLSummaryAndQuit(t *testing.T) {
	fb := &fakeBackend{status: Status{Sessions: 2, Pending: 1, Session: "abcdef123456", Model: "m1"}}
	_, closeFn := withTestInstance(t, fb)
	defer closeFn()

	var out, errb bytes.Buffer
	code := Run([]string{"-i", "demo"}, strings.NewReader("status\nquit\n"), &out, &errb)
	if code != 0 {
		t.Fatalf("repl code=%d err=%s", code, errb.String())
	}
	text := out.String()
	if !strings.Contains(text, i18n.T("cmd.ctl.prompt")) {
		t.Fatalf("repl missing prompt: %s", text)
	}
	wanted := i18n.Tf("cmd.ctl.summary", "sessions", 2, "session", "abcdef12", "pending", 1, "model", "m1")
	if !strings.Contains(text, wanted) {
		t.Fatalf("repl summary missing %q: %s", wanted, text)
	}
}

func TestParseWaitAndSplit(t *testing.T) {
	if d, err := parseWait("5"); err != nil || d != 5*time.Second {
		t.Fatalf("parseWait(5) = %v, %v", d, err)
	}
	if d, err := parseWait("1500ms"); err != nil || d != 1500*time.Millisecond {
		t.Fatalf("parseWait(1500ms) = %v, %v", d, err)
	}
	if _, err := parseWait("nope"); err == nil {
		t.Fatal("bad duration should fail")
	}
	cmd, rest := splitFirst("send a  b")
	if cmd != "send" || rest != "a  b" {
		t.Fatalf("splitFirst = %q, %q", cmd, rest)
	}
}

func TestWatchPrintsAndStopsOnCancel(t *testing.T) {
	fb := &fakeBackend{status: Status{Cursor: 1}, events: EventsResult{
		Cursor: 2,
		Events: []Event{{Seq: 2, Kind: "notice", Text: "hello"}},
	}}
	_, closeFn := withTestInstance(t, fb)
	defer closeFn()

	cl, err := NewClient("demo")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	var out bytes.Buffer
	code := runWatch(ctx, cl, nil, 0, true, time.Second, &out)
	if code != 0 {
		t.Fatalf("watch code = %d", code)
	}
	if !strings.Contains(out.String(), "#2") {
		t.Fatalf("watch output = %s", out.String())
	}
}
