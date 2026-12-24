package main

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNormalizeNotes(t *testing.T) {
	a := "# Aquarius v1.6.0\n<!-- docs-sync: 2026-12-15 @ 35f2ad2 -->\n\n正文  \r\n\r\n\r\n"
	b := "# Aquarius v1.6.0\r\n\r\n正文\n"
	if normalizeNotes(a) != normalizeNotes(b) {
		t.Fatalf("expected equal after normalize: %q vs %q", normalizeNotes(a), normalizeNotes(b))
	}
	c := "# Aquarius v1.6.0\n\n正文改了\n"
	if normalizeNotes(a) == normalizeNotes(c) {
		t.Fatal("normalize must keep wording differences")
	}
}

// TestMatrixRuntimeTargets 纯运行端只发 Linux / macOS 三个目标，Windows 走全量端 -mode=runtime。
func TestMatrixRuntimeTargets(t *testing.T) {
	want := map[string]target{
		"aquarius-runtime|linux/amd64":  {entry: "aquarius-runtime", role: "runtime", goos: "linux", goarch: "amd64", nogui: true},
		"aquarius-runtime|darwin/arm64": {entry: "aquarius-runtime", role: "runtime", goos: "darwin", goarch: "arm64", nogui: true},
		"aquarius-runtime|darwin/amd64": {entry: "aquarius-runtime", role: "runtime", goos: "darwin", goarch: "amd64", nogui: true},
	}
	got := map[string]target{}
	for _, tg := range matrix() {
		key := tg.entry + "|" + tg.goos + "/" + tg.goarch
		if _, dup := got[key]; dup {
			t.Fatalf("duplicate target %s", key)
		}
		got[key] = tg
		if tg.role == "runtime" && tg.goos == "windows" {
			t.Fatalf("windows runtime must use full binary -mode=runtime, got %+v", tg)
		}
	}
	for key, w := range want {
		if g, ok := got[key]; !ok || g != w {
			t.Fatalf("target %s = %+v (present=%v), want %+v", key, g, ok, w)
		}
	}
}

// TestPackRuntimeExecutableMode 压缩包里运行端主文件必须是 0755，文档保持 0644。
func TestPackRuntimeExecutableMode(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	for _, name := range []string{"README.md", "LICENSE", "THIRD-PARTY-NOTICES.md"} {
		if err := os.WriteFile(name, []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	member := "aquarius-runtime"
	body := []byte("binary")
	if err := os.WriteFile(member, body, 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(body)
	sumHex := hex.EncodeToString(sum[:])
	archive := filepath.Join(dir, "runtime.zip")
	if err := pack(archive, member, member, sumHex); err != nil {
		t.Fatalf("pack: %v", err)
	}
	zr, err := zip.OpenReader(archive)
	if err != nil {
		t.Fatalf("open zip: %v", err)
	}
	defer zr.Close()
	modes := map[string]os.FileMode{}
	for _, f := range zr.File {
		modes[f.Name] = f.Mode().Perm()
		if f.Name == "SHA256SUMS.txt" {
			rc, err := f.Open()
			if err != nil {
				t.Fatalf("open sums: %v", err)
			}
			data, _ := io.ReadAll(rc)
			_ = rc.Close()
			if strings.TrimSpace(string(data)) != sumHex+"  "+member {
				t.Fatalf("SHA256SUMS.txt = %q", data)
			}
		}
	}
	if modes[member] != 0o755 {
		t.Fatalf("%s mode = %o, want 755", member, modes[member])
	}
	for _, name := range []string{"README.md", "LICENSE", "THIRD-PARTY-NOTICES.md", "SHA256SUMS.txt"} {
		if modes[name] != 0o644 {
			t.Fatalf("%s mode = %o, want 644", name, modes[name])
		}
	}
}
