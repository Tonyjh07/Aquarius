package boot

// modelowners_test.go 模型 → provider 的离线映射（USAGEUI/P4-7）：分项按商家归堆的依据。

import (
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/app"
)

// TestModelOwnersOf 逐 provider 的 models 摊平成一张表；同名模型先到先得（配置给不出
// 「这一笔来自哪家」的更多信息，不猜）；没声明的名字查不到。
func TestModelOwnersOf(t *testing.T) {
	cfg := modelConfig{Providers: []providerConfig{
		{Name: "deepseek", Models: []modelEntry{{Name: "deepseek-chat"}, {Name: "deepseek-reasoner"}}},
		{Name: "anthropic", Models: []modelEntry{{Name: "claude-sonnet"}, {Name: "deepseek-chat"}}},
		{Name: "", Models: []modelEntry{{Name: ""}, {Name: "orphan"}}},
	}}
	var owners app.ModelOwners = modelOwnersOf(cfg)

	cases := map[string]string{
		"deepseek-chat":     "deepseek", // 同名时按声明顺序取第一家
		"deepseek-reasoner": "deepseek",
		"claude-sonnet":     "anthropic",
	}
	for model, want := range cases {
		got, ok := owners.Owner(model)
		if !ok || got != want {
			t.Fatalf("Owner(%q) = %q/%v, want %q", model, got, ok, want)
		}
	}
	// 空 provider 名下声明的模型归属是空串——那是「配置里没写名字」，不是「未归属」。
	if got, ok := owners.Owner("orphan"); !ok || got != "" {
		t.Fatalf("Owner(orphan) = %q/%v, want \"\"/true", got, ok)
	}
	// 没声明的模型（插件模型、旧数据里的空名）查不到，展示侧据此归「未归属」。
	for _, model := range []string{"", "mystery", "gpt-9"} {
		if name, ok := owners.Owner(model); ok {
			t.Fatalf("Owner(%q) 不该命中，得到 %q", model, name)
		}
	}
	// 一条配置都没有时是空表而不是 nil 接口（nil 会让 app 侧的分支走到另一条路）。
	if _, ok := modelOwnersOf(modelConfig{}).Owner("x"); ok {
		t.Fatal("空配置不该认出任何模型")
	}
}
