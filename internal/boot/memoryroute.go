package boot

// memoryroute.go 记忆注入的来源选择（D372）：用户在「关闭 / 内置文档记忆 / 某个记忆插件」
// 之间单选，同一时刻只有一个回答者。
//
// 为什么是一个值而不是「开关 + 覆盖」：两者同时成立时谁赢取决于读序，这种状态不该存在。
// 一个值回答「谁在回答」，读它的每一处都只问同一个问题。
//
// 启用与选中是两件事：插件启用只让它进选择器（它的后台工作照常跑），选中才独占模型面。
// 多个记忆插件可以同时启用，但非选中的那些其 `memory_*` 从工具面过滤掉——否则同名工具
// 又只能靠注册序决胜，用户启用了 B 却拿到 A 的工具，还查不出原因。

import (
	"context"
	"sort"
	"strings"
	"sync"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// memoryToolNames 内置记忆工具的名字。不在内置回答时它们从模型面撤下（名字腾给插件）。
var memoryToolNames = []string{"memory_list", "memory_read", "memory_search", "memory_write"}

// 记忆来源的词表。`plugin:` 前缀把内置值与插件名放进同一个值域，将来的 `mcp:<server>`
// 也能直接进来，不必再加一个键。
const (
	memorySourceOff     = "off"
	memorySourceBuiltin = "builtin"
	memorySourcePlugin  = "plugin:"
)

// memoryToolPrefix 插件记忆工具的名字前缀（D372 决策 3）：非选中的记忆插件按前缀过滤，
// 而不是把整台插件的工具面摘掉——记忆插件若还带别的工具，那些照常可用。
const memoryToolPrefix = "memory_"

// MemoryState 记忆来源的用户面状态（D372 决策 5/7）：给 `/context` 头部、`/memory` 无参
// 与设置窗用。Source 是用户选的，Active 是实际回答者——选中插件不可用时两者不同。
type MemoryState struct {
	Source   string   // off / builtin / plugin:<名>
	Active   string   // off / builtin / plugin:<名>（回退时固定为 builtin）
	Fallback bool     // 选中的插件不可用，当前回退内置
	Plugins  []string // 已启用的记忆插件名（选择器候选，有序）
}

// memoryRoute 记忆挂载点的路由器：内置实现 + 已启用的记忆插件注册表 + 一个选中值。
type memoryRoute struct {
	mu       sync.RWMutex
	builtin  port.MemorySource
	selected string // "" 视作 builtin（装配期还没解析时的零值）
	active   map[string]port.MemorySource
	log      port.Log
}

func newMemoryRoute(builtin port.MemorySource, log port.Log) *memoryRoute {
	return &memoryRoute{builtin: builtin, active: map[string]port.MemorySource{}, log: log}
}

var _ port.MemorySource = (*memoryRoute)(nil)

// SetSource 换选中的来源。取值不在这里校验：装配期解析过一次（词表外启动报错），
// 运行期只有设置窗与插件停用两条写路径，它们给的都是解析过的值。
func (m *memoryRoute) SetSource(v string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if strings.TrimSpace(v) == "" {
		v = memorySourceBuiltin
	}
	m.selected = v
}

// Selected 用户选中的来源（零值按 builtin 报，与「键缺失 = 内置」同义）。
func (m *memoryRoute) Selected() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.selected == "" {
		return memorySourceBuiltin
	}
	return m.selected
}

// Register 登记一个已启用的记忆插件。注册不等于选中：它只是进了选择器候选。
func (m *memoryRoute) Register(name string, src port.MemorySource) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active == nil {
		m.active = map[string]port.MemorySource{}
	}
	m.active[name] = src
}

// Unregister 摘掉一个已停用的记忆插件。选中值不在这里改——那是用户的动作，
// 由停用路径显式写回（D372 决策 5）。
func (m *memoryRoute) Unregister(name string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.active, name)
}

// Plugins 已启用的记忆插件名（有序，供选择器与用户面列候选）。
func (m *memoryRoute) Plugins() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]string, 0, len(m.active))
	for name := range m.active {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// State 当前来源的用户面状态。回退判定在读取时算：插件可能稍后才起来。
func (m *memoryRoute) State() MemoryState {
	m.mu.RLock()
	defer m.mu.RUnlock()
	src := m.selected
	if src == "" {
		src = memorySourceBuiltin
	}
	st := MemoryState{Source: src, Active: src, Plugins: m.sortedPluginsLocked()}
	if name, ok := pluginNameOf(src); ok {
		if _, live := m.active[name]; !live {
			st.Active, st.Fallback = memorySourceBuiltin, true
		}
	}
	return st
}

func (m *memoryRoute) sortedPluginsLocked() []string {
	out := make([]string, 0, len(m.active))
	for name := range m.active {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// BuiltinAnswering 当前注入是否由内置文档记忆回答（含选中插件不可用时的回退）。
// MCP resources 投影与内置四工具的可见性看这一个判断。
func (m *memoryRoute) BuiltinAnswering() bool { return m.State().Active == memorySourceBuiltin }

// EditorHidden `/memory` 编辑器是否该隐藏：只在选中插件时隐藏。关闭模型面不等于关掉
// 用户的整理入口——连入口一起关掉，用户就改不了已有的 memories.md 了。
func (m *memoryRoute) EditorHidden() bool {
	_, ok := pluginNameOf(m.Selected())
	return ok
}

// PluginToolVisible 这台插件的这条工具此刻是否可见（D372 决策 3）：非选中插件的 `memory_*`
// 过滤掉，其余照常。在每轮取清单时调用，所以切换选中即时生效。
func (m *memoryRoute) PluginToolVisible(plugin, tool string) bool {
	if !strings.HasPrefix(tool, memoryToolPrefix) {
		return true
	}
	return m.Selected() == memorySourcePlugin+plugin
}

// Recall 问当前回答者要本轮的记忆。关闭时返回空块——宿主按「空文本 = 不注入」处理，
// 所以 /context 里不会出现伪装的空段。
func (m *memoryRoute) Recall(ctx context.Context, id conversation.ID, q port.MemoryQuery) (port.MemoryBlock, error) {
	m.mu.RLock()
	src, builtin, active := m.selected, m.builtin, m.active
	m.mu.RUnlock()
	if src == "" {
		src = memorySourceBuiltin
	}
	if src == memorySourceOff {
		return port.MemoryBlock{}, nil
	}
	if name, ok := pluginNameOf(src); ok {
		if plugin, live := active[name]; live {
			blk, err := plugin.Recall(ctx, id, q)
			if err != nil {
				if m.log != nil {
					m.log(port.LogWarn, "plugin", "log.plugin.t1_memory_failed",
						"log.act.skip", "name", name, "err", err)
				}
				return port.MemoryBlock{}, err
			}
			// 细目由路由统一标：插件不该关心 /context 里怎么显示，它只回答「注入什么」。
			blk.Detail = memorySourcePlugin + name
			return blk, nil
		}
		// 选中插件不可用：回退内置，且必须明示——静默回退，用户只会发现「记忆不对」。
		blk, err := recallBuiltin(ctx, builtin, id, q)
		if err != nil {
			return port.MemoryBlock{}, err
		}
		blk.Detail = "fallback:" + memorySourceBuiltin
		return blk, nil
	}
	return recallBuiltin(ctx, builtin, id, q)
}

// recallBuiltin 内置回答者的取块（含 nil = 没有记忆面）。读取失败按空块处理，与从前一致：
// 记忆坏了不该挡住对话。
func recallBuiltin(ctx context.Context, builtin port.MemorySource, id conversation.ID, q port.MemoryQuery) (port.MemoryBlock, error) {
	if builtin == nil {
		return port.MemoryBlock{}, nil
	}
	return builtin.Recall(ctx, id, q)
}

// pluginNameOf 解析 `plugin:<名>` 形态的来源值。
func pluginNameOf(src string) (string, bool) {
	if !strings.HasPrefix(src, memorySourcePlugin) {
		return "", false
	}
	name := strings.TrimSpace(strings.TrimPrefix(src, memorySourcePlugin))
	if name == "" {
		return "", false
	}
	return name, true
}
