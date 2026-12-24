package backup

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/adapter/backuplocal"
	"github.com/Tonyjh07/Aquarius/internal/common/schedule"
)

func TestReadOnlyPathsDoNotCreateRepo(t *testing.T) {
	eng, profileDir := testEngine(t)
	seedProfile(t, profileDir)
	ctx := context.Background()

	repo := filepath.Join(t.TempDir(), "empty-repo")
	target := localTarget(t, "nas", repo, []string{"all"}, "", 3)
	list, err := eng.ListSnapshots(ctx, target)
	if err != nil || len(list) != 0 {
		t.Fatalf("ListSnapshots on empty dir = %+v, %v", list, err)
	}
	if _, err := os.Stat(filepath.Join(repo, "repo.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("ListSnapshots must not create repo.json: %v", err)
	}
	if _, err := eng.Restore(ctx, target, RestoreOptions{Into: "from-empty"}); err == nil {
		t.Fatal("Restore from uninitialized repo should fail")
	}
	if _, err := os.Stat(filepath.Join(repo, "repo.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Restore must not create repo.json: %v", err)
	}

	emptyRepo := filepath.Join(t.TempDir(), "empty-selection-repo")
	empty := localTarget(t, "chars", emptyRepo, []string{"characters"}, "", 3)
	if _, err := eng.Run(ctx, empty); err == nil {
		t.Fatal("empty selection should fail")
	}
	if _, err := os.Stat(filepath.Join(emptyRepo, "repo.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("empty run must not create repo.json: %v", err)
	}
}

func TestScanExcludesTempAndCapturesTreeBytes(t *testing.T) {
	_, profileDir := testEngine(t)
	seedProfile(t, profileDir)
	writeFile(t, filepath.Join(profileDir, "characters", "a.md.bak"), "bak")
	writeFile(t, filepath.Join(profileDir, "characters", "b.tmp"), "tmp")
	writeFile(t, filepath.Join(profileDir, "characters", "c.md.bak.1"), "bak1")
	writeFile(t, filepath.Join(profileDir, "skills", "skill-cache", "x.md"), "cache")
	writeFile(t, filepath.Join(profileDir, "plugins", "plugin-tmp", "y.go"), "tmp")
	writeFile(t, filepath.Join(profileDir, "characters", "ok.md"), "ok")

	scan, err := scanProfile(profileDir, []Selector{{Raw: "all", Kind: "all"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"characters/a.md.bak", "characters/b.tmp", "characters/c.md.bak.1",
		"skills/skill-cache/x.md", "plugins/plugin-tmp/y.go"} {
		if _, ok := scan.files[bad]; ok {
			t.Errorf("temp/cache file should not be backed up: %s", bad)
		}
	}
	if _, ok := scan.files["characters/ok.md"]; !ok {
		t.Fatal("regular file missing from scan")
	}
	tree := scan.files["conversations/c1.json"]
	if tree == nil || len(tree.Data) == 0 || !strings.Contains(string(tree.Data), "Hello") {
		t.Fatalf("conversation tree bytes must be captured at scan: %+v", tree)
	}
	// 扫描后改写源文件不影响已捕获的上传字节。
	writeFile(t, filepath.Join(profileDir, "conversations", "c1.json"), `{"id":"c1","title":"Changed","nodes":{}}`)
	if !strings.Contains(string(tree.Data), "Hello") {
		t.Fatal("captured tree bytes changed after file rewrite")
	}
}

func TestTargetNameValidationAndUploadHashCheck(t *testing.T) {
	raw := json.RawMessage(`{"kind":"local","items":["all"],"options":{"dir":"/tmp/x"}}`)
	for _, name := range []string{"", " a", "a/b", "a\\b", strings.Repeat("x", 65)} {
		if _, err := ParseTarget(name, raw); err == nil {
			t.Errorf("target name %q should be rejected", name)
		}
	}
	if _, err := ParseTarget("ok-name_1", raw); err != nil {
		t.Fatalf("valid target name rejected: %v", err)
	}

	store, err := backuplocal.New(backuplocal.Options{Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	sess := &repoSession{repo: &Repo{Encryption: EncryptionNone,
		Chunking: Chunking{Name: "fastcdc", Min: DefaultChunkMin, Avg: DefaultChunkAvg, Max: DefaultChunkMax}}}
	eng := &Engine{}
	_, err = eng.chunkAndUpload(context.Background(), store, sess, &inputFile{
		Path: "attachments/x", Source: "does-not-exist", Data: []byte("abc"),
		WantSHA: strings.Repeat("0", 64),
	}, map[string]bool{}, map[string]bool{}, &RunResult{})
	if err == nil {
		t.Fatal("attachment hash mismatch must fail upload")
	}
}

func TestCatchUpRetriesAfterFailedAttempt(t *testing.T) {
	eng, profileDir := testEngine(t)
	seedProfile(t, profileDir)
	target := localTarget(t, "sched", filepath.Join(t.TempDir(), "repo"), []string{"config"}, "", 2)
	target.Schedule = &schedule.Config{Preset: "daily", At: "00:00"}
	svc := NewService(eng, []TargetConfig{target})
	svc.JitterSource = func(time.Duration) time.Duration { return 0 }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	svc.ctx = ctx
	// 最近一次尝试已发生（晚于最近 due），但没有成功快照：启动补跑必须再跑一次。
	svc.state.Targets["sched"] = &TargetState{LastAttemptAt: nowText(time.Now())}
	svc.catchUp(time.Now())
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if svc.copyState("sched").LastSuccessAt != "" {
			svc.wg.Wait()
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	svc.wg.Wait()
	t.Fatalf("failed attempt without success should still catch up: %+v", svc.copyState("sched"))
}
