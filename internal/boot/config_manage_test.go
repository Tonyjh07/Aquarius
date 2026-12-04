package boot

// config_manage_test.go `context.manage` 的校验锁定：键缺失 = 今天的形状（compact /
// 0.7 / 内置提示词），词表外、区间外、阈值双写、提示词读不到一律启动报错。
// 静默回落会变成「以为选了 none，其实还在自动压缩」，这类错误不能靠用户发现。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func managePtr[T any](v T) *T { return &v }

// TestContextManageDefaults 键缺失 = 引入本配置之前的形状；请求体逐字节不变的验收线落在这里。
func TestContextManageDefaults(t *testing.T) {
	got, err := (&fileConfig{}).contextManage(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if got.Mode != "compact" || got.WarnAt != 0.85 || got.Strategy != "oldest" ||
		got.TargetRatio != 0.6 || got.Threshold != 0.7 || got.Prompt != "" {
		t.Fatalf("defaults = %+v", got)
	}
}

// TestContextManageModes 三态与策略词表：大小写/空白不敏感，配置值与 app 的常量同名。
func TestContextManageModes(t *testing.T) {
	for _, raw := range []string{"none", " TRUNCATE ", "Compact"} {
		mode := raw
		cfg := fileConfig{Context: contextConfig{Manage: manageConfig{Mode: &mode}}}
		got, err := cfg.contextManage(t.TempDir())
		if err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		if got.Mode != strings.ToLower(strings.TrimSpace(raw)) {
			t.Fatalf("%s: mode = %q", raw, got.Mode)
		}
	}
	strategy := "TOOL_FIRST"
	cfg := fileConfig{Context: contextConfig{Manage: manageConfig{
		Truncate: truncateConfig{Strategy: &strategy, KeepRecentTurns: 3},
	}}}
	got, err := cfg.contextManage(t.TempDir())
	if err != nil || got.Strategy != "tool_first" || got.KeepRecentTurns != 3 {
		t.Fatalf("truncate = %+v, err = %v", got, err)
	}
}

// TestContextManageErrors 所有拼错与冲突都在启动期挡住。
func TestContextManageErrors(t *testing.T) {
	bad := []struct {
		name string
		cfg  fileConfig
	}{
		{"档位拼错", fileConfig{Context: contextConfig{Manage: manageConfig{Mode: managePtr("comapct")}}}},
		{"策略拼错", fileConfig{Context: contextConfig{Manage: manageConfig{Truncate: truncateConfig{Strategy: managePtr("newest")}}}}},
		{"warn_at 越界", fileConfig{Context: contextConfig{Manage: manageConfig{WarnAt: managePtr(1.0)}}}},
		{"target_ratio 越界", fileConfig{Context: contextConfig{Manage: manageConfig{Truncate: truncateConfig{TargetRatio: managePtr(0.0)}}}}},
		{"阈值越界", fileConfig{Context: contextConfig{Manage: manageConfig{Compact: compactConfig{Threshold: managePtr(1.2)}}}}},
		{"负数轮数", fileConfig{Context: contextConfig{Manage: manageConfig{Truncate: truncateConfig{KeepRecentTurns: -1}}}}},
		{"阈值双写", fileConfig{Limits: limitsConfig{CompactThreshold: managePtr(0.8)},
			Context: contextConfig{Manage: manageConfig{Compact: compactConfig{Threshold: managePtr(0.6)}}}}},
		{"提示词读不到", fileConfig{Context: contextConfig{Manage: manageConfig{Compact: compactConfig{PromptFile: "no-such.md"}}}}},
	}
	for _, tc := range bad {
		if _, err := tc.cfg.contextManage(t.TempDir()); err == nil {
			t.Fatalf("%s: err = nil, want 报错", tc.name)
		}
	}
}

// TestContextManageThresholdAlias 新键缺失时旧键是兼容别名；旧键 <=0 仍归默认（改动前的语义）。
func TestContextManageThresholdAlias(t *testing.T) {
	cfg := fileConfig{Limits: limitsConfig{CompactThreshold: managePtr(0.8)}}
	got, err := cfg.contextManage(t.TempDir())
	if err != nil || got.Threshold != 0.8 {
		t.Fatalf("alias = %+v, err = %v", got, err)
	}
	cfg.Limits.CompactThreshold = managePtr(0.0)
	got, err = cfg.contextManage(t.TempDir())
	if err != nil || got.Threshold != 0.7 {
		t.Fatalf("zero alias = %+v, err = %v", got, err)
	}
}

// TestContextManagePromptFile 相对路径按 profileDir 解析，内容整体进 Prompt；绝对路径照原样。
func TestContextManagePromptFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "compact.md"), []byte("Summarize briefly."), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := fileConfig{Context: contextConfig{Manage: manageConfig{Compact: compactConfig{PromptFile: "compact.md"}}}}
	got, err := cfg.contextManage(dir)
	if err != nil || got.Prompt != "Summarize briefly." {
		t.Fatalf("relative = %+v, err = %v", got, err)
	}
	cfg.Context.Manage.Compact.PromptFile = filepath.Join(dir, "compact.md")
	got, err = cfg.contextManage(dir)
	if err != nil || got.Prompt != "Summarize briefly." {
		t.Fatalf("absolute = %+v, err = %v", got, err)
	}
}
