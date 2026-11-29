// Command aquarius 是 Aquarius 的单二进制入口：只做 version 注入与 opts 组装，
// flag 解析、装配与主循环全在 internal/boot（职责与边界见 development.md「装配根包」）。
package main

import (
	"os"

	"github.com/Tonyjh07/Aquarius/internal/boot"
)

// version 构建版本号：发布构建用 `-ldflags "-X main.version=v1.0.0"` 注入，开发构建
// 保持 dev。只进 `-version` 输出与欢迎信息，不参与任何行为分支。
var version = "dev"

func main() {
	os.Exit(boot.Run(boot.Opts{
		Version:   version,
		Args:      os.Args[1:],
		Factories: externalFactories(),
		Stdin:     os.Stdin,
		Stdout:    os.Stdout,
		Stderr:    os.Stderr,
	}))
}
