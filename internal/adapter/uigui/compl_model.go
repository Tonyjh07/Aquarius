package uigui

// compl_model.go 补全浮层里 `/model` 的候选（D383）：按 provider 分组，Tab 填入的是
// `provider/model`，组标题走「不可填提示行」那一档（看得见、点不动、轮换跳过）。
//
// 数据面是 Options.ModelCands：本地候选同步给（配置里已启用的声明模型 + 降级链上的
// 名字），服务端多出来的异步到（拉一次 `/models`，到达后刷一次浮层）。**不每帧拉网络**：
// 帧循环里只读缓存，拉取在旁路 goroutine 里跑。

import (
	"context"
	"strings"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

const (
	// complModelGroupMax 单个 provider 组在浮层里的候选上限：一家两百个模型时，全部铺
	// 进来只会让 Tab 轮换变成一场耐心的考验。超出的折成一行提示，让用户继续敲字收窄。
	complModelGroupMax = 24
	// modelCandFetchGap 两次远端拉取之间的最小间隔：浮层反复开关不该每次都打一遍网络。
	modelCandFetchGap = 10 * time.Minute
)

// modelCandState 补全浮层的候选缓存（仅主窗事件循环 goroutine 读写；旁路 goroutine
// 只往 ch 里投结果）。
type modelCandState struct {
	src     port.ModelCandidateSource
	groups  []port.ModelGroup
	ch      chan []port.ModelGroup
	pending bool
	fetched time.Time
}

// items 按当前 token 过滤出一批浮层行：命中判据是 `provider/model` 全串前缀，或者
// 模型名本身的前缀——用户记得的名字通常是 `gpt-4o` 而不是 `my-gateway/gpt-4o`。
// 填入的永远是全串：裸名发出去会落到当前那家，不是用户挑的那家。
func (s *modelCandState) items(tok string) []complItem {
	p := strings.ToLower(tok)
	var out []complItem
	for _, g := range s.groups {
		if len(g.Models) == 0 {
			continue
		}
		full := g.Provider + "/"
		hits := make([]string, 0, len(g.Models))
		for _, m := range g.Models {
			if p == "" || strings.HasPrefix(strings.ToLower(full+m), p) ||
				strings.HasPrefix(strings.ToLower(m), p) {
				hits = append(hits, m)
			}
		}
		if len(hits) == 0 {
			continue
		}
		over := 0
		if len(hits) > complModelGroupMax {
			over = len(hits) - complModelGroupMax
			hits = hits[:complModelGroupMax]
		}
		// 组标题：tail 报这一组有几个模型（含被折叠掉的），点它不填任何东西。
		out = append(out, complItem{label: g.Provider,
			tail: i18n.Tf("ui.cmd.model_group", "n", len(hits)+over)})
		for _, m := range hits {
			out = append(out, complItem{label: full + m, insert: full + m})
		}
		if over > 0 {
			out = append(out, complItem{label: i18n.Tf("ui.cmd.model_more", "n", over)})
		}
	}
	return out
}

// modelComplItems 帧循环入口：先收旁路结果，再取本地清单（实现方节流），最后按 token
// 过滤；顺带在需要时踢一次远端拉取。
func (u *UI) modelComplItems(tok string) []complItem {
	s := &u.cands
	if s.src == nil {
		return nil
	}
	s.groups = s.src.Local()
	if s.drain() && u.w != nil {
		u.w.Invalidate()
	}
	s.kick(u)
	return s.items(tok)
}

// drain 收旁路 goroutine 的结果（非阻塞）。到达即替换整份缓存——远端返回的是合并后的
// 完整清单，不必自己再并一次。
func (s *modelCandState) drain() bool {
	if s.ch == nil {
		return false
	}
	select {
	case groups := <-s.ch:
		s.pending = false
		if groups != nil {
			s.groups = groups
		}
		return true
	default:
		return false
	}
}

// kick 需要时发起一次远端拉取。失败静默：候选是辅助手段，拉不到服务端清单时本地候选
// 照常可用，不该在界面上留一条失败提示。
func (s *modelCandState) kick(u *UI) {
	if s.src == nil || s.pending {
		return
	}
	if !s.fetched.IsZero() && time.Since(s.fetched) < modelCandFetchGap {
		return
	}
	if s.ch == nil {
		s.ch = make(chan []port.ModelGroup, 1)
	}
	s.pending = true
	s.fetched = time.Now()
	src, ch := s.src, s.ch
	go func() {
		// 拉取不绑会话生命周期：浮层关掉、窗口还没关的时候结果照样有用。
		groups, err := src.Fetch(context.Background())
		if err != nil {
			groups = nil
		}
		select {
		case ch <- groups:
		default: // 上一份还没被消费：丢掉这次的，别让 goroutine 堵在这里
		}
		if u.w != nil {
			u.w.Invalidate()
		}
	}()
}
