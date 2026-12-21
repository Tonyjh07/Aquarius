package boot

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestNormalizeSignalsDefaults 未写 signals 段：通过，订阅为空、非 auto、不启用工具。
func TestNormalizeSignalsDefaults(t *testing.T) {
	var cfg fileConfig
	if err := cfg.normalizeSignals(); err != nil {
		t.Fatalf("normalize: %v", err)
	}
	if len(cfg.signalTopics()) != 0 || cfg.signalAuto() || cfg.signalsEnabled() {
		t.Fatalf("缺省应只有自动订阅：topics=%v auto=%v enabled=%v",
			cfg.signalTopics(), cfg.signalAuto(), cfg.signalsEnabled())
	}
	if subs := cfg.signalDefaultSubs(); len(subs) != 0 {
		t.Fatalf("缺省显式订阅应为空：%+v", subs)
	}
}

// TestNormalizeSignalsValid 合法形状：mode 归一为 observe / auto，主题去空白去重，
// 配额 0 合法。
func TestNormalizeSignalsValid(t *testing.T) {
	raw := `{"signals":{"budget_global_per_day_usd":5,"agent":{
		"mode":" AUTO ","topics":["job.done"," file.changed ","job.done"],
		"quota":{"per_hour":0,"per_day_unanswered":2},"budget":{"per_day_usd":2.0}}}}`
	var cfg fileConfig
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if err := cfg.normalizeSignals(); err != nil {
		t.Fatalf("normalize: %v", err)
	}
	if !cfg.signalAuto() || !cfg.signalsEnabled() {
		t.Fatal("mode=auto 应开启 auto 与显式订阅")
	}
	if got := cfg.signalTopics(); len(got) != 2 || got[0] != "job.done" || got[1] != "file.changed" {
		t.Fatalf("topics = %v", got)
	}
	subs := cfg.signalDefaultSubs()
	if len(subs) != 2 || subs[0].Observe || subs[1].Observe {
		t.Fatalf("auto 模式显式订阅应真投：%+v", subs)
	}

	// mode 缺省 = observe：显式订阅只记流水。
	rawObserve := `{"signals":{"agent":{"topics":["job.done"],"quota":{"per_hour":1,"per_day_unanswered":1}}}}`
	cfg = fileConfig{}
	if err := json.Unmarshal([]byte(rawObserve), &cfg); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if err := cfg.normalizeSignals(); err != nil {
		t.Fatalf("normalize: %v", err)
	}
	if cfg.signalAuto() {
		t.Fatal("缺省 mode 应为 observe")
	}
	if subs := cfg.signalDefaultSubs(); len(subs) != 1 || !subs[0].Observe {
		t.Fatalf("observe 模式显式订阅应标 Observe：%+v", subs)
	}
}

// TestNormalizeSignalsErrors 词表外 topic、非法 mode、缺失/负配额、负预算都启动报错。
func TestNormalizeSignalsErrors(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"非法 mode", `{"signals":{"agent":{"mode":"on","quota":{"per_hour":1,"per_day_unanswered":1}}}}`, "signals.agent.mode"},
		{"未知 topic", `{"signals":{"agent":{"topics":["bogus.topic"],"quota":{"per_hour":1,"per_day_unanswered":1}}}}`, "signals.agent.topics"},
		{"交互 topic 不可订阅", `{"signals":{"agent":{"topics":["user.message"],"quota":{"per_hour":1,"per_day_unanswered":1}}}}`, "signals.agent.topics"},
		{"缺 per_hour", `{"signals":{"agent":{"quota":{"per_day_unanswered":1}}}}`, "per_hour"},
		{"缺 per_day_unanswered", `{"signals":{"agent":{"quota":{"per_hour":1}}}}`, "per_day_unanswered"},
		{"负配额", `{"signals":{"agent":{"quota":{"per_hour":-1,"per_day_unanswered":1}}}}`, "signals.agent.quota"},
		{"负全局预算", `{"signals":{"budget_global_per_day_usd":-1}}`, "signals."},
		{"负 agent 预算", `{"signals":{"agent":{"quota":{"per_hour":1,"per_day_unanswered":1},"budget":{"per_day_usd":-1}}}}`, "signals."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var cfg fileConfig
			if err := json.Unmarshal([]byte(tc.raw), &cfg); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			err := cfg.normalizeSignals()
			if err == nil {
				t.Fatalf("应报错：%s", tc.raw)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %q, want 含 %q", err.Error(), tc.want)
			}
		})
	}
}

// TestContextOffSignalsBit `context.disabled` 接受 signals 位，错误值仍被拒。
func TestContextOffSignalsBit(t *testing.T) {
	cfg := fileConfig{Context: contextConfig{Disabled: []string{"signals"}}}
	off, err := cfg.contextOff()
	if err != nil {
		t.Fatalf("contextOff: %v", err)
	}
	if !off.Signals || off.Note {
		t.Fatalf("off = %+v", off)
	}
	bad := fileConfig{Context: contextConfig{Disabled: []string{"nonsense"}}}
	if _, err := bad.contextOff(); err == nil {
		t.Fatal("未知开关值应报错")
	}
}
