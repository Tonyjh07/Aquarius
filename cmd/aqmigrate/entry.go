package main

// entry.go 生成 Tier-3 入口骨架。骨架的身份是「编译得过的形状 + 一行待填的构造」：
// 工具能确定的部分（实例类型、赋值哪些面）都写死，确定不了的部分（构造要什么参数）
// 留 TODO。生成结果过一遍 go/format，语法错了当场报——不把一个坏文件交给作者。
//
// 为什么不像 Tier-1 那样返回 Instance 再让宿主断言：跨解释边界后宿主看不到方法集，
// 二元接口的包装只在作者的静态赋值点生成。所以字段必须在这里逐个赋。

import (
	"fmt"
	"go/format"
	"path/filepath"
	"strings"
)

// writeEntry 写入口骨架，返回文件路径。
func writeEntry(out string, p *pkg, pkgName, entry string) (string, error) {
	src := entrySkeleton(p, pkgName, entry)
	formatted, err := format.Source([]byte(src))
	if err != nil {
		return "", fmt.Errorf("生成的入口骨架语法不合法（工具 bug，请报告）：%w", err)
	}
	return writeFile(filepath.Join(out, "zz_tier3_entry.go"), formatted)
}

func entrySkeleton(p *pkg, pkgName, entry string) string {
	var b strings.Builder
	b.WriteString("// 由 aqmigrate 生成。补完标了 TODO 的那行之后，这段注释可以删掉。\n")
	b.WriteString("//\n")
	b.WriteString("// Tier-3 入口：plugin.json 的 entry 段指向这里。各面必须在静态赋值点赋值——\n")
	b.WriteString("// 跨解释边界之后宿主看不到方法集，运行期 type assertion 拿不到面。\n\n")
	fmt.Fprintf(&b, "package %s\n\n", pkgName)
	fmt.Fprintf(&b, "import pluginapi %q\n\n", pluginapiPath)
	fmt.Fprintf(&b, "func %s(host *pluginapi.Host) (pluginapi.FaceSet, error) {\n", entry)
	if t, faces, ok := p.bestEntryType(); ok {
		fmt.Fprintf(&b, "\ti := &%s{} // TODO: 换成你的构造（要 host 或配置就用构造函数）\n", t.name)
		b.WriteString("\tvar fs pluginapi.FaceSet\n\tfs.Instance = i\n")
		for _, f := range faces {
			fmt.Fprintf(&b, "\tfs.%s = i // 实现了 %s 面\n", f.field, f.port)
		}
	} else {
		b.WriteString("\tvar i pluginapi.Instance // TODO: 换成你的实例（实现 Start/Shutdown）\n")
		b.WriteString("\tvar fs pluginapi.FaceSet\n\tfs.Instance = i\n")
	}
	b.WriteString("\treturn fs, nil\n}\n")
	return b.String()
}
