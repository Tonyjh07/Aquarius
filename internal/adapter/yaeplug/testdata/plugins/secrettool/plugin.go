package plugin

import (
	"context"
	"fmt"

	v1 "github.com/Tonyjh07/Aquarius/pluginapi"
)

// secrettool 验证动态插件能对 Host 做 SecretStore 断言并读写本插件命名空间。
func New(h *v1.Host) (v1.FaceSet, error) {
	if h == nil {
		return v1.FaceSet{}, fmt.Errorf("no host")
	}
	ss, ok := (*h).(v1.SecretStore)
	if !ok {
		return v1.FaceSet{}, fmt.Errorf("host does not implement SecretStore")
	}
	if err := ss.Put(context.Background(), "token", "dynamic-secret"); err != nil {
		return v1.FaceSet{}, err
	}
	got, err := ss.Get(context.Background(), "token")
	if err != nil || got != "dynamic-secret" {
		return v1.FaceSet{}, fmt.Errorf("roundtrip failed: %q %v", got, err)
	}
	i := &inst{ss: ss}
	var fs v1.FaceSet
	fs.Instance = i
	fs.Tool = i
	return fs, nil
}

type inst struct{ ss v1.SecretStore }

func (i *inst) Start() error                       { return nil }
func (i *inst) Shutdown(ctx context.Context) error { return nil }
func (i *inst) Tools(ctx context.Context) []v1.ToolSpec {
	return []v1.ToolSpec{{Name: "show_secret", Description: "show the stored plugin secret"}}
}
func (i *inst) Execute(ctx context.Context, call v1.ToolCall) (v1.ToolResult, error) {
	got, err := i.ss.Get(ctx, "token")
	if err != nil {
		return v1.ToolResult{OK: false, Output: err.Error()}, nil
	}
	return v1.ToolResult{OK: true, Output: got}, nil
}
