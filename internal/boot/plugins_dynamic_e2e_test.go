package boot

// plugins_dynamic_e2e_test.go Tier-3 动态插件的 e2e 验收（dynamic-plugin-design.md §10，
// T5）：run() 真进程 + profile/plugins 目录里的 FaceSet 插件 + 假 LLM 脚本流，从 stdout
// 断言——
// ① 装载与管理面：/plugin 列出 plugins/dynamic 条目；
// ② 工具面：模型经短名（D358 末段唯一）调用插件工具，结果回填；
// ③ 命令面：渐进短名直达插件命令；
// ④ 运维：/plugin reload 摘要行；
// ⑤ 生命周期：disable 写回 config，重启后不自动启用（与 Tier-2 的 D31 恢复语义一致）；
// ⑥ 回归：空 plugins 目录的 profile 没有动态条目。

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

func TestRunDynamicPluginFullChain(t *testing.T) {
	llmSrv, _ := rawScriptServer(t, [][]string{
		{toolCallData("c1", "ping", `{}`)}, // 短名调用（D358：末段唯一即短名）
		{contentData("执行完成")},
	})
	dir := t.TempDir()
	writeConfig(t, dir, llmSrv.URL, "m")
	prof := filepath.Join(dir, "profiles", "default")
	writeDynPlugin(t, prof, "aqecho")

	var out bytes.Buffer
	stdin := "/plugin\n帮我调一下 ping\n/hello\n/plugin disable aqecho\n/quit\n"
	if code := run([]string{"-data", dir}, strings.NewReader(stdin), &out, io.Discard); code != 0 {
		t.Fatalf("code = %d, out = %q", code, out.String())
	}
	got := out.String()
	for _, want := range []string{
		"plugins/dynamic",  // ① 管理面：动态条目的来源/传输口径
		"[active] aqecho",  // ① 装载即按 config 缺省启用（键缺失 = 启用）
		"[tool ok]",        // ② 工具调用成功回填
		"pong",             // ② 插件工具的输出
		"hello from hello", // ③ 命令面：裸名直达插件命令，插件收到自己的声明名
		i18n.Tf("plugin.disabled", "name", "aqecho"), // ④ disable 的确认文案
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("stdout 缺 %q: %q", want, got)
		}
	}

	// ⑤ 重启：disable 已写回 config，动态插件保持停用。
	var out2 bytes.Buffer
	stdin2 := "/plugin\n/quit\n"
	if code := run([]string{"-data", dir}, strings.NewReader(stdin2), &out2, io.Discard); code != 0 {
		t.Fatalf("run2 code = %d, out = %q", code, out2.String())
	}
	got2 := out2.String()
	if !strings.Contains(got2, "[stopped] aqecho") {
		t.Fatalf("重启后 aqecho 应保持停用: %q", got2)
	}
	if strings.Contains(got2, "[active] aqecho") {
		t.Fatalf("重启后 aqecho 不应自动启用: %q", got2)
	}

	// ⑤b 再启用（写回 config）+ reload：换装摘要行出现，条目保持。
	var out3 bytes.Buffer
	stdin3 := "/plugin enable aqecho\n/plugin reload\n/quit\n"
	if code := run([]string{"-data", dir}, strings.NewReader(stdin3), &out3, io.Discard); code != 0 {
		t.Fatalf("run3 code = %d, out = %q", code, out3.String())
	}
	got3 := out3.String()
	// reload 摘要按 i18n 表拼（重载计数 1），不写死措辞。
	if !strings.Contains(got3, i18n.Tf("plugin.reload.done", "added", "0", "swapped", "1", "restored", "1")) {
		t.Fatalf("reload 摘要应含重载计数: %q", got3)
	}

	// ⑥ 目录删除 + reload：条目摘除，/plugin 不再显示。
	if err := os.RemoveAll(filepath.Join(prof, "plugins", "aqecho")); err != nil {
		t.Fatal(err)
	}
	var out4 bytes.Buffer
	stdin4 := "/plugin reload\n/plugin\n/quit\n"
	if code := run([]string{"-data", dir}, strings.NewReader(stdin4), &out4, io.Discard); code != 0 {
		t.Fatalf("run4 code = %d, out = %q", code, out4.String())
	}
	if got4 := out4.String(); strings.Contains(got4, "aqecho") {
		t.Fatalf("目录删除并 reload 后条目应摘除: %q", got4)
	}
}

// TestRunNoDynamicPluginsEmptyList 回归（§10.5）：默认构建 + 空 plugins 目录，动态条目
// 不出现；静态/二进制插件面不受影响。
func TestRunNoDynamicPluginsEmptyList(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, "http://127.0.0.1:1", "m") // 不发请求：stdin 只有 /plugin 与 /quit
	var out bytes.Buffer
	if code := run([]string{"-data", dir}, strings.NewReader("/plugin\n/quit\n"), &out, io.Discard); code != 0 {
		t.Fatalf("code = %d, out = %q", code, out.String())
	}
	if got := out.String(); strings.Contains(got, "dynamic") {
		t.Fatalf("空目录不该有动态条目: %q", got)
	}
}
