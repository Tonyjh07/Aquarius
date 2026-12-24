package yaeplug

// factory.go Factory 适配：解释出的入口函数包成 pluginapi.Factory，FaceSet 装进固定
// 转发适配器交给 tierone。两条边界纪律（dynamic-plugin-design.md §4/§5）：
//
//  1. FaceSet 与清单 provides 的一致性校验在 Create 时做——声明了面但字段为 nil、
//     赋了未声明的面，都拒载报因；tierone 看到的实例永远「声明与实现一致」。
//  2. 每次跨解释器调用处 recover：插件 panic = 该次调用失败 + 一条报因，实例照
//     Tier-1 的死亡重建纪律处理（tierone 侧），宿主不因插件 panic 带崩。

import (
	"context"
	"fmt"
	"time"

	v1 "github.com/Tonyjh07/Aquarius/pluginapi"
)

// dynamicFactory 清单 + 解释出的入口函数。Manifest 是纯函数（清单快照），Create 在
// 启用时才解释调用入口。
type dynamicFactory struct {
	manifest v1.Manifest
	entry    entryFunc
}

func (f *dynamicFactory) Manifest() v1.Manifest { return f.manifest }

// drainTimeout 一致性校验失败时收尾实例的等待上限（与 tierone 的 defaultDrainTimeout
// 同档：不引 tierone 包，只对齐数值）。
const drainTimeout = 10 * time.Second

// Create 调入口、校验 FaceSet 与清单的一致性、装进转发适配器。
func (f *dynamicFactory) Create(h v1.Host) (inst v1.Instance, err error) {
	fs, err := f.callEntry(h)
	if err != nil {
		return nil, err
	}
	if fs.Instance == nil {
		return nil, refusal("plugin.t3.instance_missing", "name", f.manifest.Name)
	}
	if err := checkFaces(f.manifest.Name, f.manifest.Provides, fs); err != nil {
		// 校验失败的实例就地收尾：与 tierone 启用失败路径的 Shutdown 纪律同款。
		ctx, cancel := context.WithTimeout(context.Background(), drainTimeout)
		defer cancel()
		_ = fs.Instance.Shutdown(ctx)
		return nil, err
	}
	return faceInstance{name: f.manifest.Name, Instance: fs.Instance, fs: fs}, nil
}

// callEntry 带 recover 调入口函数：解释器内部的 panic 会以 Go panic 穿出，这里收成
// 报因（启用失败，tierone 按「Create 失败」处理）。
func (f *dynamicFactory) callEntry(h v1.Host) (fs v1.FaceSet, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = refusal("plugin.t3.panic", "name", f.manifest.Name, "err", panicInfo(r))
		}
	}()
	return f.entry(&h)
}

// faceNames 供给面词表 → FaceSet 字段取值器。词表名与 pluginapi.Manifest.Provides
// 的取值一致（tierone 按同一份词表校验），表是映射关系的唯一出处。
var faceNames = map[string]func(v1.FaceSet) bool{
	"tool":       func(fs v1.FaceSet) bool { return fs.Tool != nil },
	"llm":        func(fs v1.FaceSet) bool { return fs.LLM != nil },
	"memory":     func(fs v1.FaceSet) bool { return fs.Memory != nil },
	"ingest":     func(fs v1.FaceSet) bool { return fs.Ingest != nil },
	"output":     func(fs v1.FaceSet) bool { return fs.Output != nil },
	"transcribe": func(fs v1.FaceSet) bool { return fs.Transcribe != nil },
	"synthesize": func(fs v1.FaceSet) bool { return fs.Synthesize != nil },
	"secrets":    func(fs v1.FaceSet) bool { return fs.Secrets != nil },
	"command":    func(fs v1.FaceSet) bool { return fs.Command != nil },
	"view":       func(fs v1.FaceSet) bool { return fs.View != nil },
	"settings":   func(fs v1.FaceSet) bool { return fs.Settings != nil },
	"input":      func(fs v1.FaceSet) bool { return fs.Input != nil },
	"prompt":     func(fs v1.FaceSet) bool { return fs.Prompt != nil },
}

// checkFaces FaceSet 与清单 provides 的一致性：声明了面但字段为 nil
// （plugin.t3.face_missing）、赋了未声明的面（plugin.t3.face_undeclared），都报因。
// 双向都查：清单是 /plugin 展示与挂载的依据，FaceSet 是实际能力，两份事实必须指
// 同一组面。
func checkFaces(name string, provides []string, fs v1.FaceSet) error {
	declared := make(map[string]bool, len(provides))
	for _, port := range provides {
		get, known := faceNames[port]
		if !known {
			continue // 未知词由 tierone 的清单校验拒载，这里不重复报因
		}
		declared[port] = true
		if !get(fs) {
			return refusal("plugin.t3.face_missing", "name", name, "port", port)
		}
	}
	for port, get := range faceNames {
		if get(fs) && !declared[port] {
			return refusal("plugin.t3.face_undeclared", "name", name, "port", port)
		}
	}
	return nil
}

// faceInstance 固定转发适配器：实现全部供给面，逐个方法转发到 FaceSet 对应字段。
// 字段非 nil 才可能被转发到（Create 已做一致性校验），方法里的 nil 检查是兜底——
// 命中即说明校验与转发之间出了程序 bug，报错而不是 nil 调用 panic。
//
// panic 边界（§4.3）：每个转发方法 recover 解释器穿出的 panic，收成该次调用失败。
type faceInstance struct {
	name string
	v1.Instance
	fs v1.FaceSet
}

// forward 转发调用的公共骨架：兜底 nil 检查 + panic recover。
func (f faceInstance) forward(face string, fn func() error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = refusal("plugin.t3.panic", "name", f.name, "face", face, "err", panicInfo(r))
		}
	}()
	return fn()
}

func panicInfo(r any) string {
	return fmt.Sprintf("%v", r)
}

// ---- 工具面 ----

func (f faceInstance) Tools(ctx context.Context) []v1.ToolSpec {
	if f.fs.Tool == nil {
		return nil
	}
	var out []v1.ToolSpec
	_ = f.forward("tool", func() error {
		out = f.fs.Tool.Tools(ctx)
		return nil
	})
	return out
}

func (f faceInstance) Execute(ctx context.Context, call v1.ToolCall) (res v1.ToolResult, err error) {
	if f.fs.Tool == nil {
		return res, refusal("plugin.t3.face_missing", "name", f.name, "port", "tool")
	}
	err = f.forward("tool", func() error {
		res, err = f.fs.Tool.Execute(ctx, call)
		return err
	})
	return res, err
}

// ---- 模型面（llm 链中一环）----

func (f faceInstance) Generate(ctx context.Context, req v1.GenerateRequest) (st v1.Stream, err error) {
	if f.fs.LLM == nil {
		return nil, refusal("plugin.t3.face_missing", "name", f.name, "port", "llm")
	}
	err = f.forward("llm", func() error {
		st, err = f.fs.LLM.Generate(ctx, req)
		return err
	})
	return st, err
}

func (f faceInstance) Models(ctx context.Context) (out []v1.ModelInfo, err error) {
	if f.fs.LLM == nil {
		return nil, refusal("plugin.t3.face_missing", "name", f.name, "port", "llm")
	}
	err = f.forward("llm", func() error {
		out, err = f.fs.LLM.Models(ctx)
		return err
	})
	return out, err
}

// ---- 记忆面：同一时刻至多一个插件拥有记忆（D337/D342）----

func (f faceInstance) Recall(ctx context.Context, req v1.MemoryRequest) (mc v1.MemoryContext, err error) {
	if f.fs.Memory == nil {
		return mc, refusal("plugin.t3.face_missing", "name", f.name, "port", "memory")
	}
	err = f.forward("memory", func() error {
		mc, err = f.fs.Memory.Recall(ctx, req)
		return err
	})
	return mc, err
}

// ---- 摄取面（内置优先）----

func (f faceInstance) Accepts(raw v1.RawInput) bool {
	if f.fs.Ingest == nil {
		return false
	}
	out := false
	_ = f.forward("ingest", func() error {
		out = f.fs.Ingest.Accepts(raw)
		return nil
	})
	return out
}

func (f faceInstance) Ingest(ctx context.Context, raw v1.RawInput) (rep v1.IngestReport, err error) {
	if f.fs.Ingest == nil {
		return rep, refusal("plugin.t3.face_missing", "name", f.name, "port", "ingest")
	}
	err = f.forward("ingest", func() error {
		rep, err = f.fs.Ingest.Ingest(ctx, raw)
		return err
	})
	return rep, err
}

// ---- 输出面（扇出）----

func (f faceInstance) Name() string {
	if f.fs.Output == nil {
		return ""
	}
	out := ""
	_ = f.forward("output", func() error {
		out = f.fs.Output.Name()
		return nil
	})
	return out
}

func (f faceInstance) Deliver(ctx context.Context, req v1.OutputRequest) error {
	if f.fs.Output == nil {
		return refusal("plugin.t3.face_missing", "name", f.name, "port", "output")
	}
	return f.forward("output", func() error {
		return f.fs.Output.Deliver(ctx, req)
	})
}

// ---- 语音面（启用即接管，第一个赢）----

func (f faceInstance) Transcribe(ctx context.Context, audio v1.BlobRef, lang string) (out string, err error) {
	if f.fs.Transcribe == nil {
		return out, refusal("plugin.t3.face_missing", "name", f.name, "port", "transcribe")
	}
	err = f.forward("transcribe", func() error {
		out, err = f.fs.Transcribe.Transcribe(ctx, audio, lang)
		return err
	})
	return out, err
}

func (f faceInstance) Synthesize(ctx context.Context, req v1.SpeechRequest) (ref v1.BlobRef, err error) {
	if f.fs.Synthesize == nil {
		return ref, refusal("plugin.t3.face_missing", "name", f.name, "port", "synthesize")
	}
	err = f.forward("synthesize", func() error {
		ref, err = f.fs.Synthesize.Synthesize(ctx, req)
		return err
	})
	return ref, err
}

// ---- 密钥兜底面：独占槽第一个赢（D356）----

func (f faceInstance) Get(ctx context.Context, key string) (out string, err error) {
	if f.fs.Secrets == nil {
		return out, refusal("plugin.t3.face_missing", "name", f.name, "port", "secrets")
	}
	err = f.forward("secrets", func() error {
		out, err = f.fs.Secrets.Get(ctx, key)
		return err
	})
	return out, err
}

// ---- 命令面 ----

func (f faceInstance) Commands() []v1.CommandSpec {
	if f.fs.Command == nil {
		return nil
	}
	var out []v1.CommandSpec
	_ = f.forward("command", func() error {
		out = f.fs.Command.Commands()
		return nil
	})
	return out
}

func (f faceInstance) Run(ctx context.Context, name string, args []string) (out string, err error) {
	if f.fs.Command == nil {
		return out, refusal("plugin.t3.face_missing", "name", f.name, "port", "command")
	}
	err = f.forward("command", func() error {
		out, err = f.fs.Command.Run(ctx, name, args)
		return err
	})
	return out, err
}

// ---- 面板面 ----

func (f faceInstance) Views() []v1.ViewSpec {
	if f.fs.View == nil {
		return nil
	}
	var out []v1.ViewSpec
	_ = f.forward("view", func() error {
		out = f.fs.View.Views()
		return nil
	})
	return out
}

func (f faceInstance) Render(ctx context.Context, viewID string) (n v1.Node, err error) {
	if f.fs.View == nil {
		return n, refusal("plugin.t3.face_missing", "name", f.name, "port", "view")
	}
	err = f.forward("view", func() error {
		n, err = f.fs.View.Render(ctx, viewID)
		return err
	})
	return n, err
}

func (f faceInstance) OnAction(ctx context.Context, act v1.ViewAction) (n v1.Node, err error) {
	if f.fs.View == nil {
		return n, refusal("plugin.t3.face_missing", "name", f.name, "port", "view")
	}
	err = f.forward("view", func() error {
		n, err = f.fs.View.OnAction(ctx, act)
		return err
	})
	return n, err
}

// ---- 设置节面 ----

func (f faceInstance) Sections() []v1.SettingsSection {
	if f.fs.Settings == nil {
		return nil
	}
	var out []v1.SettingsSection
	_ = f.forward("settings", func() error {
		out = f.fs.Settings.Sections()
		return nil
	})
	return out
}

func (f faceInstance) ApplySettings(ctx context.Context, patch v1.SettingsPatch) error {
	if f.fs.Settings == nil {
		return refusal("plugin.t3.face_missing", "name", f.name, "port", "settings")
	}
	return f.forward("settings", func() error {
		return f.fs.Settings.ApplySettings(ctx, patch)
	})
}
