package uigui

// 「工具与 MCP」页测试（D143）：原子快照同步、异步动作回灌、未接线占位。

import (
	"image"
	"strings"
	"sync"
	"testing"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// fakeToolsAdmin ToolsAdmin 测试替身（可变快照 + 动作记录）。
type fakeToolsAdmin struct {
	mu        sync.Mutex
	snap      ToolsSnapshot
	actions   []string
	grantErr  error
	policyErr error
}

// Snapshot 快照按值交出（切片也复制）：真实实现每次现建行，装配根改状态时不会碰到
// 界面已持有的那一份。直接返回共享切片会让「异步动作改快照」与「帧内读快照」踩同一块
// 内存——那是测试替身自己的别名，不是被测代码的问题（-race 下当场报出来）。
func (a *fakeToolsAdmin) Snapshot() ToolsSnapshot {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := a.snap
	out.Builtins = append([]BuiltinToolState(nil), a.snap.Builtins...)
	out.Plugins = append([]PluginToolState(nil), a.snap.Plugins...)
	out.DirRules = append([]DirRule(nil), a.snap.DirRules...)
	return out
}

func (a *fakeToolsAdmin) SetBuiltinEnabled(name string, enabled bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := range a.snap.Builtins {
		if a.snap.Builtins[i].Name == name {
			a.snap.Builtins[i].Enabled = enabled
		}
	}
	a.snap.Revision++
	a.actions = append(a.actions, "builtin:"+name)
	return nil
}

// SetToolPolicy 放行档位：写回快照里的行（"" = 默认），动作记成 policy:<名>/<档>。
func (a *fakeToolsAdmin) SetToolPolicy(name, mode string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.policyErr != nil {
		return a.policyErr
	}
	for i := range a.snap.Builtins {
		if a.snap.Builtins[i].Name == name {
			a.snap.Builtins[i].Policy = mode
		}
	}
	a.snap.Revision++
	a.actions = append(a.actions, "policy:"+name+"/"+mode)
	return nil
}

// RevokeDirPolicy 撤销一条目录级放宽：从快照里摘掉，动作记成 dirrevoke:<名>/<目录>。
func (a *fakeToolsAdmin) RevokeDirPolicy(tool, dir string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.policyErr != nil {
		return a.policyErr
	}
	out := a.snap.DirRules[:0]
	for _, r := range a.snap.DirRules {
		if r.Tool != tool || r.Dir != dir {
			out = append(out, r)
		}
	}
	a.snap.DirRules = out
	a.snap.Revision++
	a.actions = append(a.actions, "dirrevoke:"+tool+"/"+dir)
	return nil
}

// SetAgentPolicy 外部代理整来源的档位。
func (a *fakeToolsAdmin) SetAgentPolicy(mode string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.policyErr != nil {
		return a.policyErr
	}
	a.snap.AgentPolicy = mode
	a.snap.Revision++
	a.actions = append(a.actions, "agentpolicy:/"+mode)
	return nil
}

// SetSecretPolicy 密钥引用虚拟键的档位（SEC-6）。
func (a *fakeToolsAdmin) SetSecretPolicy(mode string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.policyErr != nil {
		return a.policyErr
	}
	a.snap.SecretPolicy = mode
	a.snap.Revision++
	a.actions = append(a.actions, "secretpolicy:/"+mode)
	return nil
}

func (a *fakeToolsAdmin) SetPluginEnabled(name string, enabled bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := range a.snap.Plugins {
		if a.snap.Plugins[i].Name == name {
			a.snap.Plugins[i].Enabled = enabled
		}
	}
	a.snap.Revision++
	a.actions = append(a.actions, "plugin:"+name)
	return nil
}

// GrantCap 手动预授权：真的把能力加回 Granted（供「再点 = 撤销」的分支判定）。
func (a *fakeToolsAdmin) GrantCap(name string, cap string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := range a.snap.Plugins {
		if a.snap.Plugins[i].Name == name && !hasStr(a.snap.Plugins[i].Granted, cap) {
			a.snap.Plugins[i].Granted = append(a.snap.Plugins[i].Granted, cap)
		}
	}
	a.snap.Revision++
	a.actions = append(a.actions, "grant:"+name+":"+cap)
	return a.grantErr
}

// RevokeGrant 撤销能力：真实语义 = 同时停用插件 + 清该授权（再启用重走确认）。
func (a *fakeToolsAdmin) RevokeGrant(name string, cap string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := range a.snap.Plugins {
		if a.snap.Plugins[i].Name == name {
			a.snap.Plugins[i].Enabled = false
			a.snap.Plugins[i].Granted = delStr(a.snap.Plugins[i].Granted, cap)
		}
	}
	a.snap.Revision++
	a.actions = append(a.actions, "revoke:"+name+":"+cap)
	return nil
}

// RevokeTrust 撤销启动信任：清 Trusted + 状态转 revoked（撤销入口随之消失）。
func (a *fakeToolsAdmin) RevokeTrust(name string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := range a.snap.Plugins {
		if a.snap.Plugins[i].Name == name {
			a.snap.Plugins[i].Trusted = false
			a.snap.Plugins[i].Status = "revoked"
		}
	}
	a.snap.Revision++
	a.actions = append(a.actions, "trust:"+name)
	return nil
}

func (a *fakeToolsAdmin) Logs(name string) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.actions = append(a.actions, "logs:"+name)
	return "日志：" + name, nil
}

// actionCount / actionList 加锁读动作记录（动作 goroutine 写，测试 goroutine 读）。
func (a *fakeToolsAdmin) actionCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.actions)
}

func (a *fakeToolsAdmin) actionList() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.actions...)
}

// hasStr / delStr 小清单辅助。
func hasStr(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func delStr(list []string, s string) []string {
	out := list[:0:0]
	for _, v := range list {
		if v != s {
			out = append(out, v)
		}
	}
	return out
}

// toolsPageUI 搭一个带假 ToolsAdmin 的 headless 设置窗。
func toolsPageUI(t *testing.T, snap ToolsSnapshot) (*UI, *settingsForm, *fakeToolsAdmin) {
	t.Helper()
	ta := &fakeToolsAdmin{snap: snap}
	u := newHeadless(t, Options{
		Settings:      func() SettingsSnapshot { return fillSnapshot() },
		ApplySettings: func(p SettingsPatch) ([]port.Command, error) { return nil, nil },
		Tools:         ta,
	})
	f := newSettingsForm(u)
	// 内置工具清单自 v1.0.0 起按类折叠且缺省收起——测试要驱动成员行（分段/启停按钮），
	// 先全部展开。折叠本身有专门用例（TestToolsPageGroupsCollapse）。
	for _, g := range builtinGroups(snap.Builtins) {
		f.toolsFold[g.key] = true
	}
	return u, f, ta
}

func toolsFrame(f *settingsForm, u *UI) {
	var ops op.Ops
	settingsFrame(layout.Context{
		Ops:         &ops,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(720, 560)),
	}, testTheme(), u, f)
}

// toolsFrameTall 高视口帧：工具页自 v1.0.0 起有 decide 全键分组，560px 视口装不下整页，
// 而材料 List 虚拟化视口外的行——要驱动页尾（MCP / 目录放宽 / 外部代理）按钮的用例
// 用这一帧把整页铺出来。
func toolsFrameTall(f *settingsForm, u *UI) {
	var ops op.Ops
	settingsFrame(layout.Context{
		Ops:         &ops,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(720, 8000)),
	}, testTheme(), u, f)
}

// clickToolAction 工具页动作的确定性驱动：清状态行 → 点击按钮 → 轮询帧直到「假实现已
// 记录下一个动作」且「状态行已回灌」。帧内顺序 = 分发 → 排空 → 快照同步，故回灌当帧快照
// 即已更新（连续动作的分支判定据此可证）。
func clickToolAction(t *testing.T, u *UI, f *settingsForm, ta *fakeToolsAdmin, key, wantStatus string) {
	t.Helper()
	btn := f.toolBtns[key]
	if btn == nil {
		t.Fatalf("按钮 %q 未渲染（已渲染 %d 个）", key, len(f.toolBtns))
	}
	f.toolsStatus, f.toolsErr = "", false
	wantN := ta.actionCount() + 1
	btn.Click()
	// 预算放宽到 20 秒：这一圈每帧都要真渲染 720×560，全量 `-race` 下几十个包并行跑时，
	// 帧耗时会涨一个量级，3 秒预算会假超时（2026-11-12 发版门禁实测踩中）。条件满足即返回，
	// 正常路径不受影响。
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		toolsFrame(f, u)
		if ta.actionCount() >= wantN && f.toolsStatus != "" {
			if f.toolsErr {
				t.Fatalf("%s 失败：%s", key, f.toolsStatus)
			}
			if !strings.Contains(f.toolsStatus, wantStatus) {
				t.Fatalf("%s 状态行 = %q, want 含 %q", key, f.toolsStatus, wantStatus)
			}
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("%s 超时：actions=%v status=%q", key, ta.actionList(), f.toolsStatus)
}

// TestToolsPageSnapshotSync 工具页动作全路径：点击 → 异步执行 → 状态行回灌 + 快照重建
// （内置启用 / 插件启停 / 逐能力撤销与预授权 / 撤销信任 / 日志）。假 ToolsAdmin 带真实
// 状态语义（撤销清授权 + 停用、预授权加回），故「同一按钮再点翻转分支」可证。
func TestToolsPageSnapshotSync(t *testing.T) {
	t.Parallel()
	restoreLight(t)
	snap := ToolsSnapshot{Revision: 1,
		Builtins: []BuiltinToolState{{Name: "think", Label: "思考草稿", Enabled: false}},
		Plugins: []PluginToolState{
			{Name: "web", Source: "config", Transport: "stdio", Status: "ready", Enabled: true,
				Capabilities: []string{"network"}, Granted: []string{"network"}},
			{Name: "secure", Source: "plugins", Transport: "stdio", Status: "ready", Enabled: true, Trusted: true},
		},
	}
	u, f, ta := toolsPageUI(t, snap)
	f.navBtns[pageTools].Click()
	toolsFrameTall(f, u)
	if f.page != pageTools {
		t.Fatalf("page = %d, want 工具与 MCP", f.page)
	}
	// 首帧即同步快照（Revision 1 ≠ 初值 0）。
	if len(f.toolsSnap.Builtins) != 1 || len(f.toolsSnap.Plugins) != 2 {
		t.Fatalf("快照未同步: %+v", f.toolsSnap)
	}

	// ① 内置启用（think 当前禁用 → 点击 = 启用）。
	clickToolAction(t, u, f, ta, "b:think", "内置工具已更新")
	if !f.toolsSnap.Builtins[0].Enabled {
		t.Fatalf("启用后快照未更新: %+v", f.toolsSnap.Builtins[0])
	}

	// ② 插件停用（web 当前启用 → 点击 = 停用）。
	clickToolAction(t, u, f, ta, "p:web:toggle", "插件状态已更新")
	if f.toolsSnap.Plugins[0].Enabled {
		t.Fatalf("停用后快照未更新: %+v", f.toolsSnap.Plugins[0])
	}

	// ③ 逐能力撤销（network 已授权 → 撤销）：假实现同时清授权 + 停用。
	clickToolAction(t, u, f, ta, "p:web:cap:network", "已撤销能力")
	if hasStr(f.toolsSnap.Plugins[0].Granted, "network") || f.toolsSnap.Plugins[0].Enabled {
		t.Fatalf("撤销后快照未更新: %+v", f.toolsSnap.Plugins[0])
	}

	// ④ 同一按钮再点 = 未授权 → 手动预授权（分支随快照翻转）。
	clickToolAction(t, u, f, ta, "p:web:cap:network", "已预授权")
	if !hasStr(f.toolsSnap.Plugins[0].Granted, "network") {
		t.Fatalf("预授权后快照未更新: %+v", f.toolsSnap.Plugins[0])
	}

	// ⑤ 打开日志。
	clickToolAction(t, u, f, ta, "p:web:logs", "日志：web")

	// ⑥ 撤销启动信任（入口仅 source=plugins 且 Trusted 时渲染）。
	clickToolAction(t, u, f, ta, "p:secure:trust", "信任已撤销")
	if f.toolsSnap.Plugins[1].Trusted {
		t.Fatalf("撤销信任后快照未更新: %+v", f.toolsSnap.Plugins[1])
	}

	want := []string{
		"builtin:think", "plugin:web", "revoke:web:network",
		"grant:web:network", "logs:web", "trust:secure",
	}
	if got := ta.actionList(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("动作序列 = %v, want %v", got, want)
	}
}

// TestToolsPageDirRules D282：目录级放宽单列一区（目录级放宽不落在任何一行工具档位里），
// 撤销走同一套异步动作 + 快照刷新。
func TestToolsPageDirRules(t *testing.T) {
	t.Parallel()
	restoreLight(t)
	snap := ToolsSnapshot{Revision: 1,
		Builtins: []BuiltinToolState{{Name: "file_write", Label: "写文件", Enabled: true}},
		DirRules: []DirRule{{Tool: "file_write", Label: "写文件", Dir: "/proj"}},
	}
	u, f, ta := toolsPageUI(t, snap)
	f.navBtns[pageTools].Click()
	toolsFrameTall(f, u)
	if f.page != pageTools {
		t.Fatalf("page = %d, want 工具与 MCP", f.page)
	}
	found := false
	for _, r := range f.pageRows(pageTools) {
		if r.kind == rowToolsDir {
			found = true
		}
	}
	if !found {
		t.Fatal("目录级放宽没有成行")
	}

	clickToolAction(t, u, f, ta, "d:file_write:/proj", "目录级放宽已撤销")
	if len(f.toolsSnap.DirRules) != 0 {
		t.Fatalf("撤销后快照仍有条目: %+v", f.toolsSnap.DirRules)
	}
	// 撤销后这一区整体消失（没有条目就不该留一个空标题）。
	for _, r := range f.pageRows(pageTools) {
		if r.kind == rowToolsDir {
			t.Fatal("条目撤完仍留着目录行")
		}
	}
}

// TestToolsPageNotWired 未接线（Tools = nil）：工具页只读占位，不空白。
func TestToolsPageNotWired(t *testing.T) {
	t.Parallel()
	restoreLight(t)
	u := newHeadless(t, Options{Settings: func() SettingsSnapshot { return fillSnapshot() }})
	f := newSettingsForm(u)
	th := testTheme()
	f.navBtns[pageTools].Click()
	var ops op.Ops
	settingsFrame(layout.Context{Ops: &ops, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}}, th, u, f)
	if f.page != pageTools {
		t.Fatalf("page = %d", f.page)
	}
	rows := f.pageRows(pageTools)
	if len(rows) < 2 || rows[0].kind != rowTitle || rows[1].kind != rowToolsEmpty {
		t.Fatalf("未接线页行计划 = %+v, want 标题 + 占位", rows)
	}
}

// TestToolsPageGroupsCollapse 分组折叠（v1.0.0）：组头点击翻转折叠态——收起时成员行
// 消失、组头行仍在；展开后成员行回来，执行类确认行跟随成员行。
func TestToolsPageGroupsCollapse(t *testing.T) {
	t.Parallel()
	restoreLight(t)
	snap := ToolsSnapshot{Revision: 1, Builtins: []BuiltinToolState{
		{Name: "file_write", Label: "写入文件", Enabled: true},
		{Name: "job_run", Label: "运行命令", Enabled: true, Exec: true},
	}}
	u, f, _ := toolsPageUI(t, snap) // 驱动器默认全展开
	f.page = pageTools
	toolsFrameTall(f, u)
	if !hasKind(policyKinds(f), rowBuiltin) || !hasKind(policyKinds(f), rowBuiltinGroup) {
		t.Fatalf("展开态应有组头与成员行")
	}

	// 点击组头收起 files 组：file_write 的成员行消失，jobs 组的 job_run 不受影响。
	f.toolBtns["g:files"].Click()
	toolsFrameTall(f, u)
	if n := countKind(policyKinds(f), rowBuiltin); n != 1 {
		t.Fatalf("files 收起后应只剩 jobs 一条成员行，实 %d", n)
	}
	f.toolBtns["g:jobs"].Click()
	toolsFrameTall(f, u)
	if hasKind(policyKinds(f), rowBuiltin) {
		t.Fatalf("两组全收起后不应有成员行")
	}

	// 全收起 → 展开 files → 成员行回来。
	f.toolsFold = map[string]bool{}
	toolsFrameTall(f, u)
	if hasKind(policyKinds(f), rowBuiltin) {
		t.Fatalf("缺省应为收起态")
	}
	f.toolsFold["files"] = true
	toolsFrameTall(f, u)
	if got := policyKinds(f); !hasKind(got, rowBuiltin) || hasKind(got, rowToolsConfirm) {
		t.Fatalf("普通工具展开不应带确认行：%v", got)
	}

	// 执行类成员行上的分段点「允许」→ 确认行跟随成员行出现（先展开 jobs 组）。
	f.toolsFold["jobs"] = true
	toolsFrameTall(f, u)
	segClick(t, f, "job_run", 2)
	toolsFrameTall(f, u)
	if !hasKind(policyKinds(f), rowToolsConfirm) {
		t.Fatalf("确认行应跟随成员行")
	}
}
