package toolbuiltin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// 桌面操作的两个工具（§5.24）：读（Safe）与写（Confirm）分成两个工具，不是一个。
//
// 分开的理由是 Spec.Risk 是静态的：读树、截图不该被确认打断，点按钮必须确认。按工具拆，
// 第一版就不需要「按调用申报风险」这种新能力，授权粒度也就是工具本身。

// computerReadSpec 读工具的描述文本（工具描述进模型上下文，一律英文）。
const computerReadDescription = `Inspect the desktop of this computer and, when the target is a tree, read its elements.

Views:
- "apps": running applications that have visible windows (id, pid, window count).
- "windows": top-level windows, optionally limited to one app (id, title, screen rectangle in physical pixels, foreground/minimized flags).
- "tree": the element tree of one window as indented text lines. Each line is "- [id] role "name" value=… actions=…". Use the ids only with the snapshot id printed on the first line, and only until you read the tree again.
- "screenshot": capture the window and attach the image for you to look at.

Reading never changes anything and never needs confirmation. Element ids are opaque and expire: after any action that changes the window, read the tree again instead of reusing an id. Prefer the least disruptive action: invoke an element directly instead of clicking coordinates, and keep the window where it is.`

// computerActDescription 写工具的描述文本。
const computerActDescription = `Act on an element of a snapshot taken by computer_read.

Pass the snapshot id and element id exactly as printed by computer_read. Supported actions:
- "invoke": press a button, menu item or link.
- "setValue": replace the text of an input field (pass "value").

An id is only valid for the snapshot that printed it. If the window changed, the call fails with a stale-snapshot error — read the tree again rather than guessing coordinates. Every call needs confirmation.`

// computerRead 读桌面（Safe）：列应用、列窗口、读树、截图。
type computerRead struct {
	computer port.Computer
	blobs    port.AttachmentStore
	vision   bool
}

func (t *computerRead) Spec() tool.Spec {
	return tool.Spec{
		Name:        "computer_read",
		Description: computerReadDescription,
		Schema: jsonSchema(`{
			"type": "object",
			"properties": {
				"view": {"type": "string", "enum": ["apps", "windows", "tree", "screenshot"],
					"description": "what to read; defaults to \"apps\""},
				"app": {"type": "string", "description": "app id from view=apps, to limit view=windows to one app"},
				"window": {"type": "string", "description": "window id from view=windows; for view=tree it defaults to the foreground window"},
				"max_nodes": {"type": "integer", "description": "element limit for view=tree"},
				"max_chars": {"type": "integer", "description": "text limit in characters for view=tree"}
			}
		}`),
		Risk: tool.Safe,
	}
}

func (t *computerRead) Execute(ctx context.Context, call tool.Call) (tool.Result, error) {
	if err := ctx.Err(); err != nil {
		return tool.Result{}, err
	}
	var a struct {
		View     string `json:"view"`
		App      string `json:"app"`
		Window   string `json:"window"`
		MaxNodes int    `json:"max_nodes"`
		MaxChars int    `json:"max_chars"`
	}
	if err := decodeArgs(call, &a); err != nil {
		return tool.Result{}, err
	}
	if t.computer == nil {
		return tool.Result{}, errors.New("computer_read: desktop control is not available in this build")
	}
	view := strings.ToLower(strings.TrimSpace(a.View))
	if view == "" {
		view = "apps"
	}
	switch view {
	case "apps":
		apps, err := t.computer.Apps(ctx)
		if err != nil {
			return tool.Result{}, computerError("computer_read", err)
		}
		if len(apps) == 0 {
			return okResult(emptyEntries), nil
		}
		var b strings.Builder
		for i, app := range apps {
			if i > 0 {
				b.WriteByte('\n')
			}
			fmt.Fprintf(&b, "id=%s pid=%d windows=%d name=\"%s\"",
				app.ID, app.PID, app.Windows, cleanWindowTitle(app.Name))
		}
		return okResult(b.String()), nil
	case "windows":
		wins, err := t.computer.Windows(ctx, port.ComputerAppID(strings.TrimSpace(a.App)))
		if err != nil {
			return tool.Result{}, computerError("computer_read", err)
		}
		if len(wins) == 0 {
			return okResult(emptyEntries), nil
		}
		var b strings.Builder
		for i, w := range wins {
			if i > 0 {
				b.WriteByte('\n')
			}
			fmt.Fprintf(&b, "id=%s app=%s rect=%d,%d,%d,%d%s%s title=\"%s\"",
				w.ID, strconv.Quote(w.App), w.Bounds.Left, w.Bounds.Top, w.Bounds.Right, w.Bounds.Bottom,
				foregroundTag(w.Foreground), minimizedTag(w.Minimized), cleanWindowTitle(w.Title))
		}
		return okResult(b.String()), nil
	case "tree":
		snap, err := t.computer.Snapshot(ctx, port.ComputerSnapshotRequest{
			Window:   port.ComputerWindowID(strings.TrimSpace(a.Window)),
			MaxNodes: a.MaxNodes,
			MaxChars: a.MaxChars,
		})
		if err != nil {
			return tool.Result{}, computerError("computer_read", err)
		}
		head := fmt.Sprintf("snapshot=%s window=%s nodes=%d", snap.ID, snap.Window, snap.Nodes)
		if snap.Title != "" {
			head += fmt.Sprintf(" title=\"%s\"", cleanWindowTitle(snap.Title))
		}
		if snap.Truncated {
			head += " truncated=true (raise max_nodes or read a narrower window)"
		}
		return okResult(head + "\n" + snap.Text), nil
	case "screenshot":
		return t.screenshot(ctx, strings.TrimSpace(a.Window))
	}
	return tool.Result{}, fmt.Errorf(`view must be one of "apps", "windows", "tree", "screenshot", got %q`, a.View)
}

// screenshot 抓一个窗口并按附件通道回给模型（与 screen_capture 同一条路）。
func (t *computerRead) screenshot(ctx context.Context, window string) (tool.Result, error) {
	if window == "" {
		return tool.Result{}, errors.New("view=screenshot needs a window id from view=windows")
	}
	if !t.vision {
		return tool.Result{}, errors.New("computer_read: the current model does not accept image input")
	}
	if t.blobs == nil {
		return tool.Result{}, errors.New("computer_read: image input is not available in this build")
	}
	img, err := t.computer.Screenshot(ctx, port.ComputerWindowID(window))
	if err != nil {
		return tool.Result{}, computerError("computer_read", err)
	}
	data, w, h, scaled, err := fitPNG(img)
	if err != nil {
		return tool.Result{}, err
	}
	ref, err := t.blobs.Put(ctx, bytes.NewReader(data), "image/png", "window.png")
	if err != nil {
		return tool.Result{}, fmt.Errorf("store screenshot: %w", err)
	}
	out := fmt.Sprintf("captured window %s (%dx%d", window, w, h)
	if scaled {
		out += fmt.Sprintf(", scaled down from %dx%d", img.Width, img.Height)
	}
	out += "); the image itself is provided with this result."
	return tool.Result{
		OK:     true,
		Output: out,
		Images: []tool.ImageRef{{Hash: ref.Hash, MIME: ref.MIME, Name: ref.Name, Size: ref.Size}},
	}, nil
}

// computerAct 对快照里的元素发动作（Confirm）。
type computerAct struct{ computer port.Computer }

func (t *computerAct) Spec() tool.Spec {
	return tool.Spec{
		Name:        "computer_act",
		Description: computerActDescription,
		Schema: jsonSchema(`{
			"type": "object",
			"properties": {
				"snapshot": {"type": "string", "description": "snapshot id printed by computer_read view=tree"},
				"element": {"type": "string", "description": "element id from that snapshot"},
				"action": {"type": "string", "enum": ["invoke", "setValue"], "description": "what to do with the element"},
				"value": {"type": "string", "description": "new text, for action=setValue"}
			},
			"required": ["snapshot", "element", "action"]
		}`),
		Risk:     tool.Confirm,
		Describe: describeComputerAct,
	}
}

// describeComputerAct 确认摘要：让用户看清要按的是哪个元素（不是一串裸参数）。
func describeComputerAct(args json.RawMessage) string {
	var a struct {
		Element string `json:"element"`
		Action  string `json:"action"`
		Value   string `json:"value"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return ""
	}
	switch a.Action {
	case port.ActSetValue:
		return fmt.Sprintf("set %s to %q", a.Element, truncateForPrompt(a.Value))
	case port.ActInvoke:
		return fmt.Sprintf("invoke %s", a.Element)
	}
	return fmt.Sprintf("%s %s", a.Action, a.Element)
}

func (t *computerAct) Execute(ctx context.Context, call tool.Call) (tool.Result, error) {
	if err := ctx.Err(); err != nil {
		return tool.Result{}, err
	}
	var a struct {
		Snapshot string  `json:"snapshot"`
		Element  string  `json:"element"`
		Action   string  `json:"action"`
		Value    *string `json:"value"`
	}
	if err := decodeArgs(call, &a); err != nil {
		return tool.Result{}, err
	}
	if t.computer == nil {
		return tool.Result{}, errors.New("computer_act: desktop control is not available in this build")
	}
	if strings.TrimSpace(a.Snapshot) == "" || strings.TrimSpace(a.Element) == "" {
		return tool.Result{}, errors.New("computer_act needs both a snapshot id and an element id from computer_read")
	}
	var arg json.RawMessage
	switch a.Action {
	case port.ActInvoke:
		if a.Value != nil {
			return tool.Result{}, errors.New(`action "invoke" takes no value`)
		}
	case port.ActSetValue:
		if a.Value == nil {
			return tool.Result{}, errors.New(`action "setValue" needs a value`)
		}
		raw, err := json.Marshal(*a.Value)
		if err != nil {
			return tool.Result{}, fmt.Errorf("computer_act: encode value: %w", err)
		}
		arg = raw
	default:
		return tool.Result{}, fmt.Errorf(`action must be "invoke" or "setValue", got %q`, a.Action)
	}
	res, err := t.computer.Act(ctx, port.ComputerSnapshotID(a.Snapshot), port.ComputerElementID(a.Element), a.Action, arg)
	if err != nil {
		return tool.Result{}, computerError("computer_act", err)
	}
	out := fmt.Sprintf("%s on element %s (snapshot %s)", a.Action, a.Element, a.Snapshot)
	if res.ForegroundChanged {
		out += "; the foreground window changed, so the window you were reading may no longer be in front"
	}
	if res.Note != "" {
		out += "; " + res.Note
	}
	return okResult(out), nil
}

// minimizedTag 清单里的最小化标记。
func minimizedTag(min bool) string {
	if min {
		return " minimized"
	}
	return ""
}

// truncateForPrompt 确认摘要里的长文本：只留能认出「要写什么」的前若干字符。
func truncateForPrompt(s string) string {
	const limit = 60
	r := []rune(s)
	if len(r) <= limit {
		return s
	}
	return string(r[:limit]) + "…"
}

// computerError 把端口哨兵错误翻成给模型的可行动提示（英文）。
//
// 关键的一条是 stale snapshot：不回退成坐标点击，也不让模型猜——直接让它重读。
func computerError(toolName string, err error) error {
	switch {
	case errors.Is(err, port.ErrComputerUnsupported):
		return fmt.Errorf("%s: desktop control is not supported on this platform", toolName)
	case errors.Is(err, port.ErrComputerNoDesktop):
		return fmt.Errorf("%s: this session has no interactive desktop (a service or disconnected session); there is nothing to control", toolName)
	case errors.Is(err, port.ErrComputerLocked):
		return fmt.Errorf("%s: the desktop is locked; ask the user to unlock it", toolName)
	case errors.Is(err, port.ErrComputerPermission):
		return fmt.Errorf("%s: the operating system denied access to that window (it may need administrator rights)", toolName)
	case errors.Is(err, port.ErrComputerStaleSnapshot):
		return fmt.Errorf("%s: that element id belongs to an older snapshot; read the tree again", toolName)
	case errors.Is(err, port.ErrComputerWindowChanged):
		return fmt.Errorf("%s: the window changed or closed; read the tree again", toolName)
	case errors.Is(err, port.ErrComputerSelf):
		return fmt.Errorf("%s: the target is this process itself; pick another window", toolName)
	case errors.Is(err, port.ErrComputerUnresponsive):
		return fmt.Errorf("%s: the target did not respond in time; it may be busy or hung", toolName)
	}
	return fmt.Errorf("%s: %w", toolName, err)
}
