package yaeplug

// symbols.go 解释器的符号表装配（dynamic-plugin-design.md §3/§4）：
//
//	stdlib 全量（yaegi 的 stdlib.Symbols）
//	  − os.Exit（黑名单：误调会带走宿主进程）
//	  − syscall / unsafe（不在 stdlib.Symbols 里——yaegi 的受限 stdlib 本就剔除它们）
//	+ pluginapi.Exports()（pluginapi/v1 的全部导出符号，v1 只增不改）
//	+ pluginAPIWrappers 的 _X 接口包装类型（yaegiwrap.go，extract 生成）
//
// 黑名单的判据是「逃出 recover 边界或破坏内存安全」，防误用不防恶意（同进程的插件
// 本来就有完整能力，这不是安全边界）。os/exec 与 os/signal 均放行（D357 拍板口径）。

import (
	"reflect"
	"sync"

	"github.com/Tonyjh07/Aquarius/pluginapi"
	"github.com/traefik/yaegi/stdlib"
)

// symbolsOnce 表是静态的，进程内只装配一次；并发装载各自拿同一份只读表。
var (
	symbolsOnce sync.Once
	symbolsTab  map[string]map[string]reflect.Value
)

// symbols 返回喂给 interp.Use 的符号表。返回值共享内部状态，调用方不得修改。
func symbols() map[string]map[string]reflect.Value {
	symbolsOnce.Do(buildSymbols)
	return symbolsTab
}

func buildSymbols() {
	tab := make(map[string]map[string]reflect.Value, len(stdlib.Symbols)+2)
	for path, pkg := range stdlib.Symbols {
		tab[path] = pkg
	}
	// os.Exit 剔除：stdlib.Symbols 的内层 map 是包级共享的，删之前先拷一份，别把
	// 别处（将来可能的第二个解释器）正在用的表改坏。
	if osPkg := tab["os"]; osPkg != nil {
		m := make(map[string]reflect.Value, len(osPkg))
		for k, v := range osPkg {
			m[k] = v
		}
		delete(m, "Exit")
		tab["os"] = m
	}
	for path, pkg := range pluginapi.Exports() {
		tab[path] = pkg
	}
	// 包装表只取 _X 条目：其余符号 Exports() 已经给过（那是 v1 的权威面），包装类型
	// 是纯宿主侧的桥接物。
	for path, pkg := range pluginAPIWrappers {
		m := tab[path]
		if m == nil {
			m = map[string]reflect.Value{}
			tab[path] = m
		}
		for name, v := range pkg {
			if len(name) > 1 && name[0] == '_' && name[1] != '_' {
				m[name] = v
			}
		}
	}
	// 预注册第三方符号表（thirdparty.go，首批清单见该文件头注释）。
	for _, lib := range thirdPartySymbols() {
		tab[lib.key] = lib.pkg
	}
	symbolsTab = tab
}

// thirdPartySymbols 首批入表的库（键 = 插件源码写的 import 路径）。
func thirdPartySymbols() []struct {
	key string
	pkg map[string]reflect.Value
} {
	return []struct {
		key string
		pkg map[string]reflect.Value
	}{
		{"gopkg.in/yaml.v3/yaml", t_gopkg_in_yaml_v3_Symbols["gopkg.in/yaml.v3/yaml"]},
		{"github.com/BurntSushi/toml/toml", t_github_com_BurntSushi_toml_Symbols["github.com/BurntSushi/toml/toml"]},
		{"github.com/google/uuid/uuid", t_github_com_google_uuid_Symbols["github.com/google/uuid/uuid"]},
		{"golang.org/x/net/html/html", t_golang_org_x_net_html_Symbols["golang.org/x/net/html/html"]},
		{"golang.org/x/text/encoding/simplifiedchinese/simplifiedchinese", t_golang_org_x_text_encoding_simplifiedchinese_Symbols["golang.org/x/text/encoding/simplifiedchinese/simplifiedchinese"]},
		{"golang.org/x/text/encoding/encoding", t_golang_org_x_text_encoding_Symbols["golang.org/x/text/encoding/encoding"]},
		{"golang.org/x/text/transform/transform", t_golang_org_x_text_transform_Symbols["golang.org/x/text/transform/transform"]},
		{"golang.org/x/crypto/ssh/ssh", t_golang_org_x_crypto_ssh_Symbols["golang.org/x/crypto/ssh/ssh"]},
	}
}
