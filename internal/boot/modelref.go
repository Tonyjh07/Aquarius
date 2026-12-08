package boot

// 模型引用的命名空间（D382）：`provider/model`。切换模型时一次把 provider 与模型名
// 一起定下来，不必再去「模型服务」页改「设为主」——那正是这次要消掉的两次点击。
//
// 解析规则只有一条：**斜杠前那段正好是一条已声明的 provider** 才算命名空间。老配置里
// 模型名本身可能带斜杠（`meta-llama/Llama-3`），把斜杠一律当分隔符会把这类名字切坏。
// 代价是「provider 名恰好是某个模型名的前缀」时按 provider 解释——这条有唯一解，用户
// 改个名字就能绕开，比猜错要切开的模型名便宜。

import (
	"os"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

// splitRef 在已知 provider 名集合上解析模型引用（未命中前缀 = 裸名）。
//
// 裸名返回的 model 是**整串**，不做任何裁剪：模型名里的空白和斜杠都是名字的一部分。
func splitRef(raw string, known map[string]bool) (provider, model string) {
	raw = strings.TrimSpace(raw)
	if i := strings.IndexByte(raw, '/'); i > 0 {
		head := strings.TrimSpace(raw[:i])
		rest := strings.TrimSpace(raw[i+1:])
		if rest != "" && known[head] {
			return head, rest
		}
	}
	return "", raw
}

// providerSet 已声明的 provider 名集合（解析前缀用；量级是几，每次现建即可）。
func (m *modelConfig) providerSet() map[string]bool {
	out := make(map[string]bool, len(m.Providers))
	for i := range m.Providers {
		out[m.Providers[i].Name] = true
	}
	return out
}

// splitModelRef 配置侧的解析入口（写回、探测、启动归一都走这里）。
func (m *modelConfig) splitModelRef(raw string) (provider, model string) {
	return splitRef(raw, m.providerSet())
}

// ref 把「provider + 模型名」合成引用（provider 空 = 裸名）。
func ref(provider, model string) port.ModelRef {
	return port.ModelRef{Provider: provider, Model: model}
}

// primaryName 当前主 provider 名；一条 provider 都没有时为空（空态，D278 决策 3）。
func (m *modelConfig) primaryName() string {
	if p := m.primaryProvider(); p != nil {
		return p.Name
	}
	return ""
}

// applyModelOverrides 应用 -model / -base-url 与环境变量覆盖（flags > 环境变量 > config，
// D110 修订②：前者覆盖 model.name，后者覆盖主 provider 的 base_url——调试逃生口），
// 返回覆盖之后的主 provider 指针。
//
// 覆盖后的模型名可能带命名空间（D382：`-model anthropic/claude`）：与启动归一同一套
// 规则拆开——落盘形态只有一种（primary + 裸名）。拆出来的 provider 顺带成为新的 primary，
// 否则请求还是会发到旧家，正是这次要去掉的那种「填了名字却没换端点」。
func (w *wiring) applyModelOverrides(cfg *fileConfig, modelName, baseURL string) *providerConfig {
	primary := cfg.Model.primaryProvider()
	if v := os.Getenv("AQUARIUS_MODEL"); v != "" {
		cfg.Model.Name = v
	}
	if modelName != "" {
		cfg.Model.Name = modelName
	}
	if prov, model := cfg.Model.splitModelRef(cfg.Model.Name); prov != "" {
		cfg.Model.Primary, cfg.Model.Name = prov, model
		primary = cfg.Model.byName(prov)
	}
	// 空态（D278 决策 3）：没有 primary 就没有可覆盖的 base_url——这是调试逃生口，
	// 不是「新建一家 provider」的入口（那要走设置窗或向导）。
	if v := os.Getenv("AQUARIUS_BASE_URL"); v != "" && primary != nil {
		primary.BaseURL = v
	}
	if baseURL != "" && primary != nil {
		primary.BaseURL = baseURL
	}
	// 运行态模型位置初值（D382）：此后只有 `/model provider/model` 会改它。
	w.runModel.Store(&modelRun{Provider: cfg.Model.primaryName(), Model: cfg.Model.Name})
	return primary
}
