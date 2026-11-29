// Package extra 第二个插件仓库里唯一导出的东西：聚合入口 import 它，验证「多个 -plugin
// 都进了依赖视图」——没有 require/replace，这一行编译不过。
package extra

// Extra 一个只有名字的插件工厂（宿主的 Factory 面只有 Name）。
type Extra struct{}

// Name 插件名。
func (Extra) Name() string { return "extra" }
