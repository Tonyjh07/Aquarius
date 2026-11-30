package stdlibsub

// exec.go os/exec 的符号表，手写维护——不是 yaegi extract 生成。
//
// yaegi 的生成清单里没有 os/exec（stdlib.go 的 go:generate 只有 `os os/signal os/user`），
// 所以这张表没有上游文件可拷。而 D357 明确放行动态插件拉起本地子进程，这条能力得自己补。
//
// 只登记类型与包级函数：Cmd 的方法（Run / Output / CombinedOutput / Start / Wait /
// StdinPipe / StdoutPipe / StderrPipe / String / Environ）由解释器经反射自动获得，与
// extract 生成文件的写法一致。
//
// gofmt 与 vet 都查不出这张表与当前 Go 版本的差池：标准库给 os/exec 新增导出符号时
// 这里不会报错，只是新符号在插件里不可见。要保持最新，把新符号按下面的格式补一行。
// 也不要指望「删掉的符号」会报错——插件引用它时才会在装载期拒载。

import (
	"os/exec"
	"reflect"
)

func init() {
	Symbols["os/exec/exec"] = map[string]reflect.Value{
		// function, constant and variable definitions
		"Command":        reflect.ValueOf(exec.Command),
		"CommandContext": reflect.ValueOf(exec.CommandContext),
		"ErrDot":         reflect.ValueOf(&exec.ErrDot).Elem(),
		"ErrNotFound":    reflect.ValueOf(&exec.ErrNotFound).Elem(),
		"ErrWaitDelay":   reflect.ValueOf(&exec.ErrWaitDelay).Elem(),
		"LookPath":       reflect.ValueOf(exec.LookPath),

		// type definitions
		"Cmd":       reflect.ValueOf((*exec.Cmd)(nil)),
		"Error":     reflect.ValueOf((*exec.Error)(nil)),
		"ExitError": reflect.ValueOf((*exec.ExitError)(nil)),
	}
}
