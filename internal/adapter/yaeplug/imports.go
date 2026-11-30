package yaeplug

// imports.go 装载器能解析的 import 路径清单。迁移检查工具（cmd/aqmigrate）拿它判断
// 一份源码直接放进 plugins 目录会不会因「符号表里没有这个库」而拒载；清单从符号表
// 反推，不另维护一份——否则两边迟早对不上。

import (
	"sort"
	"strings"
)

// SupportedImports 插件源码里可以 import 的全部路径，升序。
//
// 覆盖三类：stdlib（已剔除黑名单成员，但 import 路径本身仍在）、pluginapi、以及
// 预注册的第三方库（thirdparty.go）。`unsafe` 与 `syscall` 不在其中：yaegi 的受限
// stdlib 本就不提供它们。
func SupportedImports() []string {
	seen := make(map[string]struct{})
	for key := range symbols() {
		seen[importPathOf(key)] = struct{}{}
	}
	out := make([]string, 0, len(seen))
	for p := range seen {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// SupportedImport 单个路径是否可解释。逐条判定走这里而不是自己拼表：符号表的键形状
// 随库不同（`os`、`net/http/http`、`gopkg.in/yaml.v3/yaml`），拼一遍容易漏。
func SupportedImport(path string) bool {
	for key := range symbols() {
		if importPathOf(key) == path {
			return true
		}
	}
	return false
}

// importPathOf 符号表键 → 源码里该写的 import 路径。键的形状是「导入路径/包名」
// （`net/http/http`、`gopkg.in/yaml.v3/yaml`），去掉最后一段即可；没有斜杠的键
// （`os`、`fmt`）本身就是路径。
func importPathOf(key string) string {
	if i := strings.LastIndex(key, "/"); i >= 0 {
		return key[:i]
	}
	return key
}
