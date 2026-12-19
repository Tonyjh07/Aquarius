package plugin

// 运行期声明管理（设置窗「工具与 MCP」页的新增 / 编辑 / 删除 / 连通测试）。
//
// 宿主的声明表原先只在 New 与 Start 建一次：改一条 server 要改 config 再重启。这里把
// 「一条声明」的生命周期开成方法，装配根写盘、界面读表都走它。工具面不在这里刷新——
// 仍由 changed() → 装配根的 OnChange → pluginSurfaces.refresh() 的集合 diff 跟上，
// 所以新增的 server 一连上就能在对话里调到，删除的 server 的工具会被同一处摘掉。

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

// probeTimeout 连通测试拉一次工具面的上限（拨号本身另有 dialTimeout）。
const probeTimeout = 10 * time.Second

// ProbeResult 一次连通测试的回执：通了就能告诉用户对面有几件工具、有没有 prompt。
type ProbeResult struct {
	Tools   []string // tools/list 的工具名（服务端给序，不排序：那是它自己的清单）
	Prompts int      // prompts/list 条数（未声明 prompts 能力 = 0）
}

// Decl 读取一条已发现的声明（设置窗展开编辑时取原值）；没有这条返回 false。
func (h *Host) Decl(name string) (Decl, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	d, ok := h.decls[name]
	return d, ok
}

// AddDecl 新增一条声明并立即连接。声明先过与启动期同一套校验：写进 config 的坏条目会让
// 下次启动 fail-fast，拦在入口比让用户回头改文件好。名字重复直接报错（含 broken 条目
// 之外的现有声明；目录解析失败的条目允许被 config 同名条目接管，与发现的合并规则一致）。
func (h *Host) AddDecl(ctx context.Context, d Decl) error {
	if d.Source == "" {
		d.Source = SourceConfig
	}
	if err := d.validate(); err != nil {
		return err
	}
	on := true
	h.mu.Lock()
	if _, dup := h.decls[d.Name]; dup {
		h.mu.Unlock()
		return errors.New(i18n.Tf("plugin.host.err_exists", "name", d.Name))
	}
	h.decls[d.Name] = d
	h.states[d.Name] = State{Enabled: &on}
	h.mu.Unlock()
	perr := h.saveStates()
	h.activate(ctx, d)
	h.changed()
	if perr != nil {
		return fmt.Errorf("%s: %w", i18n.Tf("plugin.host.err_add_persist", "name", d.Name), perr)
	}
	return nil
}

// UpdateDecl 替换一条声明的启动描述并重连。
//
// 一律断开重连，不比对差量：env / capabilities / risk 都会改变子进程的实际形态，却都不在
// 信任指纹里（指纹只回答「跑的是哪个程序」）——按指纹判断要不要重连会留下「配置改了但
// 进程还是老的」这种最难查的状态。plugins 目录来源改描述时信任门会重新问一次，正是要的效果。
func (h *Host) UpdateDecl(ctx context.Context, d Decl) error {
	if err := d.validate(); err != nil {
		return err
	}
	h.mu.Lock()
	old, ok := h.decls[d.Name]
	if !ok {
		h.mu.Unlock()
		return errors.New(i18n.Tf("plugin.host.err_missing", "name", d.Name))
	}
	if d.Source == "" {
		d.Source = old.Source
	}
	enabled := h.states[d.Name].IsEnabled()
	h.decls[d.Name] = d
	h.mu.Unlock()

	if !enabled {
		h.changed() // 停用态只换描述，连接留到下次启用
		return nil
	}
	h.stop(d.Name)
	h.mu.Lock()
	if m := h.managed[d.Name]; m != nil {
		m.stopping = false // 这次断开是改配置，不是用户停用
		m.restarts = 0
		m.lastErr = ""
	}
	h.mu.Unlock()
	h.activate(ctx, d)
	h.changed()
	return nil
}

// RemoveDecl 移除一条声明并断开：状态一并从 config `plugins.<name>` 里消失（persist 按
// 整表重写，删掉的键自然不在了）。只处理声明表里的条目——plugins 目录里解析失败的条目
// 由文件决定，删文件才是删它。
func (h *Host) RemoveDecl(name string) error {
	h.mu.Lock()
	if _, ok := h.decls[name]; !ok {
		h.mu.Unlock()
		return errors.New(i18n.Tf("plugin.host.err_missing", "name", name))
	}
	delete(h.decls, name)
	delete(h.states, name)
	m := h.managed[name]
	delete(h.managed, name)
	h.mu.Unlock()

	if m != nil {
		m.stopping = true // 抑制崩溃重连（watch 醒来时 managed 里已经没有它了）
		if m.session != nil {
			_ = m.session.Close()
		}
	}
	perr := h.saveStates()
	h.changed()
	if perr != nil {
		return fmt.Errorf("%s: %w", i18n.Tf("plugin.host.err_remove_persist", "name", name), perr)
	}
	return nil
}

// Probe 拨号测一次连通：跑完即收，不登记声明也不写状态。参数是**草稿**——用户还没保存的
// 那条也能测，否则得先存一份坏的进去才知道它坏。
//
// 会真的起子进程（stdio）或发网络请求（http），调用方必须在旁路 goroutine 里跑。
func (h *Host) Probe(ctx context.Context, d Decl) (ProbeResult, error) {
	if err := d.validate(); err != nil {
		return ProbeResult{}, err
	}
	dctx, cancel := context.WithTimeout(ctx, dialTimeout)
	s, err := h.dial(dctx, d)
	cancel()
	if err != nil {
		return ProbeResult{}, err
	}
	defer func() { _ = s.Close() }() // 探针的会话不属于任何观察者，关掉不留孤儿子进程

	tctx, cancel := context.WithTimeout(ctx, probeTimeout)
	tools, err := s.Tools(tctx)
	cancel()
	if err != nil {
		return ProbeResult{}, err
	}
	out := ProbeResult{Tools: make([]string, 0, len(tools))}
	for _, t := range tools {
		out.Tools = append(out.Tools, t.Spec().Name)
	}
	pctx, cancel := context.WithTimeout(ctx, probeTimeout)
	prompts, perr := s.Prompts(pctx)
	cancel()
	if perr == nil { // prompt 清单是尽力而为：没声明 prompts 能力的 server 合法
		out.Prompts = len(prompts)
	}
	return out, nil
}

// activate 走一次「信任门 → 能力授权 → 连接」（Start / AddDecl / UpdateDecl 共用一条路，
// 免得三处各写一遍顺序）。返回 false = 没连上（状态已置为 revoked 或 failed 的原因）。
func (h *Host) activate(ctx context.Context, d Decl) bool {
	if !h.trustGate(ctx, d) {
		h.setStatus(d.Name, StatusRevoked, i18n.T("plugin.host.status_untrusted"))
		return false
	}
	if !h.grant(ctx, d) {
		h.setStatus(d.Name, StatusRevoked, i18n.T("plugin.host.status_ungranted"))
		return false
	}
	h.connect(ctx, d.Name)
	return true
}

// validate 声明自检：与配置启动期用的是同一套规则（名字、传输、风险档）。
func (d Decl) validate() error {
	return MCPServer{
		MCPConfig: d.MCPConfig, Capabilities: d.Capabilities, Risk: d.Risk,
	}.Validate(d.Name)
}
