package skillfs

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

// TestBuiltinsListedFirst 内置技能排在清单最前且标了 Builtin：工具清单与 /skill list 都靠
// 这个顺序把「本来就有」和「用户装的」分开。
func TestBuiltinsListedFirst(t *testing.T) {
	root := t.TempDir()
	writeSkill(t, filepath.Join(root, "zzz"), "zzz", "A user skill.", "body")

	c := New(Options{Dirs: []string{root}})
	list, err := c.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != len(builtinSkills)+1 {
		t.Fatalf("list = %d 条，want %d", len(list), len(builtinSkills)+1)
	}
	for i, b := range builtinSkills {
		if list[i].Name != b.Name || !list[i].Builtin {
			t.Fatalf("第 %d 条 = %+v，want 内置 %s", i, list[i], b.Name)
		}
		if list[i].Dir != "" {
			t.Fatalf("内置技能不该有目录：%+v", list[i])
		}
	}
	if last := list[len(list)-1]; last.Name != "zzz" || last.Builtin {
		t.Fatalf("末条 = %+v，want 磁盘上的 zzz", last)
	}
}

// TestBuiltinLoadReturnsBody 载入内置技能：正文来自二进制，没有路径（也就没有续读提示）。
func TestBuiltinLoadReturnsBody(t *testing.T) {
	c := New(Options{})
	for _, b := range builtinSkills {
		doc, err := c.Load(context.Background(), b.Name)
		if err != nil {
			t.Fatalf("%s: %v", b.Name, err)
		}
		if doc.Body == "" || doc.Body != b.Body {
			t.Fatalf("%s 正文不对：%d 字节", b.Name, len(doc.Body))
		}
		if !doc.Info.Builtin || doc.Info.Dir != "" || doc.Path != "" {
			t.Fatalf("%s 元数据不对：%+v path=%q", b.Name, doc.Info, doc.Path)
		}
	}
}

// TestBuiltinConflictSkipsDiskCopy 磁盘上一份同名的技能被跳过并说清原因：内置的总是生效，
// 否则用户会以为改了自己那份就改了内置行为。
func TestBuiltinConflictSkipsDiskCopy(t *testing.T) {
	name := builtinSkills[0].Name
	root := t.TempDir()
	writeSkill(t, filepath.Join(root, name), name, "A shadow copy.", "shadow body")

	c := New(Options{Dirs: []string{root}})
	doc, err := c.Load(context.Background(), name)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Body == "shadow body" {
		t.Fatal("磁盘上的同名副本盖掉了内置技能")
	}
	want := i18n.Tf("skill.err.skill_builtin_conflict", "name", name, "dir", filepath.Join(root, name))
	found := false
	for _, w := range c.Warnings(context.Background()) {
		if w == want {
			found = true
		}
	}
	if !found {
		t.Fatalf("警告里没有内置冲突那一条：%v", c.Warnings(context.Background()))
	}
}

// TestBuiltinBodiesPointAtHostHelp 内置技能只讲做法：受支持类型、格式损失这类事实要指向
// host_help，不许在技能里抄一份清单（抄了就会与实现漂开）。
func TestBuiltinBodiesPointAtHostHelp(t *testing.T) {
	for _, b := range builtinSkills {
		if !strings.Contains(b.Body, "host_help") {
			t.Fatalf("%s 正文没有指向 host_help：事实该只在宿主那两层", b.Name)
		}
	}
	for _, b := range builtinSkills {
		for _, banned := range []string{"stateDiagram-v2", "flowchart TD", "erDiagram"} {
			if strings.Contains(b.Body, banned) {
				t.Fatalf("%s 抄了受支持类型清单（%q）：改成指向 host_help render", b.Name, banned)
			}
		}
	}
}

// TestBuiltinDescriptionsFitListing 说明必须能进工具声明的一行（超长会被截掉，模型看不到后半句）。
func TestBuiltinDescriptionsFitListing(t *testing.T) {
	for _, b := range builtinSkills {
		if n := len([]rune(b.Description)); n > 300 {
			t.Fatalf("%s 的 description 有 %d 字，清单里只放得下一行摘要", b.Name, n)
		}
	}
}

// TestBuiltinEmbeddedFilesExist 守住「embed 的目录名 = frontmatter name」这条：改名时两侧
// 必须一起改，否则包初始化就 panic（这条测试只是把原因说清楚）。
func TestBuiltinEmbeddedFilesExist(t *testing.T) {
	if len(builtinSkills) != 2 {
		t.Fatalf("内置技能 = %d 篇，want 2（aquarius-diagrams / aquarius-deliverables）", len(builtinSkills))
	}
	for _, b := range builtinSkills {
		p := filepath.Join("builtin", b.Name, "SKILL.md")
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("源文件不在 %s：%v", p, err)
		}
	}
}

// TestBuiltinHiddenIsGoneButRestorable 隐藏的内置技能（HOST-4）：清单、载入、候选名里都
// 当它不存在；但 Hidden() 报得出来（用户要能找到恢复入口），名字仍被占着。
func TestBuiltinHiddenIsGoneButRestorable(t *testing.T) {
	name := builtinSkills[0].Name
	c := New(Options{Disabled: []string{name}})

	list, err := c.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range list {
		if s.Name == name {
			t.Fatalf("隐藏的 %s 还在清单里：%+v", name, s)
		}
	}
	if _, err := c.Load(context.Background(), name); err == nil {
		t.Fatal("隐藏的技能居然载得到：等于没隐藏")
	}
	for _, n := range c.Names() {
		if n == name {
			t.Fatalf("隐藏的 %s 还在候选名里", name)
		}
	}
	hidden := c.Hidden()
	if len(hidden) != 1 || hidden[0].Name != name || !hidden[0].Builtin {
		t.Fatalf("Hidden() = %+v，want 一条 %s", hidden, name)
	}

	// 恢复：名字从隐藏名单拿掉就回来。
	c.SetDisabled(nil)
	if _, err := c.Load(context.Background(), name); err != nil {
		t.Fatalf("恢复之后载不到：%v", err)
	}
	if got := c.Hidden(); len(got) != 0 {
		t.Fatalf("恢复后 Hidden() = %+v", got)
	}
}

// TestHiddenBuiltinStillOwnsName 隐藏不等于让名字：磁盘上放一份同名的照样被跳过。
// 反过来会让「隐藏 + 装同名」悄悄换掉正在用的那份，而用户以为自己只是关了个开关。
func TestHiddenBuiltinStillOwnsName(t *testing.T) {
	name := builtinSkills[0].Name
	root := t.TempDir()
	writeSkill(t, filepath.Join(root, name), name, "A shadow copy.", "shadow body")

	c := New(Options{Dirs: []string{root}, Disabled: []string{name}})
	if _, err := c.Load(context.Background(), name); err == nil {
		t.Fatal("隐藏的槽位被磁盘副本填上了")
	}
	var conflicted bool
	for _, w := range c.Warnings(context.Background()) {
		if strings.Contains(w, name) {
			conflicted = true
		}
	}
	if !conflicted {
		t.Fatalf("没有报内置冲突：%v", c.Warnings(context.Background()))
	}
}
