package app

import (
	"regexp"
	"strings"
	"testing"
)

// hostFixture 一份典型的宿主事实（取值形状与装配根一致）。
func hostFixture() HostFacts {
	return HostFacts{
		Surface:  "desktop app; replies render as Markdown inside a chat bubble",
		Render:   []string{"$$...$$ is typeset; mermaid fences become diagrams (flowchart, sequence)"},
		DataDir:  `C:\Users\x\profiles\default`,
		HelpTool: true, BuiltinSkills: true,
	}
}

// TestHostLinesEmpty 零值一行都不出：`@host` 整组随「空组不出」消失，直接构造组合器的
// 路径（测试与嵌入方）输出与引入该模块之前逐字节相同。
func TestHostLinesEmpty(t *testing.T) {
	if got := hostLines(HostFacts{}); len(got) != 0 {
		t.Fatalf("零值出了 %d 行：%v", len(got), got)
	}
}

// TestHostLinesStable 同一份取值两次装配逐字节相同：块落在缓存前缀里，任何会变的东西
// （时间戳、map 遍历序）都会让前缀每轮失效。
func TestHostLinesStable(t *testing.T) {
	f := hostFixture()
	first := hostLines(f)
	for i := 0; i < 50; i++ {
		got := hostLines(f)
		if len(got) != len(first) {
			t.Fatalf("第 %d 次行数变了：%d vs %d", i, len(got), len(first))
		}
		for k, v := range first {
			if got[k] != v {
				t.Fatalf("第 %d 次 %s 变了：%q vs %q", i, k, got[k], v)
			}
		}
	}
}

// TestHostLinesContent 只写「不说就会做错」的，且每条都带得出用途。
func TestHostLinesContent(t *testing.T) {
	lines := hostLines(hostFixture())
	for key, want := range map[string]string{
		"@host.surface": "Surface: desktop app",
		"@host.render":  "$$...$$ is typeset",
		"@host.storage": `Data directory: "C:\\Users\\x\\profiles\\default"`,
		"@host.help":    "host_help",
	} {
		if !strings.Contains(lines[key], want) {
			t.Fatalf("%s = %q，缺 %q", key, lines[key], want)
		}
	}
	if !strings.Contains(lines["@host.help"], "[built-in]") {
		t.Fatalf("内置技能存在时末行该指向 [built-in]：%q", lines["@host.help"])
	}
	// 前缀缓存：不带日期（`@env.date` 那样的逐日变化绝不能混进来）。
	date := regexp.MustCompile(`\d{4}-\d{2}-\d{2}`)
	for key, v := range lines {
		if date.MatchString(v) {
			t.Fatalf("%s 带日期，前缀每轮失效：%q", key, v)
		}
	}
}

// TestHostLinesNoEmptyLines 空字段不出行（与 @env 同规则）；零值整组不出。
func TestHostLinesNoEmptyLines(t *testing.T) {
	lines := hostLines(HostFacts{Surface: "terminal UI"})
	if _, ok := lines["@host.storage"]; ok {
		t.Fatalf("空数据目录不该出行：%v", lines)
	}
	if _, ok := lines["@host.help"]; ok {
		t.Fatalf("既无 host_help 也无内置技能，末行该空：%v", lines)
	}
}

// TestHostHelpTailMentionsToolSearch 有 host_help 的构建，末行必须提 tool_search：
// 目录里没有的工具不等于本构建没有它。
func TestHostHelpTailMentionsToolSearch(t *testing.T) {
	tail := hostLines(hostFixture())["@host.help"]
	if !strings.Contains(tail, "tool_search") {
		t.Fatalf("末行缺折叠工具提示：%q", tail)
	}
}

// TestHostModuleInDefaultPersona 默认人格引用 @host：出厂即生效。
func TestHostModuleInDefaultPersona(t *testing.T) {
	c := NewPersonaComposer(PromptSpec{Host: hostFixture()}, RuntimeEnv{}, nil)
	got, _ := c.Compose()
	title := strings.Index(got, "Host facts for this build:")
	if title < 0 {
		t.Fatalf("默认人格里没有宿主块：\n%s", got)
	}
	env := strings.Index(got, "Runtime environment:")
	if env < 0 {
		t.Fatalf("环境块不见了：\n%s", got)
	}
	if title < env {
		t.Fatalf("宿主块应排在环境块之后：\n%s", got)
	}
	for _, want := range []string{"Surface: desktop app", "Data directory:", "host_help"} {
		if !strings.Contains(got, want) {
			t.Fatalf("宿主块缺 %q：\n%s", want, got)
		}
	}
}

// TestHostModuleOptOut 用户自定义 persona 不引用 @host 就不出现——这是「可以不加」的
// 具体含义，也是与每轮硬塞一段的区别。
func TestHostModuleOptOut(t *testing.T) {
	c := NewPersonaComposer(PromptSpec{
		Persona: []string{"@default", "@env"},
		Host:    hostFixture(),
	}, RuntimeEnv{}, nil)
	got, missing := c.Compose()
	if strings.Contains(got, "Host facts for this build:") {
		t.Fatalf("未引用 @host 却出现了：\n%s", got)
	}
	if len(missing) > 0 {
		t.Fatalf("未引用不该算缺失：%v", missing)
	}
}

// TestHostModuleSingleRef 只引用一段（用户自己写了输出形式，只想要数据目录）。
func TestHostModuleSingleRef(t *testing.T) {
	c := NewPersonaComposer(PromptSpec{
		Persona: []string{"@default", "@host.storage"},
		Host:    hostFixture(),
	}, RuntimeEnv{}, nil)
	got, _ := c.Compose()
	if !strings.Contains(got, "Data directory:") {
		t.Fatalf("单段引用没生效：\n%s", got)
	}
	for _, unwanted := range []string{"Surface: desktop app", "$$...$$ is typeset", "host_help"} {
		if strings.Contains(got, unwanted) {
			t.Fatalf("只引用 @host.storage 却出现了 %q：\n%s", unwanted, got)
		}
	}
}

// TestHostModuleReplacementKeepsHost 替换模式（卡的 system_prompt 顶掉用户人格）下 @host
// 仍然出现：宿主事实不是人格，卡的提示词顶不掉它。
func TestHostModuleReplacementKeepsHost(t *testing.T) {
	c := NewPersonaComposer(PromptSpec{
		Persona: []string{"我的规矩"},
		Modules: map[string]PromptModule{"我的规矩": {Text: "我的规矩"}},
		Character: &CharacterPrompt{Display: "小明", System: "你是小明。",
			PreferSystem: true},
		Host: hostFixture(),
	}, RuntimeEnv{}, nil)
	got, _ := c.Compose()
	if !strings.Contains(got, "Host facts for this build:") {
		t.Fatalf("替换模式把宿主块也顶掉了：\n%s", got)
	}
	if !strings.Contains(got, "Runtime environment:") {
		t.Fatalf("替换模式把环境块也顶掉了：\n%s", got)
	}
}

// TestBuiltinModuleNamesHasHost 设置窗要能列出 @host 与其子模块供引用。
func TestBuiltinModuleNamesHasHost(t *testing.T) {
	names := BuiltinModuleNames()
	for _, want := range append([]string{"@host"}, builtinHostRefs...) {
		found := false
		for _, n := range names {
			if n == want {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("内置模块清单缺 %q：%v", want, names)
		}
	}
}

// TestHostNotInUserPersona U（{{original}} 的取值）不含宿主事实：它不是用户写下的规则。
func TestHostNotInUserPersona(t *testing.T) {
	for _, r := range []string{"@host", "@host.render"} {
		if !isHostRef(r) {
			t.Fatalf("%q 应被判为宿主引用", r)
		}
	}
	out := userOnlyRefs([]string{"@default", "@env", "@host", "@host.render", "@char"})
	if len(out) != 1 || out[0] != "@default" {
		t.Fatalf("userOnlyRefs = %v，应只留 @default", out)
	}
}
