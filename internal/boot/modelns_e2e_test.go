package boot

// D382 端到端：`/model provider/model` 之后请求真的打到那一家。

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

// TestRunModelNamespaceSwitchE2E 两家 provider 各配一个**同名**模型 shared：来回切三轮，
// 每轮的请求都要落在对应的端点上，而模型名始终是 shared（前缀归路由，不进请求体）。
// 同时验证写回：最后一次切到 b，config 里 primary 与 name 一起变。
func TestRunModelNamespaceSwitchE2E(t *testing.T) {
	srvA, reqsA := scriptServer(t, []string{"A 的第一答", "A 的第二答"})
	srvB, reqsB := scriptServer(t, []string{"B 的回答"})
	dir := t.TempDir()
	prof := writeProfileLayout(t, dir, fmt.Sprintf(`{
  "model": {"providers":[
      {"name":"a","base_url":%q,"keys":[{"api_key":"secret:X"}],"models":[{"name":"shared"}]},
      {"name":"b","base_url":%q,"keys":[{"api_key":"secret:X"}],"models":[{"name":"shared"}]}],
    "primary":"a","name":"shared"},
  "ui": {"kind":"repl"},
  "limits": {"max_turns": 8, "max_context_tokens": 64000, "tool_output_chars": 20000, "tool_timeout_sec": 60}
}`, srvA.URL, srvB.URL))
	t.Setenv("X", "k")

	var out bytes.Buffer
	in := strings.NewReader("hi\n/model b/shared\nhi2\n/model a/shared\nhi3\n/model b/shared\n/quit\n")
	if code := run([]string{"-data", dir}, in, &out, io.Discard); code != 0 {
		t.Fatalf("code = %d, out = %q", code, out.String())
	}
	got := out.String()
	// 三轮回执与回答：A → B → A，最后一轮之前切到 b。
	for _, want := range []string{"A 的第一答", "B 的回答", "A 的第二答",
		i18n.Tf("model.switched", "model", "b/shared")} {
		if !strings.Contains(got, want) {
			t.Fatalf("stdout 缺 %q: %q", want, got)
		}
	}
	if reqsA.len() != 2 || reqsB.len() != 1 {
		t.Fatalf("请求分布 a/b = %d/%d, want 2/1（切到 b 的那轮该打到 b）", reqsA.len(), reqsB.len())
	}
	// 前缀在路由层剥掉：请求体里的模型名是共享的那个，没有 `b/`。
	for _, r := range reqsB.all() {
		if m := string(r.body); !strings.Contains(m, `"model":"shared"`) {
			t.Fatalf("b 收到的请求模型名不对: %.200s", m)
		}
	}

	// CFGSC：最后一次切换落在**会话**里（provider 前缀带上，切回来时才知道发哪儿），
	// config 的 primary/name 保持启动值——那条命令不再改部署配置。
	if got := sessionSettingsFromDisk(t, prof)["model"]; got != "b/shared" {
		t.Fatalf("会话里的 model = %v, want b/shared", got)
	}
	data, err := os.ReadFile(filepath.Join(prof, "config.json"))
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	var back map[string]any
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatalf("config 不是合法 JSON: %v", err)
	}
	model := back["model"].(map[string]any)
	if model["primary"] != "a" || model["name"] != "shared" {
		t.Fatalf("primary/name = %v/%v, want a/shared（config 不该被会话级切换改动）", model["primary"], model["name"])
	}
	// 其余 provider 的声明不能被这次切换改掉。
	provs, _ := model["providers"].([]any)
	if len(provs) != 2 {
		t.Fatalf("providers 被改坏: %v", provs)
	}
}

// TestRunModelNamespaceBareSlashE2E 斜杠前那段不是 provider：整串当模型名，并明说
// 一句——否则用户会以为自己切到了那一家。
func TestRunModelNamespaceBareSlashE2E(t *testing.T) {
	srv, reqs := scriptServer(t, []string{"答"})
	dir := t.TempDir()
	writeProfileLayout(t, dir, fmt.Sprintf(`{
  "model": {"providers":[{"name":"a","base_url":%q,"keys":[{"api_key":"secret:X"}],"models":[{"name":"mA"}]}],"name":"mA"},
  "ui": {"kind":"repl"},
  "limits": {"max_turns": 8, "max_context_tokens": 64000, "tool_output_chars": 20000, "tool_timeout_sec": 60}
}`, srv.URL))
	t.Setenv("X", "k")

	var out bytes.Buffer
	if code := run([]string{"-data", dir}, strings.NewReader("/model openrouter/llama-3\nhi\n/quit\n"), &out, io.Discard); code != 0 {
		t.Fatalf("code = %d, out = %q", code, out.String())
	}
	got := out.String()
	if !strings.Contains(got, i18n.Tf("model.slash_bare", "name", "openrouter/llama-3")) {
		t.Fatalf("stdout 缺「按裸名处理」的说明: %q", got)
	}
	if reqs.len() != 1 {
		t.Fatalf("llm requests = %d, want 1", reqs.len())
	}
	if m := string(reqs.at(0).body); !strings.Contains(m, `"model":"openrouter/llama-3"`) {
		t.Fatalf("整串应原样作为模型名发出去: %.200s", m)
	}
}
