package app

import (
	"context"
	"testing"
)

type fakeTaskAdmin struct{ got []string }

func (f *fakeTaskAdmin) Exec(_ context.Context, args []string) (string, error) {
	f.got = append(f.got, args...)
	return "ok", nil
}

func TestTaskCommandWiring(t *testing.T) {
	// 命令表里必须有 /task（含 host: 全名）且参数声明可投影。
	found := false
	for _, ci := range CommandCatalog() {
		for _, n := range ci.Names {
			if n == "task" || n == "host:task" {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("task command missing from CommandCatalog")
	}
	s := &Session{}
	if _, err := s.execTask(context.Background(), []string{"list"}); err == nil {
		t.Fatal("execTask without admin should error")
	}
	admin := &fakeTaskAdmin{}
	s.tasks = admin
	out, err := s.execTask(context.Background(), []string{"list"})
	if err != nil || out != "ok" || len(admin.got) != 1 || admin.got[0] != "list" {
		t.Fatalf("execTask = %q, %v, args=%v", out, err, admin.got)
	}
}
