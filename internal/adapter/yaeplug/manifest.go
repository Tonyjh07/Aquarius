package yaeplug

// manifest.go 清单（plugin.json）的读取与校验。字段口径见 dynamic-plugin-design.md §6：
// 与 Tier-2 清单同名同目录，但没有 mcp 段、多一个 entry 段——entry 段就是两级的分界
// 标记（Tier-2 的发现扫描见到它静默跳过，本包见到没有它的静默跳过）。
//
// `api` 字段没有：进程内只有一份 pluginapi，契约版本由宿主单方面决定（§8.3）；插件
// 用了 v1 没有的符号 = 解释报因，自然暴露版本差。provides 词表的合法性也不在本包查：
// 清单逐字交给 tierone 的清单校验，未知词在那边拒载报因，本包不复制一份词表出来。

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	v1 "github.com/Tonyjh07/Aquarius/pluginapi"
)

// decl Tier-3 清单（plugin.json）。
type decl struct {
	Name         string    `json:"name"`
	Entry        entryDecl `json:"entry"`
	Provides     []string  `json:"provides,omitempty"`
	Capabilities []string  `json:"capabilities,omitempty"`
	Locales      []string  `json:"locales,omitempty"`
	Risk         string    `json:"risk,omitempty"`
	Version      string    `json:"version,omitempty"`
	Depends      []depDecl `json:"depends,omitempty"`
	Inbound      []string  `json:"inbound,omitempty"`
}

// depDecl plugin.json 里的一条依赖声明，字段名用 snake_case 与其余键一致。
type depDecl struct {
	Name       string `json:"name"`
	MinVersion string `json:"min_version,omitempty"`
	Optional   bool   `json:"optional,omitempty"`
}

// entryDecl 工厂函数所在包与函数名。
type entryDecl struct {
	Pkg  string `json:"pkg"`
	Func string `json:"func"`
}

// readDecl 读并校验一个插件目录的清单。
//
//   - skip=true：目录没有清单、清单没有 entry 段（Tier-2 MCP 清单）——不是 Tier-3
//     的对象，静默跳过；
//   - rerr 非 nil：清单坏了（不可解析、名字与目录不一致、entry 不完整、risk 非法），
//     记为拒载；
//   - 否则返回合法清单。
func readDecl(dir, dirName string) (d decl, rerr error, skip bool) {
	raw, err := os.ReadFile(filepath.Join(dir, "plugin.json"))
	if err != nil {
		return decl{}, nil, true
	}
	if err := json.Unmarshal(raw, &d); err != nil {
		return decl{}, refusal("plugin.t3.manifest_bad", "name", dirName, "err", err), false
	}
	// 没有 entry 段 = Tier-2 MCP 清单，静默跳过。
	if d.Entry.Pkg == "" && d.Entry.Func == "" {
		return decl{}, nil, true
	}
	if d.Name == "" {
		// 名字缺省取目录名：目录名本来就是给人看的删除对象，两个来源不一致才会让人
		// 删错，缺省成同一个值不会。
		d.Name = dirName
	}
	if d.Name != dirName {
		return decl{}, refusal("plugin.t3.name_mismatch", "name", d.Name, "dir", dirName), false
	}
	if d.Entry.Pkg == "" || d.Entry.Func == "" {
		return decl{}, refusal("plugin.t3.entry_bad", "name", d.Name), false
	}
	switch d.Risk {
	case "", "safe", "confirm":
	default:
		return decl{}, refusal("plugin.cfg.unknown_risk", "name", d.Name, "risk", d.Risk, "safe", "safe", "confirm", "confirm"), false
	}
	return d, nil, false
}

// manifest 清单 → v1.Manifest：API 由宿主单方面定为当前版本（§8.3）。
func (d decl) manifest() v1.Manifest {
	deps := make([]v1.Dependency, 0, len(d.Depends))
	for _, dep := range d.Depends {
		deps = append(deps, v1.Dependency{
			Name:       dep.Name,
			MinVersion: dep.MinVersion,
			Optional:   dep.Optional,
		})
	}
	return v1.Manifest{
		Name:         d.Name,
		API:          v1.APIVersion,
		Provides:     append([]string(nil), d.Provides...),
		Capabilities: append([]string(nil), d.Capabilities...),
		Locales:      append([]string(nil), d.Locales...),
		Version:      d.Version,
		Depends:      deps,
		Inbound:      append([]string(nil), d.Inbound...),
	}
}

// errf 报因包装（保持错误链，统一前缀便于日志过滤）。
func errf(err error) error {
	return fmt.Errorf("plugin: %w", err)
}
