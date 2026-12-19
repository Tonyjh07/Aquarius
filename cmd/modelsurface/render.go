package main

import (
	"fmt"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/common/modeltext"
)

var categoryTitle = map[modeltext.Category]string{
	modeltext.CategoryPersona:  "人格与角色卡",
	modeltext.CategoryNote:     "说明与注记",
	modeltext.CategoryFence:    "注入围栏",
	modeltext.CategoryPrompt:   "提示词与内置模块",
	modeltext.CategoryContext:  "上下文管理",
	modeltext.CategoryCompact:  "压缩摘要",
	modeltext.CategoryTool:     "工具回执与占位",
	modeltext.CategoryMemory:   "记忆",
	modeltext.CategorySkill:    "技能注入",
	modeltext.CategoryJob:      "后台任务",
	modeltext.CategoryDelegate: "转交",
	modeltext.CategoryDiagram:  "图表修复",
	modeltext.CategoryWatch:    "观察器",
}

func render(entries []modeltext.Entry, tools []toolDoc, anns map[string]annotation) string {
	var b strings.Builder
	b.WriteString("# 模型面英文文案清单\n\n")
	b.WriteString("> 本文由 `go run ./cmd/modelsurface` 生成，不要手改。改动入口在 `internal/common/modeltext`\n")
	b.WriteString("> （原文与 key）与 `docs/model-surface/annotations.zh.yaml`（中文参考译文、可选说明与原文指纹）；\n")
	b.WriteString("> 设计、范围与门禁约定见主文档 [model-surface.md](../model-surface.md)。\n\n")
	fmt.Fprintf(&b, "- 固定文案：%d 条（`internal/common/modeltext.Catalog()`）\n", len(entries))
	fmt.Fprintf(&b, "- 内置工具声明：%d 个（遍历真实注册结果）\n\n", len(tools))
	b.WriteString("固定文案里的「原文」是代码里的常量或格式串，也就是模型实际读到的英文；\n")
	b.WriteString("`格式串` 标出含 `fmt` 占位符的条目。参考译文与「何时写入 / 为何写入」只供人读，不进运行时。\n\n")

	order := make([]modeltext.Category, 0)
	byCat := make(map[modeltext.Category][]modeltext.Entry)
	for _, e := range entries {
		if _, ok := byCat[e.Category]; !ok {
			order = append(order, e.Category)
		}
		byCat[e.Category] = append(byCat[e.Category], e)
	}

	b.WriteString("## 固定文案\n\n")
	for _, cat := range order {
		title := categoryTitle[cat]
		if title == "" {
			title = string(cat)
		}
		fmt.Fprintf(&b, "### %s（%s）\n\n", title, cat)
		for _, e := range byCat[cat] {
			a := anns[e.Key]
			fmt.Fprintf(&b, "#### `%s`\n\n", e.Key)
			fmt.Fprintf(&b, "- **类别**：`%s`\n", e.Category)
			if e.Format {
				b.WriteString("- **类型**：格式串（含 `fmt` 占位符）\n")
			} else {
				b.WriteString("- **类型**：常量\n")
			}
			b.WriteString("- **原文**：\n\n")
			writeBlock(&b, e.Text, "text")
			b.WriteString("- **参考译文**：\n\n")
			writeBlock(&b, strings.TrimRight(a.ZH, "\n"), "text")
			if a.When != "" {
				fmt.Fprintf(&b, "- **何时写入**：%s\n", a.When)
			}
			if a.Why != "" {
				fmt.Fprintf(&b, "- **为何写入**：%s\n", a.Why)
			}
			b.WriteString("\n")
		}
	}

	b.WriteString("## 内置工具声明\n\n")
	b.WriteString("> 工具声明取自 `toolbuiltin.New` 的真实注册结果与 `app.CompactTool`。\n")
	b.WriteString("> 这里的代表性依赖把按配置才注册的工具也一并列出；`delegate` 描述里的\n")
	b.WriteString("> `Available agents` 段在运行期按配置的代理清单生成，下面用占位代理展示这一段的形状。\n")
	b.WriteString("> `Spec.Describe` 是确认弹窗的用户面摘要（不进模型上下文），不列出。\n\n")
	for _, t := range tools {
		a := anns[toolKey(t.Name)]
		fmt.Fprintf(&b, "### `%s`\n\n", t.Name)
		fmt.Fprintf(&b, "- **风险档（Risk）**：`%s`\n", t.Risk)
		b.WriteString("- **描述原文**：\n\n")
		writeBlock(&b, t.Desc, "text")
		b.WriteString("- **参考译文**：\n\n")
		writeBlock(&b, strings.TrimRight(a.ZH, "\n"), "text")
		if a.When != "" {
			fmt.Fprintf(&b, "- **何时写入**：%s\n", a.When)
		}
		if a.Why != "" {
			fmt.Fprintf(&b, "- **为何写入**：%s\n", a.Why)
		}
		b.WriteString("- **参数 Schema**：\n\n")
		writeBlock(&b, strings.TrimRight(t.Schema, "\n"), "json")
		b.WriteString("\n")
	}
	return b.String()
}

func writeBlock(b *strings.Builder, body, lang string) {
	f := strings.Repeat("`", fenceLen(body))
	fmt.Fprintf(b, "%s%s\n%s\n%s\n\n", f, lang, body, f)
}

func fenceLen(s string) int {
	n := 3
	for strings.Contains(s, strings.Repeat("`", n)) {
		n++
	}
	return n
}
