package toolbuiltin

import (
	"context"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

// fakeCatalog 命令清单假件（真实清单在 app 侧，这里只要形状）。
type fakeCatalog []port.CommandInfo

func (f fakeCatalog) Commands() []port.CommandInfo { return f }

func hostHelpFixture() *hostHelp {
	return &hostHelp{d: HostFacts{
		Surface: "desktop app; replies render as Markdown",
		Render:  []string{"$$...$$ is typeset.", "Mermaid fences are drawn as images."},
		DataDir: `C:\data\profiles\default`,
		Sandbox: `C:\data\profiles\default\sandbox`,
		Commands: fakeCatalog{
			{Names: []string{"host:help", "help"}, Desc: "show this list"},
			{Names: []string{"quit", "exit"}, Desc: "quit the app"},
			{Names: []string{"export"}, Usage: "[--all] [--format <name>]", Desc: "export sessions"},
		},
	}}
}

func runHostHelp(t *testing.T, tl *hostHelp, topic string) string {
	t.Helper()
	args := "{}"
	if topic != "" {
		args = `{"topic":"` + topic + `"}`
	}
	res, err := tl.Execute(context.Background(), call(args))
	if err != nil {
		t.Fatalf("topic %q: %v", topic, err)
	}
	if !res.OK {
		t.Fatalf("topic %q: 结果不 OK", topic)
	}
	return res.Output
}

// TestHostHelpIndexListsEveryTopic 无参给索引，且索引与实现不脱节：五页都得能从索引里点到。
func TestHostHelpIndexListsEveryTopic(t *testing.T) {
	t.Parallel()
	idx := runHostHelp(t, hostHelpFixture(), "")
	for _, tp := range hostTopics {
		if !strings.Contains(idx, tp.name) {
			t.Fatalf("索引缺 %q：\n%s", tp.name, idx)
		}
		// 索引里的每一页都要真的打得开。
		if out := runHostHelp(t, hostHelpFixture(), tp.name); strings.TrimSpace(out) == "" {
			t.Fatalf("%s 页是空的", tp.name)
		}
	}
	if !strings.Contains(idx, `C:\data\profiles\default`) {
		t.Fatalf("索引没给数据目录：\n%s", idx)
	}
}

// TestHostHelpUnknownTopic 拼错主题要报错并列出可选值（空结果会让模型以为这页没内容）。
func TestHostHelpUnknownTopic(t *testing.T) {
	t.Parallel()
	_, err := hostHelpFixture().Execute(context.Background(), call(`{"topic":"renderer"}`))
	if err == nil {
		t.Fatal("未知主题居然成功了")
	}
	for _, tp := range hostTopics {
		if !strings.Contains(err.Error(), tp.name) {
			t.Fatalf("报错没列出 %q：%v", tp.name, err)
		}
	}
}

// TestHostHelpCommandsPagesSameTable 命令页与 /help 同源：主名、别名、参数用例都在，
// 内部全名 `host:` 不出现（那是补全浮层的地址，不是给人读的名字），本地化的 Desc 也不搬
// （模型面英文，D36）。
func TestHostHelpCommandsPagesSameTable(t *testing.T) {
	t.Parallel()
	page := runHostHelp(t, hostHelpFixture(), "commands")
	for _, want := range []string{"/help", "/quit (exit)", "/export [--all] [--format <name>]"} {
		if !strings.Contains(page, want) {
			t.Fatalf("命令页缺 %q：\n%s", want, page)
		}
	}
	if strings.Contains(page, "host:help") {
		t.Fatalf("命令页列了内部全名：\n%s", page)
	}
	if strings.Contains(page, "show this list") {
		t.Fatalf("命令页搬了界面语言的描述：\n%s", page)
	}
}

// TestHostHelpCommandsEmptyCatalog nil catalog 不是崩溃点：会话还没建好时清单就是空的。
func TestHostHelpCommandsEmptyCatalog(t *testing.T) {
	t.Parallel()
	h := &hostHelp{d: HostFacts{DataDir: "/data"}}
	page := runHostHelp(t, h, "commands")
	if !strings.Contains(page, "(no commands)") {
		t.Fatalf("空清单该明说：\n%s", page)
	}
}

// TestHostHelpExportCoversEveryFormat 交换格式页逐档说方向与损失：漏一档，模型就会替它编一个方向。
func TestHostHelpExportCoversEveryFormat(t *testing.T) {
	t.Parallel()
	page := runHostHelp(t, hostHelpFixture(), "export")
	for _, f := range port.ExchangeFormats() {
		if !strings.Contains(page, f.Name) {
			t.Fatalf("格式页缺 %q：\n%s", f.Name, page)
		}
	}
	if !strings.Contains(page, "import only") {
		t.Fatalf("没标出只认不写的格式：\n%s", page)
	}
	if !strings.Contains(page, "lossless") {
		t.Fatalf("没标出无损的那一档：\n%s", page)
	}
}

// TestHostHelpLimitsAreStated limits 页是这一层的主菜：模型最爱承诺做不到的事。
func TestHostHelpLimitsAreStated(t *testing.T) {
	t.Parallel()
	page := runHostHelp(t, hostHelpFixture(), "limits")
	for _, want := range []string{"No workspace", "sampling", "cannot be resumed", "named-pipe", "cron", "secret_put",
		"not guaranteed complete", "Conversation summary", "host may"} {
		if !strings.Contains(page, want) {
			t.Fatalf("limits 页缺 %q：\n%s", want, page)
		}
	}
}

// TestHostHelpPagesAreASCII 页面正文进模型上下文，按硬规则用英文（D36）。命令与格式的
// 描述取自界面语言，这一条只守我们自己写的那部分——夹具用英文，所以整页应为 ASCII。
func TestHostHelpPagesAreASCII(t *testing.T) {
	t.Parallel()
	for _, topic := range []string{"", "commands", "render", "storage", "export", "limits"} {
		checkASCII(t, runHostHelp(t, hostHelpFixture(), topic), "host_help "+topic)
	}
}

// TestHostHelpClip 超长页按行截到 4 KiB，且不劈开多字节字符（页里有用户路径）。
func TestHostHelpClip(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("一行很长的说明文字，用来把页面撑过上限。\n", 400)
	h := &hostHelp{d: HostFacts{Surface: long, DataDir: "/data"}}
	page := runHostHelp(t, h, "render")
	if len(page) > hostPageLimit+80 {
		t.Fatalf("截断后仍有 %d 字节", len(page))
	}
	if !strings.Contains(page, "cut at 4 KiB") {
		t.Fatalf("截断没留提示：\n%s", page[max(0, len(page)-200):])
	}
	for _, r := range page {
		if r == '\uFFFD' {
			t.Fatalf("截断劈开了多字节字符：\n%s", page)
		}
	}
}

// TestHostHelpRegistration 没有数据目录就不注册（不给必然失败的入口），但恒在管理页清单里。
func TestHostHelpRegistration(t *testing.T) {
	t.Parallel()
	registered := func(tools []port.Tool) bool {
		for _, tl := range tools {
			if tl.Spec().Name == "host_help" {
				return true
			}
		}
		return false
	}
	if registered(New(Deps{})) {
		t.Fatal("没有数据目录时不该注册 host_help")
	}
	if !registered(New(Deps{Host: HostFacts{DataDir: "/data"}})) {
		t.Fatal("有数据目录时该注册 host_help")
	}
	if !registered(New(Deps{Host: HostFacts{DataDir: " /data "}})) {
		t.Fatal("前后空白不该被当成空")
	}
	found := false
	for _, n := range Names() {
		if n == "host_help" {
			found = true
		}
	}
	if !found {
		t.Fatal("host_help 该恒在 Names() 里（管理页要能停用）")
	}
}
