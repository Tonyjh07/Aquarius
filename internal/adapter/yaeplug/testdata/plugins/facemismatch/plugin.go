package plugin

import (
	"context"

	v1 "github.com/Tonyjh07/Aquarius/pluginapi"
)

func New(cfg *v1.Host) (v1.FaceSet, error) {
	i := &inst{}
	var fs v1.FaceSet
	fs.Instance = i
	fs.Tool = i // 声明了 tool 与 memory，只给了 tool：Create 要拒
	return fs, nil
}

type inst struct{}

func (i *inst) Start() error                       { return nil }
func (i *inst) Shutdown(ctx context.Context) error { return nil }
func (i *inst) Tools(ctx context.Context) []v1.ToolSpec {
	return []v1.ToolSpec{{Name: "echo"}}
}
func (i *inst) Execute(ctx context.Context, call v1.ToolCall) (v1.ToolResult, error) {
	return v1.ToolResult{OK: true}, nil
}
