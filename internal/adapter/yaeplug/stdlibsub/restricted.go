package stdlibsub

// restricted.go 与 yaegi stdlib 同名文件的作用一致：把会终结宿主进程的标准库函数换成
// 等价的「不越界」版本。只保留子集里真正被引用的三项——log 那一组在没有 log 包时不
// 需要，拷过来只会白白把 log 拖进二进制。
//
// 这段是 hand-written（不是 yaegi extract 的产物），改动请对照上游 restricted.go。

import (
	"errors"
	"os"
	"strconv"
)

var errRestricted = errors.New("restricted")

// osExit invokes panic instead of exit.
func osExit(code int) { panic("os.Exit(" + strconv.Itoa(code) + ")") }

// osFindProcess returns os.FindProcess, except for self process.
func osFindProcess(pid int) (*os.Process, error) {
	if pid == os.Getpid() {
		return nil, errRestricted
	}
	return os.FindProcess(pid)
}
