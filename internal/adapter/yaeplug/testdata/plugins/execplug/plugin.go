package plugin

// 源码 import os/exec：验证手写的 exec 符号表真的能拉起子进程并取回 stdout。
// 符号表来自 stdlibsub/exec.go（yaegi 不提供这个包）。
import (
	"context"
	"os"
	"os/exec"

	v1 "github.com/Tonyjh07/Aquarius/pluginapi"
)

func New(cfg *v1.Host) (v1.FaceSet, error) {
	i := &inst{}
	var fs v1.FaceSet
	fs.Instance = i
	fs.Tool = i
	return fs, nil
}

type inst struct{}

func (i *inst) Start() error                       { return nil }
func (i *inst) Shutdown(ctx context.Context) error { return nil }
func (i *inst) Tools(ctx context.Context) []v1.ToolSpec {
	return []v1.ToolSpec{{Name: "exec", Description: "run a local command"}}
}

// Execute 挑一台机器上一定有的 echo：Windows 走 cmd /c，其余走 echo 本身。
// 不用 runtime.GOOS——runtime 不在符号子集里，用它会装载期拒载。
func (i *inst) Execute(ctx context.Context, call v1.ToolCall) (v1.ToolResult, error) {
	cmd := exec.Command("echo", "exec-ok")
	if os.Getenv("COMSPEC") != "" {
		cmd = exec.Command("cmd", "/c", "echo", "exec-ok")
	}
	out, err := cmd.Output()
	if err != nil {
		return v1.ToolResult{}, err
	}
	return v1.ToolResult{OK: true, Output: string(out)}, nil
}
