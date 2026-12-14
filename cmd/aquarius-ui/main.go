// Command aquarius-ui 是固定角色的界面端产物：带图形界面，只做呈现与输入，
// 必须用 -connect 连远程服务器。角色在构建期写死，参数面里没有 -mode。
package main

import (
	"os"

	"github.com/Tonyjh07/Aquarius/internal/boot"
)

// version 构建版本号：发布构建用 `-ldflags "-X main.version=v1.7.0"` 注入。
var version = "dev"

func main() {
	os.Exit(boot.Run(boot.Opts{
		Version: version,
		Role:    boot.RoleUI,
		Args:    os.Args[1:],
		Stdin:   os.Stdin,
		Stdout:  os.Stdout,
		Stderr:  os.Stderr,
	}))
}
