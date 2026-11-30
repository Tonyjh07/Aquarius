package main

// main_test.go 检查与迁移的验收：夹具是一个真实的 Tier-1 形状（编译期入口 + 兄弟包 +
// 测试文件），断言「不加 -merge 会挡」「加了能过」「迁出来的目录摊平、包名改对、
// 限定符去掉、测试文件不拷、入口骨架生成」。

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// captureRun 跑一次命令并收下报告文本。
func captureRun(t *testing.T, args ...string) (string, error) {
	t.Helper()
	old := stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout = w
	runErr := run(args)
	w.Close()
	stdout = old
	out, _ := io.ReadAll(r)
	r.Close()
	return string(out), runErr
}

func fixture(parts ...string) string {
	return filepath.Join(append([]string{"testdata", "tier1"}, parts...)...)
}

func TestCheckWithoutMergeReportsSibling(t *testing.T) {
	out, err := captureRun(t, "-src", fixture("demo"))
	if err == nil {
		t.Fatal("兄弟包没并进来时检查该失败")
	}
	for _, want := range []string{"sibling_pkg", "factory_only", "test_files"} {
		if !strings.Contains(out, want) {
			t.Errorf("报告里缺 %q：\n%s", want, out)
		}
	}
}

func TestCheckWithMergePasses(t *testing.T) {
	out, err := captureRun(t, "-src", fixture("demo"), "-merge", fixture("store"))
	if err != nil {
		t.Fatalf("并进兄弟包后该通过：%v\n%s", err, out)
	}
	if strings.Contains(out, "ERROR") {
		t.Errorf("不该还有错误：\n%s", out)
	}
	if !strings.Contains(out, "检查通过") {
		t.Errorf("缺通过结论：\n%s", out)
	}
}

func TestMigrateFlattens(t *testing.T) {
	out := t.TempDir()
	report, err := captureRun(t, "-src", fixture("demo"), "-merge", fixture("store"), "-out", out, "-name", "demo")
	if err != nil {
		t.Fatalf("迁移失败：%v\n%s", err, report)
	}

	// 测试文件不拷。
	if _, err := os.Stat(filepath.Join(out, "plugin_test.go")); err == nil {
		t.Error("_test.go 不该被拷进 Tier-3 目录")
	}

	plugin := read(t, filepath.Join(out, "plugin.go"))
	if !strings.Contains(plugin, "package demo") {
		t.Error("plugin.go 包名不对")
	}
	if strings.Contains(plugin, "example.com/demo/store") || strings.Contains(plugin, "store.Open") {
		t.Errorf("兄弟包的 import 与限定符没去掉：\n%s", plugin)
	}
	if !strings.Contains(plugin, "Open(host.DataDir())") {
		t.Errorf("限定符去掉后应留下裸调用：\n%s", plugin)
	}

	if !strings.Contains(plugin, "type Store struct") {
		t.Error("兄弟包的声明应合进同一个文件")
	}
	if strings.Count(plugin, "package demo") != 1 {
		t.Error("合并后只该有一个 package 子句")
	}

	entry := read(t, findSuffix(t, out, "_tier3_entry.go"))
	for _, want := range []string{"func New(host *pluginapi.Host) (pluginapi.FaceSet, error)", "fs.Tool = i", "fs.Command = i", "TODO"} {
		if !strings.Contains(entry, want) {
			t.Errorf("入口骨架缺 %q：\n%s", want, entry)
		}
	}

	m := readManifest(t, filepath.Join(out, "plugin.json"))
	if m.Name != "demo" || m.Entry.Pkg != "demo" || m.Entry.Func != "New" {
		t.Errorf("清单头不对：%+v", m)
	}
	if len(m.Provides) != 2 || m.Provides[0] != "tool" || m.Provides[1] != "command" {
		t.Errorf("provides 应取代码里 Manifest 的声明，得到 %v", m.Provides)
	}
	if len(m.Locales) != 2 || m.Locales[0] != "zh" || m.Locales[1] != "en" {
		t.Errorf("locales 应取代码里 Manifest 的声明，得到 %v", m.Locales)
	}
	if len(m.Capabilities) != 1 || m.Capabilities[0] != "network" {
		t.Errorf("capabilities 应取代码里 Manifest 的声明，得到 %v", m.Capabilities)
	}
}

func TestMigrateRejectsNonEmptyOut(t *testing.T) {
	out := t.TempDir()
	if _, err := writeFile(filepath.Join(out, "junk.txt"), []byte("x")); err != nil {
		t.Fatal(err)
	}
	_, err := captureRun(t, "-src", fixture("demo"), "-merge", fixture("store"), "-out", out)
	if err == nil || !strings.Contains(err.Error(), "非空") {
		t.Fatalf("非空目录该拒：%v", err)
	}
}

func TestMigrateKeepsExistingEntry(t *testing.T) {
	src := t.TempDir()
	writeSrc(t, src, "plugin.go", `package solo

import (
	"context"

	"github.com/Tonyjh07/Aquarius/pluginapi"
)

type inst struct{}

func (i *inst) Start() error                       { return nil }
func (i *inst) Shutdown(ctx context.Context) error { return nil }
func (i *inst) Tools(ctx context.Context) []pluginapi.ToolSpec { return nil }
func (i *inst) Execute(ctx context.Context, c pluginapi.ToolCall) (pluginapi.ToolResult, error) {
	return pluginapi.ToolResult{}, nil
}

func New(host *pluginapi.Host) (pluginapi.FaceSet, error) {
	var fs pluginapi.FaceSet
	i := &inst{}
	fs.Instance = i
	fs.Tool = i
	return fs, nil
}
`)
	out := t.TempDir()
	if _, err := captureRun(t, "-src", src, "-out", out); err != nil {
		t.Fatalf("已有入口时不该失败：%v", err)
	}
	if hits := suffixed(t, out, "_tier3_entry.go"); len(hits) > 0 {
		t.Errorf("作者已经写了入口，不该再生成骨架：%v", hits)
	}
}

func TestCheckFlagsUnsupportedImport(t *testing.T) {
	src := t.TempDir()
	writeSrc(t, src, "plugin.go", `package bad

import (
	"unsafe"

	"github.com/not-in-table/lib"
)

var _ = func() {
	_ = unsafe.Sizeof(0)
	lib.Use()
}
`)
	out, err := captureRun(t, "-src", src)
	if err == nil {
		t.Fatal("不可解释的 import 该报错")
	}
	for _, want := range []string{"banned_import", "unsupported_import"} {
		if !strings.Contains(out, want) {
			t.Errorf("报告里缺 %q：\n%s", want, out)
		}
	}
}

func TestJSONReport(t *testing.T) {
	out, err := captureRun(t, "-src", fixture("demo"), "-json")
	if err == nil {
		t.Fatal("有错时该返回错误（供脚本判非零退出）")
	}
	var rep struct {
		Findings []finding `json:"findings"`
		Errors   int       `json:"errors"`
	}
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("报告不是合法 JSON：%v\n%s", err, out)
	}
	if rep.Errors == 0 || len(rep.Findings) == 0 {
		t.Errorf("JSON 报告应有错误项：%+v", rep)
	}
}

// suffixed 目录里以 suffix 结尾的文件。序号由依赖排序决定（算法输出），测试不该把它
// 写死，按后缀找。
func suffixed(t *testing.T, dir, suffix string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var hits []string
	for _, en := range entries {
		if strings.HasSuffix(en.Name(), suffix) {
			hits = append(hits, filepath.Join(dir, en.Name()))
		}
	}
	return hits
}

// findSuffix 唯一的那个匹配文件。
func findSuffix(t *testing.T, dir, suffix string) string {
	t.Helper()
	hits := suffixed(t, dir, suffix)
	if len(hits) != 1 {
		t.Fatalf("目录里 %q 结尾的文件有 %d 个，want 1", suffix, len(hits))
	}
	return hits[0]
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读 %s：%v", path, err)
	}
	return string(b)
}

func readManifest(t *testing.T, path string) manifestFile {
	t.Helper()
	var m manifestFile
	if err := json.Unmarshal([]byte(read(t, path)), &m); err != nil {
		t.Fatalf("解析清单：%v", err)
	}
	return m
}

func writeSrc(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestMigrateRenamesClashingEntry 源包里已有 `func New() pluginapi.Factory`（Tier-1
// 骨架惯例）时，生成的入口必须换名：同一包里两个 New 会让 go build 报重复声明，
// 解释装载则按文件序悄悄覆盖，两种结果都不能交给作者。
func TestMigrateRenamesClashingEntry(t *testing.T) {
	out := filepath.Join(t.TempDir(), "conflict")
	if _, err := captureRun(t, "-src", fixture("conflict"), "-out", out); err != nil {
		t.Fatalf("迁移失败：%v", err)
	}
	entry := read(t, findSuffix(t, out, "_tier3_entry.go"))
	if !strings.Contains(entry, "func NewFaceSet(host *pluginapi.Host)") {
		t.Errorf("撞名时入口应改名为 NewFaceSet：\n%s", entry)
	}
	if strings.Contains(entry, "func New(host *pluginapi.Host)") {
		t.Error("仍生成了与源包同名的 New")
	}
	m := readManifest(t, filepath.Join(out, "plugin.json"))
	if m.Entry.Func != "NewFaceSet" {
		t.Errorf("清单应指向改后的入口名，得到 %q", m.Entry.Func)
	}
}
