package yaeplug

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReadDeclVersionAndDepends(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "plug")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	raw := `{"name":"plug","entry":{"pkg":"plugin","func":"New"},"version":"1.2.3","depends":[{"name":"base","min_version":"1.0.0"},{"name":"soft","optional":true}]}`
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	d, rerr, skip := readDecl(dir, "plug")
	if rerr != nil || skip {
		t.Fatalf("rerr=%v skip=%v", rerr, skip)
	}
	m := d.manifest()
	if m.Version != "1.2.3" || len(m.Depends) != 2 {
		t.Fatalf("manifest = %+v", m)
	}
	if dep := m.Depends[0]; dep.Name != "base" || dep.MinVersion != "1.0.0" || dep.Optional {
		t.Fatalf("dep[0] = %+v", dep)
	}
	if dep := m.Depends[1]; dep.Name != "soft" || dep.MinVersion != "" || !dep.Optional {
		t.Fatalf("dep[1] = %+v", dep)
	}
}
