package yaeplug

// symbols.go 解释器的符号表装配（dynamic-plugin-design.md §3/§4）：
//
//	stdlib 子集（stdlibsub.Symbols，清单见 stdlibsub 包注释）
//	  − os.Exit（黑名单：误调会带走宿主进程；yaegi 自己也把它换成了 panic wrapper，
//	    这里剔除是让缺符号在调用点直接报出来，而不是等到 panic 才被收）
//	  + pluginapi.Exports()（pluginapi/v1 的全部导出符号，v1 只增不改）
//	  + pluginAPIWrappers 的 _X 接口包装类型（yaegiwrap.go，extract 生成）
//
// 不用 yaegi 的全量 stdlib.Symbols：那会把 317 个标准库包全部链进二进制（体积账见
// stdlibsub 包注释）。子集是「插件可以 import 什么」的唯一真源，SupportedImports 从
// 这张表反推，迁移检查工具因此与装载器同口径。
//
// 黑名单的判据是「逃出 recover 边界或破坏内存安全」，防误用不防恶意（同进程的插件
// 本来就有完整能力，这不是安全边界）。os/exec 与 os/signal 均放行（D357 拍板口径）；
// os/exec 没有上游 go1_22_*.go 可拷，表在 stdlibsub/exec.go 里手写维护。

import (
	"reflect"
	"sync"

	"github.com/Tonyjh07/Aquarius/internal/adapter/yaeplug/stdlibsub"
	"github.com/Tonyjh07/Aquarius/pluginapi"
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
	tab := make(map[string]map[string]reflect.Value, len(stdlibsub.Symbols)+2)
	for path, pkg := range stdlibsub.Symbols {
		tab[path] = pkg
	}
	// os.Exit 剔除：子集的键是「导入路径/包名」（`os/os`），不是裸包名——这里曾经写成
	// tab["os"]，取不到就不会剔除，一直没有生效（yaegi 的 panic wrapper 兜住了后果，
	// 但设计意图是缺符号）。内层 map 是包级共享的，删之前先拷一份。
	if osPkg := tab["os/os"]; osPkg != nil {
		m := make(map[string]reflect.Value, len(osPkg))
		for k, v := range osPkg {
			m[k] = v
		}
		delete(m, "Exit")
		tab["os/os"] = m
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
