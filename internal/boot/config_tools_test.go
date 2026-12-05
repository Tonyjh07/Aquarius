package boot

// config_tools_test.go tools.mode（D319）的校验锁定：键缺失 = native、指针语义与
// clockMode 同口径（没写 ≠ 写了空串）、词表外启动报错。
import "testing"

func TestToolsMode(t *testing.T) {
	native := "native"
	ptc := "ptc"
	warp := "warp"
	empty := ""
	cases := []struct {
		name string
		cfg  toolsConfig
		want string
		bad  bool
	}{
		{"键缺失", toolsConfig{}, "native", false},
		{"显式 native", toolsConfig{Mode: &native}, "native", false},
		{"显式 ptc", toolsConfig{Mode: &ptc}, "ptc", false},
		{"写了空串也按词表拒", toolsConfig{Mode: &empty}, "", true},
		{"词表外", toolsConfig{Mode: &warp}, "", true},
	}
	for _, tc := range cases {
		got, err := tc.cfg.toolsMode()
		if tc.bad {
			if err == nil {
				t.Fatalf("%s: err = nil, want 报错", tc.name)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Fatalf("%s: got = %q err = %v, want %q", tc.name, got, err, tc.want)
		}
	}
}

func TestPtcLimits(t *testing.T) {
	i := func(v int) *int { return &v }
	// 缺省：四键全默认（D319 实测值）。
	lim, err := ptcConfig{}.ptcLimits()
	if err != nil || lim.MaxSteps != 200_000_000 || lim.MaxCalls != 256 ||
		lim.MaxParallel != 10 || lim.ConfirmLimit != 8 {
		t.Fatalf("lim = %+v err = %v, want 全默认", lim, err)
	}
	// 显式改大生效。
	lim, err = ptcConfig{MaxCalls: i(1024), MaxSteps: i(500_000_000)}.ptcLimits()
	if err != nil || lim.MaxCalls != 1024 || lim.MaxSteps != 500_000_000 {
		t.Fatalf("lim = %+v err = %v, want 显式值", lim, err)
	}
	// 越界 fail-fast（下界与上界各一例）。
	for _, tc := range []ptcConfig{
		{MaxCalls: i(0)},
		{MaxCalls: i(4097)},
		{MaxSteps: i(999_999)},
		{MaxSteps: i(2_000_000_001)},
		{MaxParallel: i(65)},
		{ConfirmLimit: i(0)},
	} {
		if _, err := tc.ptcLimits(); err == nil {
			t.Fatalf("%+v: want 越界报错", tc)
		}
	}
}

// TestPtcCatalogTokens 目录预算：缺省 1000、显式 0 合法（只列命名空间行）、越界报错。
func TestPtcCatalogTokens(t *testing.T) {
	i := func(v int) *int { return &v }
	lim, err := ptcConfig{}.ptcLimits()
	if err != nil || lim.CatalogTokens == nil || *lim.CatalogTokens != 1000 {
		t.Fatalf("缺省 = %v err = %v, want 1000", lim.CatalogTokens, err)
	}
	// 0 是合法取值：语义是「只列命名空间行与 pinned」，不是「没配」。
	lim, err = ptcConfig{CatalogTokens: i(0)}.ptcLimits()
	if err != nil || lim.CatalogTokens == nil || *lim.CatalogTokens != 0 {
		t.Fatalf("显式 0 = %v err = %v", lim.CatalogTokens, err)
	}
	lim, err = ptcConfig{CatalogTokens: i(8000)}.ptcLimits()
	if err != nil || *lim.CatalogTokens != 8000 {
		t.Fatalf("上界 8000 = %v err = %v", lim.CatalogTokens, err)
	}
	for _, tc := range []ptcConfig{{CatalogTokens: i(-1)}, {CatalogTokens: i(8001)}} {
		if _, err := tc.ptcLimits(); err == nil {
			t.Fatalf("%+v: want 越界报错", tc)
		}
	}
}

// TestPtcPinned pinned 名单：键缺失走内置缺省、显式空数组一个都不 pin、空名字报错。
func TestPtcPinned(t *testing.T) {
	s := func(v ...string) *[]string { return &v }
	lim, err := ptcConfig{}.ptcLimits()
	if err != nil || lim.Pinned != nil {
		// nil 让 starlarkrun 的 withDefaults 填 DefaultPinned（配置层不复制那份名单，
		// 免得两处各存一份、改一处忘另一处）。
		t.Fatalf("缺省 = %v err = %v, want nil（交给执行面取缺省）", lim.Pinned, err)
	}
	lim, err = ptcConfig{Pinned: s()}.ptcLimits()
	if err != nil || lim.Pinned == nil || len(lim.Pinned) != 0 {
		t.Fatalf("空数组 = %v err = %v, want 非 nil 空切片", lim.Pinned, err)
	}
	lim, err = ptcConfig{Pinned: s("term_exec", " file_read ")}.ptcLimits()
	if err != nil || len(lim.Pinned) != 2 || lim.Pinned[1] != "file_read" {
		t.Fatalf("名单 = %v err = %v, want 去空白后两项", lim.Pinned, err)
	}
	if _, err := (ptcConfig{Pinned: s("term_exec", "  ")}).ptcLimits(); err == nil {
		t.Fatal("空名字该报错")
	}
}

// TestToolsDeferRules 折叠规则（TSC-4）：键缺失 = 折叠 MCP、显式空表 = 不折叠、空名字报错。
func TestToolsDeferRules(t *testing.T) {
	m := func(kv map[string]bool) *map[string]bool { return &kv }
	got, err := toolsConfig{}.deferRules()
	if err != nil || !got["mcp:*"] || len(got) != 1 {
		t.Fatalf("缺省 = %v err = %v, want 只有 mcp:*", got, err)
	}
	got, err = toolsConfig{Defer: m(map[string]bool{})}.deferRules()
	if err != nil || len(got) != 0 {
		t.Fatalf("显式空表 = %v err = %v, want 不折叠", got, err)
	}
	got, err = toolsConfig{Defer: m(map[string]bool{"mcp:*": false, "plugin:foo:*": true})}.deferRules()
	if err != nil || got["mcp:*"] || !got["plugin:foo:*"] {
		t.Fatalf("规则 = %v err = %v, want 原样保留（含 false）", got, err)
	}
	if _, err := (toolsConfig{Defer: m(map[string]bool{"  ": true})}).deferRules(); err == nil {
		t.Fatal("空名字该报错")
	}
}
