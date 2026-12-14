package boot

// role.go 进程角色：一个进程在服务器 / 界面 / 运行环境三种职责里挑哪几样。
//
// 只有全量构建（aquarius）装得下全部四态，所以只有它注册 -mode；其余三份产物在
// 构建期把角色写死，参数面里根本没有这个键。运行期参数决定「做什么」，构建期决定
// 「能起在哪台机器上」，两件事不合并。

import "fmt"

// Role 进程角色。零值 = 全量端（今天 Windows 的单进程形态）。
type Role string

const (
	// RoleFull 全量端：服务器 + 界面 + 运行环境全在本进程，今天的默认形态。
	RoleFull Role = ""
	// RoleServer 服务器：Agent 循环、会话树、权限判定，不开窗口。
	RoleServer Role = "server"
	// RoleUI 界面端：只呈现与输入，连远程服务器（本版尚未提供）。
	RoleUI Role = "ui"
	// RoleRuntime 运行端：只提供文件、终端、屏幕等运行环境（本版尚未提供）。
	RoleRuntime Role = "runtime"
)

// roleName 用户面角色名（-version、报错文案都用它）。
func (r Role) roleName() string {
	if r == RoleFull {
		return "full"
	}
	return string(r)
}

// artifact 该角色对应的产物名：文件名就是角色，运维不必猜。
func (r Role) artifact() string {
	if r == RoleFull {
		return "aquarius"
	}
	return "aquarius-" + string(r)
}

// parseMode 把 -mode 的取值落到角色。未知值不算「暂时没有的实现」，按参数错处理。
func parseMode(v string) (Role, bool) {
	switch v {
	case "", "full":
		return RoleFull, true
	case "server":
		return RoleServer, true
	case "ui":
		return RoleUI, true
	case "runtime":
		return RoleRuntime, true
	}
	return RoleFull, false
}

// buildHasGUI 本构建是否链进图形界面。固定角色里目前只有界面端带 GUI；后续把
// server / runtime 换成不带 GUI 的构建时，这一项由构建标签改写。
var buildHasGUI = true

// buildVariant 构建变体的一句话（-version 第二行）。
func buildVariant() string {
	if buildHasGUI {
		return "gui"
	}
	return "nogui"
}

// versionSuffix -version 第二行：角色与构建变体。
func (r Role) versionSuffix() string {
	return fmt.Sprintf("role: %s (build: %s)", r.roleName(), buildVariant())
}
