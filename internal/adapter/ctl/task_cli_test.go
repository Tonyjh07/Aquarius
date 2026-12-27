package ctl

import (
	"bytes"
	"strings"
	"testing"
)

func TestTaskVerbCLI(t *testing.T) {
	fb := &fakeBackend{}
	_, closeFn := withTestInstance(t, fb)
	defer closeFn()

	var out, errb bytes.Buffer
	code := Run([]string{"-i", "demo", "-c", "task run daily --dry-run --session s1 --limit 7"}, strings.NewReader(""), &out, &errb)
	if code != 0 {
		t.Fatalf("task code=%d out=%s err=%s", code, out.String(), errb.String())
	}
	if !strings.Contains(out.String(), "task run daily") {
		t.Fatalf("output = %q", out.String())
	}
	if fb.taskArgs.Sub != "run" || fb.taskArgs.ID != "daily" || !fb.taskArgs.DryRun ||
		fb.taskArgs.Session != "s1" || fb.taskArgs.Limit != 7 {
		t.Fatalf("args = %+v", fb.taskArgs)
	}

	out.Reset()
	errb.Reset()
	code = Run([]string{"-i", "demo", "-c", "task list"}, strings.NewReader(""), &out, &errb)
	if code != 0 || fb.taskArgs.Sub != "list" || fb.taskArgs.ID != "" {
		t.Fatalf("list code=%d args=%+v out=%s err=%s", code, fb.taskArgs, out.String(), errb.String())
	}

	out.Reset()
	errb.Reset()
	code = Run([]string{"-i", "demo", "-c", "task"}, strings.NewReader(""), &out, &errb)
	if code == 0 {
		t.Fatalf("missing subcommand should fail: out=%s", out.String())
	}

	out.Reset()
	errb.Reset()
	code = Run([]string{"-i", "demo", "-c", "task logs daily --limit 0"}, strings.NewReader(""), &out, &errb)
	if code == 0 {
		t.Fatalf("bad limit should fail")
	}

	out.Reset()
	errb.Reset()
	code = Run([]string{"-i", "demo", "-c", "task show a b"}, strings.NewReader(""), &out, &errb)
	if code == 0 {
		t.Fatalf("extra positional arg should fail")
	}
}
