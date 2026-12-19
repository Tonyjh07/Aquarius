// Command aquarius-runtime 是固定角色的运行端产物：只提供文件、终端、屏幕等
// 运行环境，角色在构建期写死，参数面里没有 -mode。
//
// 远程协议与运行端绑定在后续批次接入；本产物先立住「角色不靠参数选」这条边界。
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
		Role:    boot.RoleRuntime,
		Args:    os.Args[1:],
		Stdin:   os.Stdin,
		Stdout:  os.Stdout,
		Stderr:  os.Stderr,
	}))
}
