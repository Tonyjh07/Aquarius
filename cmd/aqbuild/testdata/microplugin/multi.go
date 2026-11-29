//go:build tier1sample

// 聚合入口：一个二进制同时带两个插件仓库时，注入文件仍只有一份（overlay 只换一个文件）。
// 它必须自包含——各插件的 pluginext.go 都定义同一个 externalFactories，不能简单叠加；
// 真实写法是 import 每个插件的工厂包，这里用第二个仓库的 extra 包演示这一点。
package main

import "example.com/microplugin2/extra"

// demoFactory 第一个仓库的工厂（在聚合入口里内联定义，等价于 import 它的工厂包）。
type demoFactory struct{}

func (demoFactory) Name() string { return "demo" }

// externalFactories 两个仓库的工厂一起交给宿主。
func externalFactories() []Factory { return []Factory{demoFactory{}, extra.Extra{}} }
