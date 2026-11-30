package main

// migrate_integration_test.go 端到端：迁移产出的目录真的能被 Tier-3 装载器吃下。
// 单测只能证明文本改对了，装载器才知道形状对不对——两者的口径必须一致，否则工具会
// 稳定产出一份「看着对、装不上」的目录。

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/adapter/yaeplug"
	v1 "github.com/Tonyjh07/Aquarius/pluginapi"
)

type fakeHost struct{}

func (fakeHost) Logger() v1.Logger          { return nil }
func (fakeHost) Secrets() v1.SecretResolver { return nil }
func (fakeHost) Blobs() v1.BlobStore        { return nil }
func (fakeHost) DataDir() string            { return "" }
func (fakeHost) WorkDir() string            { return "" }
func (fakeHost) Locale() string             { return "zh" }
func (fakeHost) Notify(string, string)      {}
func (fakeHost) Confirm(context.Context, v1.ConfirmRequest) (v1.ConfirmAnswer, error) {
	return v1.ConfirmAnswer{}, nil
}

func TestMigratedPluginLoads(t *testing.T) {
	plugins := t.TempDir()
	out := filepath.Join(plugins, "demo")
	if _, err := captureRun(t, "-src", fixture("demo"), "-merge", fixture("store"), "-out", out, "-name", "demo"); err != nil {
		t.Fatalf("迁移失败：%v", err)
	}
	loaded := yaeplug.Load(yaeplug.Options{Dir: plugins})
	if len(loaded) != 1 {
		t.Fatalf("装载结果 %d 条，want 1", len(loaded))
	}
	p := loaded[0]
	if p.Err != nil {
		t.Fatalf("迁移产物被拒载：%v", p.Err)
	}
	if m := p.Factory.Manifest(); m.Name != "demo" || len(m.Provides) != 2 {
		t.Fatalf("清单不对：%+v", m)
	}
	inst, err := p.Factory.Create(fakeHost{})
	if err != nil {
		t.Fatalf("Create：%v", err)
	}
	tp, ok := inst.(v1.ToolProvider)
	if !ok {
		t.Fatal("实例没挂上工具面：检查生成的入口骨架有没有把面赋给 FaceSet")
	}
	if _, err := tp.Execute(context.Background(), v1.ToolCall{}); err != nil {
		t.Fatalf("调用工具面：%v", err)
	}
	if err := inst.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown：%v", err)
	}
	// 迁出来的目录里不该有测试文件（装载器也跳过，但不该占位置）。
	if _, err := os.Stat(filepath.Join(out, "plugin_test.go")); err == nil {
		t.Error("_test.go 被拷进产物")
	}
}
