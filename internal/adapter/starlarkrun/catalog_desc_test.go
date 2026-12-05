package starlarkrun

// catalog_desc_test.go 描述文案的集成锁定（算法本身在 toolsearch 包测）：目录列全
// 与没列全时 run_code 描述给模型的话不同，且数字要具体。

import (
	"strings"
	"testing"
)

// TestDescriptionSaysCompleteOrNot 描述按 Complete() 选文案：列全时说「别猜名字」，
// 没列全时说「先 search，别猜名字」。
func TestDescriptionSaysCompleteOrNot(t *testing.T) {
	// 预算大：列全。
	f := runnerFixture()
	big := 10_000
	desc := New(Deps{Inner: f, AllSpecs: specsFn(f), Limits: Limits{CatalogTokens: &big}}).Spec().Description
	if !strings.Contains(desc, "catalog below is complete") {
		t.Fatalf("列全时该说 complete：\n%s", desc)
	}
	if strings.Contains(desc, "is not complete") {
		t.Fatal("列全时不该说 not complete")
	}
	// 预算 0 且不 pin：只剩命名空间行。
	zero := 0
	desc = New(Deps{Inner: f, AllSpecs: specsFn(f), Limits: Limits{CatalogTokens: &zero, Pinned: []string{}}}).Spec().Description
	if !strings.Contains(desc, "is not complete") {
		t.Fatalf("没列全时该说 not complete：\n%s", desc)
	}
	if !strings.Contains(desc, "never guess a name") {
		t.Fatal("没列全时该提示别猜名字")
	}
	// 数字要具体（几个里列了几个），不能只说「没列全」。
	if !strings.Contains(desc, "shows 0 of 2 tools") {
		t.Fatalf("没写具体数量：\n%s", desc)
	}
}

// TestDescriptionPinnedDefaultInEffect 不配 pinned 时 DefaultPinned 生效：
// 夹具里的工具不在缺省名单里，预算 0 时一条工具行都不出。
func TestDescriptionPinnedDefaultInEffect(t *testing.T) {
	f := runnerFixture()
	zero := 0
	desc := New(Deps{Inner: f, AllSpecs: specsFn(f), Limits: Limits{CatalogTokens: &zero}}).Spec().Description
	if strings.Contains(desc, "tools.echo(") || strings.Contains(desc, "tools.probe(") {
		t.Fatalf("夹具工具不在缺省 pinned 名单里，预算 0 时不该列出：\n%s", desc)
	}
	// 但命名空间行仍在，模型知道有这个域。
	if !strings.Contains(desc, "- (built-in)") {
		t.Fatalf("命名空间行该恒出：\n%s", desc)
	}
}
