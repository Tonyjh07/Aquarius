package app

// memory_state.go 记忆来源在会话层的投影（D372）：`/memory` 无参与 `/context` 头部各读
// 一次，说明「谁在回答、还有哪些可选」。会话只读，切换是装配根与设置窗的事。

import (
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

// MemoryState 记忆来源的用户面状态。Source 是用户选的，Active 是实际回答者——选中插件
// 不可用时会回退内置，两者因此可能不同。
type MemoryState struct {
	Source   string // off / builtin / plugin:<名>
	Active   string // off / builtin / plugin:<名>
	Fallback bool   // 选中的插件不可用，当前回退内置
	Plugins  []string
}

// MemoryStateFunc 读当前状态的函数（装配根实现，运行期值随时会被设置窗改）。
type MemoryStateFunc func() MemoryState

// memorySourceLabel 来源值翻成人话：内置与关闭走文案表，插件直接报名字。
func memorySourceLabel(src string) string {
	switch src {
	case "off":
		return i18n.T("session.memory.src_off")
	case "builtin", "":
		return i18n.T("session.memory.src_builtin")
	}
	return strings.TrimPrefix(src, "plugin:")
}

// memoryStateLine `/context` 头部那一行（D372 决策 7）：关掉也要看得见，否则用户只发现
// 「记忆不进上下文了」，查不到是哪一层关的。
func (s *Session) memoryStateLine() string {
	if s.memState == nil {
		return ""
	}
	st := s.memState()
	line := i18n.Tf("session.ctx.memory", "source", memorySourceLabel(st.Source))
	if st.Fallback {
		line += i18n.Tf("session.ctx.memory_fallback", "source", memorySourceLabel(st.Source))
	}
	return line
}

// memoryReport `/memory` 无参的回执：当前来源 + 可选项 + 打开文件的两条入口。
// 无参不再直接打开全局文件——那件事挪到 `/memory global`，否则状态无从查看。
func (s *Session) memoryReport() string {
	if s.memState == nil {
		return i18n.T("session.memory.no_state")
	}
	st := s.memState()
	var b strings.Builder
	b.WriteString(i18n.Tf("session.memory.state", "source", memorySourceLabel(st.Source)))
	if st.Fallback {
		b.WriteString(i18n.Tf("session.memory.state_fallback", "source", memorySourceLabel(st.Source)))
	}
	opts := []string{i18n.T("session.memory.src_off"), i18n.T("session.memory.src_builtin")}
	opts = append(opts, st.Plugins...)
	b.WriteString("\n")
	b.WriteString(i18n.Tf("session.memory.options", "list", strings.Join(opts, " / ")))
	if st.Active != "plugin:" {
		b.WriteString("\n")
		b.WriteString(i18n.T("session.memory.open_hint"))
	}
	return b.String()
}

// memoryPluginHint 设置窗里「所选插件不可用」那行说明的数据面留给适配器自己拼文案；
// 这里只导出状态里的两个事实（Source / Active），不替界面决定措辞。
