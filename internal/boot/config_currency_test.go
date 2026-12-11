package boot

// config_currency_test.go 单价币种与缓存三格的配置面（D392）。
//
// 三条要守住的东西：
//  1. 缓存三格**没填**时回落到 cost_in（全价）——老配置一个字不改，行为逐字节一致；
//  2. 缓存三格**填了 0** 是「免费」，不能被当成「没填」再回落到全价；
//  3. currency 只收三字母代码，写错就在启动时拦住——它决定账目分几个桶。

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

// loadModelCfg 写一份只有 model 段的配置并加载（其余段取缺省）。
func loadModelCfg(t *testing.T, body string) (*fileConfig, error) {
	t.Helper()
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	cfg := `{
  "model": ` + body + `,
  "ui": {"kind": "repl"}
}`
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return loadConfig(cfgPath)
}

// TestRateFallbacks 回落链逐档：1h → 通用写价 → in；命中读 → in。
func TestRateFallbacks(t *testing.T) {
	t.Parallel()
	cfg, err := loadModelCfg(t, `{
    "providers": [
      {"name": "a", "base_url": "http://a/v1", "models": [
        {"name": "bare", "cost_in": 3, "cost_out": 15},
        {"name": "read", "cost_in": 3, "cost_out": 15, "cost_cache_read": 0.3},
        {"name": "write", "cost_in": 3, "cost_out": 15, "cost_cache_write": 3.75},
        {"name": "ttl", "cost_in": 3, "cost_out": 15, "cost_cache_write": 3.75, "cost_cache_write_1h": 6},
        {"name": "free", "cost_in": 3, "cost_out": 15, "cost_cache_read": 0, "cost_cache_write": 0}
      ]}
    ],
    "primary": "a",
    "name": "bare"
  }`)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	m := cfg.Model

	// 只有 in/out 的老条目：缓存两格都回落成全价。
	if r := m.rateFor("a", "bare"); r.CacheRead != 3 || r.CacheWrite != 3 || r.CacheWrite1h != 3 {
		t.Fatalf("bare 的缓存价应全部回落成 cost_in: %+v", r)
	}
	// 只填了命中读：写价仍回落全价。
	if r := m.rateFor("a", "read"); r.CacheRead != 0.3 || r.CacheWrite != 3 || r.CacheWrite1h != 3 {
		t.Fatalf("read 只该改命中读那一格: %+v", r)
	}
	// 只有通用写价：1h 跟着它。
	if r := m.rateFor("a", "write"); r.CacheWrite != 3.75 || r.CacheWrite1h != 3.75 {
		t.Fatalf("1h 应回落到通用写价: %+v", r)
	}
	// 三格都有：各归各的。
	if r := m.rateFor("a", "ttl"); r.CacheWrite != 3.75 || r.CacheWrite1h != 6 {
		t.Fatalf("1h 用了自己的价: %+v", r)
	}
	// 显式 0 = 免费，不是「没填」。
	if r := m.rateFor("a", "free"); r.CacheRead != 0 || r.CacheWrite != 0 {
		t.Fatalf("显式 0 应保持 0（免费），不能回落到全价: %+v", r)
	}
}

// TestRateCurrency 币种上到 ModelInfo 与费率：大小写规范化，空 = USD。
func TestRateCurrency(t *testing.T) {
	t.Parallel()
	cfg, err := loadModelCfg(t, `{
    "providers": [
      {"name": "cn", "base_url": "http://cn/v1", "models": [
        {"name": "ds", "cost_in": 1, "cost_out": 2, "currency": "cny"}
      ]},
      {"name": "us", "base_url": "http://us/v1", "models": [
        {"name": "gpt", "cost_in": 3, "cost_out": 15}
      ]}
    ],
    "primary": "cn",
    "name": "ds"
  }`)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if r := cfg.Model.rateFor("cn", "ds"); r.Currency != "CNY" {
		t.Fatalf("币种应规范成大写: %+v", r)
	}
	if r := cfg.Model.rateFor("us", "gpt"); r.Currency != "" {
		t.Fatalf("没写币种应留空（读作 USD）: %+v", r)
	}
	// enrichModels 把同一份费率交给 /model 的清单，两处不能各算各的。
	got := cfg.Model.enrichModels([]port.ModelInfo{{Name: "ds", Provider: "cn"}}, "cn", "ds")
	if len(got) != 1 || got[0].Cost.Currency != "CNY" || got[0].Cost.In != 1 {
		t.Fatalf("清单里的费率不对: %+v", got)
	}
}

// TestRateCurrencyRejected 币种写错在启动时拦住：账目分桶靠它，一个错的代码会多出一个
// 永远合不上的桶。
func TestRateCurrencyRejected(t *testing.T) {
	t.Parallel()
	for _, cur := range []string{"RMB¥", "US", "USDD", "人"} {
		body := `{
    "providers": [
      {"name": "a", "base_url": "http://a/v1", "models": [
        {"name": "m", "cost_in": 1, "cost_out": 2, "currency": "` + cur + `"}
      ]}
    ],
    "primary": "a",
    "name": "m"
  }`
		cfg, err := loadModelCfg(t, body)
		if err == nil {
			err = cfg.Model.normalize()
		}
		if err == nil {
			t.Fatalf("currency %q 应被拒", cur)
		}
	}
	// 大小写混写是同一个币种，不是错。
	cfg, err := loadModelCfg(t, `{
    "providers": [
      {"name": "a", "base_url": "http://a/v1", "models": [
        {"name": "m", "cost_in": 1, "cost_out": 2, "currency": "CnY"}
      ]}
    ],
    "primary": "a",
    "name": "m"
  }`)
	if err != nil {
		t.Fatalf("CnY 应被接受: %v", err)
	}
	if err := cfg.Model.normalize(); err != nil {
		t.Fatalf("CnY 应通过校验: %v", err)
	}
	if r := cfg.Model.rateFor("a", "m"); r.Currency != "CNY" {
		t.Fatalf("CnY 应规范成 CNY: %+v", r)
	}
}

// TestRateNegativeCacheCost 缓存价写负数是写错了，启动时拒掉（与 cost_in 同一条规则）。
func TestRateNegativeCacheCost(t *testing.T) {
	t.Parallel()
	body := `{
    "providers": [
      {"name": "a", "base_url": "http://a/v1", "models": [
        {"name": "m", "cost_in": 1, "cost_out": 2, "cost_cache_read": -0.1}
      ]}
    ],
    "primary": "a",
    "name": "m"
  }`
	cfg, err := loadModelCfg(t, body)
	if err == nil {
		err = cfg.Model.normalize()
	}
	if err == nil {
		t.Fatal("负的缓存价应被拒")
	}
}
