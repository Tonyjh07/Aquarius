package port

// DiagramLint 图源码体检（MERMAID-2）：喂一段 mermaid 围栏源码，能解析就不出声。
//
// 为什么是端口而不是直接 import：解析器在 `internal/adapter/diagram`，而调用点在 app 的
// 轮末。让 app 去认识 mermaid，等于把渲染库拖进会话层，也让「这份构建要不要检查图」
// 变成编译期固定的事；装配根注入 null 实现即可整体关掉。
//
// 实现只做解析与布局，不出像素——图上能出的错（括号不闭合、节点未声明、关键字拼错）都在
// 解析阶段暴露，光栅化那一步没有必要。
type DiagramLint interface {
	// Lint 解析一段围栏**内部**的源码（不含 ```mermaid 这两行）。
	// 返回的 error 会被原样交给模型，所以要写成它读得懂的一句：位置 + 原因。
	Lint(src string) error
}
