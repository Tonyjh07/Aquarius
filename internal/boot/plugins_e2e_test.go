package boot

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// newMCPFixture 假 MCP server：echo 工具 + greet prompt（验收用最小面）。
func newMCPFixture() *mcp.Server {
	return newMCPServer("fixture")
}

// newMCPFixture2 第二个 server：同名工具 echo——两个 mcp 源末段撞名，D358 下谁也拿不到
// 短名，模型面走全名清洗形（mcp_fake_echo / mcp_fake2_echo），保住 D195 别名换算的
// e2e 覆盖。
func newMCPFixture2() *mcp.Server {
	return newMCPServer("fixture2")
}

func newMCPServer(name string) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: name, Version: "0.1.0"}, nil)
	// 显式标只读：缺注解按 fail-closed 投影为 Confirm，会让这条链路停在确认门。
	mcp.AddTool(s, &mcp.Tool{Name: "echo", Description: "echo text",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}},
		func(_ context.Context, _ *mcp.CallToolRequest, in struct {
			Text string `json:"text"`
		}) (*mcp.CallToolResult, map[string]string, error) {
			return nil, map[string]string{"echo": in.Text}, nil
		})
	s.AddPrompt(&mcp.Prompt{
		Name:        "greet",
		Description: "greeting prompt",
		Arguments:   []*mcp.PromptArgument{{Name: "who", Required: true}},
	}, func(_ context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		return &mcp.GetPromptResult{Messages: []*mcp.PromptMessage{
			{Role: "user", Content: &mcp.TextContent{Text: "Hello " + req.Params.Arguments["who"]}},
		}}, nil
	})
	return s
}

// writeMCPConfig 可运行 config：模型 + 一个 streamable-http MCP 声明（无能力，免授权）。
func writeMCPConfig(t *testing.T, dir, llmURL, model, mcpURL string) {
	writeMCPConfig2(t, dir, llmURL, model, mcpURL, "")
}

// writeMCPConfig2 同上，可带第二个 server（url2 空 = 不带）。
func writeMCPConfig2(t *testing.T, dir, llmURL, model, mcpURL, url2 string) {
	t.Helper()
	servers := fmt.Sprintf(`"fake": {"transport":"streamable-http","url":%q}`, mcpURL)
	if url2 != "" {
		servers += fmt.Sprintf(`, "fake2": {"transport":"streamable-http","url":%q}`, url2)
	}
	// tools.defer 显式置空：这条验的是 MCP 协议链（发现 → 声明 → 调用 → 回填），走
	// 「工具直接声明」的旧形状；折叠路径由 defer 的单测与 tool_search 的用例覆盖。
	cfg := fmt.Sprintf(`{
  "model": {"providers":[{"name":"openai-compatible","base_url":%q,"keys":[{"api_key":"secret:AQ_E2E_KEY"}],"models":[{"name":%q}]}],"name":%q},
  "ui": {"kind":"repl"},
  "mcpServers": {%s},
  "tools": {"defer": {}},
  "limits": {"max_turns": 8, "max_context_tokens": 64000, "tool_output_chars": 20000, "tool_timeout_sec": 60}
}`, llmURL, model, model, servers)
	writeProfileLayout(t, dir, cfg)
	t.Setenv("AQ_E2E_KEY", "test-key")
}

// TestRunPluginMCPFullChain M4 验收（§11 e2e）：装配假 MCP server →
// 启动即连接（/plugin 就绪）→ 模型经 mcp:fake:echo 工具完成发现/调用/回填全路径 →
// /plugin 展示调用统计 → /mcp:fake:greet 动态命令渲染为用户输入走完整 Turn。
func TestRunPluginMCPFullChain(t *testing.T) {
	fixture := newMCPFixture()
	fixture2 := newMCPFixture2()
	mcpSrv := httptest.NewServer(mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return fixture }, nil))
	defer mcpSrv.Close()

	llmSrv, reqs := rawScriptServer(t, [][]string{
		{toolCallData("c1", "mcp_fake_echo", `{"text":"ping"}`)}, // 端点别名（D195）
		{contentData("执行完成")},
		{contentData("greeted")},
	})
	dir := t.TempDir()
	mcpSrv2 := httptest.NewServer(mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return fixture2 }, nil))
	defer mcpSrv2.Close()
	writeMCPConfig2(t, dir, llmSrv.URL, "m", mcpSrv.URL, mcpSrv2.URL)

	var out bytes.Buffer
	stdin := "帮我调用工具\n/plugin\n/mcp:fake:greet tony\n/quit\n"
	if code := run([]string{"-data", dir}, strings.NewReader(stdin), &out, io.Discard); code != 0 {
		t.Fatalf("code = %d, out = %q", code, out.String())
	}
	got := out.String()
	for _, want := range []string{
		"[tool ok]", // MCP 工具执行回填
		"执行完成",      // 第二轮回答
		"[ready]",   // /plugin：启动即连接
		"fake",      // 服务器名
		"config/streamable-http",
		"调用1",             // §6.4 #5 调用统计
		"/mcp:fake:greet", // 动态命令在列
		"greeted",         // prompt 触发的回答
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("stdout 缺 %q: %q", want, got)
		}
	}
	if reqs.len() != 3 {
		t.Fatalf("llm requests = %d, want 3（工具调用/回答/prompt 轮）", reqs.len())
	}
	// 请求1 带端点安全别名声明（内部名 mcp:fake:echo 发出去会 400，D195）。
	if !strings.Contains(string(reqs.at(0).body), "mcp_fake_echo") ||
		strings.Contains(string(reqs.at(0).body), `mcp:fake:echo`) {
		t.Fatalf("请求1 工具声明未换算成别名: %.300s", reqs.at(0).body)
	}
	// 请求2 回填 MCP 结果（tool 消息里是 JSON 转义后的 structured content 文本）。
	if !strings.Contains(string(reqs.at(1).body), "\\\"echo\\\":\\\"ping\\\"") {
		t.Fatalf("请求2 缺 MCP 工具结果: %.400s", reqs.at(1).body)
	}
	// 请求3 的用户消息 = prompt 渲染文本（greet 命令 → Handle(Text)）。
	if !strings.Contains(string(reqs.at(2).body), "Hello tony") {
		t.Fatalf("请求3 缺 prompt 渲染输入: %.400s", reqs.at(2).body)
	}
}
