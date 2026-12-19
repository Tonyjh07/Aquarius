package boot

// 模型候选清单（D383）：设置窗的「选」与 `/model` 的参数补全共用这一份分组清单。
//
// 两个来源合并：配置里已启用的声明模型 + 降级链上出现过的名字（断网也有得选），
// 再异步拉各家 `/models` 补服务端多出来的。拉取失败只丢远端那一半——本地候选照常
// 可用，也不往状态行写东西：候选是辅助手段，用户没要求「刷新」时不该冒出失败提示。

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

const (
	// modelCandTTL 本地候选的缓存时长。候选来自配置读盘（写回只改文件、不改内存里的
	// 启动快照），补全浮层每帧都要问一次——每秒重建一次足够跟上设置窗的改动，也不必
	// 每帧解析一遍 JSON。
	modelCandTTL = time.Second
	// modelCandFetchTimeout 单次远端拉取的超时。`/models` 是轻请求，慢到这个程度
	// 基本就是端点不通；候选是加分项，不值得让用户等位更久。
	modelCandFetchTimeout = 8 * time.Second
)

// modelCandidates 实现 port.ModelCandidateSource（端口在 UI 侧，实现落在装配根——
// 只有这里同时握有配置路径与各家客户端）。
type modelCandidates struct {
	w       *wiring
	cfgPath string

	mu     sync.Mutex
	local  []port.ModelGroup // 最近一次从配置建出来的本地清单
	remote []port.ModelGroup // 最近一次拉到的服务端清单（Local 重建时一起并进去）
	merged []port.ModelGroup // 本地 ∪ 已拉到的服务端清单（对外返回的就是它）
	at     time.Time         // local 的构建时刻
}

var _ port.ModelCandidateSource = (*modelCandidates)(nil)

// Local 本地候选（同步、离线可用）。配置读不出来时返回上一次的结果：候选少几个名字，
// 好过让补全浮层在配置半写坏的瞬间整个消失。
func (c *modelCandidates) Local() []port.ModelGroup {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.refreshLocked()
	return copyGroups(c.merged)
}

// refreshLocked 缓存过期就从配置重建本地清单，再与已拉到的远端清单合并。
func (c *modelCandidates) refreshLocked() {
	if !c.at.IsZero() && time.Since(c.at) < modelCandTTL {
		return
	}
	c.at = time.Now()
	cfg, err := loadConfig(c.cfgPath)
	if err != nil {
		return // 保留上一次的结果（首次失败 = 空清单，界面自会空态）
	}
	c.local = localModelGroups(cfg)
	c.merged = mergeGroups(c.local, c.remote)
}

// Fetch 拉各家服务端清单并与本地合并。
func (c *modelCandidates) Fetch(ctx context.Context) ([]port.ModelGroup, error) {
	remote, err := c.w.fetchProviderModels(ctx)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.refreshLocked()
	c.remote = remote
	c.merged = mergeGroups(c.local, remote)
	return copyGroups(c.merged), nil
}

// localModelGroups 配置里的本地候选：按 provider 声明序分组，组内是启用中的模型；
// 降级链上出现过、但不在该 provider 声明里的名字追加到组尾（它们能被路由到，就能被选）。
func localModelGroups(cfg *fileConfig) []port.ModelGroup {
	var groups []port.ModelGroup
	index := map[string]int{}
	add := func(provider, model string) {
		if provider == "" || model == "" {
			return
		}
		i, ok := index[provider]
		if !ok {
			index[provider] = len(groups)
			groups = append(groups, port.ModelGroup{Provider: provider})
			i = len(groups) - 1
		}
		for _, m := range groups[i].Models {
			if m == model {
				return
			}
		}
		groups[i].Models = append(groups[i].Models, model)
	}
	for i := range cfg.Model.Providers {
		p := &cfg.Model.Providers[i]
		for _, m := range p.enabledModels() {
			add(p.Name, m)
		}
	}
	// 降级链上的名字（D173 起就是 provider + 可选模型）：Model 空 = 那家的缺省模型。
	for _, fb := range cfg.Model.Fallback {
		p := cfg.Model.byName(fb.Provider)
		if p == nil {
			continue
		}
		model := fb.Model
		if model == "" && len(p.Models) > 0 {
			model = p.models0()
		}
		add(fb.Provider, model)
	}
	return groups
}

// mergeGroups 本地在前、远端补在后面，按 (provider, model) 去重。组序沿用先出现的那一份：
// 本地组序 = 配置声明序，用户改过的顺序不该被服务端的返回顺序顶掉。
func mergeGroups(local, remote []port.ModelGroup) []port.ModelGroup {
	out := copyGroups(local)
	index := map[string]int{}
	for i, g := range out {
		index[g.Provider] = i
	}
	for _, g := range remote {
		if g.Provider == "" {
			continue
		}
		i, ok := index[g.Provider]
		if !ok {
			index[g.Provider] = len(out)
			out = append(out, port.ModelGroup{Provider: g.Provider})
			i = len(out) - 1
		}
		for _, m := range g.Models {
			dup := false
			for _, have := range out[i].Models {
				if have == m {
					dup = true
					break
				}
			}
			if !dup {
				out[i].Models = append(out[i].Models, m)
			}
		}
	}
	return out
}

// copyGroups 深拷贝一份再交出去：调用方拿到的切片不该被下一次刷新改到。
func copyGroups(in []port.ModelGroup) []port.ModelGroup {
	if len(in) == 0 {
		return nil
	}
	out := make([]port.ModelGroup, len(in))
	for i, g := range in {
		out[i] = port.ModelGroup{Provider: g.Provider, Models: append([]string(nil), g.Models...)}
	}
	return out
}

// fetchProviderModels 并行拉各 provider 的 `/models`，按 provider 归组。
//
// 只问已建起客户端的那些家：设置窗里新加、尚未重启的 provider 还发不出请求，问它只会
// 得到一条必然失败的连接（provider 变更重启生效，与「获取模型」同规则）。
func (w *wiring) fetchProviderModels(ctx context.Context) ([]port.ModelGroup, error) {
	if len(w.providerClients) == 0 {
		return nil, errors.New(i18n.T("model.unwired"))
	}
	ctx, cancel := context.WithTimeout(ctx, modelCandFetchTimeout)
	defer cancel()
	names := make([]string, 0, len(w.providerClients))
	for name := range w.providerClients {
		names = append(names, name)
	}
	slices.Sort(names) // 并发结果按名单定序，别让组序随调度抖

	var (
		mu       sync.Mutex
		groups   []port.ModelGroup
		firstErr error
		okCount  int
		wg       sync.WaitGroup
	)
	for _, name := range names {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			infos, err := w.providerClients[name].Models(ctx)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				return
			}
			okCount++
			g := port.ModelGroup{Provider: name}
			for _, info := range infos {
				// 插件模型不挂在任何 provider 上（Provider 空）：它们不是「这一家的」，
				// 分组里放不进去，也让 `/model` 的 `provider/model` 候选无从填写。
				if info.Provider != name || info.Name == "" {
					continue
				}
				g.Models = append(g.Models, info.Name)
			}
			if len(g.Models) > 0 {
				groups = append(groups, g)
			}
		}(name)
	}
	wg.Wait()
	if okCount == 0 {
		return nil, firstErr
	}
	return groups, nil
}
