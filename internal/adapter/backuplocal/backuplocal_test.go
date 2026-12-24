package backuplocal

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

func TestStoreContract(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "repo")
	if _, err := ParseOptions(json.RawMessage(`{"dir":"relative"}`)); err == nil {
		t.Fatal("relative dir should fail")
	}
	if _, err := ParseOptions(json.RawMessage(`{"dir":"` + filepath.ToSlash(dir) + `","extra":1}`)); err == nil {
		t.Fatal("unknown field should fail")
	}
	raw, _ := json.Marshal(map[string]string{"dir": dir})
	o, err := ParseOptions(raw)
	if err != nil {
		t.Fatal(err)
	}
	st, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := st.Check(ctx); err != nil {
		t.Fatalf("Check: %v", err)
	}
	body := []byte("hello backup")
	if err := st.Put(ctx, "objects/ab/abcd", bytes.NewReader(body), int64(len(body))); err != nil {
		t.Fatal(err)
	}
	// Overwrite same key (Windows rename path).
	if err := st.Put(ctx, "objects/ab/abcd", bytes.NewReader(body), int64(len(body))); err != nil {
		t.Fatal(err)
	}
	rc, n, err := st.Get(ctx, "objects/ab/abcd")
	if err != nil || n != int64(len(body)) {
		t.Fatalf("Get n=%d err=%v", n, err)
	}
	got, _ := io.ReadAll(rc)
	_ = rc.Close()
	if !bytes.Equal(got, body) {
		t.Fatalf("got %q", got)
	}
	obj, err := st.Stat(ctx, "objects/ab/abcd")
	if err != nil || obj.Size != int64(len(body)) || obj.ModTime.IsZero() {
		t.Fatalf("Stat = %+v, %v", obj, err)
	}
	list, err := st.List(ctx, "objects/")
	if err != nil || len(list) != 1 || list[0].Key != "objects/ab/abcd" {
		t.Fatalf("List = %+v, %v", list, err)
	}
	if err := st.Put(ctx, "../escape", bytes.NewReader(body), -1); err == nil {
		t.Fatal("bad key should fail")
	}
	if _, err := st.Stat(ctx, "missing"); !errors.Is(err, port.ErrBackupNotFound) {
		t.Fatalf("Stat missing err = %v", err)
	}
	if _, _, err := st.Get(ctx, "missing"); !errors.Is(err, port.ErrBackupNotFound) {
		t.Fatalf("Get missing err = %v", err)
	}
	if err := st.Delete(ctx, "objects/ab/abcd"); err != nil {
		t.Fatal(err)
	}
	if err := st.Delete(ctx, "objects/ab/abcd"); !errors.Is(err, port.ErrBackupNotFound) {
		t.Fatalf("Delete missing err = %v", err)
	}
	// Symlinks are skipped by List and rejected by Get.
	real := filepath.Join(t.TempDir(), "outside.txt")
	_ = os.WriteFile(real, body, 0o600)
	_ = os.Symlink(real, filepath.Join(dir, "objects", "link"))
	list, err = st.List(ctx, "objects/")
	if err != nil || len(list) != 0 {
		t.Fatalf("List with symlink = %+v, %v", list, err)
	}
	if _, _, err := st.Get(ctx, "objects/link"); err == nil {
		t.Fatal("symlink should not be readable")
	}
}
