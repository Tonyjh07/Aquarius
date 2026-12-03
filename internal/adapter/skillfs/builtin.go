package skillfs

import (
	"embed"
	iofs "io/fs"
	"path"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

// 内置技能（HOST-3）：两篇 SKILL.md 编进二进制，走与用户装的技能完全相同的发现、校验与
// 载入路径——同一张清单、同一个 `skill` 工具、同一套正文预算。它们的职责是讲**做法**
// （什么时候画图、交付物该落文件还是留在气泡），事实（支持哪些图类型、格式丢什么）只在
// `@host` 与 `host_help` 里，这里只指向，不抄第二份。
//
// 为什么不做成「首跑时写到 <profile>/skills」：那会产生一份与二进制内版本分叉的副本，
// 用户改的那份看上去像内置的，升级之后又会被覆盖或永久落后。

// Builtin 一个编译进二进制的技能。
type Builtin struct {
	Name        string
	Description string
	Body        string // frontmatter 之后的正文（LF 归一、未截断）
}

// builtinSource 内置技能的「来源」标记（清单与 /skill list 里显示为「内置」）。
const builtinSource = "builtin"

//go:embed all:builtin
var builtinFS embed.FS

// builtinSkills 解析好的内置技能（顺序 = 目录名序，确定性）。
//
// 包初始化时解析：这些文件是构建产物的一部分，解析不了就是构建错了，不该让程序带着半套
// 内置技能跑起来（那时模型会以为没有这些技能，而用户以为有）。
var builtinSkills = mustParseBuiltinSkills()

// Builtins 内置技能清单（只读副本；装配根与设置面展示用）。
func Builtins() []Builtin {
	out := make([]Builtin, len(builtinSkills))
	copy(out, builtinSkills)
	return out
}

// IsBuiltin 名字是否被内置技能占用（安装面拒绝同名时给一句准确的原因）。
func IsBuiltin(name string) bool {
	for _, b := range builtinSkills {
		if b.Name == name {
			return true
		}
	}
	return false
}

// mustParseBuiltinSkills 读 embed 的 `builtin/<name>/SKILL.md`。
//
// 走 parseSkillText 而不是自己解 frontmatter：内置技能必须过与用户技能同一条校验，
// 否则它们会成为规则之外的特例——而特例一旦存在，下一次改规则就会漏掉它们。
func mustParseBuiltinSkills() []Builtin {
	dirs, err := iofs.ReadDir(builtinFS, "builtin")
	if err != nil {
		panic("skillfs: embedded builtin skills are missing: " + err.Error())
	}
	out := make([]Builtin, 0, len(dirs))
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		p := path.Join("builtin", d.Name(), skillFileName)
		data, err := builtinFS.ReadFile(p)
		if err != nil {
			panic("skillfs: read " + p + ": " + err.Error())
		}
		fm, body, _, err := parseSkillText(data)
		if err != nil {
			panic("skillfs: " + p + ": " + err.Error())
		}
		if fm.Name != d.Name() {
			panic("skillfs: " + p + ": frontmatter name " + fm.Name + " does not match directory " + d.Name())
		}
		out = append(out, Builtin{Name: fm.Name, Description: fm.Description, Body: body})
	}
	return out
}

// builtinInfos 内置技能投影成端口形状（清单最前那一段）。
func builtinInfos() []port.SkillInfo {
	out := make([]port.SkillInfo, 0, len(builtinSkills))
	for _, b := range builtinSkills {
		out = append(out, port.SkillInfo{
			Name:        b.Name,
			Description: b.Description,
			Source:      builtinSource,
			Builtin:     true,
		})
	}
	return out
}
