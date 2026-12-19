package main

import (
	"strings"
	"testing"
)

func surfaceFromSource(t *testing.T, src string) pluginapiSurface {
	t.Helper()
	surface, err := parsePluginAPISurface(map[string]string{"pluginapi/contract.go": src})
	if err != nil {
		t.Fatalf("parse surface: %v", err)
	}
	return surface
}

func containsItem(t *testing.T, items []string, substr, label string) {
	t.Helper()
	for _, item := range items {
		if strings.Contains(item, substr) {
			return
		}
	}
	t.Fatalf("%s: missing %q in %v", label, substr, items)
}

func TestDiffPluginAPISurfaceBreaking(t *testing.T) {
	t.Parallel()
	oldSrc := `package pluginapi

import "context"

const APIVersion = 1

type Kind int

const (
	KindA Kind = iota
	KindB
)

type Manifest struct {
	Name string
	API  int
}

type Host interface {
	Confirm(ctx context.Context, name string) error
}

type Box struct {
	V int
}

func WithSession(ctx context.Context, id string) context.Context { return ctx }

func Validate(name string) bool { return name != "" }

func Removed() {}
`
	newSrc := `package pluginapi

import "context"

const APIVersion = 2

type Kind int

const (
	KindA Kind = iota
	KindX
	KindB
)

type Manifest struct {
	API  int
	Name string
}

type Host interface {
	Confirm(ctx context.Context, name string) error
	Extra()
}

type Box struct {
	V int
}

func WithSession(ctx context.Context, renamed string) context.Context { return ctx }

func Validate(name string) error { return nil }
`
	diff := diffPluginAPISurface(surfaceFromSource(t, oldSrc), surfaceFromSource(t, newSrc))
	for _, want := range []string{
		"changed const:APIVersion",
		"changed const:KindB",
		"changed struct Manifest",
		"changed type:Host",
		"removed func:Removed",
		"changed func:Validate",
	} {
		containsItem(t, diff.breaking, want, "breaking")
	}
	for _, item := range diff.breaking {
		if strings.Contains(item, "WithSession") {
			t.Fatalf("parameter rename must not be breaking: %q", item)
		}
	}
	// 新常量 KindX 本身是只增项；KindB 的值随 iota 后移才是破坏项。
	containsItem(t, diff.additions, "added const:KindX", "additions")
}

func TestDiffPluginAPISurfaceAdditive(t *testing.T) {
	t.Parallel()
	oldSrc := `package pluginapi

const APIVersion = 1

type Manifest struct {
	Name string
}

type Box struct {
	V int
}

type Host interface {
	Confirm(name string) error
}
`
	newSrc := `package pluginapi

const APIVersion = 1

const ExtraConst = "x"

type Manifest struct {
	Name  string
	Extra []string
}

type Box struct {
	V int
}

func (b Box) Get() int { return b.V }

type Host interface {
	Confirm(name string) error
}

type Helper interface {
	Help()
}

func NewFunc(x int) error { return nil }
`
	diff := diffPluginAPISurface(surfaceFromSource(t, oldSrc), surfaceFromSource(t, newSrc))
	for _, want := range []string{
		"added const:ExtraConst",
		"added field Manifest.Extra",
		"added method:Box.Get",
		"added type:Helper",
		"added func:NewFunc",
	} {
		containsItem(t, diff.additions, want, "additions")
	}
	if len(diff.breaking) != 0 {
		t.Fatalf("additive fixture must not be breaking: %v", diff.breaking)
	}
}

func TestDiffPluginAPISurfaceImplOnly(t *testing.T) {
	t.Parallel()
	oldSrc := `package pluginapi

func Validate(name string) bool { return name != "" }
`
	implSrc := `package pluginapi

// non-empty names are valid
func Validate(name string) bool {
	return len(name) > 0
}
`
	diff := diffPluginAPISurface(surfaceFromSource(t, oldSrc), surfaceFromSource(t, implSrc))
	if len(diff.breaking) != 0 || len(diff.additions) != 0 {
		t.Fatalf("body change should be impl-only: breaking=%v additions=%v", diff.breaking, diff.additions)
	}
	containsItem(t, diff.implChanges, "changed func:Validate", "impl")

	reformatted := `package pluginapi

// same body, different layout
func Validate(name string) bool {
	return name != ""
}
`
	diff = diffPluginAPISurface(surfaceFromSource(t, oldSrc), surfaceFromSource(t, reformatted))
	if len(diff.breaking) != 0 || len(diff.additions) != 0 || len(diff.implChanges) != 0 {
		t.Fatalf("comments and layout must not count as changes: %+v", diff)
	}
}

func TestLatestPluginAPITag(t *testing.T) {
	t.Parallel()
	tags := []string{"pluginapi/v1.0.0", "pluginapi/v1.1.0", "pluginapi/v1.10.2", "pluginapi/v2/v2.0.0", "pluginapi/v1.9.9", "junk"}
	tag, minor, patch, err := latestPluginAPITag(tags)
	if err != nil {
		t.Fatalf("latest tag: %v", err)
	}
	if tag != "pluginapi/v1.10.2" || minor != 10 || patch != 2 {
		t.Fatalf("got %q %d.%d, want pluginapi/v1.10.2 10.2", tag, minor, patch)
	}
	if _, _, _, err := latestPluginAPITag([]string{"pluginapi/v2/v2.0.0", "v1.6.0"}); err == nil {
		t.Fatal("expected error when no v1 contract tag exists")
	}
}

func TestPluginAPINextTag(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		c    pluginapiCheck
		want string
	}{
		{name: "no change", c: pluginapiCheck{minor: 1, patch: 1}, want: ""},
		{name: "additive", c: pluginapiCheck{minor: 1, patch: 1, additions: []string{"added const:X"}}, want: "pluginapi/v1.2.0"},
		{name: "impl only", c: pluginapiCheck{minor: 1, patch: 1, implChanges: []string{"changed func:F"}}, want: "pluginapi/v1.1.2"},
		{name: "breaking", c: pluginapiCheck{minor: 1, patch: 1, additions: []string{"added const:X"}, breaking: []string{"removed func:F"}}, want: ""},
	}
	for _, tc := range cases {
		if got := tc.c.nextTag(); got != tc.want {
			t.Errorf("%s: nextTag = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestIsPluginAPIContractFile(t *testing.T) {
	t.Parallel()
	cases := map[string]bool{
		"pluginapi/host.go":          true,
		"pluginapi/host_test.go":     false,
		"pluginapi/go.mod":           false,
		"pluginapi/v2/host.go":       false,
		"internal/pluginapi/host.go": false,
	}
	for path, want := range cases {
		if got := isPluginAPIContractFile(path); got != want {
			t.Errorf("isPluginAPIContractFile(%q) = %v, want %v", path, got, want)
		}
	}
}
