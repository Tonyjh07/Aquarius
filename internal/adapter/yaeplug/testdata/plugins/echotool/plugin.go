package plugin

import (
	"context"
	"fmt"

	v1 "github.com/Tonyjh07/Aquarius/pluginapi"
)

func New(cfg *v1.Host) (v1.FaceSet, error) {
	if cfg == nil {
		return v1.FaceSet{}, fmt.Errorf("no host")
	}
	i := &inst{m: manifest()}
	var fs v1.FaceSet
	fs.Instance = i
	fs.Tool = i
	return fs, nil
}

type inst struct{ m v1.Manifest }

func (i *inst) Start() error                       { return nil }
func (i *inst) Shutdown(ctx context.Context) error { return nil }
func (i *inst) Tools(ctx context.Context) []v1.ToolSpec {
	return []v1.ToolSpec{{Name: "echo", Description: "echo back the call args"}}
}
func (i *inst) Execute(ctx context.Context, call v1.ToolCall) (v1.ToolResult, error) {
	return v1.ToolResult{OK: true, Output: greet(call)}, nil
}
