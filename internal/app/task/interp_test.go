package task

import (
	"strings"
	"testing"
)

func TestExpandAllVars(t *testing.T) {
	v := Vars{Date: "2026-12-27", Time: "08:00", Profile: "p", Task: "t", Trigger: "daily 09:00", Run: "r1", Signal: "sig", TaskDir: "/data/tasks/t"}
	got, err := Expand("${date} ${time} ${profile} ${task} ${trigger} ${run} ${signal} ${task_dir}", v)
	if err != nil {
		t.Fatalf("Expand: %v", err)
	}
	want := "2026-12-27 08:00 p t daily 09:00 r1 sig /data/tasks/t"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestExpandLiteralDollar(t *testing.T) {
	got, err := Expand("cost is $${date}", Vars{})
	if err != nil {
		t.Fatalf("Expand: %v", err)
	}
	if got != "cost is ${date}" {
		t.Fatalf("got %q", got)
	}
}

func TestExpandErrors(t *testing.T) {
	if _, err := Expand("${unknown}", Vars{}); err == nil || !strings.Contains(err.Error(), "unknown") {
		t.Fatalf("unknown err = %v", err)
	}
	if _, err := Expand("a ${date", Vars{}); err == nil || !strings.Contains(err.Error(), "${date") {
		t.Fatalf("unclosed err = %v", err)
	}
	if err := ValidateTemplate("ok ${date} $${task}"); err != nil {
		t.Fatalf("ValidateTemplate: %v", err)
	}
	if err := ValidateTemplate("${bad}"); err == nil {
		t.Fatalf("expected error")
	}
}
