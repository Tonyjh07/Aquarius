// Package yaeplug Tier-3 动态插件的装载器（D357 / dynamic-plugin-design.md）：扫描插件
// 目录，逐个用 yaegi 解释器装载普通 Go 源码，按清单 `entry` 取出工厂函数，包成
// pluginapi 的 Factory 交给 tierone 注册表。
//
// 依赖方向：本包只认 pluginapi（解释器符号表 + FaceSet 契约）、yaegi 与标准库——
// 状态机与挂载纪律全在 tierone，宿主服务由装配根经 NewHost 注入，本包不做接线。
// 接口包装表（yaegi extract 生成的 _X 类型）在 yaegiwrap.go，单独成文件便于整文件
// 重生成。
//
// 信任模型 = 本机可信代码（同 Tier-1）：本包只做「防写坏」的符号黑名单（§4），不做
// 运行时降权；解释执行慢、插件 goroutine 卸载不回收、panic 靠本包 recover 成调用失败，
// 这些已知限制与设计文档 §2/§4 的口径一致。
package yaeplug

import (
	"errors"
	"os"
	"path/filepath"
	"sort"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
	v1 "github.com/Tonyjh07/Aquarius/pluginapi"
)

// Plugin 一次装载的产物：Factory 可直接 Register 进 tierone；拒载时 Factory 为 nil、
// Err 记因（/plugin 列表可见，启停会被拒）。
type Plugin struct {
	// Name 清单里的插件名；清单不可读或没有 entry 段时为空。
	Name string
	// Dir 插件目录（<root>/<name>）。
	Dir string
	// Factory 装载成功的工厂；拒载为 nil。
	Factory v1.Factory
	// Err 拒载报因；Factory 非 nil 时为 nil。
	Err error
}

// Options 装载参数。
type Options struct {
	// Dir 插件根目录（<profile>/plugins）。不存在时返回空表，不报错。
	Dir string
	// Log 五段式日志出口；nil = 不记。装载成功与拒载各记一行。
	Log port.Log
}

// Load 扫描根目录下每个子目录的 plugin.json：带 `entry` 段的按 Tier-3 装载，不带
// entry 的静默跳过（那是 Tier-2 MCP 清单，交给 Tier-2 的发现扫描）。单个插件失败
// 不影响其他插件（软启动），失败只报因、不写盘。
func Load(opts Options) []Plugin {
	entries, err := os.ReadDir(opts.Dir)
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(entries))
	for _, en := range entries {
		if en.IsDir() {
			names = append(names, en.Name())
		}
	}
	sort.Strings(names)

	out := make([]Plugin, 0, len(names))
	for _, name := range names {
		p, ok := loadPlugin(opts, filepath.Join(opts.Dir, name), name)
		if !ok {
			continue // 没清单或没 entry 段：不是 Tier-3 的对象，静默跳过
		}
		logLoad(opts.Log, p)
		out = append(out, p)
	}
	return out
}

// loadPlugin 装载单个插件目录。第二个返回值 false = 该目录不是 Tier-3 插件（没清单
// 或清单没有 entry 段），静默跳过；true = 已装载或已拒载（看 p.Err）。
func loadPlugin(opts Options, dir, dirName string) (Plugin, bool) {
	d, rerr, skip := readDecl(dir, dirName)
	if skip {
		return Plugin{}, false
	}
	p := Plugin{Name: d.Name, Dir: dir}
	if rerr != nil {
		if p.Name == "" {
			p.Name = dirName // 名字校验失败的条目按目录名挂账，/plugin 里指得出是哪个目录
		}
		p.Err = rerr
		return p, true
	}
	f, err := buildFactory(d, dir)
	if err != nil {
		p.Err = err
		return p, true
	}
	p.Factory = f
	return p, true
}

// logLoad 装载结果记一行：成功与拒载各一条，事件走 log.* 文案表。
func logLoad(l port.Log, p Plugin) {
	if l == nil {
		return
	}
	ctx := "plugin:" + p.Name
	if p.Err != nil {
		l(port.LogWarn, ctx, "log.plugin.t3_refused", "log.act.skip", "name", p.Name, "err", p.Err)
		return
	}
	l(port.LogInfo, ctx, "log.plugin.t3_loaded", "log.act.ready", "name", p.Name)
}

// refusal 组一条报因：i18n 取词（报因会进 /plugin 列表，用户可见）。
func refusal(key string, kv ...any) error {
	return errors.New(i18n.Tf(key, kv...))
}
