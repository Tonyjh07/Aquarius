package boot

// D382 命名空间：解析规则、写回原子性、按 provider 路由。

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

// TestSplitModelRef 解析规则：斜杠前那段正好是已声明的 provider 才拆。
func TestSplitModelRef(t *testing.T) {
	t.Parallel()
	m := modelConfig{Providers: []providerConfig{
		{Name: "a", BaseURL: "http://a", Models: []modelEntry{{Name: "mA"}}},
		{Name: "b", BaseURL: "http://b", Models: []modelEntry{{Name: "mB"}}},
	}}
	if err := m.normalize(); err != nil {
		t.Fatalf("normalize: %v", err)
	}
	cases := []struct{ in, provider, model string }{
		{"mB", "", "mB"},    // 裸名：仍指当前那家
		{"b/mB", "b", "mB"}, // 点名的 provider 已声明
		{"a/some/undeclared", "a", "some/undeclared"},    // 只切第一个斜杠：模型名自己可以带斜杠
		{"meta-llama/Llama-3", "", "meta-llama/Llama-3"}, // 前缀不是 provider：整串按模型名
		{"b/", "", "b/"},        // 斜杠后为空：不是命名空间，别把模型名吃掉
		{"  b/mB  ", "b", "mB"}, // 两端空白照旧裁掉
	}
	for _, c := range cases {
		prov, model := m.splitModelRef(c.in)
		if prov != c.provider || model != c.model {
			t.Errorf("splitModelRef(%q) = (%q, %q), want (%q, %q)", c.in, prov, model, c.provider, c.model)
		}
	}
}

// TestNormalizeSplitsNamespacedName 手写 `provider/model` 在启动归一里拆成两份：
// 落盘形态只有一种，运行期与写回都不必各自再解析。
func TestNormalizeSplitsNamespacedName(t *testing.T) {
	t.Parallel()
	m := modelConfig{
		Providers: []providerConfig{
			{Name: "a", BaseURL: "http://a", Models: []modelEntry{{Name: "mA"}}},
			{Name: "b", BaseURL: "http://b", Models: []modelEntry{{Name: "mB"}}},
		},
		Name: "b/mB", // primary 缺省 = 首个（a），名字却点了 b
	}
	if err := m.normalize(); err != nil {
		t.Fatalf("normalize: %v", err)
	}
	if m.Primary != "b" || m.Name != "mB" {
		t.Fatalf("primary/name = %q/%q, want b/mB（拆开后）", m.Primary, m.Name)
	}
}

// TestPersistModelRefWritesBoth 一次写回两个键：主家与模型名同生共死。
func TestPersistModelRefWritesBoth(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "config.json")
	base := `{"model":{"providers":[{"name":"a","base_url":"http://a","models":[{"name":"mA"}]},` +
		`{"name":"b","base_url":"http://b","models":[{"name":"mB"}]}],"primary":"a","name":"mA"}}`
	if err := os.WriteFile(path, []byte(base), 0o644); err != nil {
		t.Fatal(err)
	}
	c := &cfgWriter{path: path}
	if err := c.persistModelRef("b", "mB2"); err != nil {
		t.Fatalf("persistModelRef: %v", err)
	}
	var back map[string]any
	data, _ := os.ReadFile(path)
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatalf("config 不是合法 JSON: %v", err)
	}
	model := back["model"].(map[string]any)
	if model["primary"] != "b" || model["name"] != "mB2" {
		t.Fatalf("primary/name = %v/%v, want b/mB2", model["primary"], model["name"])
	}
	// 裸名写回不动 primary。
	if err := c.persistModelRef("", "mB3"); err != nil {
		t.Fatalf("persistModelRef(裸名): %v", err)
	}
	data, _ = os.ReadFile(path)
	_ = json.Unmarshal(data, &back)
	model = back["model"].(map[string]any)
	if model["primary"] != "b" || model["name"] != "mB3" {
		t.Fatalf("裸名写回动了 primary: %v/%v", model["primary"], model["name"])
	}
}

// TestModelRouterByProvider 路由层：带前缀的请求交给那一家，裸名走当前链头；
// 前缀点名了一家但它没有可用链时明确报因，不把请求发到别家去。
func TestModelRouterByProvider(t *testing.T) {
	t.Parallel()
	a, b := &fakeLLM{}, &fakeLLM{}
	r := newProviderRouter(map[string]port.LLM{"a": a, "b": b}, "a")
	ctx := context.Background()

	if _, err := r.Generate(ctx, port.GenerateRequest{Model: "b/shared"}); err != nil {
		t.Fatalf("Generate(b/shared): %v", err)
	}
	if len(b.got) != 1 || b.got[0] != "shared" {
		t.Fatalf("b 收到 %v, want [shared]（前缀应在路由层剥掉）", b.got)
	}
	if len(a.got) != 0 {
		t.Fatalf("a 不该收到请求: %v", a.got)
	}

	// 裸名 → 当前链头（a），模型名原样。
	if _, err := r.Generate(ctx, port.GenerateRequest{Model: "mA"}); err != nil {
		t.Fatalf("Generate(mA): %v", err)
	}
	if len(a.got) != 1 || a.got[0] != "mA" {
		t.Fatalf("a 收到 %v, want [mA]", a.got)
	}

	// 热切链头之后，裸名跟着走新家。
	if err := r.setHead("b"); err != nil {
		t.Fatalf("setHead: %v", err)
	}
	if _, err := r.Generate(ctx, port.GenerateRequest{Model: "mB"}); err != nil {
		t.Fatalf("Generate(mB): %v", err)
	}
	if len(b.got) != 2 || b.got[1] != "mB" {
		t.Fatalf("b 收到 %v, want 第二个是 mB", b.got)
	}

	// 前缀不是已声明的 provider：整串按模型名发往当前链头（老配置里带斜杠的名字
	// 照常能用）。这条与「点名了一家却不可用」是两回事——后者只有 setHead 拦得住。
	if _, err := r.Generate(ctx, port.GenerateRequest{Model: "c/x"}); err != nil {
		t.Fatalf("Generate(c/x): %v", err)
	}
	if len(b.got) != 3 || b.got[2] != "c/x" {
		t.Fatalf("b 收到 %v, want 第三个是 c/x（未声明前缀按裸名）", b.got)
	}
	// 切到一家没有链的 provider：报因，不静默改发别家。
	if err := r.setHead("c"); err == nil {
		t.Fatal("未装配的 provider 应拒绝成为链头")
	}
	if got := r.headName(); got != "b" {
		t.Fatalf("失败的切换不该动链头: %q", got)
	}
}
