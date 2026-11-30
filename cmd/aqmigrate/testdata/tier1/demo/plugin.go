// Package demo 夹具：一个典型的 Tier-1 插件包——编译期入口（Manifest + Create）、
// 工具与命令两面、把落盘交给兄弟包 store。不含可运行逻辑，只用来喂 aqmigrate 的检查
// 与改写。
package demo

import (
	"context"

	"github.com/Tonyjh07/Aquarius/pluginapi"

	"example.com/demo/store"
)

// plug 实例本体。
type plug struct {
	db *store.Store
}

// Manifest 编译期清单。
func (p *plug) Manifest() pluginapi.Manifest {
	return pluginapi.Manifest{
		Name:         "demo",
		API:          pluginapi.APIVersion,
		Provides:     []string{"tool", "command"},
		Capabilities: []string{"network"},
		Locales:      []string{"zh", "en"},
	}
}

// Create 编译期入口：宿主在装配时调用。
func (p *plug) Create(host pluginapi.Host) (pluginapi.Instance, error) {
	return &plug{db: store.Open(host.DataDir())}, nil
}

func (p *plug) Start() error { return nil }

func (p *plug) Shutdown(ctx context.Context) error { return nil }

func (p *plug) Tools(ctx context.Context) []pluginapi.ToolSpec { return nil }

func (p *plug) Execute(ctx context.Context, call pluginapi.ToolCall) (pluginapi.ToolResult, error) {
	return store.Result(), nil
}

func (p *plug) Commands() []pluginapi.CommandSpec { return nil }

func (p *plug) Run(ctx context.Context, name string, args []string) (string, error) {
	return "", nil
}
