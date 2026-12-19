package toolbuiltin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// fakeComputer 一份可控的桌面实现：能力面与返回值由测试摆。
type fakeComputer struct {
	caps port.ComputerCapabilities
	apps []port.ComputerApp
	wins []port.ComputerWindow
	snap port.ComputerSnapshot

	appsErr       error
	windowsErr    error
	snapErr       error
	actErr        error
	screenErr     error
	screenshotErr error

	screen       port.Image
	windowImages map[port.ComputerWindowID]port.Image

	screenCalls       int
	screenshotCalls   int
	lastScreenshotWin port.ComputerWindowID
	lastApp           port.ComputerAppID
	lastSnapReq       port.ComputerSnapshotRequest
	lastAction        string
	lastArg           json.RawMessage
}

func (f *fakeComputer) Capabilities() port.ComputerCapabilities { return f.caps }

func (f *fakeComputer) Apps(context.Context) ([]port.ComputerApp, error) {
	return f.apps, f.appsErr
}

func (f *fakeComputer) Windows(_ context.Context, app port.ComputerAppID) ([]port.ComputerWindow, error) {
	f.lastApp = app
	if f.windowsErr != nil {
		return nil, f.windowsErr
	}
	return f.wins, nil
}

func (f *fakeComputer) Snapshot(_ context.Context, req port.ComputerSnapshotRequest) (port.ComputerSnapshot, error) {
	f.lastSnapReq = req
	if f.snapErr != nil {
		return port.ComputerSnapshot{}, f.snapErr
	}
	return f.snap, nil
}

func (f *fakeComputer) Act(_ context.Context, _ port.ComputerSnapshotID, _ port.ComputerElementID, action string, arg json.RawMessage) (port.ComputerActResult, error) {
	f.lastAction, f.lastArg = action, arg
	if f.actErr != nil {
		return port.ComputerActResult{}, f.actErr
	}
	return port.ComputerActResult{}, nil
}

func (f *fakeComputer) Screenshot(_ context.Context, win port.ComputerWindowID) (port.Image, error) {
	f.screenshotCalls++
	f.lastScreenshotWin = win
	if f.screenshotErr != nil {
		return port.Image{}, f.screenshotErr
	}
	if img, ok := f.windowImages[win]; ok {
		return img, nil
	}
	return f.screen, nil
}

func (f *fakeComputer) Screen(context.Context) (port.Image, error) {
	f.screenCalls++
	if f.screenErr != nil {
		return port.Image{}, f.screenErr
	}
	return f.screen, nil
}

func usableFake() *fakeComputer {
	return &fakeComputer{caps: port.ComputerCapabilities{
		Platform: "test", Desktop: port.DesktopOK, Accessibility: true, ScreenRecording: true,
	}}
}

// cargs 把参数表编成一次工具调用。
func cargs(t *testing.T, args map[string]any) tool.Call {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatalf("marshal args: %v", err)
	}
	return tool.Call{ID: "c1", Args: raw}
}

func toolNames(tools []port.Tool) map[string]port.Tool {
	m := make(map[string]port.Tool, len(tools))
	for _, t := range tools {
		m[t.Spec().Name] = t
	}
	return m
}

// 开关关/平台没实现/没有桌面/两样能力都没有：一个都不注册。
func TestComputerToolsNotRegisteredWhenUnusable(t *testing.T) {
	unusable := []port.ComputerCapabilities{
		{Platform: "test", Desktop: port.DesktopUnavailable},
		{Platform: "test", Desktop: port.DesktopNoDesktop, Accessibility: true, ScreenRecording: true},
		{Platform: "test", Desktop: port.DesktopLocked, Accessibility: true, ScreenRecording: true},
		{Platform: "test", Desktop: port.DesktopOK},
	}
	for _, caps := range unusable {
		names := toolNames(New(Deps{Computer: &fakeComputer{caps: caps}}))
		for _, name := range computerNames {
			if _, ok := names[name]; ok {
				t.Fatalf("caps %+v: %s must not be registered", caps, name)
			}
		}
	}
	names := toolNames(New(Deps{}))
	for _, name := range computerNames {
		if _, ok := names[name]; ok {
			t.Fatalf("nil port: %s must not be registered", name)
		}
	}
}

// 只能截图（Accessibility=false）时只注册读工具；看树可用但截图不可用时读工具裁剪描述。
func TestComputerToolsCapabilityTrimmed(t *testing.T) {
	caps := port.ComputerCapabilities{Platform: "test", Desktop: port.DesktopOK, ScreenRecording: true}
	names := toolNames(New(Deps{Computer: &fakeComputer{caps: caps}}))
	if _, ok := names["computer_read"]; !ok {
		t.Fatal("computer_read must be registered when only screen recording is available")
	}
	if _, ok := names["computer_act"]; ok {
		t.Fatal("computer_act must not be registered without accessibility")
	}
	spec := names["computer_read"].Spec()
	if strings.Contains(spec.Description, `"tree"`) {
		t.Fatalf("description must not mention tree without accessibility: %q", spec.Description)
	}
	if strings.Contains(string(spec.Schema), `"tree"`) {
		t.Fatalf("schema must not list tree without accessibility: %s", spec.Schema)
	}
	if !strings.Contains(string(spec.Schema), `"screenshot"`) {
		t.Fatalf("schema must list screenshot: %s", spec.Schema)
	}

	caps = port.ComputerCapabilities{Platform: "test", Desktop: port.DesktopOK, Accessibility: true}
	names = toolNames(New(Deps{Computer: &fakeComputer{caps: caps}}))
	spec = names["computer_read"].Spec()
	if _, ok := names["computer_act"]; !ok {
		t.Fatal("computer_act must be registered when accessibility is available")
	}
	if strings.Contains(spec.Description, "screenshot") || strings.Contains(string(spec.Schema), `"screenshot"`) {
		t.Fatalf("description/schema must not mention screenshot without screen recording: %q / %s", spec.Description, spec.Schema)
	}
	if !strings.Contains(spec.Description, `"tree"`) || !strings.Contains(string(spec.Schema), `"tree"`) {
		t.Fatalf("tree must be listed when accessibility is available: %q / %s", spec.Description, spec.Schema)
	}
}

// 能用时两个都注册，风险档一读一写。
func TestComputerToolsRiskSplit(t *testing.T) {
	names := toolNames(New(Deps{Computer: usableFake(), Vision: true}))
	read, ok := names["computer_read"]
	if !ok {
		t.Fatal("computer_read missing")
	}
	act, ok := names["computer_act"]
	if !ok {
		t.Fatal("computer_act missing")
	}
	if read.Spec().Risk != tool.Safe {
		t.Fatalf("computer_read risk = %v, want Safe", read.Spec().Risk)
	}
	if act.Spec().Risk != tool.Confirm {
		t.Fatalf("computer_act risk = %v, want Confirm", act.Spec().Risk)
	}
	// !vision 与 blobs==nil 不挡注册（截图时再报因）。
	if _, ok := toolNames(New(Deps{Computer: usableFake(), Vision: false}))["computer_read"]; !ok {
		t.Fatal("computer_read must register without vision")
	}
}

// 管理页清单：两个名字恒在（不管这台机器能不能用）。
func TestComputerNamesListed(t *testing.T) {
	have := map[string]bool{}
	for _, n := range Names() {
		have[n] = true
	}
	for _, name := range computerNames {
		if !have[name] {
			t.Fatalf("%s missing from Names()", name)
		}
	}
}

func TestComputerReadViews(t *testing.T) {
	c := usableFake()
	c.apps = []port.ComputerApp{{ID: "a1", Name: "notepad", PID: 12, Windows: 2}}
	c.wins = []port.ComputerWindow{{
		ID: "w1", Title: "untitled\nwindow", App: "notepad", Foreground: true, Minimized: true,
		Bounds: port.Rect{Left: 10, Top: 20, Right: 300, Bottom: 400},
	}}
	c.snap = port.ComputerSnapshot{ID: "s1", Window: "w1", Nodes: 3, Text: "- [e1] Button \"OK\" actions=invoke"}
	read := toolNames(New(Deps{Computer: c}))["computer_read"]

	for _, tc := range []struct {
		view string
		args map[string]any
		want string
	}{
		{"apps", map[string]any{"view": "apps"}, `id=a1 pid=12 windows=2 name="notepad"`},
		{"windows", map[string]any{"view": "windows"}, `id=w1 app="notepad" rect=10,20,300,400 foreground minimized title="untitled window"`},
		{"windows app filter", map[string]any{"view": "windows", "app": "a1"}, `id=w1`},
		{"tree", map[string]any{"view": "tree", "window": "w1", "max_nodes": 10}, `snapshot=s1 window=w1 nodes=3`},
	} {
		res, err := read.Execute(context.Background(), cargs(t, tc.args))
		if err != nil {
			t.Fatalf("%s: %v", tc.view, err)
		}
		if !strings.Contains(res.Output, tc.want) {
			t.Fatalf("%s output = %q, want it to contain %q", tc.view, res.Output, tc.want)
		}
	}
	if c.lastApp != "a1" {
		t.Fatalf("last app = %q, want a1", c.lastApp)
	}
	if c.lastSnapReq.Window != "w1" || c.lastSnapReq.MaxNodes != 10 {
		t.Fatalf("last snapshot request = %+v", c.lastSnapReq)
	}
}

func TestComputerReadEmptyLists(t *testing.T) {
	read := toolNames(New(Deps{Computer: usableFake()}))["computer_read"]
	res, err := read.Execute(context.Background(), cargs(t, map[string]any{"view": "apps"}))
	if err != nil {
		t.Fatal(err)
	}
	if res.Output != emptyEntries {
		t.Fatalf("output = %q, want %q", res.Output, emptyEntries)
	}
}

func TestComputerReadBadView(t *testing.T) {
	read := toolNames(New(Deps{Computer: usableFake()}))["computer_read"]
	if _, err := read.Execute(context.Background(), cargs(t, map[string]any{"view": "everything"})); err == nil {
		t.Fatal("unknown view should fail")
	}
}

// shotBlobs 记下写入的截图像节（computer_read 截图只用到 Put）。
type shotBlobs struct {
	data []byte
	mime string
	name string
}

func (b *shotBlobs) Put(_ context.Context, r io.Reader, mime, name string) (conversation.BlobRef, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return conversation.BlobRef{}, err
	}
	b.data, b.mime, b.name = data, mime, name
	return conversation.BlobRef{Hash: strings.Repeat("b", 64), MIME: mime, Name: name, Size: int64(len(data))}, nil
}

func (b *shotBlobs) Get(context.Context, conversation.BlobRef) (io.ReadCloser, error) {
	return nil, os.ErrNotExist
}
func (b *shotBlobs) Stat(context.Context, conversation.BlobRef) (bool, error) { return false, nil }
func (b *shotBlobs) GC(context.Context, map[string]bool) error                { return nil }

// makePNG 构造一张可解码的渐变 PNG（缩放测试需要真实像素）。
func makePNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x % 256), G: uint8(y % 256), B: 128, A: 255})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// 大图按长边 1600 缩小后进附件库，回填说明原始尺寸；附件名为 screen.png。
func TestComputerReadScreenshotScreenScalesAndAttaches(t *testing.T) {
	c := usableFake()
	c.screen = port.Image{Data: makePNG(t, 2000, 1000), Width: 2000, Height: 1000}
	blobs := &shotBlobs{}
	read := toolNames(New(Deps{Computer: c, Blobs: blobs, Vision: true}))["computer_read"]
	res, err := read.Execute(context.Background(), cargs(t, map[string]any{"view": "screenshot", "window": "screen"}))
	if err != nil || !res.OK {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
	if c.screenCalls != 1 || c.screenshotCalls != 0 {
		t.Fatalf("calls screen=%d screenshot=%d", c.screenCalls, c.screenshotCalls)
	}
	if len(res.Images) != 1 || res.Images[0].MIME != "image/png" {
		t.Fatalf("images = %+v", res.Images)
	}
	if !strings.Contains(res.Output, "the whole desktop") || !strings.Contains(res.Output, "1600x800") ||
		!strings.Contains(res.Output, "scaled down from 2000x1000") {
		t.Fatalf("output = %q", res.Output)
	}
	if blobs.mime != "image/png" || blobs.name != "screen.png" || len(blobs.data) == 0 {
		t.Fatalf("blob = %s %s %d bytes", blobs.mime, blobs.name, len(blobs.data))
	}
	img, err := png.Decode(bytes.NewReader(blobs.data))
	if err != nil {
		t.Fatalf("stored bytes are not a PNG: %v", err)
	}
	if got := img.Bounds().Size(); got.X != 1600 || got.Y != 800 {
		t.Fatalf("stored size = %v, want 1600x800", got)
	}
}

// 省略 window 抓前台窗口；指定 id 抓该窗口；"screen" 先按保留字解析。
func TestComputerReadScreenshotTargets(t *testing.T) {
	c := usableFake()
	c.wins = []port.ComputerWindow{
		{ID: "w1", Title: "a", App: "a.exe"},
		{ID: "w-fg", Title: "fg", App: "fg.exe", Foreground: true},
	}
	c.windowImages = map[port.ComputerWindowID]port.Image{
		"w-fg": {Data: makePNG(t, 320, 200), Width: 320, Height: 200},
		"w42":  {Data: makePNG(t, 100, 80), Width: 100, Height: 80},
	}
	c.screen = port.Image{Data: makePNG(t, 100, 80), Width: 100, Height: 80}

	blobs := &shotBlobs{}
	read := toolNames(New(Deps{Computer: c, Blobs: blobs, Vision: true}))["computer_read"]

	res, err := read.Execute(context.Background(), cargs(t, map[string]any{"view": "screenshot"}))
	if err != nil || !res.OK {
		t.Fatalf("foreground: res = %+v, err = %v", res, err)
	}
	if c.lastScreenshotWin != "w-fg" || c.screenCalls != 0 {
		t.Fatalf("screenshot win = %q, screen calls = %d", c.lastScreenshotWin, c.screenCalls)
	}
	if !strings.Contains(res.Output, "the foreground window (320x200)") || blobs.name != "window.png" || strings.Contains(res.Output, "scaled") {
		t.Fatalf("foreground output = %q, blob = %q", res.Output, blobs.name)
	}

	res, err = read.Execute(context.Background(), cargs(t, map[string]any{"view": "screenshot", "window": "w42"}))
	if err != nil || !res.OK {
		t.Fatalf("window: res = %+v, err = %v", res, err)
	}
	if c.lastScreenshotWin != "w42" || !strings.Contains(res.Output, "window w42 (100x80)") || blobs.name != "window.png" {
		t.Fatalf("window output = %q, blob = %q, win = %q", res.Output, blobs.name, c.lastScreenshotWin)
	}

	res, err = read.Execute(context.Background(), cargs(t, map[string]any{"view": "screenshot", "window": "SCREEN"}))
	if err != nil || c.screenCalls != 1 {
		t.Fatalf("screen: res = %+v, err = %v, screenCalls = %d", res, err, c.screenCalls)
	}
	if !strings.Contains(res.Output, "the whole desktop (100x80)") || blobs.name != "screen.png" {
		t.Fatalf("screen output = %q, blob = %q", res.Output, blobs.name)
	}
}

func TestComputerReadScreenshotErrors(t *testing.T) {
	newTool := func(c *fakeComputer, blobs port.AttachmentStore, vision bool) port.Tool {
		t.Helper()
		c.caps = port.ComputerCapabilities{Platform: "test", Desktop: port.DesktopOK, Accessibility: true, ScreenRecording: true}
		var deps Deps
		deps.Computer = c
		deps.Blobs = blobs
		deps.Vision = vision
		return toolNames(New(deps))["computer_read"]
	}
	okBlobs := func() *shotBlobs { return &shotBlobs{} }

	cases := []struct {
		name string
		tool port.Tool
		args map[string]any
		want string
	}{
		{"no vision", newTool(usableFake(), okBlobs(), false), map[string]any{"view": "screenshot", "window": "screen"}, "does not accept image input"},
		{"no blobs", newTool(usableFake(), nil, true), map[string]any{"view": "screenshot", "window": "screen"}, "not available in this build"},
		{"no foreground", newTool(usableFake(), okBlobs(), true), map[string]any{"view": "screenshot"}, `no foreground window; pass a window id or "screen"`},
	}
	noFg := usableFake()
	noFg.wins = []port.ComputerWindow{{ID: "w1", Title: "bg", App: "a.exe"}}
	cases[2].tool = newTool(noFg, okBlobs(), true)

	for _, tc := range cases {
		_, err := tc.tool.Execute(context.Background(), cargs(t, tc.args))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: err = %v, want contains %q", tc.name, err, tc.want)
		}
		if err != nil && !strings.HasPrefix(err.Error(), "computer_read:") {
			t.Fatalf("%s: err = %v, want computer_read: prefix", tc.name, err)
		}
	}

	// 端口错误与坏 PNG 都走 computer_read: 前缀。
	c := usableFake()
	c.screenErr = port.ErrComputerUnsupported
	_, err := newTool(c, okBlobs(), true).Execute(context.Background(), cargs(t, map[string]any{"view": "screenshot", "window": "screen"}))
	if err == nil || !strings.Contains(err.Error(), "not supported on this platform") {
		t.Fatalf("unsupported err = %v", err)
	}
	c = usableFake()
	c.screenErr = errors.New("boom")
	_, err = newTool(c, okBlobs(), true).Execute(context.Background(), cargs(t, map[string]any{"view": "screenshot", "window": "screen"}))
	if err == nil || !strings.Contains(err.Error(), "computer_read: boom") {
		t.Fatalf("wrapped err = %v", err)
	}
	c = usableFake()
	c.screen = port.Image{Data: []byte("not png"), Width: 1, Height: 1}
	_, err = newTool(c, okBlobs(), true).Execute(context.Background(), cargs(t, map[string]any{"view": "screenshot", "window": "screen"}))
	if err == nil || !strings.Contains(err.Error(), "computer_read: decode capture") {
		t.Fatalf("bad png err = %v", err)
	}
}

func TestComputerActValidation(t *testing.T) {
	c := usableFake()
	act := toolNames(New(Deps{Computer: c}))["computer_act"]

	cases := []struct {
		name string
		args map[string]any
		want string
	}{
		{"missing ids", map[string]any{"action": "invoke"}, "snapshot id and an element id"},
		{"unknown action", map[string]any{"snapshot": "s1", "element": "e1", "action": "click"}, `"invoke" or "setValue"`},
		{"invoke with value", map[string]any{"snapshot": "s1", "element": "e1", "action": "invoke", "value": "x"}, "takes no value"},
		{"setValue without value", map[string]any{"snapshot": "s1", "element": "e1", "action": "setValue"}, "needs a value"},
	}
	for _, tc := range cases {
		_, err := act.Execute(context.Background(), cargs(t, tc.args))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: err = %v, want %q", tc.name, err, tc.want)
		}
	}
	if c.lastAction != "" {
		t.Fatalf("invalid calls must not reach the port, last action = %q", c.lastAction)
	}
}

func TestComputerActPassesValue(t *testing.T) {
	c := usableFake()
	act := toolNames(New(Deps{Computer: c}))["computer_act"]
	res, err := act.Execute(context.Background(), cargs(t,
		map[string]any{"snapshot": "s1", "element": "e1", "action": "setValue", "value": "hello"}))
	if err != nil {
		t.Fatal(err)
	}
	if c.lastAction != port.ActSetValue {
		t.Fatalf("action = %q", c.lastAction)
	}
	var v string
	if err := json.Unmarshal(c.lastArg, &v); err != nil || v != "hello" {
		t.Fatalf("arg = %s, %v", c.lastArg, err)
	}
	if !strings.Contains(res.Output, "setValue on element e1") {
		t.Fatalf("output = %q", res.Output)
	}
}

// 旧 id 的报因必须指向「重读」，不能含糊成一句失败。
func TestComputerActStaleSnapshot(t *testing.T) {
	c := usableFake()
	c.actErr = port.ErrComputerStaleSnapshot
	act := toolNames(New(Deps{Computer: c}))["computer_act"]
	_, err := act.Execute(context.Background(), cargs(t,
		map[string]any{"snapshot": "s1", "element": "e1", "action": "invoke"}))
	if err == nil || !strings.Contains(err.Error(), "read the tree again") {
		t.Fatalf("err = %v", err)
	}
}

// 动作超时：提醒模型动作可能仍会兑现，重读树确认后再决定是否重试。
func TestComputerActTimeoutWarnsActionMayHappen(t *testing.T) {
	c := usableFake()
	c.actErr = port.ErrComputerUnresponsive
	act := toolNames(New(Deps{Computer: c}))["computer_act"]
	_, err := act.Execute(context.Background(), cargs(t,
		map[string]any{"snapshot": "s1", "element": "e1", "action": "invoke"}))
	if err == nil || !strings.Contains(err.Error(), "may still be carried out") ||
		!strings.Contains(err.Error(), "read the tree again") {
		t.Fatalf("err = %v", err)
	}
}

func TestComputerErrorMapping(t *testing.T) {
	cases := map[error]string{
		port.ErrComputerNoDesktop:     "no interactive desktop",
		port.ErrComputerLocked:        "locked",
		port.ErrComputerPermission:    "denied access",
		port.ErrComputerSelf:          "this process itself",
		port.ErrComputerWindowChanged: "window changed",
		port.ErrComputerUnresponsive:  "did not respond",
	}
	for sentinel, want := range cases {
		if got := computerError("computer_act", sentinel).Error(); !strings.Contains(got, want) {
			t.Fatalf("%v → %q, want %q", sentinel, got, want)
		}
	}
}

// TestCleanWindowTitle 控制字符压成空格、连续空白折叠、超长截断、双引号换单引号。
func TestCleanWindowTitle(t *testing.T) {
	if got := cleanWindowTitle("a\n\tb  c"); got != "a b c" {
		t.Fatalf("got %q", got)
	}
	if got := cleanWindowTitle(`say "hi"`); got != "say 'hi'" {
		t.Fatalf("got %q", got)
	}
	long := strings.Repeat("标", windowTitleChars+10)
	got := cleanWindowTitle(long)
	if n := len([]rune(got)); n != windowTitleChars+3 {
		t.Fatalf("rune count = %d, want %d (%q)", n, windowTitleChars+3, got)
	}
	if !strings.HasSuffix(got, "...") {
		t.Fatalf("got %q, want ellipsis", got)
	}
}

// describeComputerAct 给确认框一句话：用户要能看出这是在按什么、写什么。
func TestDescribeComputerAct(t *testing.T) {
	cases := map[string]string{
		`{"element":"e1","action":"invoke"}`:                   "invoke e1",
		`{"element":"e7","action":"setValue","value":"hello"}`: `set e7 to "hello"`,
	}
	for args, want := range cases {
		if got := describeComputerAct(json.RawMessage(args)); got != want {
			t.Fatalf("%s → %q, want %q", args, got, want)
		}
	}
}
