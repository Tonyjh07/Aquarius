package tierone

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/port"
	v1 "github.com/Tonyjh07/Aquarius/pluginapi"
)

// fakeHost 只用来喂 Create：状态机的测试不关心 Host 提供了什么。
type fakeHost struct{}

func (fakeHost) Logger() v1.Logger          { return nil }
func (fakeHost) Secrets() v1.SecretResolver { return nil }
func (fakeHost) Blobs() v1.BlobStore        { return nil }
func (fakeHost) DataDir() string            { return "" }
func (fakeHost) WorkDir() string            { return "" }
func (fakeHost) Locale() string             { return "zh" }
func (fakeHost) Notify(string, string)      {}
func (fakeHost) Confirm(context.Context, v1.ConfirmRequest) (v1.ConfirmAnswer, error) {
	return v1.ConfirmAnswer{}, nil
}

// fakePlugin 一个可配置的插件：声明什么、实现什么、哪一步失败都由字段决定。
type fakePlugin struct {
	name     string
	api      int
	provides []string
	version  string
	depends  []v1.Dependency
	lifeLog  *[]string
	// implement 声明「实例实际实现了哪个供给面」；空 = 与 provides 一致（正常插件）。
	// 填一个别的值就造出「声明了但没实现」。
	implement []string
	tools     []v1.ToolSpec
	startErr  error
	shutErr   error
	shutDelay time.Duration // Shutdown 故意拖这么久（Draining 窗口观测用）
	started   int
	shutdowns int
}

func (p *fakePlugin) Manifest() v1.Manifest {
	api := p.api
	if api == 0 {
		api = v1.APIVersion
	}
	return v1.Manifest{
		Name: p.name, API: api, Provides: p.provides,
		Version: p.version, Depends: append([]v1.Dependency(nil), p.depends...),
	}
}

// factory 一个按插件配置造实例的工厂。
type factory struct{ p *fakePlugin }

func (f factory) Manifest() v1.Manifest { return f.p.Manifest() }

func (f factory) Create(v1.Host) (v1.Instance, error) {
	base := &fakeInstance{p: f.p}
	port := firstPort(f.p.implement, f.p.provides)
	switch port {
	case PortLLM:
		return &faceLLM{fakeFace{base}}, nil
	case PortTool:
		return &faceTool{fakeFace{base}}, nil
	case PortMemory:
		return &faceMemory{fakeFace{base}}, nil
	}
	return base, nil
}

// firstPort 实例实际实现的供给面：优先 implement，其次 provides 的第一项。
func firstPort(implement, provides []string) string {
	if len(implement) > 0 {
		return implement[0]
	}
	if len(provides) > 0 {
		return provides[0]
	}
	return ""
}

// fakeInstance 只有生命周期，没有供给面——供给面由 face* 类型逐个加上，这样「声明了
// 但没实现」才构造得出来。
type fakeInstance struct{ p *fakePlugin }

func (i *fakeInstance) Start() error {
	if i.p.startErr != nil {
		return i.p.startErr
	}
	i.p.started++
	if i.p.lifeLog != nil {
		*i.p.lifeLog = append(*i.p.lifeLog, "+"+i.p.name)
	}
	return nil
}

func (i *fakeInstance) Shutdown(ctx context.Context) error {
	if i.p.shutDelay > 0 {
		select {
		case <-time.After(i.p.shutDelay):
		case <-ctx.Done():
		}
	}
	i.p.shutdowns++
	if i.p.lifeLog != nil {
		*i.p.lifeLog = append(*i.p.lifeLog, "-"+i.p.name)
	}
	return i.p.shutErr
}

type fakeFace struct{ *fakeInstance }

type faceLLM struct{ fakeFace }

func (faceLLM) Generate(context.Context, v1.GenerateRequest) (v1.Stream, error) {
	return nil, errors.New("not used in the state machine")
}
func (faceLLM) Models(context.Context) ([]v1.ModelInfo, error) { return nil, nil }

type faceTool struct{ fakeFace }

func (f faceTool) Tools(context.Context) []v1.ToolSpec { return f.p.tools }
func (faceTool) Execute(context.Context, v1.ToolCall) (v1.ToolResult, error) {
	return v1.ToolResult{OK: true}, nil
}

type faceMemory struct{ fakeFace }

func (faceMemory) Recall(context.Context, v1.MemoryRequest) (v1.MemoryContext, error) {
	return v1.MemoryContext{}, nil
}

func newRegistry(t *testing.T, ps ...*fakePlugin) *Registry {
	t.Helper()
	fs := make([]v1.Factory, 0, len(ps))
	for _, p := range ps {
		fs = append(fs, factory{p: p})
	}
	return New(Options{Factories: fs, NewHost: func(v1.Manifest) v1.Host { return fakeHost{} }})
}

func TestManifestValidationStopsPlugin(t *testing.T) {
	// 断言用报因里的稳定片段（版本号、非法名、词表外的词），不绑中文措辞。
	cases := []struct {
		name   string
		plugin *fakePlugin
		want   string
	}{
		{"api 版本不符", &fakePlugin{name: "old", api: 99}, "v99"},
		{"名字带冒号", &fakePlugin{name: "a:b"}, "a:b"},
		{"未知供给面", &fakePlugin{name: "x", provides: []string{"magic"}}, "magic"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newRegistry(t, c.plugin)
			rec, ok := r.Record(c.plugin.name)
			if !ok {
				t.Fatalf("插件没登记上")
			}
			if rec.State != StateStopped || rec.Err == nil {
				t.Fatalf("状态=%v err=%v，想要 stopped + 报因", rec.State, rec.Err)
			}
			if !strings.Contains(rec.Err.Error(), c.want) {
				t.Fatalf("报因=%q，想看到 %q", rec.Err, c.want)
			}
			if err := r.SetEnabled(context.Background(), c.plugin.name, true); err == nil {
				t.Fatal("校验失败的插件不该启用成功")
			}
			if c.plugin.started != 0 {
				t.Fatal("校验失败不该走到 Start")
			}
		})
	}
}

func TestEmptyNameIsNotRegistered(t *testing.T) {
	r := newRegistry(t, &fakePlugin{name: ""})
	if got := len(r.List()); got != 0 {
		t.Fatalf("无名插件不该进注册表，List=%d", got)
	}
}

func TestNameTakenIsRejected(t *testing.T) {
	p := &fakePlugin{name: "dup", provides: []string{PortTool}, tools: []v1.ToolSpec{{Name: "t"}}}
	r := New(Options{
		Factories: []v1.Factory{factory{p: p}},
		NewHost:   func(v1.Manifest) v1.Host { return fakeHost{} },
		Taken:     func(string) bool { return true },
	})
	rec, _ := r.Record("dup")
	if rec.State != StateStopped || rec.Err == nil {
		t.Fatalf("撞名应拒载：state=%v err=%v", rec.State, rec.Err)
	}
}

// TestDuplicateFactoryAtStartLogsAndRejects 两个编译期插件同名：后来的拒载、不顶掉先登记者，
// 并且必须留一行日志——撞名的那份连 entries 都进不去，/plugin 里看不到它。
func TestDuplicateFactoryAtStartLogsAndRejects(t *testing.T) {
	first := &fakePlugin{name: "same", provides: []string{PortTool}, tools: []v1.ToolSpec{{Name: "t"}}}
	second := &fakePlugin{name: "same", provides: []string{PortTool}, tools: []v1.ToolSpec{{Name: "t"}}}
	var events []string
	r := New(Options{
		Factories: []v1.Factory{factory{p: first}, factory{p: second}},
		NewHost:   func(v1.Manifest) v1.Host { return fakeHost{} },
		Log: func(_ port.LogLevel, _, event, _ string, _ ...any) {
			events = append(events, event)
		},
	})
	if got := len(r.List()); got != 1 {
		t.Fatalf("同名只该留一条，List=%d", got)
	}
	if rec, ok := r.Record("same"); !ok || rec.Err != nil {
		t.Fatalf("先登记者不该被后来的拖下水：%+v ok=%v", rec, ok)
	}
	if len(events) != 1 || events[0] != "log.plugin.t1_rejected" {
		t.Fatalf("后来的同名插件应记一行拒载日志，得到 %v", events)
	}
}

func TestEnableDisableRoundTrip(t *testing.T) {
	p := &fakePlugin{name: "mem", provides: []string{PortMemory}}
	r := newRegistry(t, p)
	if rec, _ := r.Record("mem"); rec.State != StateStopped {
		t.Fatalf("启动后应是 stopped，得到 %v", rec.State)
	}
	if err := r.SetEnabled(context.Background(), "mem", true); err != nil {
		t.Fatalf("启用失败：%v", err)
	}
	rec, _ := r.Record("mem")
	if rec.State != StateActive || rec.Guard == nil {
		t.Fatalf("应是 active + 有守卫，得到 %v guard=%v", rec.State, rec.Guard)
	}
	if _, _, ok := r.Active("mem"); !ok {
		t.Fatal("Active 取不到实例")
	}
	if err := r.SetEnabled(context.Background(), "mem", true); err != nil {
		t.Fatalf("重复启用不该报错：%v", err)
	}
	if err := r.SetEnabled(context.Background(), "mem", false); err != nil {
		t.Fatalf("停用失败：%v", err)
	}
	rec, _ = r.Record("mem")
	if rec.State != StateStopped || p.shutdowns != 1 {
		t.Fatalf("停用后 state=%v shutdowns=%d", rec.State, p.shutdowns)
	}
	if _, _, ok := r.Active("mem"); ok {
		t.Fatal("停用后不该再取到实例")
	}
	// 重新启用＝新实例
	if err := r.SetEnabled(context.Background(), "mem", true); err != nil {
		t.Fatalf("重新启用失败：%v", err)
	}
	if p.started != 2 {
		t.Fatalf("重新启用要造新实例，started=%d", p.started)
	}
}

func TestStartFailureLeavesStopped(t *testing.T) {
	p := &fakePlugin{name: "bad", provides: []string{PortMemory}, startErr: errors.New("boom")}
	r := newRegistry(t, p)
	if err := r.SetEnabled(context.Background(), "bad", true); err == nil {
		t.Fatal("Start 失败应报错")
	}
	rec, _ := r.Record("bad")
	if rec.State != StateStopped || rec.Err == nil {
		t.Fatalf("state=%v err=%v", rec.State, rec.Err)
	}
	if p.shutdowns != 1 {
		t.Fatalf("失败路径要收尾，shutdowns=%d", p.shutdowns)
	}
}

func TestProvidesMismatchRejected(t *testing.T) {
	p := &fakePlugin{name: "liar", provides: []string{PortLLM}, implement: []string{PortTool}}
	r := newRegistry(t, p)
	err := r.SetEnabled(context.Background(), "liar", true)
	if err == nil {
		t.Fatal("声明 llm 但没实现应拒载")
	}
	if !strings.Contains(err.Error(), "plugin.t1.provides_mismatch") &&
		!strings.Contains(err.Error(), "llm") {
		t.Fatalf("报因应指向供给面不符：%v", err)
	}
	if rec, _ := r.Record("liar"); rec.State != StateStopped {
		t.Fatalf("state=%v", rec.State)
	}
}

// TestEmptyToolListAllowed 声明 tool 但这一轮零工具是合法状态（D340）：工具面按轮给，
// 空库、游标停在根都会这样。拿启用时的一次采样当拒载理由，会把首次启用的记忆插件误杀。
func TestEmptyToolListAllowed(t *testing.T) {
	p := &fakePlugin{name: "empty", provides: []string{PortTool}}
	r := newRegistry(t, p)
	if err := r.SetEnabled(context.Background(), "empty", true); err != nil {
		t.Fatalf("零工具不该拒载：%v", err)
	}
	if rec, _ := r.Record("empty"); rec.State != StateActive {
		t.Fatalf("state=%v", rec.State)
	}
	if p.shutdowns != 0 {
		t.Fatalf("启用的插件不该被收尾，shutdowns=%d", p.shutdowns)
	}
}

func TestMemoryPluginsCoexist(t *testing.T) {
	// 记忆插件不再互斥（D372）：多份可以同时启用，谁回答由 memory.source 选中决定。
	// 旧口径在这里拒掉第二个，结果是把「选哪个」交给注册顺序，用户查不到原因。
	a := &fakePlugin{name: "a", provides: []string{PortMemory}}
	b := &fakePlugin{name: "b", provides: []string{PortMemory}}
	r := newRegistry(t, a, b)
	for _, name := range []string{"a", "b"} {
		if err := r.SetEnabled(context.Background(), name, true); err != nil {
			t.Fatalf("%s 启用应成功：%v", name, err)
		}
	}
	for _, name := range []string{"a", "b"} {
		if rec, _ := r.Record(name); rec.State != StateActive {
			t.Fatalf("%s state=%v，want Active", name, rec.State)
		}
	}
}

func TestDrainingRefusesNewCalls(t *testing.T) {
	p := &fakePlugin{name: "slow", provides: []string{PortMemory}}
	r := newRegistry(t, p)
	if err := r.SetEnabled(context.Background(), "slow", true); err != nil {
		t.Fatal(err)
	}
	_, g, _ := r.Active("slow")
	if !g.Enter() {
		t.Fatal("Active 时 Enter 应成功")
	}

	done := make(chan error, 1)
	go func() { done <- r.SetEnabled(context.Background(), "slow", false) }()

	// 等 Draining 的观测点是守卫本身：Registry 的锁在停用全程被持有，探 Record/Auth
	// 会一直阻塞到停完，探不出中间态。
	deadline := time.Now().Add(time.Second)
	closedEntry := false
	for time.Now().Before(deadline) {
		if g.Enter() {
			g.Leave()
			time.Sleep(time.Millisecond)
			continue
		}
		closedEntry = true
		break
	}
	if !closedEntry {
		t.Fatal("停用没有关掉入口")
	}
	select {
	case err := <-done:
		t.Fatalf("在途调用没跑完就不该返回：%v", err)
	case <-time.After(20 * time.Millisecond):
	}

	g.Leave()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("停用应成功：%v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("交还在途后停用没有返回")
	}
	if rec, _ := r.Record("slow"); rec.State != StateStopped {
		t.Fatalf("state=%v", rec.State)
	}
}

func TestDrainTimeoutStillShutsDown(t *testing.T) {
	p := &fakePlugin{name: "stuck", provides: []string{PortMemory}}
	r := New(Options{
		Factories:    []v1.Factory{factory{p: p}},
		NewHost:      func(v1.Manifest) v1.Host { return fakeHost{} },
		DrainTimeout: 10 * time.Millisecond,
	})
	if err := r.SetEnabled(context.Background(), "stuck", true); err != nil {
		t.Fatal(err)
	}
	_, g, _ := r.Active("stuck")
	g.Enter() // 故意不交还：模拟卡住的调用
	if err := r.SetEnabled(context.Background(), "stuck", false); err != nil {
		t.Fatalf("等待超时也该完成停用：%v", err)
	}
	if p.shutdowns != 1 {
		t.Fatalf("超时也照常 Shutdown，shutdowns=%d", p.shutdowns)
	}
	g.Leave()
}

func TestShutdownErrorSurfaces(t *testing.T) {
	p := &fakePlugin{name: "err", provides: []string{PortMemory}, shutErr: errors.New("half closed")}
	r := newRegistry(t, p)
	if err := r.SetEnabled(context.Background(), "err", true); err != nil {
		t.Fatal(err)
	}
	if err := r.SetEnabled(context.Background(), "err", false); err == nil {
		t.Fatal("Shutdown 失败要冒出来")
	}
	if rec, _ := r.Record("err"); rec.State != StateStopped {
		t.Fatalf("即便报错也要落到 stopped，得到 %v", rec.State)
	}
}

func TestCloseStopsEverything(t *testing.T) {
	a := &fakePlugin{name: "a", provides: []string{PortMemory}}
	b := &fakePlugin{name: "b", provides: []string{PortTool}, tools: []v1.ToolSpec{{Name: "t"}}}
	r := newRegistry(t, a, b)
	for _, n := range []string{"a", "b"} {
		if err := r.SetEnabled(context.Background(), n, true); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.Close(context.Background()); err != nil {
		t.Fatalf("Close 报错：%v", err)
	}
	for _, rec := range r.List() {
		if rec.State != StateStopped {
			t.Fatalf("%s 还在 %v", rec.Name, rec.State)
		}
	}
}

// TestPluginNameMustBeUsableAsDir 插件名拼进私有目录（`plugin-data/<name>`），所以除了
// 工具/命令名的限制，还不能带路径分隔符：否则一个名字就能把数据写到 profile 之外。
func TestPluginNameMustBeUsableAsDir(t *testing.T) {
	for _, name := range []string{"../escape", "a/b", `a\b`, "..", "."} {
		r := newRegistry(t, &fakePlugin{name: name})
		rec, ok := r.Record(name)
		if !ok {
			t.Fatalf("%q 没进注册表", name)
		}
		if rec.Err == nil {
			t.Fatalf("名字 %q 应被拒载（不能当目录名）", name)
		}
		if rec.State != StateStopped {
			t.Fatalf("名字 %q 被拒后应停在 Stopped，实际 %v", name, rec.State)
		}
	}
}

// TestEnableWhileDrainingQueuesUntilStopped 停用期间的启用排队生效（D355 复核结论）：
// disable 全程持注册表锁，enable 看不到 Draining 中间态，排队到停完之后照常 Create/Start。
func TestEnableWhileDrainingQueuesUntilStopped(t *testing.T) {
	p := &fakePlugin{name: "slow", provides: []string{PortMemory}, shutDelay: 150 * time.Millisecond}
	r := newRegistry(t, p)
	if err := r.SetEnabled(context.Background(), "slow", true); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- r.SetEnabled(context.Background(), "slow", false) }()

	// 等 Draining 的观测点是守卫本身：Registry 的锁在停用全程被持有，Record 会阻塞到
	// 停完，探不出中间态；入口被关（Enter 失败）= 已进 Draining。
	var closed bool
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if _, g, ok := r.Active("slow"); ok && g.Enter() {
			g.Leave()
			time.Sleep(time.Millisecond)
			continue
		}
		closed = true
		break
	}
	if !closed {
		t.Fatal("没等到 Draining 态")
	}
	// 停用全程持锁：此刻发出的 enable 排队到停完之后执行，不与收尾赛跑。
	// 终态 Active，且实例是停用后新建的（shutdowns=1、started=2）。
	go func() { time.Sleep(10 * time.Millisecond); _ = r.SetEnabled(context.Background(), "slow", true) }()
	if err := <-done; err != nil {
		t.Fatalf("停用应成功：%v", err)
	}
	wait := time.Now().Add(2 * time.Second)
	var rec Record
	for time.Now().Before(wait) {
		rec, _ = r.Record("slow")
		if rec.State == StateActive {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if rec.State != StateActive {
		t.Fatalf("停用期间的启用应排队生效：state=%v", rec.State)
	}
	if p.started != 2 || p.shutdowns != 1 {
		t.Fatalf("生命周期=%d/%d， want start 2 次（原启 + 排队重启）、shutdown 1 次", p.started, p.shutdowns)
	}
}

// TestSetEnabledUnknownName 未知名报因可读，不 panic。
func TestSetEnabledUnknownName(t *testing.T) {
	r := newRegistry(t)
	if err := r.SetEnabled(context.Background(), "nope", true); err == nil {
		t.Fatal("未知名应报因")
	}
}

// ———— 运行期注册（Tier-3 动态插件的入口，dynamic-plugin-design.md §3）———

// TestRegisterAtRuntime 构造后 Register 合法工厂：进 List、落 Stopped，启停走通且与
// 编译期插件无差别（Create/Start/Active 同一条路径）。
func TestRegisterAtRuntime(t *testing.T) {
	base := &fakePlugin{name: "compiled", provides: []string{PortTool}, tools: []v1.ToolSpec{{Name: "t"}}}
	r := newRegistry(t, base)
	dyn := &fakePlugin{name: "dynamic", provides: []string{PortTool}, tools: []v1.ToolSpec{{Name: "dt"}}}
	if err := r.Register(factory{p: dyn}); err != nil {
		t.Fatalf("运行期注册失败：%v", err)
	}
	recs := r.List()
	if len(recs) != 2 || recs[1].Name != "dynamic" {
		t.Fatalf("动态条目应追加在 List 末尾：%v", recs)
	}
	if rec := recs[1]; rec.State != StateStopped {
		t.Fatalf("注册后应停在 stopped，得到 %v", rec.State)
	}
	if err := r.SetEnabled(context.Background(), "dynamic", true); err != nil {
		t.Fatalf("启用失败：%v", err)
	}
	if rec, _ := r.Record("dynamic"); rec.State != StateActive {
		t.Fatalf("state=%v", rec.State)
	}
	if _, _, ok := r.Active("dynamic"); !ok {
		t.Fatal("动态插件启用后取不到实例")
	}
}

// TestRegisterDuplicate 运行期注册撞既有条目名：后到的拒载，既有条目原样不动。
func TestRegisterDuplicate(t *testing.T) {
	base := &fakePlugin{name: "dup", provides: []string{PortMemory}}
	r := newRegistry(t, base)
	if err := r.SetEnabled(context.Background(), "dup", true); err != nil {
		t.Fatal(err)
	}
	err := r.Register(factory{p: &fakePlugin{name: "dup", provides: []string{PortTool}}})
	if err == nil || !strings.Contains(err.Error(), "dup") {
		t.Fatalf("重名应拒载：%v", err)
	}
	rec, _ := r.Record("dup")
	if rec.State != StateActive || rec.Dynamic {
		t.Fatalf("既有条目被动了：state=%v dynamic=%v", rec.State, rec.Dynamic)
	}
}

// TestRegisterInvalidManifest 清单非法的动态插件：返回报因、条目照常进 List（/plugin
// 里可见报因）、启用被拒。
func TestRegisterInvalidManifest(t *testing.T) {
	r := newRegistry(t)
	err := r.Register(factory{p: &fakePlugin{name: "bad", api: 99}})
	if err == nil || !strings.Contains(err.Error(), "v99") {
		t.Fatalf("应返回清单报因：%v", err)
	}
	rec, ok := r.Record("bad")
	if !ok {
		t.Fatal("报因条目也该进注册表")
	}
	if rec.State != StateStopped || rec.Err == nil {
		t.Fatalf("state=%v err=%v", rec.State, rec.Err)
	}
	if err := r.SetEnabled(context.Background(), "bad", true); err == nil {
		t.Fatal("校验失败不该启用成功")
	}
}

// TestRegisterDynamicFlag 动态标记只给运行期注册的条目：构造期条目 Dynamic=false。
func TestRegisterDynamicFlag(t *testing.T) {
	base := &fakePlugin{name: "compiled", provides: []string{PortTool}}
	r := newRegistry(t, base)
	_ = r.Register(factory{p: &fakePlugin{name: "dynamic", provides: []string{PortTool}}})
	recs := r.List()
	if recs[0].Dynamic {
		t.Fatal("构造期条目不该带动态标记")
	}
	if !recs[1].Dynamic {
		t.Fatal("运行期注册的条目该带动态标记")
	}
}

// TestRegisterMemoryPluginsCoexistForDynamic 动态记忆插件与编译期条目同口径（D372）：
// 两个同时启用互不干扰，选中谁由选择器决定。
func TestRegisterMemoryPluginsCoexistForDynamic(t *testing.T) {
	base := &fakePlugin{name: "a", provides: []string{PortMemory}}
	r := newRegistry(t, base)
	if err := r.SetEnabled(context.Background(), "a", true); err != nil {
		t.Fatal(err)
	}
	_ = r.Register(factory{p: &fakePlugin{name: "dyn-mem", provides: []string{PortMemory}}})
	if err := r.SetEnabled(context.Background(), "dyn-mem", true); err != nil {
		t.Fatalf("动态记忆插件应能与既有条目并存：%v", err)
	}
	if rec, _ := r.Record("dyn-mem"); rec.State != StateActive {
		t.Fatalf("state=%v，want Active", rec.State)
	}
}

// TestRegisterNilFactoryAndNameless nil 工厂与无名清单：与 New 同口径不炸、不进表。
func TestRegisterNilFactoryAndNameless(t *testing.T) {
	r := newRegistry(t)
	if err := r.Register(nil); err != nil {
		t.Fatalf("nil 工厂应静默跳过：%v", err)
	}
	if err := r.Register(factory{p: &fakePlugin{name: ""}}); err == nil {
		t.Fatal("无名清单应报因给调用方")
	}
	if got := len(r.List()); got != 0 {
		t.Fatalf("不该有条目进表，List=%d", got)
	}
}

// ———— 重载语义（/plugin reload，dynamic-plugin-design.md §7.2）———

// TestSwapReplacesDynamicEntry 换工厂：条目还在、Dynamic 保持、新清单生效、状态归
// Stopped，旧实例先停掉（Shutdown 走一次）。
func TestSwapReplacesDynamicEntry(t *testing.T) {
	old := &fakePlugin{name: "dyn", provides: []string{PortTool}}
	r := newRegistry(t)
	if err := r.Register(factory{p: old}); err != nil {
		t.Fatal(err)
	}
	if err := r.SetEnabled(context.Background(), "dyn", true); err != nil {
		t.Fatal(err)
	}
	fresh := &fakePlugin{name: "dyn", provides: []string{PortTool}}
	if err := r.Swap(context.Background(), factory{p: fresh}); err != nil {
		t.Fatalf("Swap 失败：%v", err)
	}
	if old.shutdowns != 1 {
		t.Fatalf("旧实例没停（shutdowns=%d）", old.shutdowns)
	}
	rec, _ := r.Record("dyn")
	if rec.State != StateStopped || !rec.Dynamic {
		t.Fatalf("state=%v dynamic=%v", rec.State, rec.Dynamic)
	}
	if err := r.SetEnabled(context.Background(), "dyn", true); err != nil {
		t.Fatalf("换装后启用失败：%v", err)
	}
	if fresh.started != 1 || old.started != 1 {
		t.Fatalf("新实例没被用到：fresh=%d old=%d", fresh.started, old.started)
	}
}

// TestSwapRegistersUnknownName Swap 未注册过的名字：转成注册语义。
func TestSwapRegistersUnknownName(t *testing.T) {
	r := newRegistry(t)
	p := &fakePlugin{name: "new", provides: []string{PortTool}}
	if err := r.Swap(context.Background(), factory{p: p}); err != nil {
		t.Fatalf("Swap 失败：%v", err)
	}
	rec, ok := r.Record("new")
	if !ok || !rec.Dynamic || rec.State != StateStopped {
		t.Fatalf("rec=%+v ok=%v", rec, ok)
	}
}

// TestSwapRejectsStaticEntry 编译期条目换不了：报因且条目原样。
func TestSwapRejectsStaticEntry(t *testing.T) {
	p := &fakePlugin{name: "compiled", provides: []string{PortMemory}}
	r := newRegistry(t, p)
	err := r.Swap(context.Background(), factory{p: &fakePlugin{name: "compiled", provides: []string{PortMemory}}})
	if err == nil {
		t.Fatal("编译期条目应拒绝 Swap")
	}
	rec, _ := r.Record("compiled")
	if rec.State != StateStopped {
		t.Fatalf("条目被动了：%v", rec.State)
	}
}

// TestSwapInvalidManifest 新清单非法：条目留表、Stopted + 报因，启用被拒。
func TestSwapInvalidManifest(t *testing.T) {
	r := newRegistry(t)
	if err := r.Register(factory{p: &fakePlugin{name: "dyn", provides: []string{PortTool}}}); err != nil {
		t.Fatal(err)
	}
	if err := r.Swap(context.Background(), factory{p: &fakePlugin{name: "dyn", api: 99}}); err != nil {
		t.Fatalf("Swap 本身该成功（报因记在条目上）：%v", err)
	}
	rec, _ := r.Record("dyn")
	if rec.State != StateStopped || rec.Err == nil {
		t.Fatalf("state=%v err=%v", rec.State, rec.Err)
	}
	if err := r.SetEnabled(context.Background(), "dyn", true); err == nil {
		t.Fatal("新清单非法不该启用成功")
	}
}

// TestUnregisterRemovesDynamicEntry 摘除动态条目：活实例停掉、条目与顺序都摘掉；
// 未知名幂等。
func TestUnregisterRemovesDynamicEntry(t *testing.T) {
	p := &fakePlugin{name: "gone", provides: []string{PortTool}}
	r := newRegistry(t)
	if err := r.Register(factory{p: p}); err != nil {
		t.Fatal(err)
	}
	if err := r.SetEnabled(context.Background(), "gone", true); err != nil {
		t.Fatal(err)
	}
	if err := r.Unregister(context.Background(), "gone"); err != nil {
		t.Fatalf("Unregister 失败：%v", err)
	}
	if p.shutdowns != 1 {
		t.Fatalf("活实例没停（shutdowns=%d）", p.shutdowns)
	}
	if _, ok := r.Record("gone"); ok {
		t.Fatal("条目还在表里")
	}
	if err := r.Unregister(context.Background(), "gone"); err != nil {
		t.Fatalf("未知名应幂等：%v", err)
	}
}

// TestUnregisterRejectsStaticEntry 编译期条目拒绝摘除。
func TestUnregisterRejectsStaticEntry(t *testing.T) {
	r := newRegistry(t, &fakePlugin{name: "compiled", provides: []string{PortMemory}})
	if err := r.Unregister(context.Background(), "compiled"); err == nil {
		t.Fatal("编译期条目应拒绝摘除")
	}
	if _, ok := r.Record("compiled"); !ok {
		t.Fatal("编译期条目不该被摘掉")
	}
}
