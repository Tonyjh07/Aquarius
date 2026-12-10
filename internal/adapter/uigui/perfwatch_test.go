package uigui

import "testing"

// TestPerfWatchDisabled 未启用时不计数、不取时钟（零开销路径）。
func TestPerfWatchDisabled(t *testing.T) {
	old := perfOn
	perfOn = false
	defer func() { perfOn = old }()

	f0, c0 := perfFrames.Load(), perfCostNs.Load()
	if got := perfBegin(); got != 0 {
		t.Fatalf("未启用时 perfBegin 应为 0，得 %d", got)
	}
	perfEnd(0) // 零值 = 未启用那帧的收尾，必须安静返回
	if perfFrames.Load() != f0 || perfCostNs.Load() != c0 {
		t.Fatal("未启用时不应累加帧数与耗时")
	}
}

// TestPerfWatchCounts 启用后每帧计一次、耗时为增量。
func TestPerfWatchCounts(t *testing.T) {
	old := perfOn
	perfOn = true
	defer func() { perfOn = old }()

	f0, c0 := perfFrames.Load(), perfCostNs.Load()
	perfEnd(perfBegin())
	if got := perfFrames.Load(); got != f0+1 {
		t.Fatalf("帧数应为 %d，得 %d", f0+1, got)
	}
	// 两次时钟读数可能落在同一 ns（Windows QPC 单调但不必每次跳），只要求不倒退。
	if perfCostNs.Load() < c0 {
		t.Fatal("耗时不应倒退")
	}
}

// TestPerfEnvOr 空环境变量回落内置口径（自省首行标注用）。
func TestPerfEnvOr(t *testing.T) {
	t.Setenv("AQ_TEST_KNOB_EMPTY", "")
	if got := envOr("AQ_TEST_KNOB_EMPTY", "builtin"); got != "builtin" {
		t.Fatalf("空值应回落，得 %q", got)
	}
	t.Setenv("AQ_TEST_KNOB_SET", "explicit")
	if got := envOr("AQ_TEST_KNOB_SET", "builtin"); got != "explicit" {
		t.Fatalf("有值应取环境变量，得 %q", got)
	}
}
