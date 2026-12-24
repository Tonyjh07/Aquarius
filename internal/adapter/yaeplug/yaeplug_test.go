package yaeplug

// yaeplug_test.go 装载器的验收面（dynamic-plugin-design.md §10 的装载端到端在 T5 全量
// 过，这里锁单件行为）：装载成功走 tierone 启停真链路，拒载逐项报因，panic 边界与
// 符号黑名单各一条。

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/adapter/plugingo"
	"github.com/Tonyjh07/Aquarius/internal/plugin/tierone"
	v1 "github.com/Tonyjh07/Aquarius/pluginapi"
)

const testdataDir = "testdata/plugins"

// fakeHost 只用来喂 Create：装载器测试不关心 Host 提供了什么。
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

func loadAll(t *testing.T) []Plugin {
	t.Helper()
	return Load(Options{Dir: testdataDir})
}

func find(t *testing.T, ps []Plugin, name string) Plugin {
	t.Helper()
	for _, p := range ps {
		if p.Name == name {
			return p
		}
	}
	t.Fatalf("装载结果里没有插件 %s", name)
	return Plugin{}
}

// TestLoadEchoTool 端到端最小链路：解释装载 → tierone 注册 → 启用 → 工具调用回传。
// 顺带锁两件事实：跨文件符号按文件序可见（helpers.go 在 plugin.go 之前 Eval）；
// faceInstance 断得出 ToolProvider（FaceSet 的包装在作者的静态赋值点生成）。
func TestLoadEchoTool(t *testing.T) {
	p := find(t, loadAll(t), "echotool")
	if p.Err != nil {
		t.Fatalf("echotool 拒载：%v", p.Err)
	}
	if p.Factory == nil {
		t.Fatal("echotool 没给出工厂")
	}
	if m := p.Factory.Manifest(); m.Name != "echotool" || m.API != v1.APIVersion || len(m.Provides) != 1 || m.Provides[0] != "tool" {
		t.Fatalf("清单不符：%+v", m)
	}

	reg := tierone.New(tierone.Options{
		Factories: []v1.Factory{p.Factory},
		NewHost:   func(v1.Manifest) v1.Host { return fakeHost{} },
	})
	if err := reg.SetEnabled(context.Background(), "echotool", true); err != nil {
		t.Fatalf("启用失败：%v", err)
	}
	inst, _, ok := reg.Active("echotool")
	if !ok {
		t.Fatal("启用后取不到实例")
	}
	tp, ok := inst.(v1.ToolProvider)
	if !ok {
		t.Fatal("实例断不出 ToolProvider（FaceSet 包装没生成？）")
	}
	tools := tp.Tools(context.Background())
	if len(tools) != 1 || tools[0].Name != "echo" {
		t.Fatalf("工具清单不符：%+v", tools)
	}
	res, err := tp.Execute(context.Background(), v1.ToolCall{Name: "echo", Args: []byte(`{"x":1}`)})
	if err != nil || !res.OK {
		t.Fatalf("执行失败：res=%+v err=%v", res, err)
	}
	if res.Output != `echo: {"x":1}` {
		t.Fatalf("回传不符：%q", res.Output)
	}
}

// TestDynamicPluginSecretStore 动态插件对 Host 做 SecretStore 断言也能工作：
// 断言成功、读写往返，并把值存在宿主给的命名空间里。
func TestDynamicPluginSecretStore(t *testing.T) {
	p := find(t, loadAll(t), "secrettool")
	if p.Err != nil {
		t.Fatalf("secrettool 拒载：%v", p.Err)
	}
	store := &memSecretStore{vals: map[string]string{}}
	h := plugingo.NewHost(plugingo.HostOptions{Plugin: "secrettool", SecretStore: store})
	reg := tierone.New(tierone.Options{
		Factories: []v1.Factory{p.Factory},
		NewHost:   func(v1.Manifest) v1.Host { return h },
	})
	if err := reg.SetEnabled(context.Background(), "secrettool", true); err != nil {
		t.Fatalf("启用失败：%v", err)
	}
	inst, _, ok := reg.Active("secrettool")
	if !ok {
		t.Fatal("启用后取不到实例")
	}
	tp, ok := inst.(v1.ToolProvider)
	if !ok {
		t.Fatal("实例断不出 ToolProvider")
	}
	res, err := tp.Execute(context.Background(), v1.ToolCall{Name: "show_secret"})
	if err != nil || !res.OK || res.Output != "dynamic-secret" {
		t.Fatalf("执行失败：res=%+v err=%v", res, err)
	}
	if store.vals["token"] != "dynamic-secret" {
		t.Fatalf("值没落到宿主命名空间：%v", store.vals)
	}
}

type memSecretStore struct{ vals map[string]string }

func (m *memSecretStore) Get(_ context.Context, key string) (string, error) {
	v, ok := m.vals[key]
	if !ok {
		return "", errors.New("missing")
	}
	return v, nil
}
func (m *memSecretStore) Put(_ context.Context, key, value string) error {
	m.vals[key] = value
	return nil
}
func (m *memSecretStore) Delete(_ context.Context, key string) error {
	if _, ok := m.vals[key]; !ok {
		return errors.New("missing")
	}
	delete(m.vals, key)
	return nil
}

// TestLoadSkipsNonEntryManifest 没有 entry 段的清单是 Tier-2 的对象：静默跳过，
// 不进装载结果也不报因。
func TestLoadSkipsNonEntryManifest(t *testing.T) {
	for _, p := range loadAll(t) {
		if p.Name == "plainmcp" || strings.HasSuffix(p.Dir, "plainmcp") {
			t.Fatal("Tier-2 清单不该出现在 Tier-3 装载结果里")
		}
	}
}

// TestLoadMissingDir 目录不存在 = 空结果，不报错（profile 没建插件目录是常态）。
func TestLoadMissingDir(t *testing.T) {
	ps := Load(Options{Dir: testdataDir + "/../no-such-dir"})
	if len(ps) != 0 {
		t.Fatalf("空目录应得空表，实际 %d 个", len(ps))
	}
}

// TestLoadRefusals 拒载逐项报因：报因是稳定片段断言（目录名、入口名、签名形状），
// 不绑中文措辞。
func TestLoadRefusals(t *testing.T) {
	cases := []struct {
		name string
		want string
	}{
		{"wrongname", "wrongname"},      // 清单名与目录名不一致
		{"badentry", "Missing"},         // 入口符号不存在
		{"badsig", "pluginapi.FaceSet"}, // 入口签名不符（返回裸 Instance）
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := find(t, loadAll(t), c.name)
			if p.Factory != nil {
				t.Fatalf("%s 应拒载", c.name)
			}
			if p.Err == nil || !strings.Contains(p.Err.Error(), c.want) {
				t.Fatalf("报因=%v，想看到 %q", p.Err, c.want)
			}
		})
	}
}

// TestLoadIsolation 一个插件拒载不影响其他：坏清单目录在结果里有报因条目，
// echotool 照常装载成功（软启动）。
func TestLoadIsolation(t *testing.T) {
	ps := loadAll(t)
	var loaded, refused int
	for _, p := range ps {
		if p.Factory != nil {
			loaded++
		} else {
			refused++
		}
	}
	if loaded == 0 || refused == 0 {
		t.Fatalf("测试前提不成立：loaded=%d refused=%d（testdata 应两者都有）", loaded, refused)
	}
	if p := find(t, ps, "echotool"); p.Err != nil {
		t.Fatalf("echotool 被别的插件连坐：%v", p.Err)
	}
}

// TestCreateFaceMismatch 声明了面但 FaceSet 没给：Create 报因（声明 memory、只赋 Tool）。
func TestCreateFaceMismatch(t *testing.T) {
	p := find(t, loadAll(t), "facemismatch")
	if p.Err != nil {
		t.Fatalf("装载期就该过（一致性校验在 Create）：%v", p.Err)
	}
	_, err := p.Factory.Create(fakeHost{})
	if err == nil || !strings.Contains(err.Error(), "memory") {
		t.Fatalf("Create 应报 memory 面缺失：%v", err)
	}
}

// TestExecutePanicRecovered 插件 panic 穿不出转发适配器：收成该次调用失败，宿主活着。
func TestExecutePanicRecovered(t *testing.T) {
	p := find(t, loadAll(t), "panicface")
	if p.Err != nil {
		t.Fatalf("panicface 拒载：%v", p.Err)
	}
	inst, err := p.Factory.Create(fakeHost{})
	if err != nil {
		t.Fatalf("Create 失败：%v", err)
	}
	tp := inst.(v1.ToolProvider)
	_, err = tp.Execute(context.Background(), v1.ToolCall{Name: "boom"})
	if err == nil || !strings.Contains(err.Error(), "plugin blew up") {
		t.Fatalf("panic 应收成调用失败：%v", err)
	}
	// panic 之后的实例还能走收尾（tierone 停用纪律的前提）。
	if err := inst.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown 失败：%v", err)
	}
}

// TestRegisterIntoTierOne T2 的运行期注册入口接动态工厂：Register → SetEnabled 全链路。
func TestRegisterIntoTierOne(t *testing.T) {
	p := find(t, loadAll(t), "echotool")
	reg := tierone.New(tierone.Options{NewHost: func(v1.Manifest) v1.Host { return fakeHost{} }})
	if err := reg.Register(p.Factory); err != nil {
		t.Fatalf("运行期注册失败：%v", err)
	}
	rec, ok := reg.Record("echotool")
	if !ok {
		t.Fatal("注册后查不到条目")
	}
	if !rec.Dynamic {
		t.Fatal("运行期注册的条目该带动态标记")
	}
	if err := reg.SetEnabled(context.Background(), "echotool", true); err != nil {
		t.Fatalf("启用失败：%v", err)
	}
}

// TestCreateEntryPanicRecovered 入口函数本身 panic：收成启用失败（tierone 按 Create 失败处理）。
func TestCreateEntryPanicRecovered(t *testing.T) {
	f := &dynamicFactory{
		manifest: v1.Manifest{Name: "panic-entry", API: v1.APIVersion},
		entry: func(*v1.Host) (v1.FaceSet, error) {
			panic("entry blew up")
		},
	}
	_, err := f.Create(fakeHost{})
	if err == nil || !strings.Contains(err.Error(), "entry blew up") {
		t.Fatalf("入口 panic 应收成启用失败：%v", err)
	}
}

// TestOsExitBlacklisted 符号黑名单在解释器里没有 os.Exit：引用它的源码在装载期就被
// 拒载。yaegi 在 Eval 函数体时就解析引用的符号，所以不是「装上等调用才炸」——这比
// 让插件带着一颗雷跑起来要好。
func TestOsExitBlacklisted(t *testing.T) {
	p := find(t, loadAll(t), "osexit")
	if p.Err == nil || !strings.Contains(p.Err.Error(), "no symbol Exit") {
		t.Fatalf("装载期应报 os.Exit 不可用：%v", p.Err)
	}
}

// TestCheckFacesUndeclared 赋了未声明的面：反向一致性也要报因。
func TestCheckFacesUndeclared(t *testing.T) {
	err := checkFaces("x", []string{"tool"}, v1.FaceSet{Tool: faceToolStub{}, Memory: faceMemoryStub{}})
	if err == nil || !strings.Contains(err.Error(), "memory") {
		t.Fatalf("应报 memory 未声明：%v", err)
	}
	if err := checkFaces("x", []string{"tool"}, v1.FaceSet{Tool: faceToolStub{}}); err != nil {
		t.Fatalf("一致时不应报因：%v", err)
	}
	// 未知词不在这里报因（tierone 的清单校验管）。
	if err := checkFaces("x", []string{"magic"}, v1.FaceSet{}); err != nil {
		t.Fatalf("未知词不该在这里报因：%v", err)
	}
}

// ———— 一致性测试用的最小桩 ————

type faceToolStub struct{}

func (faceToolStub) Tools(context.Context) []v1.ToolSpec { return nil }
func (faceToolStub) Execute(context.Context, v1.ToolCall) (v1.ToolResult, error) {
	return v1.ToolResult{}, errors.New("stub")
}

type faceMemoryStub struct{}

func (faceMemoryStub) Recall(context.Context, v1.MemoryRequest) (v1.MemoryContext, error) {
	return v1.MemoryContext{}, errors.New("stub")
}

// TestExecSubprocess 手写的 os/exec 符号表要真能拉起子进程。这张表没有上游
// go1_22_*.go 可拷（yaegi 的生成清单里就没有 os/exec），靠人维护，所以得用一次
// 真调用钉住：只验「符号在表里」查不出 Cmd 的方法有没有被解释器正确反射。
func TestExecSubprocess(t *testing.T) {
	p := find(t, loadAll(t), "execplug")
	if p.Err != nil {
		t.Fatalf("execplug 拒载：%v", p.Err)
	}
	inst, err := p.Factory.Create(fakeHost{})
	if err != nil {
		t.Fatalf("Create 失败：%v", err)
	}
	tp, ok := inst.(v1.ToolProvider)
	if !ok {
		t.Fatal("实例给不出工具面")
	}
	res, err := tp.Execute(context.Background(), v1.ToolCall{Name: "exec"})
	if err != nil || !res.OK {
		t.Fatalf("执行失败：res=%+v err=%v", res, err)
	}
	if !strings.Contains(res.Output, "exec-ok") {
		t.Fatalf("子进程输出不符：%q", res.Output)
	}
}
