// Package conflict 夹具：与 demo 的区别只有一处——源包里已经有一个
// `func New() pluginapi.Factory`（Tier-1 骨架的惯例）。迁移时生成的入口必须避让，
// 否则同一包里两个 New 会让 go build 报重复声明。
package conflict

import (
	"context"

	"github.com/Tonyjh07/Aquarius/pluginapi"
)

type plug struct{}

// New 编译期入口，与 Tier-3 入口撞名。
func New() pluginapi.Factory { return plug{} }

func (plug) Manifest() pluginapi.Manifest {
	return pluginapi.Manifest{Name: "conflict", API: pluginapi.APIVersion, Provides: []string{"tool"}}
}

func (plug) Create(pluginapi.Host) (pluginapi.Instance, error) { return plug{}, nil }

func (plug) Start() error { return nil }

func (plug) Shutdown(ctx context.Context) error { return nil }

func (plug) Tools(ctx context.Context) []pluginapi.ToolSpec { return nil }

func (plug) Execute(ctx context.Context, call pluginapi.ToolCall) (pluginapi.ToolResult, error) {
	return pluginapi.ToolResult{OK: true}, nil
}
