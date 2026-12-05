package boot

// defer_e2e_test.go 折叠的装配面验收（TSC-4）：默认 tools.defer 把 MCP 工具收起，
// 模型先 tool_search 再直调；未声明时不发别名声明，激活后下一轮声明恢复。

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// writeMCPConfigDeferDefault 只写一个 MCP server、不写 tools.defer：走缺省折叠 mcp:*，
// 与用户开箱即得的那份配置一致。
func writeMCPConfigDeferDefault(t *testing.T, dir, llmURL, model, mcpURL string) {
	t.Helper()
	cfg := fmt.Sprintf(`{
  "model": {"providers":[{"name":"openai-compatible","base_url":%q,"keys":[{"api_key":"secret:AQ_E2E_KEY"}],"models":[{"name":%q}]}],"name":%q},
  "ui": {"kind":"repl"},
  "mcpServers": {"fake": {"transport":"streamable-http","url":%q}},
  "limits": {"max_turns": 8, "max_context_tokens": 64000, "tool_output_chars": 20000, "tool_timeout_sec": 60}
}`, llmURL, model, model, mcpURL)
	writeProfileLayout(t, dir, cfg)
	t.Setenv("AQ_E2E_KEY", "test-key")
}

// TestRunMCPDeferSearchThenCall 默认折叠 mcp:*：第一轮只看到 tool_search 与隐藏目录，
// 搜到后同一 Turn 里直调成功。
func TestRunMCPDeferSearchThenCall(t *testing.T) {
	fixture := newMCPFixture()
	mcpSrv := httptest.NewServer(mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return fixture }, nil))
	defer mcpSrv.Close()

	llmSrv, reqs := rawScriptServer(t, [][]string{
		{toolCallData("s1", "tool_search", `{"query":"echo"}`)},
		{toolCallData("c1", "mcp:fake:echo", `{"text":"ping"}`)},
		{contentData("折叠后调用完成")},
	})
	dir := t.TempDir()
	writeMCPConfigDeferDefault(t, dir, llmSrv.URL, "m", mcpSrv.URL)

	var out bytes.Buffer
	if code := run([]string{"-data", dir}, strings.NewReader("先找工具再调用\n/quit\n"), &out, io.Discard); code != 0 {
		t.Fatalf("code = %d, out = %q", code, out.String())
	}
	got := out.String()
	for _, want := range []string{"[tool ok]", "折叠后调用完成"} {
		if !strings.Contains(got, want) {
			t.Fatalf("stdout 缺 %q: %q", want, got)
		}
	}
	if reqs.len() != 3 {
		t.Fatalf("llm requests = %d, want 3（search / 调用 / 回答）", reqs.len())
	}
	// 第一轮：MCP 工具没进声明（全名与短名都不该出现），但有 tool_search 与隐藏目录段。
	first := string(reqs.at(0).body)
	if strings.Contains(first, `"name":"mcp_fake_echo"`) || strings.Contains(first, `"name":"echo"`) {
		t.Fatalf("默认折叠下 MCP 工具不该被声明: %.400s", first)
	}
	if !strings.Contains(first, `"tool_search"`) {
		t.Fatalf("第一轮缺 tool_search 声明: %s", first)
	}
	if !strings.Contains(first, "Some tools are withheld") {
		t.Fatalf("第一轮缺隐藏工具目录段: %.600s", first)
	}
	// 第三轮（激活之后）：MCP 工具声明恢复，且按 D195 换成端点别名。
	third := string(reqs.at(2).body)
	if !strings.Contains(third, "mcp_fake_echo") {
		t.Fatalf("激活后声明未恢复: %.400s", third)
	}
}
