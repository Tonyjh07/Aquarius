package boot

// 模型候选清单（D383）：本地分组、远端合并去重、失败时仍然有本地可选项。

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

// candConfig 测试配置：两家 provider（alpha 有一个禁用模型）、降级链里有一家 bravo
// 的模型名（bravo 自己没声明它）。
const candConfig = `{
  "model": {
    "providers": [
      {"name":"alpha","base_url":"https://a.example/v1","models":[
        {"name":"a-1"},{"name":"a-2"},{"name":"a-off","enabled":false}]},
      {"name":"bravo","base_url":"https://b.example/v1","models":[{"name":"b-1"}]}
    ],
    "primary": "alpha",
    "name": "a-1",
    "fallback": [{"provider":"bravo","model":"b-legacy"},{"provider":"alpha"}]
  }
}`

// writeCandConfig 落一份测试配置并返回路径。
func writeCandConfig(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestLocalModelGroups 本地候选：按 provider 声明序分组、只收启用中的模型、降级链上
// 出现过的名字追加到组尾（不在声明里也能选——它确实能被路由到）。
func TestLocalModelGroups(t *testing.T) {
	cfg, err := loadConfig(writeCandConfig(t, candConfig))
	if err != nil {
		t.Fatal(err)
	}
	groups := localModelGroups(cfg)
	if len(groups) != 2 || groups[0].Provider != "alpha" || groups[1].Provider != "bravo" {
		t.Fatalf("分组 = %+v, want alpha 后 bravo", groups)
	}
	if got := groups[0].Models; len(got) != 2 || got[0] != "a-1" || got[1] != "a-2" {
		t.Fatalf("alpha 组 = %v, want 启用项 a-1/a-2（禁用的 a-off 不进候选）", got)
	}
	// bravo 组：声明的 b-1 在前，降级链上的 b-legacy 补在后面。
	if got := groups[1].Models; len(got) != 2 || got[0] != "b-1" || got[1] != "b-legacy" {
		t.Fatalf("bravo 组 = %v, want b-1 + 降级链的 b-legacy", got)
	}
}

// TestMergeGroups 远端并入：组序沿用本地、新 provider 追加在后、按 (provider, model) 去重。
func TestMergeGroups(t *testing.T) {
	local := []port.ModelGroup{
		{Provider: "alpha", Models: []string{"a-1"}},
		{Provider: "bravo", Models: []string{"b-1"}},
	}
	remote := []port.ModelGroup{
		{Provider: "bravo", Models: []string{"b-1", "b-2"}},
		{Provider: "charlie", Models: []string{"c-1"}},
	}
	got := mergeGroups(local, remote)
	if len(got) != 3 {
		t.Fatalf("组数 = %d, want 3: %+v", len(got), got)
	}
	if got[0].Provider != "alpha" || got[1].Provider != "bravo" || got[2].Provider != "charlie" {
		t.Fatalf("组序 = %v, want 本地序在前、新家缀后", got)
	}
	if len(got[1].Models) != 2 || got[1].Models[1] != "b-2" {
		t.Fatalf("bravo 组 = %v, want 同名去重后补上 b-2", got[1].Models)
	}
	if len(local[1].Models) != 1 {
		t.Fatalf("合并改到了入参（本地切片被追加）: %v", local[1].Models)
	}
}

// TestModelCandidatesLocalFromDisk 缓存按配置读盘建清单：配置换掉后（超过缓存时长）
// 下一次 Local 就能看到新名字。
func TestModelCandidatesLocalFromDisk(t *testing.T) {
	path := writeCandConfig(t, candConfig)
	c := &modelCandidates{cfgPath: path}
	if groups := c.Local(); len(groups) != 2 {
		t.Fatalf("首次 Local = %+v, want 两组", groups)
	}
	// 清掉缓存时刻模拟过期（真实路径只差一个 TTL 等待）。
	c.mu.Lock()
	c.at = c.at.Add(-2 * modelCandTTL)
	c.mu.Unlock()
	if err := os.WriteFile(path, []byte(`{"model":{"providers":[
		{"name":"alpha","base_url":"https://a.example/v1","models":[{"name":"a-9"}]}],
		"primary":"alpha","name":"a-9"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	groups := c.Local()
	if len(groups) != 1 || len(groups[0].Models) != 1 || groups[0].Models[0] != "a-9" {
		t.Fatalf("过期后 Local = %+v, want 只剩 a-9", groups)
	}
}

// TestModelCandidatesFetchMerges 远端结果并进缓存：Fetch 之后 Local 也看得到服务端多出来
// 的模型（补全浮层与设置窗共用同一份）。
func TestModelCandidatesFetchMerges(t *testing.T) {
	path := writeCandConfig(t, candConfig)
	w := &wiring{providerClients: map[string]port.LLM{"alpha": fakeModelsLLM{
		infos: []port.ModelInfo{{Name: "a-1", Provider: "alpha"}, {Name: "a-new", Provider: "alpha"}},
	}}}
	c := &modelCandidates{w: w, cfgPath: path}
	groups, err := c.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var alpha []string
	for _, g := range groups {
		if g.Provider == "alpha" {
			alpha = g.Models
		}
	}
	if len(alpha) != 3 || alpha[0] != "a-1" || alpha[1] != "a-2" || alpha[2] != "a-new" {
		t.Fatalf("合并后 alpha = %v, want a-1/a-2/a-new", alpha)
	}
	for _, g := range c.Local() {
		if g.Provider == "alpha" && len(g.Models) != 3 {
			t.Fatalf("Local 没带上远端结果: %v", g.Models)
		}
	}
}

// TestModelCandidatesFetchAllFail 全失败才报错（单家失败也只丢那一家）。
func TestModelCandidatesFetchAllFail(t *testing.T) {
	path := writeCandConfig(t, candConfig)
	w := &wiring{providerClients: map[string]port.LLM{
		"alpha": fakeModelsLLM{err: errors.New("boom")},
	}}
	c := &modelCandidates{w: w, cfgPath: path}
	if _, err := c.Fetch(context.Background()); err == nil {
		t.Fatal("全部 provider 都失败时应返回错误")
	}
	// 本地候选不受影响：断网时用户照样能选到配置里的模型。
	if groups := c.Local(); len(groups) != 2 {
		t.Fatalf("拉取失败后的本地候选 = %+v, want 两组", groups)
	}
}

// fakeModelsLLM 只实现 Models 的假客户端（Fetch 路径只用到它）。
type fakeModelsLLM struct {
	infos []port.ModelInfo
	err   error
}

func (f fakeModelsLLM) Generate(context.Context, port.GenerateRequest) (port.Stream, error) {
	return nil, errors.New("not used")
}

func (f fakeModelsLLM) Models(context.Context) ([]port.ModelInfo, error) {
	return f.infos, f.err
}
