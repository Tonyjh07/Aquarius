package boot

import (
	"context"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/plugin"
	"github.com/Tonyjh07/Aquarius/internal/port"
	v1 "github.com/Tonyjh07/Aquarius/pluginapi"
)

// inboundPlugin 同时供给 input 与 prompt 两个入站面，用于路由顺序/静音测试。
type inboundPlugin struct {
	name    string
	depends string
}

func (p inboundPlugin) Manifest() v1.Manifest {
	m := v1.Manifest{Name: p.name, API: v1.APIVersion, Provides: []string{"input", "prompt"}}
	if p.depends != "" {
		m.Depends = []v1.Dependency{{Name: p.depends}}
	}
	return m
}

func (p inboundPlugin) Create(v1.Host) (v1.Instance, error) { return inboundInst{name: p.name}, nil }

type inboundInst struct{ name string }

func (inboundInst) Start() error                   { return nil }
func (inboundInst) Shutdown(context.Context) error { return nil }

func (i inboundInst) Transform(ctx context.Context, in v1.InputDraft) (v1.InputDraft, error) {
	in.Text += "+" + i.name
	return in, nil
}

func (i inboundInst) Sections(ctx context.Context) []v1.PromptSection {
	return []v1.PromptSection{{Text: "sec-" + i.name}}
}

func (i inboundInst) Notes(ctx context.Context, info v1.PromptInfo) []v1.PromptNote {
	return []v1.PromptNote{{Text: "note-" + i.name}}
}

// TestInboundRouteOrderAndMute 入站贡献按硬依赖拓扑序给出；静音通道从结果消失并在
// MutedPrompts 可见。
func TestInboundRouteOrderAndMute(t *testing.T) {
	w, _ := newBootWiring(t, `{"plugins":{"base":{"inbound_muted":["prompt"]}}}`,
		inboundPlugin{name: "top", depends: "base"}, inboundPlugin{name: "base"})
	w.startTierOne(context.Background())

	// 即使 top 先登记，硬依赖拓扑序仍把 base 排在前面。
	in := w.inbound().Inputs()
	if len(in) != 2 || in[0].Plugin != "base" || in[1].Plugin != "top" {
		t.Fatalf("改写器顺序应为 [base top]，得到 %+v", in)
	}
	s := in[0].Fn
	if out, err := s.TransformInput(context.Background(), "hi", nil); err != nil || out != "hi+base" {
		t.Fatalf("base 改写 = %q, %v", out, err)
	}
	prompts := w.inbound().Prompts()
	if len(prompts) != 1 || prompts[0].Plugin != "top" {
		t.Fatalf("base 的 prompt 应被静音，得到 %+v", prompts)
	}
	muted := w.inbound().MutedPrompts()
	if len(muted) != 1 || muted[0] != "base" {
		t.Fatalf("MutedPrompts = %v, want [base]", muted)
	}
}

// TestPluginHostInboundExtensions 只有声明了通道才包出扩展；静音后扩展消失。
func TestPluginHostInboundExtensions(t *testing.T) {
	w := &wiring{profileDir: t.TempDir(), lang: "zh"}
	newHost := w.pluginHostFor(nil)
	plain := newHost(v1.Manifest{Name: "p"})
	if _, ok := plain.(v1.Injector); ok {
		t.Fatal("未声明 inject 不该有 Injector")
	}
	declared := newHost(v1.Manifest{Name: "p", Inbound: []string{"inject", "signal"}})
	if _, ok := declared.(v1.Injector); !ok {
		t.Fatal("声明 inject 应有 Injector")
	}
	if _, ok := declared.(v1.SignalEmitter); !ok {
		t.Fatal("声明 signal 应有 SignalEmitter")
	}
	w.cfg = &fileConfig{Plugins: map[string]plugin.State{"p": {InboundMuted: []string{"inject"}}}}
	mutedHost := newHost(v1.Manifest{Name: "p", Inbound: []string{"inject"}})
	if _, ok := mutedHost.(v1.Injector); ok {
		t.Fatal("静音 inject 后不该再有 Injector")
	}
}

// TestConfigPluginPromptAndInboundMuted 解析与校验：plugin_prompt 开关与合法通道清单。
func TestConfigPluginPromptAndInboundMuted(t *testing.T) {
	c := &fileConfig{Context: contextConfig{Disabled: []string{"plugin_prompt"}}}
	off, err := c.contextOff()
	if err != nil || !off.PluginPrompt {
		t.Fatalf("plugin_prompt 应解析成关闭位：%+v, %v", off, err)
	}
	bad := &fileConfig{Plugins: map[string]plugin.State{"p": {InboundMuted: []string{"promt"}}}}
	if _, err := bad.contextOff(); err == nil || !strings.Contains(err.Error(), "promt") {
		t.Fatalf("拼错的静音通道应启动报错，得到 %v", err)
	}
}

// TestPluginInjectNoSessionRejected 没有会话 ctx 的注入被拒（1.8 只认 ctx 会话）。
func TestPluginInjectNoSessionRejected(t *testing.T) {
	w, _ := newBootWiring(t, `{}`)
	err := w.pluginInject(context.Background(), port.Injection{
		Source: "plugin:p", Parts: []conversation.Part{{Kind: conversation.PartText, Text: "x"}},
	})
	if err == nil || !strings.Contains(err.Error(), "no session") {
		t.Fatalf("无会话 ctx 应被拒，得到 %v", err)
	}
}

// TestPluginInjectPerTurnQuota 每插件每会话每轮 ≤8 条：第 9 条先被配额拒，而不是走到
// 会话未打开那类下游错误。
func TestPluginInjectPerTurnQuota(t *testing.T) {
	w, _ := newBootWiring(t, `{}`)
	ctx := port.WithSessionID(context.Background(), "s1")
	ctx = port.WithTurnScope(ctx)
	port.AdvanceTurn(ctx)
	in := port.Injection{Source: "plugin:p", Parts: []conversation.Part{{Kind: conversation.PartText, Text: "x"}}}
	for i := 0; i < pluginInjectPerTurn; i++ {
		err := w.pluginInject(ctx, in)
		if err == nil || !strings.Contains(err.Error(), "not open") {
			t.Fatalf("第 %d 条应到会话未打开，得到 %v", i+1, err)
		}
	}
	err := w.pluginInject(ctx, in)
	if err == nil || !strings.Contains(err.Error(), "quota") {
		t.Fatalf("第 %d 条应被配额拒，得到 %v", pluginInjectPerTurn+1, err)
	}
}
