package toolbuiltin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"strconv"
	"strings"

	xdraw "golang.org/x/image/draw"

	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// 桌面操作的两个工具（§5.24）：读（Safe）与写（Confirm）分成两个工具，不是一个。
// 分开的理由是 Spec.Risk 是静态的：读树、截图不该被确认打断，点按钮必须确认。按工具拆，
// 第一版就不需要「按调用申报风险」这种新能力，授权粒度也就是工具本身。

// maxCaptureEdge 截图长边上限：超过就按比例缩小再编码，
// 避免一张 4K 截图把上下文吃掉小半（规则同 file_read 的图片上限）。
const maxCaptureEdge = 1600

// windowTitleChars 窗口标题在清单里的字符上限：标题是用户数据，可能很长，
// 清单只用于「认出是哪个窗口」，不需要全文。
const windowTitleChars = 120

func computerReadDescription(caps port.ComputerCapabilities) string {
	lines := []string{
		"Inspect the desktop of this computer without changing anything.",
		"",
		"Views:",
		`- "apps": running applications with visible windows (id, pid, window count).`,
		`- "windows": visible top-level windows (id, app, title, screen rectangle in physical pixels, foreground and minimized flags); pass "app" to limit the list to one application.`,
	}
	if caps.Accessibility {
		lines = append(lines,
			`- "tree": the element tree of one window as indented text lines like "- [e1] Button \"OK\" actions=invoke"; ids are opaque and valid only in the snapshot that printed them.`,
		)
	}
	if caps.ScreenRecording {
		lines = append(lines,
			`- "screenshot": capture and attach an image for you to look at; it captures the foreground window by default, a window id from view=windows, or the whole desktop when window is "screen".`,
		)
	}
	lines = append(lines, "")
	if caps.Accessibility {
		lines = append(lines,
			`For "tree", omit "window" to read the foreground window; when a window changes or a call reports a stale snapshot, read the tree again instead of relying on old ids.`,
		)
	}
	if caps.ScreenRecording {
		lines = append(lines,
			`For "screenshot", long edges are scaled down to 1600 pixels; prefer capturing a single window and keep it where it is.`,
		)
	}
	return strings.Join(lines, "\n")
}

func computerReadSchema(caps port.ComputerCapabilities) json.RawMessage {
	views := []string{"apps", "windows"}
	if caps.Accessibility {
		views = append(views, "tree")
	}
	if caps.ScreenRecording {
		views = append(views, "screenshot")
	}
	enumParts := make([]string, len(views))
	for i, v := range views {
		enumParts[i] = strconv.Quote(v)
	}
	windowDesc := "window id from view=windows"
	switch {
	case caps.Accessibility && caps.ScreenRecording:
		windowDesc += `; for view=tree or view=screenshot omit it for the foreground window, or pass "screen" for view=screenshot to capture the whole desktop`
	case caps.Accessibility:
		windowDesc += "; for view=tree omit it for the foreground window"
	case caps.ScreenRecording:
		windowDesc += `; for view=screenshot omit it for the foreground window, or pass "screen" to capture the whole desktop`
	}
	return jsonSchema(fmt.Sprintf(`{
		"type": "object",
		"properties": {
			"view": {"type": "string", "enum": [%s],
				"description": "what to read; defaults to \"apps\""},
			"app": {"type": "string", "description": "app id from view=apps, to limit view=windows to one app"},
			"window": {"type": "string", "description": %s},
			"max_nodes": {"type": "integer", "description": "element limit for view=tree"},
			"max_chars": {"type": "integer", "description": "text limit in characters for view=tree"}
		}
	}`, strings.Join(enumParts, ", "), strconv.Quote(windowDesc)))
}

// computerRead 读桌面（Safe）：列应用、列窗口、读树、截图。
type computerRead struct {
	computer port.Computer
	blobs    port.AttachmentStore
	vision   bool
	caps     port.ComputerCapabilities
}

func (t *computerRead) Spec() tool.Spec {
	return tool.Spec{
		Name:        "computer_read",
		Description: computerReadDescription(t.caps),
		Schema:      computerReadSchema(t.caps),
		Risk:        tool.Safe,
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
		if !t.caps.Accessibility {
			return tool.Result{}, errors.New("computer_read: reading the element tree is not available on this computer")
		}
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
		if !t.caps.ScreenRecording {
			return tool.Result{}, errors.New("computer_read: screen capture is not available on this computer")
		}
		return t.screenshot(ctx, strings.TrimSpace(a.Window))
	}
	return tool.Result{}, fmt.Errorf(`view must be one of "apps", "windows", "tree", "screenshot", got %q`, a.View)
}

// screenshot 抓前台窗口、整桌面或指定窗口，并按附件通道回给模型。
func (t *computerRead) screenshot(ctx context.Context, window string) (tool.Result, error) {
	if !t.vision {
		return tool.Result{}, errors.New("computer_read: the current model does not accept image input")
	}
	if t.blobs == nil {
		return tool.Result{}, errors.New("computer_read: image input is not available in this build")
	}
	var (
		img  port.Image
		what string
		name string
		err  error
	)
	switch {
	case window == "":
		wins, werr := t.computer.Windows(ctx, "")
		if werr != nil {
			return tool.Result{}, computerError("computer_read", werr)
		}
		var fg *port.ComputerWindow
		for i := range wins {
			if wins[i].Foreground {
				fg = &wins[i]
				break
			}
		}
		if fg == nil {
			return tool.Result{}, errors.New(`computer_read: no foreground window; pass a window id or "screen"`)
		}
		img, err = t.computer.Screenshot(ctx, fg.ID)
		what, name = "the foreground window", "window.png"
	case strings.EqualFold(window, "screen"):
		img, err = t.computer.Screen(ctx)
		what, name = "the whole desktop", "screen.png"
	default:
		img, err = t.computer.Screenshot(ctx, port.ComputerWindowID(window))
		what, name = "window "+window, "window.png"
	}
	if err != nil {
		return tool.Result{}, computerError("computer_read", err)
	}
	data, w, h, scaled, err := fitPNG(img)
	if err != nil {
		return tool.Result{}, err
	}
	ref, err := t.blobs.Put(ctx, bytes.NewReader(data), "image/png", name)
	if err != nil {
		return tool.Result{}, fmt.Errorf("computer_read: store screenshot: %w", err)
	}
	out := fmt.Sprintf("captured %s (%dx%d", what, w, h)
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

// fitPNG 解码抓屏结果，长边超过 maxCaptureEdge 时按比例缩小，再编码 PNG。
// 返回值里的 w/h 是最终尺寸，scaled 表示是否缩过（回填里说明原始尺寸）。
func fitPNG(img port.Image) (data []byte, w, h int, scaled bool, err error) {
	src, err := png.Decode(bytes.NewReader(img.Data))
	if err != nil {
		return nil, 0, 0, false, fmt.Errorf("computer_read: decode capture: %w", err)
	}
	b := src.Bounds()
	w, h = b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil, 0, 0, false, fmt.Errorf("computer_read: the capture is empty (%dx%d)", w, h)
	}
	if longest := max(w, h); longest > maxCaptureEdge {
		scale := float64(maxCaptureEdge) / float64(longest)
		nw := max(1, int(float64(w)*scale+0.5))
		nh := max(1, int(float64(h)*scale+0.5))
		dst := image.NewRGBA(image.Rect(0, 0, nw, nh))
		xdraw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, b, xdraw.Src, nil)
		src, w, h, scaled = dst, nw, nh, true
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, src); err != nil {
		return nil, 0, 0, false, fmt.Errorf("computer_read: encode png: %w", err)
	}
	return buf.Bytes(), w, h, scaled, nil
}

func foregroundTag(fg bool) string {
	if fg {
		return " foreground"
	}
	return ""
}

// minimizedTag 清单里的最小化标记。
func minimizedTag(min bool) string {
	if min {
		return " minimized"
	}
	return ""
}

// cleanWindowTitle 把标题里的换行/控制字符压成空格，并按字符数截断
// （窗口标题是用户数据，可能带引号与换行，不能直接拼进清单）。
func cleanWindowTitle(s string) string {
	var b strings.Builder
	n := 0
	prevSpace := false
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			r = ' '
		} else if r == '"' {
			r = '\'' // 清单里用双引号包标题，标题自己的双引号换成单引号
		}
		if r == ' ' {
			if prevSpace {
				continue
			}
			prevSpace = true
		} else {
			prevSpace = false
		}
		if n >= windowTitleChars {
			b.WriteString("...")
			break
		}
		b.WriteRune(r)
		n++
	}
	return b.String()
}

// computerActDescription 写工具的描述文本。
const computerActDescription = `Act on an element of a snapshot taken by computer_read.

Pass the snapshot id and element id exactly as printed by computer_read. Supported actions:
- "invoke": press a button, menu item or link.
- "setValue": replace the text of an input field (pass "value").

An id is only valid for the snapshot that printed it. If the window changed, the call fails with a stale-snapshot error — read the tree again rather than guessing coordinates.`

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
		if errors.Is(err, port.ErrComputerUnresponsive) {
			// 看门狗只让调用方止损，已经发出的 COM 调用无法收回：动作可能仍会兑现。
			return tool.Result{}, errors.New("computer_act: the target did not respond in time; the action may still be carried out later — read the tree again before retrying")
		}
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
