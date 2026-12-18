// Package stdlibsub 是喂给 Tier-3 解释器的标准库符号子集。
//
// 为什么不直接用 yaegi 的 stdlib.Symbols：那张表把 317 个标准库包的导出符号全用
// reflect.ValueOf 引用了一遍，链接器看不到「这个包没人调」，一个都删不掉——插件
// 永远走不到的 database/sql、debug/elf、net/http/httptest 都会进二进制。yaegi 作者
// 在 traefik/yaegi#1555 给的口径也是「自己写一份只含需要的包的 stdlib」，他量的数字
// 是 hello world 24M → 6M；本项目同口径实测 31.5 MiB → 8.0 MiB。
//
// 代价是允许面收窄：插件 import 清单外的标准库会在装载期拒载。这份清单就是
// yaeplug.SupportedImports 的内容（从符号表反推，不另维护第二份），所以迁移检查工具
// 与装载器的口径天然一致。
//
// 本目录下的 go1_22_*.go 是 traefik/yaegi v0.16.3 的 stdlib 包文件（Apache-2.0），
// 只改了 package 行，其余原样保留——它们由 yaegi extract 生成，手改会在下次同步时丢。
// 加一个包：从 yaegi 同版本 stdlib 目录拷对应的 go1_22_<名字>.go，把 package 行改成
// stdlibsub，然后同步 docs/design/dynamic-plugin-design.md 的清单（两边一起改，否则插件作者
// 看到的可用范围与实际装载能力对不上）。
package stdlibsub

import "reflect"

// Symbols 各标准库包的符号表，键形状是「导入路径/包名」（`fmt/fmt`、`net/url`），
// 与 yaegi interp 的查找方式一致。由本包各文件的 init 填充。
var Symbols = map[string]map[string]reflect.Value{}
