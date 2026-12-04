//go:build windows

package jobproc

import "syscall"

// kernel32 的代码页只读两个入口：当前控制台的输出代码页，以及系统 OEM 代码页。
// 用 LazyDLL 而不是 x/sys/windows：这两个调用没有结构体参数，syscall 的形态就够，
// 不必为两行引入整个包面（本包已用 syscall 做 OpenProcess）。
var (
	modkernel32         = syscall.NewLazyDLL("kernel32.dll")
	procGetConsoleOutCP = modkernel32.NewProc("GetConsoleOutputCP")
	procGetOEMCP        = modkernel32.NewProc("GetOEMCP")
)

// consoleCodePage 子进程输出该按哪张代码页解释（D41 后续）。
//
// 先问控制台：`chcp 65001` 这类切换改的正是它，子进程写管道时用的也是它。本进程
// 可能根本没有控制台（D114 双击启动后 FreeConsole），此时它返回 0——那就问 OEM
// 代码页，也就是「这台机器上没有控制台时，cmd 默认按哪张表写字节」。两者都取不到
// 才返回 0，由 encodingForCodePage 按 GBK 兜底。
//
// 每次调用都现取、不缓存：用户可能在命令里自己 `chcp`，缓存下来就会把切换之后
// 的输出按旧表解。两次系统调用的代价在一次 IO 之后可以忽略。
func consoleCodePage() uint32 {
	if p, _, _ := procGetConsoleOutCP.Call(); p != 0 {
		return uint32(p)
	}
	if p, _, _ := procGetOEMCP.Call(); p != 0 {
		return uint32(p)
	}
	return 0
}
