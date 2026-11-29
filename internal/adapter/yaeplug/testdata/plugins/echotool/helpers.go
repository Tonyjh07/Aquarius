package plugin

// helpers.go 跨文件引用的出处：plugin.go 在装载序里靠后，引用这里声明的符号
//（顺序 Eval 的既有行为，测试顺带锁住）。

import v1 "github.com/Tonyjh07/Aquarius/pluginapi"

func manifest() v1.Manifest {
	return v1.Manifest{Name: "echotool", API: v1.APIVersion, Provides: []string{"tool"}}
}

func greet(call v1.ToolCall) string {
	return "echo: " + string(call.Args)
}
