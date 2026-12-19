package uigui

// MCP server 声明的动作面（v1.2.0）：按钮分发、草稿组装、表单值的读写。
//
// 动作一律异步（mcpAsync）：新增与保存都要拨号，最长十几秒；同步调会冻住次窗。删除虽然
// 只是写盘 + 断开，也走同一条通道——同一页的两类动作各用一套等待模型，只会让人猜
// 「为什么这个按钮卡、那个不卡」。

import (
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

// dispatchMCPAction MCP 区按钮分发（key = "m:<名字>:<动作>"，新增是 "m::add"）。
// 名字里允许出现冒号以外的一切；按**首个与末个**冒号切，避免把动作串进名字。
func (u *UI) dispatchMCPAction(f *settingsForm, key string) {
	rest := strings.TrimPrefix(key, "m:")
	i := strings.LastIndex(rest, ":")
	if i < 0 {
		return
	}
	name, act := rest[:i], rest[i+1:]
	switch act {
	case "edit":
		if f.mcpOpen == name {
			f.mcpOpen = ""
		} else {
			f.mcpOpen = name
			f.mcpFormFor(name) // 展开即按快照预填
		}
	case "save":
		draft := f.mcpFormFor(name).draft(name)
		u.mcpAsync(f, func() (string, error) {
			if err := f.mcp.Update(name, draft); err != nil {
				return "", err
			}
			return i18n.T("ui.page.mcp.saved"), nil
		})
	case "probe":
		draft := f.mcpFormFor(name).draft(name)
		u.probeMCP(f, draft)
	case "del":
		f.mcpConfirm = name
	case "delyes":
		f.mcpConfirm = ""
		u.mcpAsync(f, func() (string, error) {
			if err := f.mcp.Remove(name); err != nil {
				return "", err
			}
			if f.mcpOpen == name {
				f.mcpOpen = ""
			}
			delete(f.mcpForms, name)
			return i18n.Tf("ui.page.mcp.removed", "name", name), nil
		})
	case "delno":
		f.mcpConfirm = ""
	case "add":
		f.addMCP(u)
	}
}

// addMCP 新增区提交：名字 + 传输方式 + 命令行（或端点地址）。
//
// 命令行原文整条交给装配根拆——引号规则（含空白的参数加双引号、Windows 路径里的反斜杠
// 不吞）在那边已经有一份，界面再写一遍就多了一处会跟它分家的地方。
func (f *settingsForm) addMCP(u *UI) {
	name := strings.TrimSpace(f.mcpAddN.Text())
	transport := f.mcpAddT.value()
	launch := strings.TrimSpace(f.mcpAddC.Text())
	draft := ServerDraft{Name: name, Transport: transport}
	if transport == "streamable-http" {
		draft.URL = launch
	} else {
		draft.Launch = launch
	}
	u.mcpAsync(f, func() (string, error) {
		if err := f.mcp.Add(draft); err != nil {
			return "", err
		}
		f.mcpAddN.SetText("")
		f.mcpAddC.SetText("")
		f.mcpOpen = name // 加完直接展开：参数 / 环境变量这些还没填
		f.mcpFormFor(name)
		return i18n.Tf("ui.page.mcp.added", "name", name), nil
	})
}

// probeMCP 用草稿测一次连通：草稿从表单现取，所以测的就是屏幕上这份，不是盘上那份。
func (u *UI) probeMCP(f *settingsForm, draft ServerDraft) {
	u.mcpAsync(f, func() (string, error) {
		res, err := f.mcp.Probe(draft)
		if err != nil {
			return "", err
		}
		return i18n.Tf("ui.page.mcp.probe_ok", "n", len(res.Tools), "p", res.Prompts), nil
	})
}

// splitLines 多行档 → 字符串表（去空行与首尾空白；顺序即用户输入顺序）。
func splitLines(text string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		if s := strings.TrimSpace(line); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// parseLines 多行 KEY=VALUE → 表（忽略空行与没有等号的行；键去空白，值保留原样——
// 值里可能有空格或等号）。
func parseLines(text string) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		if k = strings.TrimSpace(k); k == "" {
			continue
		}
		out[k] = strings.TrimSpace(v)
	}
	if len(out) == 0 {
		return nil // nil = 不写这个键（与 config 的 omitempty 同口径）
	}
	return out
}

// splitList 逗号分隔 → 字符串表（中英文逗号都认；去空白、丢空项）。
func splitList(text string) []string {
	fields := strings.FieldsFunc(text, func(r rune) bool {
		return r == ',' || r == '，'
	})
	var out []string
	for _, s := range fields {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}
