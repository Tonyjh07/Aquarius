package main

import (
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/common/modeltext"
)

func TestValidateAcceptance(t *testing.T) {
	entries := []modeltext.Entry{
		{Key: "note.plain", Category: modeltext.CategoryNote, Text: "Branch note"},
		{Key: "note.fmt", Category: modeltext.CategoryNote, Text: "Hello %s: %d", Format: true},
	}
	tools := []toolDoc{{Name: "demo", Desc: "Run a demo."}}
	anns := map[string]annotation{
		"note.plain":    {Source: sourceHash("Branch note"), ZH: "分支说明"},
		"note.fmt":      {Source: sourceHash("Hello %s: %d"), ZH: "你好 %[2]d：%[1]s"},
		toolKey("demo"): {Source: sourceHash("Run a demo."), ZH: "运行示例。"},
	}
	if errs := validate(entries, tools, anns); len(errs) != 0 {
		t.Fatalf("完整旁表不该报错：%v", errs)
	}
}

func TestValidateCatchesDrift(t *testing.T) {
	entries := []modeltext.Entry{
		{Key: "note.plain", Category: modeltext.CategoryNote, Text: "Branch note"},
		{Key: "note.fmt", Category: modeltext.CategoryNote, Text: "Hello %s: %d", Format: true},
	}
	tools := []toolDoc{{Name: "demo", Desc: "Run a demo."}}
	base := func() map[string]annotation {
		return map[string]annotation{
			"note.plain":    {Source: sourceHash("Branch note"), ZH: "分支说明"},
			"note.fmt":      {Source: sourceHash("Hello %s: %d"), ZH: "你好 %s：%d"},
			toolKey("demo"): {Source: sourceHash("Run a demo."), ZH: "运行示例。"},
		}
	}
	cases := []struct {
		name string
		mut  func(map[string]annotation)
		want string
	}{
		{"缺译文条目", func(m map[string]annotation) { delete(m, "note.plain") }, "旁表缺这条"},
		{"空 zh", func(m map[string]annotation) {
			a := m["note.plain"]
			a.ZH = "  "
			m["note.plain"] = a
		}, "zh 为空"},
		{"指纹不符", func(m map[string]annotation) {
			a := m["note.plain"]
			a.Source = sourceHash("old text")
			m["note.plain"] = a
		}, "原文指纹不符"},
		{"占位符不一致", func(m map[string]annotation) {
			a := m["note.fmt"]
			a.ZH = "你好 %s：%s 个"
			m["note.fmt"] = a
		}, "占位符与原文不一致"},
		{"工具描述指纹不符", func(m map[string]annotation) {
			a := m[toolKey("demo")]
			a.Source = sourceHash("Run an older demo.")
			m[toolKey("demo")] = a
		}, "原文指纹不符"},
		{"孤儿键", func(m map[string]annotation) {
			m["note.gone"] = annotation{Source: sourceHash("x"), ZH: "已删除"}
		}, "不在 catalog 或工具清单里"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := base()
			c.mut(m)
			errs := validate(entries, tools, m)
			joined := strings.Join(errs, "\n")
			if !strings.Contains(joined, c.want) {
				t.Fatalf("错误里应有 %q，得到：\n%s", c.want, joined)
			}
		})
	}
}

func TestWhenWhyOptional(t *testing.T) {
	entries := []modeltext.Entry{{Key: "note.plain", Category: modeltext.CategoryNote, Text: "Branch note"}}
	anns := map[string]annotation{
		"note.plain": {Source: sourceHash("Branch note"), ZH: "分支说明"},
	}
	if errs := validate(entries, nil, anns); len(errs) != 0 {
		t.Fatalf("when/why 缺失不应失败：%v", errs)
	}
}

func TestPlaceholdersResolveArgSlots(t *testing.T) {
	en := placeholders("Hello %s: %d")
	zh := placeholders("你好 %[2]d：%[1]s")
	if strings.Join(en, ",") != strings.Join(zh, ",") {
		t.Fatalf("换语序但实参槽位一致时应等价：en=%v zh=%v", en, zh)
	}
	if strings.Join(en, ",") == strings.Join(placeholders("你好 %s：%s"), ",") {
		t.Fatalf("格式动词类型不同不该等价")
	}
	if got := placeholders("100%% ok"); len(got) != 0 {
		t.Fatalf("转义百分号不该被当占位符：%v", got)
	}
}

func TestAckLineOnlyUpdatesTargetKey(t *testing.T) {
	src := "entries:\n" +
		"  # 说明保留\n" +
		"  a.key:\n" +
		"    source: \"sha256:old-a\"\n" +
		"    zh: \"甲\"\n" +
		"  b.key:\n" +
		"    source: \"sha256:old-b\"\n" +
		"    zh: \"乙\"\n"
	got, ok := ackLine(src, "a.key", "sha256:new-a")
	if !ok {
		t.Fatal("找不到 a.key")
	}
	if !strings.Contains(got, "    source: \"sha256:new-a\"") {
		t.Fatalf("目标指纹没更新：\n%s", got)
	}
	if !strings.Contains(got, "    source: \"sha256:old-b\"") {
		t.Fatalf("别的条目被改了：\n%s", got)
	}
	if !strings.Contains(got, "  # 说明保留\n") || !strings.Contains(got, "    zh: \"甲\"") {
		t.Fatalf("注释或译文被破坏：\n%s", got)
	}
}

func TestWithExistingMarkerPreserved(t *testing.T) {
	old := "# 标题\n<!-- docs-sync: 2026-12-18 @ abcdef1 -->\n\n> 旧内容\n"
	gen := "# 标题\n\n> 新内容\n"
	out := withExistingMarker(gen, old)
	if !strings.Contains(out, "<!-- docs-sync: 2026-12-18 @ abcdef1 -->") {
		t.Fatalf("标记应保留：\n%s", out)
	}
	if stripMarker(out) != gen {
		t.Fatalf("去标记后应与生成内容一致：\n%s", stripMarker(out))
	}
}

func TestHardWrapLines(t *testing.T) {
	bad := []string{
		"First line\nsecond line starts on the next line",
		"First line,\nsecond line starts on the next line",
		"First line without stop\nnext line",
	}
	for _, text := range bad {
		if got := hardWrapLines(text); len(got) != 1 || got[0] != 1 {
			t.Errorf("hardWrapLines(%q) = %v, want [1]", text, got)
		}
	}
	good := []string{
		"First sentence.\nSecond sentence.",
		"- first item\n- second item",
		"A heading:\nsecond line starts with a word",
		"Parenthetical (done)\nnext line",
		"Line one\n\n-line",
	}
	for _, text := range good {
		if got := hardWrapLines(text); len(got) != 0 {
			t.Errorf("hardWrapLines(%q) = %v, want none", text, got)
		}
	}
}

func TestCollectToolsCoversRegistry(t *testing.T) {
	got := make(map[string]bool)
	for _, td := range collectTools() {
		got[td.Name] = true
	}
	for _, name := range []string{
		"memory_list", "job_run", "watch_start", "ask_user", "web_search", "skill",
		"computer_read", "computer_act", "host_help", "delegate", "context_compact",
	} {
		if !got[name] {
			t.Errorf("披露清单缺工具 %s", name)
		}
	}
}
