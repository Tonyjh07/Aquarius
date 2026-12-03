package boot

import (
	"strings"
	"testing"
)

// TestHostRenderFollowsSurface `@host.render` 只写这条构建里为真的事：图与公式只在图形界面
// 出像素，命令行保持源码。这条断言的存在理由是 MERMAID-1 之后自述里还留着「图按源码显示」，
// 模型据此会少写图——自述与实现漂开，比不写更糟。
func TestHostRenderFollowsSurface(t *testing.T) {
	t.Parallel()
	gui := strings.Join(hostRender("gui"), " ")
	if !strings.Contains(gui, "Mermaid fences are drawn as images") {
		t.Fatalf("GUI 自述没提能画图：%q", gui)
	}
	for _, typ := range []string{"flowchart", "sequence", "class", "er", "state"} {
		if !strings.Contains(gui, typ) {
			t.Fatalf("GUI 自述缺支持类型 %q：%q", typ, gui)
		}
	}
	if strings.Contains(gui, "source text, so prefer prose") {
		t.Fatalf("GUI 自述还在劝阻用图：%q", gui)
	}
	for _, kind := range []string{"tui", "cli", ""} {
		got := strings.Join(hostRender(kind), " ")
		if strings.Contains(got, "drawn as images") {
			t.Fatalf("%q 界面不该声称能画图：%q", kind, got)
		}
		if !strings.Contains(got, "source text") {
			t.Fatalf("%q 界面应说明图按源码显示：%q", kind, got)
		}
	}
}
