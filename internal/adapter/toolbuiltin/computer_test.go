package toolbuiltin

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// fakeComputer 一份可控的桌面实现：能力面由字段决定，返回值由测试摆。
type fakeComputer struct {
	caps    port.ComputerCapabilities
	apps    []port.ComputerApp
	windows []port.ComputerWindow
	snap    port.ComputerSnapshot
	actErr  error
	snapErr error
	// 记录最后一次动作。
	lastAction string
	lastArg    json.RawMessage
}

func (f *fakeComputer) Capabilities() port.ComputerCapabilities { return f.caps }

func (f *fakeComputer) Apps(ctx context.Context) ([]port.ComputerApp, error) { return f.apps, nil }

func (f *fakeComputer) Windows(ctx context.Context, app port.ComputerAppID) ([]port.ComputerWindow, error) {
	return f.windows, nil
}

func (f *fakeComputer) Snapshot(ctx context.Context, req port.ComputerSnapshotRequest) (port.ComputerSnapshot, error) {
	if f.snapErr != nil {
		return port.ComputerSnapshot{}, f.snapErr
	}
	return f.snap, nil
}

func (f *fakeComputer) Act(ctx context.Context, id port.ComputerSnapshotID, el port.ComputerElementID, action string, arg json.RawMessage) (port.ComputerActResult, error) {
	f.lastAction, f.lastArg = action, arg
	if f.actErr != nil {
		return port.ComputerActResult{}, f.actErr
	}
	return port.ComputerActResult{}, nil
}

func (f *fakeComputer) Screenshot(ctx context.Context, win port.ComputerWindowID) (port.Image, error) {
	return port.Image{}, port.ErrComputerUnsupported
}

func usableFake() *fakeComputer {
	return &fakeComputer{caps: port.ComputerCapabilities{
		Platform: "test", Desktop: port.DesktopOK, Accessibility: true,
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

// 开关关/平台没实现/没有桌面/读树没接：两个工具都不注册（四条都在同一处判）。
func TestComputerToolsNotRegisteredWhenUnusable(t *testing.T) {
	unusable := []port.ComputerCapabilities{
		{Platform: "test", Desktop: port.DesktopUnavailable},
		{Platform: "test", Desktop: port.DesktopNoDesktop, Accessibility: true},
		{Platform: "test", Desktop: port.DesktopLocked, Accessibility: true},
		{Platform: "test", Desktop: port.DesktopOK, Accessibility: false},
	}
	for _, caps := range unusable {
		names := toolNames(New(Deps{Computer: &fakeComputer{caps: caps}}))
		for _, name := range computerNames {
			if _, ok := names[name]; ok {
				t.Fatalf("caps %+v: %s must not be registered", caps, name)
			}
		}
	}
	// 端口缺失（开关关、nogui 产物）同样不注册。
	names := toolNames(New(Deps{}))
	for _, name := range computerNames {
		if _, ok := names[name]; ok {
			t.Fatalf("nil port: %s must not be registered", name)
		}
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
	c.windows = []port.ComputerWindow{{
		ID: "w1", Title: "untitled", App: "notepad", Foreground: true,
		Bounds: port.Rect{Left: 10, Top: 20, Right: 300, Bottom: 400},
	}}
	c.snap = port.ComputerSnapshot{ID: "s1", Window: "w1", Nodes: 3, Text: "- [e1] Button \"OK\""}
	read := toolNames(New(Deps{Computer: c}))["computer_read"]

	for _, tc := range []struct {
		view string
		want string
	}{
		{"apps", "id=a1 pid=12 windows=2 name=\"notepad\""},
		{"windows", "id=w1 app=\"notepad\" rect=10,20,300,400 foreground title=\"untitled\""},
		{"tree", "snapshot=s1 window=w1 nodes=3"},
	} {
		res, err := read.Execute(context.Background(), cargs(t, map[string]any{"view": tc.view}))
		if err != nil {
			t.Fatalf("%s: %v", tc.view, err)
		}
		if !strings.Contains(res.Output, tc.want) {
			t.Fatalf("%s output = %q, want it to contain %q", tc.view, res.Output, tc.want)
		}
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

// 截图要模型能看图；不能时明确报因，不静默返回空。
func TestComputerReadScreenshotNeedsVision(t *testing.T) {
	read := toolNames(New(Deps{Computer: usableFake(), Vision: false}))["computer_read"]
	_, err := read.Execute(context.Background(), cargs(t, map[string]any{"view": "screenshot", "window": "w1"}))
	if err == nil || !strings.Contains(err.Error(), "image input") {
		t.Fatalf("err = %v, want an image-input explanation", err)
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

func TestComputerErrorMapping(t *testing.T) {
	cases := map[error]string{
		port.ErrComputerNoDesktop:  "no interactive desktop",
		port.ErrComputerLocked:     "locked",
		port.ErrComputerPermission: "denied access",
		port.ErrComputerSelf:       "this process itself",
	}
	for sentinel, want := range cases {
		if got := computerError("computer_act", sentinel).Error(); !strings.Contains(got, want) {
			t.Fatalf("%v → %q, want %q", sentinel, got, want)
		}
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
