// Command aquarius-runtime 是固定角色的运行端产物：只提供文件、终端等运行环境，
// 角色在构建期写死，参数面里没有 -mode。
//
// 运行端用 -connect 主动连接服务器，申报本机环境并执行服务器转发的环境工具调用。
package main

import (
	"os"

	"github.com/Tonyjh07/Aquarius/internal/boot"
)

// version 构建版本号：发布构建用 `-ldflags "-X main.version=v1.8.0"` 注入。
var version = "dev"

func main() {
	os.Exit(boot.Run(boot.Opts{
		Version: version,
		Role:    boot.RoleRuntime,
		Args:    os.Args[1:],
		Stdin:   os.Stdin,
		Stdout:  os.Stdout,
		Stderr:  os.Stderr,
	}))
}
