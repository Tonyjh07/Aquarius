package llm

// anthropic_cache_test.go 缓存断点（D393）与临时注记（D394）的线上形状锁定。
//
// 要守住的两件事：断点落在「跨轮不变的那一段」的系统段末尾与对话尾；尾巴上那条逐轮变的
// 时间感知注记**不许**被标上（标了就等于每轮换一个哈希，前面整段历史跟着白算）。

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// anthropicCacheBody 只解测试要看的那几层。
type anthropicCacheBody struct {
	System []struct {
		Type         string `json:"type"`
		Text         string `json:"text"`
		CacheControl *struct {
			Type string `json:"type"`
		} `json:"cache_control"`
	} `json:"system"`
	Messages []struct {
		Role    string `json:"role"`
		Content []struct {
			Type         string `json:"type"`
			Text         string `json:"text"`
			CacheControl *struct {
				Type string `json:"type"`
			} `json:"cache_control"`
		} `json:"content"`
	} `json:"messages"`
}

// cacheClient 声明认 prompt_cache 的 Anthropic 客户端。
func cacheClient(t *testing.T, base string, want bool) *Client {
	t.Helper()
	c, err := New(Config{
		BaseURL: base, APIKey: "ak-test", Protocol: ProtoAnthropic,
		ServerCaps: port.ServerCaps{PromptCache: want},
	})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	return c
}

// toolLoopRequest 一条工具循环里的第二轮请求：persona + 用户提问 + 工具调用 + 工具结果 +
// 时间感知那条临时注记（D394 的原样形状）。
func toolLoopRequest() port.GenerateRequest {
	return port.GenerateRequest{
		Model: "m",
		Messages: []port.PromptMessage{
			{Role: port.PromptSystem, Content: []port.PromptPart{{Kind: port.PromptText, Text: "人格"}}},
			{Role: port.PromptUser, Content: []port.PromptPart{{Kind: port.PromptText, Text: "读一下这个文件"}}},
			{Role: port.PromptAssistant, ToolCalls: []tool.Call{{ID: "toolu_1", Name: "file_read", Args: []byte(`{}`)}}},
			{Role: port.PromptTool, CallID: "toolu_1", Content: []port.PromptPart{{Kind: port.PromptText, Text: "文件正文"}}},
			{Role: port.PromptUser, Ephemeral: true,
				Content: []port.PromptPart{{Kind: port.PromptText, Text: "Current time: 2026-12-12 17:09:05."}}},
		},
	}
}

// TestAnthropicCacheSkipsEphemeralNote 断点两个、注记不沾缓存。
func TestAnthropicCacheSkipsEphemeralNote(t *testing.T) {
	srv, rec := newAnthropicServer(t, `data: {"type":"message_stop"}`+"\n")
	c := cacheClient(t, srv.URL, true)

	s, err := c.Generate(context.Background(), toolLoopRequest())
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	_ = s.Close()

	var body anthropicCacheBody
	if err := json.Unmarshal([]byte(rec.body(0)), &body); err != nil {
		t.Fatalf("解析: %v", err)
	}
	// 注记不进系统段：写 system 会被提到顶层，等于每轮改一次系统前缀。
	for _, sb := range body.System {
		if sb.Text == "Current time: 2026-12-12 17:09:05." {
			t.Fatalf("时间感知注记进了顶层 system：%+v", body.System)
		}
	}
	if len(body.System) != 1 || body.System[0].CacheControl == nil {
		t.Fatalf("第 1 个断点应落在人格段末尾: %+v", body.System)
	}

	// 注记与本轮工具结果合成同一条 user 消息（角色交替要求），不是新的一条。
	last := body.Messages[len(body.Messages)-1]
	if last.Role != "user" || len(last.Content) != 2 {
		t.Fatalf("末条消息 = %+v, want user + [tool_result, text]", last)
	}
	if last.Content[0].Type != "tool_result" || last.Content[0].CacheControl == nil {
		t.Fatalf("第 2 个断点应落在工具结果上: %+v", last.Content[0])
	}
	if last.Content[1].CacheControl != nil {
		t.Fatalf("临时注记被标了断点——它每轮都变，标上等于整段前缀白算: %+v", last.Content[1])
	}
	// 全请求恰两个断点（上限 4，多标没有额外收益）。
	marks := 0
	for _, sb := range body.System {
		if sb.CacheControl != nil {
			marks++
		}
	}
	for _, m := range body.Messages {
		for _, b := range m.Content {
			if b.CacheControl != nil {
				marks++
			}
		}
	}
	if marks != 2 {
		t.Fatalf("断点数 = %d, want 2", marks)
	}
}

// TestAnthropicCacheUnderToolUseTail 末条是纯 tool_use 的 assistant（没有可标块）时，
// 断点停在前面那条的末尾，不半路挪进消息中间。
func TestAnthropicCacheUnderToolUseTail(t *testing.T) {
	srv, rec := newAnthropicServer(t, `data: {"type":"message_stop"}`+"\n")
	c := cacheClient(t, srv.URL, true)

	s, err := c.Generate(context.Background(), port.GenerateRequest{
		Model: "m",
		Messages: []port.PromptMessage{
			{Role: port.PromptSystem, Content: []port.PromptPart{{Kind: port.PromptText, Text: "人格"}}},
			{Role: port.PromptUser, Content: []port.PromptPart{{Kind: port.PromptText, Text: "第一句"}}},
			{Role: port.PromptAssistant, ToolCalls: []tool.Call{{ID: "toolu_1", Name: "think", Args: []byte(`{}`)}}},
		},
	})
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	_ = s.Close()

	var body anthropicCacheBody
	if err := json.Unmarshal([]byte(rec.body(0)), &body); err != nil {
		t.Fatalf("解析: %v", err)
	}
	user := body.Messages[0]
	if len(user.Content) != 1 || user.Content[0].CacheControl == nil {
		t.Fatalf("断点应落在这条 user 上: %+v", user)
	}
}

// TestAnthropicNoCacheWhenCapOff 端点没声明认 prompt_cache：一个 cache_control 都不发
// （旧请求体逐字节不变）。
func TestAnthropicNoCacheWhenCapOff(t *testing.T) {
	srv, rec := newAnthropicServer(t, `data: {"type":"message_stop"}`+"\n")
	c := cacheClient(t, srv.URL, false)

	s, err := c.Generate(context.Background(), toolLoopRequest())
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	_ = s.Close()

	if got := rec.body(0); strings.Contains(got, `"cache_control"`) {
		t.Fatalf("没声明能力却发了 cache_control: %s", got)
	}
}

// TestAnthropicCacheDowngradeOn400 端点不认这个字段时记一笔，此后不再发（D307 的老路子）。
//
// 判据只到「400/422 且错误文本点名 cache_control」：兼容端点对不认识的字段常常只回一句
// 「not permitted」，要求它同时出现「未知参数」措辞等于永远记不上，每轮白撞一次 400。
func TestAnthropicCacheDowngradeOn400(t *testing.T) {
	c := cacheClient(t, "http://127.0.0.1:1", true)
	if !c.wantPromptCache() {
		t.Fatalf("声明认 prompt_cache 时应该标断点")
	}
	c.noteCapFrom400(400, `{"error":{"message":"messages.0.content.1.cache_control: Extra inputs are not permitted"}}`,
		port.GenerateRequest{})
	if c.wantPromptCache() {
		t.Fatalf("400 点名 cache_control 后不该再标断点")
	}
	if !c.caps[port.ServerCapPromptCache] {
		t.Fatalf("不认名单没记上: %v", c.caps)
	}
	// 别的 400 与别的状态码不触发降级（persona 写错不该把缓存关掉）。
	c2 := cacheClient(t, "http://127.0.0.1:1", true)
	c2.noteCapFrom400(400, `{"error":{"message":"max_tokens: required"}}`, port.GenerateRequest{})
	c2.noteCapFrom400(500, `{"error":{"message":"cache_control broken"}}`, port.GenerateRequest{})
	if !c2.wantPromptCache() {
		t.Fatalf("无关的 400/500 不该关掉缓存断点")
	}
}
