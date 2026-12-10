package boot

import (
	"strings"
	"testing"
)

// TestStartupStages 逐阶段记录 + 总账只打一次（首帧与无界面两条收尾路径会各调一次）。
func TestStartupStages(t *testing.T) {
	w := &wiring{}
	w.stage("flags")
	w.stage("ui")
	w.finishStartup()
	n := len(w.pendingLog)
	w.finishStartup() // 第二次必须是 no-op，否则每次启动会多一行总账

	if got := len(w.pendingLog); got != n {
		t.Fatalf("finishStartup 打了两次总账（pendingLog %d → %d）", n-1, got)
	}
	if len(w.pendingLog) != 3 {
		t.Fatalf("pendingLog 条数 = %d，期望 2 条明细 + 1 条总账", len(w.pendingLog))
	}
	for i, name := range []string{"flags", "ui"} {
		p := w.pendingLog[i]
		if p.event != "log.boot.stage" {
			t.Fatalf("第 %d 条 event = %q，期望 log.boot.stage", i, p.event)
		}
		if len(p.kv) != 4 || p.kv[1] != name {
			t.Fatalf("第 %d 条 kv = %v，期望 stage=%s + ms", i, p.kv, name)
		}
	}
	sum := w.pendingLog[2]
	if sum.event != "log.boot.startup" {
		t.Fatalf("末条 event = %q，期望 log.boot.startup", sum.event)
	}
	kv := map[string]any{}
	for i := 0; i+1 < len(sum.kv); i += 2 {
		if name, ok := sum.kv[i].(string); ok {
			kv[name] = sum.kv[i+1]
		}
	}
	for _, key := range []string{"total", "slowest", "t0"} {
		if _, ok := kv[key]; !ok {
			t.Fatalf("总账缺 %s：%v", key, sum.kv)
		}
	}
	if slow, _ := kv["slowest"].(string); slow == "" || !strings.Contains(slow, "ms") {
		t.Fatalf("slowest = %q，期望「名字 + ms」形态", kv["slowest"])
	}
}

// TestStartupSlowest 取最慢三段：降序、只取 n 个、同毫秒保持装配顺序。
//
// 直接喂跨度而不是时间点：首段从包初始化算起，测试里那一段是真实时间差（几秒到几十秒），
// 会把别的段全压下去——那样测的就不是这个函数了。
func TestStartupSlowest(t *testing.T) {
	spans := []startupSpan{{"a", 5}, {"b", 10}, {"c", 300}, {"d", 20}}
	got := startupSlowest(spans, 3)
	want := []string{"c 300ms", "d 20ms", "b 10ms"}
	if len(got) != len(want) {
		t.Fatalf("取了三段以外的东西：%v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("第 %d 名 = %q，期望 %q（全量 %v）", i, got[i], want[i], got)
		}
	}
}

// TestStartupSummaryEmpty 一个阶段都没记时不该打总账（未装配的路径不该产出空行）。
func TestStartupSummaryEmpty(t *testing.T) {
	w := &wiring{}
	w.finishStartup()
	if len(w.pendingLog) != 0 {
		t.Fatalf("空启动不该有日志，却得到 %d 条", len(w.pendingLog))
	}
}
