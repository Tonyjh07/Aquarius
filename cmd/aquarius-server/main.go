// Command aquarius-server 是固定角色的服务器产物：不带图形界面、不开窗口，
// 角色在构建期写死，参数面里没有 -mode。
//
// 装配与主循环仍在 internal/boot；本包只注入版本号与角色。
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
		Role:    boot.RoleServer,
		Args:    os.Args[1:],
		Stdin:   os.Stdin,
		Stdout:  os.Stdout,
		Stderr:  os.Stderr,
	}))
}
