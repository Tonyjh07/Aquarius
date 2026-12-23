package boot

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/adapter/decorate"
	"github.com/Tonyjh07/Aquarius/internal/plugin/tierone"
	v1 "github.com/Tonyjh07/Aquarius/pluginapi"
)

type depBootFactory struct {
	name     string
	version  string
	deps     []v1.Dependency
	provides []string
	lifeLog  *[]string
	shutErr  error
}

func (f depBootFactory) Manifest() v1.Manifest {
	return v1.Manifest{
		Name: f.name, API: v1.APIVersion, Provides: f.provides,
		Version: f.version, Depends: append([]v1.Dependency(nil), f.deps...),
	}
}

func (f depBootFactory) Create(v1.Host) (v1.Instance, error) {
	return depBootInstance{f: f}, nil
}

type depBootInstance struct{ f depBootFactory }

func (i depBootInstance) Start() error {
	if i.f.lifeLog != nil {
		*i.f.lifeLog = append(*i.f.lifeLog, "+"+i.f.name)
	}
	return nil
}

func (i depBootInstance) Shutdown(context.Context) error {
	if i.f.lifeLog != nil {
		*i.f.lifeLog = append(*i.f.lifeLog, "-"+i.f.name)
	}
	return i.f.shutErr
}

func (i depBootInstance) Tools(context.Context) []v1.ToolSpec {
	return []v1.ToolSpec{{Name: i.f.name + "_tool", Risk: v1.RiskSafe}}
}

func (i depBootInstance) Execute(context.Context, v1.ToolCall) (v1.ToolResult, error) {
	return v1.ToolResult{OK: true}, nil
}

func hardDep(name, min string) v1.Dependency {
	return v1.Dependency{Name: name, MinVersion: min}
}

func TestStartTierOneTopoOrderAndWaitingProjection(t *testing.T) {
	var log []string
	base := depBootFactory{name: "base", version: "1.2.0", provides: []string{"tool"}, lifeLog: &log}
	app := depBootFactory{name: "app", deps: []v1.Dependency{hardDep("base", "1.0.0")}, provides: []string{"tool"}, lifeLog: &log}

	w, _ := newBootWiring(t, `{"plugins":{"base":{"enabled":true},"app":{"enabled":true}}}`, app, base)
	w.startTierOne(context.Background())
	if got := strings.Join(log, ","); got != "+base,+app" {
		t.Fatalf("启动顺序 = %s, want +base,+app", got)
	}
	var active []string
	for _, rec := range w.plugins1.ActiveOrder() {
		active = append(active, rec.Name)
	}
	if strings.Join(active, ",") != "base,app" {
		t.Fatalf("ActiveOrder = %v", active)
	}
	for _, name := range []string{"base", "app"} {
		if w.pluginSets[name] == nil {
			t.Fatalf("%s 工具面没挂上", name)
		}
	}

	// 依赖被配置停用：依赖方意图仍为真，进入等待依赖（非报错）。
	w2, notes := newBootWiring(t, `{"plugins":{"base":{"enabled":false},"app":{"enabled":true}}}`, app, base)
	w2.startTierOne(context.Background())
	rec, _ := w2.plugins1.Record("app")
	if rec.State != tierone.StateWaiting || rec.Err != nil || !rec.Desired || rec.Waiting == "" {
		t.Fatalf("app = %+v, want Waiting + 意图保留", rec)
	}
	admin := tierOneAdmin{w: w2}
	var appInfo, baseInfo bool
	for _, p := range admin.Plugins() {
		switch p.Name {
		case "app":
			appInfo = p.Enabled && p.Status == "waiting" && p.Waiting != "" && len(p.Depends) == 1 && p.Depends[0].Name == "base"
		case "base":
			baseInfo = !p.Enabled && p.Status == "stopped" &&
				len(p.Dependents) == 1 && p.Dependents[0] == "app" &&
				len(p.HardDependents) == 1 && p.HardDependents[0] == "app"
		}
	}
	if !appInfo || !baseInfo {
		t.Fatalf("投影不完整：app=%v base=%v list=%+v", appInfo, baseInfo, admin.Plugins())
	}
	if !strings.Contains((*notes).String(), "log.plugin.t1_waiting") {
		t.Fatalf("等待依赖应落日志：%v", *notes)
	}
}

func TestCascadeToggleKeepsIntentAuditsAndRestores(t *testing.T) {
	var log []string
	base := depBootFactory{name: "base", version: "1.0.0", provides: []string{"tool"}, lifeLog: &log}
	app := depBootFactory{name: "app", deps: []v1.Dependency{hardDep("base", "1.0.0")}, provides: []string{"tool"}, lifeLog: &log}
	w, notes := newBootWiring(t, `{"plugins":{"base":{"enabled":false},"app":{"enabled":true}}}`, base, app)
	audit, err := decorate.NewAudit(filepath.Join(w.profileDir, "audit.log"), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	w.audit = audit
	w.startTierOne(context.Background())

	admin := tierOneAdmin{w: w}
	// 用户启用 base：app 按拓扑序自动恢复并挂回工具面。
	if err := admin.Enable(context.Background(), "base"); err != nil {
		t.Fatal(err)
	}
	if rec, _ := w.plugins1.Record("app"); rec.State != tierone.StateActive || !rec.Desired {
		t.Fatalf("app = %+v, want Active", rec)
	}
	if w.pluginSets["app"] == nil {
		t.Fatal("app 自动恢复后工具面应挂回")
	}
	if !strings.Contains((*notes).String(), "log.plugin.t1_cascade_on") {
		t.Fatalf("级联恢复应记日志：%v", *notes)
	}
	if !w.cfg.Plugins["base"].IsEnabled() {
		t.Fatal("base 意图应写回")
	}

	// 用户停用 base：app 一并停用并摘工具面，但意图仍为真；配置只改 base。
	if err := admin.Disable("base"); err != nil {
		t.Fatal(err)
	}
	recApp, _ := w.plugins1.Record("app")
	if recApp.State != tierone.StateWaiting || !recApp.Desired || recApp.Waiting == "" {
		t.Fatalf("app = %+v, want Waiting + 意图保留", recApp)
	}
	if w.pluginSets["app"] != nil {
		t.Fatal("app 被级联停用后工具面应摘除")
	}
	if w.cfg.Plugins["base"].IsEnabled() {
		t.Fatal("base 意图应写回停用")
	}
	if !w.cfg.Plugins["app"].IsEnabled() {
		t.Fatal("级联停用不应改写依赖方意图")
	}
	if !strings.Contains((*notes).String(), "log.plugin.t1_cascade_off") {
		t.Fatalf("级联停用应记日志：%v", *notes)
	}
	if err := audit.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(w.profileDir, "audit.log"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, want := range []string{`"kind":"plugin"`, `"name":"base"`, `"action":"enable"`, `"action":"disable"`, `"name":"app"`, `"action":"auto-enable"`, `"action":"auto-disable"`} {
		if !strings.Contains(text, want) {
			t.Fatalf("审计日志缺 %s：%s", want, text)
		}
	}

	// 再启用 base：app 自动恢复。
	if err := admin.Enable(context.Background(), "base"); err != nil {
		t.Fatal(err)
	}
	if rec, _ := w.plugins1.Record("app"); rec.State != tierone.StateActive {
		t.Fatalf("app = %+v, want 自动恢复 Active", rec)
	}
}

func TestExplicitEnableRejectDoesNotPersistIntent(t *testing.T) {
	base := depBootFactory{name: "base", version: "1.2.0", provides: []string{"tool"}}
	app := depBootFactory{name: "app", deps: []v1.Dependency{hardDep("base", "1.3.0")}, provides: []string{"tool"}}
	w, _ := newBootWiring(t, `{"plugins":{"base":{"enabled":false},"app":{"enabled":false}}}`, base, app)
	w.startTierOne(context.Background())

	admin := tierOneAdmin{w: w}
	err := admin.Enable(context.Background(), "app")
	if err == nil || !strings.Contains(err.Error(), "base") {
		t.Fatalf("缺依赖启用错误 = %v", err)
	}
	if w.cfg.Plugins["app"].IsEnabled() {
		t.Fatal("拒启用不应写回意图")
	}
	if rec, _ := w.plugins1.Record("app"); rec.Desired || rec.State != tierone.StateStopped {
		t.Fatalf("app = %+v", rec)
	}
	// 启用依赖但版本不足同样拒绝且不写意图。
	if err := admin.Enable(context.Background(), "base"); err != nil {
		t.Fatal(err)
	}
	err = admin.Enable(context.Background(), "app")
	if err == nil || !strings.Contains(err.Error(), "1.3.0") || !strings.Contains(err.Error(), "1.2.0") {
		t.Fatalf("版本不足错误 = %v", err)
	}
	if w.cfg.Plugins["app"].IsEnabled() {
		t.Fatal("版本不足拒启用不应写回意图")
	}
}

func TestDisableShutdownErrorAuditsFailure(t *testing.T) {
	base := depBootFactory{name: "base", version: "1.0.0", provides: []string{"tool"},
		shutErr: errors.New("shutdown boom")}
	w, _ := newBootWiring(t, `{"plugins":{"base":{"enabled":true}}}`, base)
	audit, err := decorate.NewAudit(filepath.Join(w.profileDir, "audit.log"), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	w.audit = audit
	w.startTierOne(context.Background())
	admin := tierOneAdmin{w: w}
	if err := admin.Disable("base"); err == nil {
		t.Fatal("停用关闭失败应返回错误")
	}
	if err := audit.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(w.profileDir, "audit.log"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, want := range []string{`"kind":"plugin"`, `"name":"base"`, `"action":"disable"`, `"ok":false`, `"err":`} {
		if !strings.Contains(text, want) {
			t.Fatalf("审计缺 %s：%s", want, text)
		}
	}
}
