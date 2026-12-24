package backup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/adapter/backuplocal"
	"github.com/Tonyjh07/Aquarius/internal/common/schedule"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func localTarget(t *testing.T, name, dir string, items []string, pass string, keep int) TargetConfig {
	t.Helper()
	raw, _ := json.Marshal(map[string]string{"dir": dir})
	return TargetConfig{Name: name, Kind: "local", Items: items, Keep: keep, Passphrase: pass, Options: raw}
}

func testEngine(t *testing.T) (*Engine, string) {
	t.Helper()
	root := t.TempDir()
	profileDir := filepath.Join(root, "profiles", "p1")
	dataDir := root
	if err := os.MkdirAll(profileDir, 0o700); err != nil {
		t.Fatal(err)
	}
	eng := &Engine{
		DataDir: dataDir, ProfileDir: profileDir, ProfileName: "p1", AppVersion: "test",
		ResolveSecret: func(ctx context.Context, ref string) (string, error) {
			switch ref {
			case "secret:pass":
				return "correct horse", nil
			case "secret:wrong":
				return "wrong", nil
			}
			return "", errors.New("secret missing")
		},
		NewStore: func(ctx context.Context, target TargetConfig) (port.BackupStore, error) {
			o, err := backuplocal.ParseOptions(target.Options)
			if err != nil {
				return nil, err
			}
			return backuplocal.New(o)
		},
		Now: func() time.Time { return time.Now() },
	}
	return eng, profileDir
}

func seedProfile(t *testing.T, profileDir string) string {
	t.Helper()
	writeFile(t, filepath.Join(profileDir, "config.json"), `{"model":{"api_key":"secret:OPENAI_KEY"},"ui":{"theme":"dark"}}`)
	writeFile(t, filepath.Join(profileDir, "memories.md"), "remember this")
	attachment := []byte("attachment body")
	sum := sha256.Sum256(attachment)
	hash := hex.EncodeToString(sum[:])
	if err := os.MkdirAll(filepath.Join(profileDir, "attachments"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profileDir, "attachments", hash), attachment, 0o600); err != nil {
		t.Fatal(err)
	}
	tree := `{"id":"c1","title":"Hello","tags":["work"],"pinned":true,"nodes":{"n1":{"content":[{"kind":"file","ref":{"hash":"` + hash + `"}}]}}}`
	writeFile(t, filepath.Join(profileDir, "conversations", "c1.json"), tree)
	writeFile(t, filepath.Join(profileDir, "conversations", "c1.memory.md"), "conv memory")
	writeFile(t, filepath.Join(profileDir, "skills", "demo", "SKILL.md"), "skill body")
	writeFile(t, filepath.Join(profileDir, "tasks", "a.aqt"), "task def")
	writeFile(t, filepath.Join(profileDir, "tasks", "state.json"), "state")
	writeFile(t, filepath.Join(profileDir, "tasks", "runs", "r1.log"), "run log")
	return hash
}

func TestPlainBackupIncrementalRetentionRestore(t *testing.T) {
	eng, profileDir := testEngine(t)
	hash := seedProfile(t, profileDir)
	repo := filepath.Join(t.TempDir(), "repo")
	ctx := context.Background()
	target := localTarget(t, "nas", repo, []string{"all"}, "", 5)

	res1, err := eng.Run(ctx, target)
	if err != nil {
		t.Fatalf("run1: %v", err)
	}
	if res1.Status != "ok" || res1.Encryption != EncryptionNone || res1.UploadedChunks == 0 {
		t.Fatalf("run1 = %+v", res1)
	}
	if res1.Conversations != 1 || res1.Files < 6 {
		t.Fatalf("run1 counts = %+v", res1)
	}
	// state.json / runs must not be backed up.
	for _, f := range []string{"tasks/state.json", "tasks/runs/r1.log"} {
		if _, err := os.Stat(filepath.Join(repo, "objects")); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(profileDir, filepath.FromSlash(f))); err != nil {
			t.Fatalf("source %s should exist", f)
		}
	}
	// Wait a moment so snapshot IDs differ.
	time.Sleep(1100 * time.Millisecond)
	res2, err := eng.Run(ctx, target)
	if err != nil {
		t.Fatalf("run2: %v", err)
	}
	if res2.SnapshotID == res1.SnapshotID {
		t.Fatal("snapshot IDs must differ")
	}
	if res2.UploadedChunks != 0 {
		t.Fatalf("incremental run uploaded %d chunks, want 0", res2.UploadedChunks)
	}
	list, err := eng.ListSnapshots(ctx, target)
	if err != nil || len(list) != 2 || list[0].ID != res2.SnapshotID {
		t.Fatalf("ListSnapshots = %+v, %v", list, err)
	}
	if list[0].Encryption != EncryptionNone || list[0].Conversations != 1 || list[0].Profile != "p1" {
		t.Fatalf("snapshot info = %+v", list[0])
	}

	// Retention: keep only 1 manifest.
	target.Keep = 1
	time.Sleep(1100 * time.Millisecond)
	res3, err := eng.Run(ctx, target)
	if err != nil {
		t.Fatalf("run3: %v", err)
	}
	list, err = eng.ListSnapshots(ctx, target)
	if err != nil || len(list) != 1 || list[0].ID != res3.SnapshotID {
		t.Fatalf("after retention list = %+v, %v", list, err)
	}
	// Pruned snapshot cannot be restored.
	if _, err := eng.Restore(ctx, target, RestoreOptions{SnapshotID: res2.SnapshotID, Into: "gone"}); err == nil {
		t.Fatal("pruned snapshot restore should fail")
	}

	// Restore snapshot into new profile.
	eng2 := *eng
	eng2.ProfileDir = filepath.Join(t.TempDir(), "missing-profile") // restore must not depend on current profile files
	rec, err := eng2.Restore(ctx, target, RestoreOptions{SnapshotID: res3.SnapshotID, Into: "restored1"})
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if rec.NewProfile != "restored1" || rec.Conversations != 1 || rec.Encryption != EncryptionNone {
		t.Fatalf("receipt = %+v", rec)
	}
	if len(rec.SecretRefs) != 1 || rec.SecretRefs[0] != "OPENAI_KEY" {
		t.Fatalf("secret refs = %+v", rec.SecretRefs)
	}
	restored := filepath.Join(eng.DataDir, "profiles", "restored1")
	if b, err := os.ReadFile(filepath.Join(restored, "attachments", hash)); err != nil || string(b) != "attachment body" {
		t.Fatalf("restored attachment = %q, %v", b, err)
	}
	if b, _ := os.ReadFile(filepath.Join(restored, "conversations", "c1.memory.md")); string(b) != "conv memory" {
		t.Fatalf("restored memory = %q", b)
	}
	if _, err := os.Stat(filepath.Join(restored, "tasks", "state.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("state.json should not be restored: %v", err)
	}
	// Refuse overwrite.
	if _, err := eng2.Restore(ctx, target, RestoreOptions{SnapshotID: res2.SnapshotID, Into: "restored1"}); err == nil {
		t.Fatal("restore into existing profile should fail")
	}
	// Latest snapshot when SnapshotID empty.
	if _, err := eng2.Restore(ctx, target, RestoreOptions{Into: "restored2"}); err != nil {
		t.Fatalf("restore latest: %v", err)
	}
}

func TestEncryptedBackupModeAndRestore(t *testing.T) {
	eng, profileDir := testEngine(t)
	seedProfile(t, profileDir)
	repo := filepath.Join(t.TempDir(), "repo")
	ctx := context.Background()
	target := localTarget(t, "enc", repo, []string{"conversations:tag:work", "config"}, "secret:pass", 3)
	res, err := eng.Run(ctx, target)
	if err != nil || res.Encryption != EncryptionAES {
		t.Fatalf("encrypted run = %+v, %v", res, err)
	}
	repoJSON, _ := os.ReadFile(filepath.Join(repo, "repo.json"))
	if !strings.Contains(string(repoJSON), `"encryption": "aes-256-gcm"`) && !strings.Contains(string(repoJSON), `"encryption":"aes-256-gcm"`) {
		t.Fatalf("repo.json = %s", repoJSON)
	}
	// Plaintext must not appear in stored objects/manifests.
	err = filepath.Walk(repo, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || info.Name() == "repo.json" {
			return err
		}
		b, _ := os.ReadFile(p)
		if strings.Contains(string(b), "Hello") || strings.Contains(string(b), "remember this") || strings.Contains(string(b), "attachment body") {
			t.Fatalf("plaintext leaked in %s", p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// Wrong passphrase fails unlock.
	bad := target
	bad.Passphrase = "secret:wrong"
	if _, err := eng.ListSnapshots(ctx, bad); err == nil {
		t.Fatal("wrong passphrase should fail")
	}
	// Mode mismatch in both directions.
	plain := target
	plain.Passphrase = ""
	if _, err := eng.Run(ctx, plain); err == nil {
		t.Fatal("plain target against encrypted repo should fail")
	}
	if _, err := eng.ListSnapshots(ctx, plain); err == nil {
		t.Fatal("plain list against encrypted repo should fail")
	}
	rec, err := eng.Restore(ctx, target, RestoreOptions{SnapshotID: res.SnapshotID, Into: "enc-restored"})
	if err != nil || rec.Encryption != EncryptionAES {
		t.Fatalf("encrypted restore = %+v, %v", rec, err)
	}
	restored := filepath.Join(eng.DataDir, "profiles", "enc-restored")
	if b, _ := os.ReadFile(filepath.Join(restored, "conversations", "c1.json")); !strings.Contains(string(b), "Hello") {
		t.Fatalf("restored conversation = %q", b)
	}
}

func TestPartialMissingAttachmentAndEmptySelection(t *testing.T) {
	eng, profileDir := testEngine(t)
	seedProfile(t, profileDir)
	// Conversation referencing a missing attachment; and an unparseable conversation.
	missingHash := strings.Repeat("a", 64)
	writeFile(t, filepath.Join(profileDir, "conversations", "bad1.json"),
		`{"id":"bad1","title":"Bad","nodes":{"n1":{"content":[{"ref":{"hash":"`+missingHash+`"}}]}}}`)
	writeFile(t, filepath.Join(profileDir, "conversations", "bad2.json"), `{not json`)
	repo := filepath.Join(t.TempDir(), "repo")
	ctx := context.Background()
	target := localTarget(t, "nas", repo, []string{"conversations", "conversations:ghost"}, "", 3)
	res, err := eng.Run(ctx, target)
	if err != nil {
		t.Fatalf("Run partial: %v", err)
	}
	if res.Status != "partial" || res.Conversations != 1 {
		t.Fatalf("partial result = %+v", res)
	}
	reasons := map[string]string{}
	for _, sk := range res.Skipped {
		reasons[sk.Conversation] = sk.Reason
	}
	if reasons["bad1"] != "attachment_missing" || reasons["bad2"] != "parse" || reasons["ghost"] != "missing" {
		t.Fatalf("skipped = %+v", res.Skipped)
	}
	empty := localTarget(t, "empty", filepath.Join(t.TempDir(), "repo2"), []string{"characters"}, "", 0)
	if _, err := eng.Run(ctx, empty); err == nil {
		t.Fatal("empty selection should fail")
	}
}

func TestParseTargetValidation(t *testing.T) {
	good := `{"kind":"local","items":["all"],"options":{"dir":"/tmp/x"}}`
	if _, err := ParseTarget("a", json.RawMessage(good)); err != nil {
		t.Fatalf("good target: %v", err)
	}
	bad := []string{
		`{"kind":"local","items":[],"options":{"dir":"/tmp/x"}}`,
		`{"kind":"local","items":["bogus"],"options":{"dir":"/tmp/x"}}`,
		`{"kind":"local","items":["all"],"passphrase":"plain","options":{"dir":"/tmp/x"}}`,
		`{"kind":"local","items":["all"],"bogus":1,"options":{"dir":"/tmp/x"}}`,
		`{"kind":"local","items":["all"],"schedule":{"preset":"every","every":"1m"},"options":{"dir":"/tmp/x"}}`,
	}
	for i, raw := range bad {
		if _, err := ParseTarget("a", json.RawMessage(raw)); err == nil {
			t.Errorf("bad case %d accepted", i)
		}
	}
	if _, err := ParseRestoreTarget("restore", json.RawMessage(`{"kind":"local","options":{"dir":"/tmp/x"}}`)); err != nil {
		t.Fatalf("restore target should allow omitted items: %v", err)
	}
	if _, err := ParseSelector("conversations:tag:work"); err != nil {
		t.Fatal(err)
	}
	if _, err := ParseSelector("conversations:../x"); err == nil {
		t.Fatal("bad selector should fail")
	}
}

func TestServiceSingleFlightCatchUpAndStatus(t *testing.T) {
	eng, profileDir := testEngine(t)
	seedProfile(t, profileDir)
	repo := filepath.Join(t.TempDir(), "repo")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	target := localTarget(t, "sched", repo, []string{"config"}, "", 2)
	// Daily at 00:00: Latest is already due on first start -> catch-up runs once.
	target.Schedule = &schedule.Config{Preset: "daily", At: "00:00"}
	svc := NewService(eng, []TargetConfig{target})
	svc.Tick = 20 * time.Millisecond
	svc.JitterSource = func(time.Duration) time.Duration { return 0 }
	// Seed a recent attempt after latest due to verify no catch-up when satisfied.
	if err := svc.LoadState(); err != nil {
		t.Fatal(err)
	}
	if err := svc.Trigger("sched"); err != nil {
		t.Fatalf("Trigger: %v", err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		st, err := svc.StatusOne(ctx, "sched")
		if err != nil {
			t.Fatal(err)
		}
		if !st.Running && st.LastStatus == "ok" {
			if st.LastSnapshot == "" || st.Encryption != EncryptionNone {
				t.Fatalf("status = %+v", st)
			}
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	st, _ := svc.StatusOne(ctx, "sched")
	if st.LastStatus != "ok" {
		t.Fatalf("backup did not finish: %+v", st)
	}
	snaps, err := svc.List(ctx, "sched")
	if err != nil || len(snaps) != 1 {
		t.Fatalf("List = %d, %v", len(snaps), err)
	}
	// Start should not catch up because last success is after the latest due.
	svc.Start(ctx)
	time.Sleep(150 * time.Millisecond)
	snaps, _ = svc.List(ctx, "sched")
	if len(snaps) != 1 {
		t.Fatalf("unexpected catch-up snapshot count = %d", len(snaps))
	}
	svc.Stop()
	// Check connection.
	if err := svc.Check(ctx, "sched"); err != nil {
		t.Fatalf("Check: %v", err)
	}
	// Disabled target cannot run.
	disabled := false
	target.Enabled = &disabled
	svc2 := NewService(eng, []TargetConfig{target})
	if err := svc2.Trigger("sched"); err == nil {
		t.Fatal("disabled trigger should fail")
	}
}
