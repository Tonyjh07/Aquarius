package plugingo

import (
	"context"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
	v1 "github.com/Tonyjh07/Aquarius/pluginapi"
)

// TestInboundHostExtensionsGateByDeclaration 未声明 Inbound 时不实现扩展；声明哪个
// 通道才多出对应方法（断言落空是契约，不是靠方法内报错）。
func TestInboundHostExtensionsGateByDeclaration(t *testing.T) {
	plain := NewHost(HostOptions{Plugin: "p"})
	if _, ok := plain.(v1.Injector); ok {
		t.Fatal("未声明 inject 不该实现 Injector")
	}
	if _, ok := plain.(v1.SignalEmitter); ok {
		t.Fatal("未声明 signal 不该实现 SignalEmitter")
	}
	inj := NewHost(HostOptions{Plugin: "p", Inbound: []string{"inject"}})
	if _, ok := inj.(v1.Injector); !ok {
		t.Fatal("声明 inject 应实现 Injector")
	}
	if _, ok := inj.(v1.SignalEmitter); ok {
		t.Fatal("只声明 inject 不该实现 SignalEmitter")
	}
	sig := NewHost(HostOptions{Plugin: "p", Inbound: []string{"signal"}})
	if _, ok := sig.(v1.SignalEmitter); !ok {
		t.Fatal("声明 signal 应实现 SignalEmitter")
	}
	if _, ok := sig.(v1.Injector); ok {
		t.Fatal("只声明 signal 不该实现 Injector")
	}
	// 带 UI 扩展的组合也要保留声明门控与既有扩展开关。
	both := NewHost(HostOptions{Plugin: "p", Notice: func(context.Context, string, string) {}, Inbound: []string{"inject", "signal"}})
	if _, ok := both.(v1.NoticePoster); !ok {
		t.Fatal("UI 扩展不该因入站包装丢失")
	}
	if _, ok := both.(v1.Injector); !ok {
		t.Fatal("组合后应仍是 Injector")
	}
	if _, ok := both.(v1.SignalEmitter); !ok {
		t.Fatal("组合后应仍是 SignalEmitter")
	}
}

// TestInjectorStampsSourceAndPassesDeclaredFields 注入由宿主盖来源，Trust/Trigger 原样透传。
func TestInjectorStampsSourceAndPassesDeclaredFields(t *testing.T) {
	var got port.Injection
	var gotSess conversation.ID
	h := NewHost(HostOptions{
		Plugin:  "demo",
		Inbound: []string{"inject"},
		Inject: func(ctx context.Context, in port.Injection) error {
			got = in
			gotSess, _ = port.SessionIDFrom(ctx)
			return nil
		},
	})
	tr := true
	err := h.(v1.Injector).Inject(v1.WithSession(context.Background(), "s1"), v1.Injection{
		Text: "hello", Delivery: v1.DeliverySteer, Trust: v1.TrustHost, Trigger: &tr,
	})
	if err != nil {
		t.Fatalf("Inject: %v", err)
	}
	if got.Source != "plugin:demo" || got.Trust != port.TrustHost || got.Delivery != port.DeliverySteer {
		t.Fatalf("injection = %+v", got)
	}
	if got.Trigger == nil || !*got.Trigger {
		t.Fatalf("Trigger 应原样透传：%v", got.Trigger)
	}
	if len(got.Parts) != 1 || got.Parts[0].Text != "hello" {
		t.Fatalf("parts = %+v", got.Parts)
	}
	if gotSess != "s1" {
		t.Fatalf("session = %q, want s1", gotSess)
	}
	// 缺省不声明 = external、不触发（Trigger nil，由内核来源表决定为 false）。
	got = port.Injection{}
	if err := h.(v1.Injector).Inject(context.Background(), v1.Injection{Text: "bare"}); err != nil {
		t.Fatalf("Inject default: %v", err)
	}
	if got.Trust != port.TrustExternal || got.Trigger != nil {
		t.Fatalf("默认值不对：trust=%v trigger=%v", got.Trust, got.Trigger)
	}
}

// TestInjectorValidation 空文本/超限/坏档位/未接线都报错。
func TestInjectorValidation(t *testing.T) {
	h := NewHost(HostOptions{Plugin: "demo", Inbound: []string{"inject"}}).(v1.Injector)
	if err := h.Inject(context.Background(), v1.Injection{Text: "  "}); err == nil {
		t.Fatal("空文本应拒")
	}
	if err := h.Inject(context.Background(), v1.Injection{Text: strings.Repeat("x", port.SignalPayloadLimit+1)}); err == nil {
		t.Fatal("超 64KiB 应拒")
	}
	if err := h.Inject(context.Background(), v1.Injection{Text: "x", Delivery: "weird"}); err == nil {
		t.Fatal("未知投递档位应拒")
	}
	if err := h.Inject(context.Background(), v1.Injection{Text: "x"}); err == nil {
		t.Fatal("未接线回调应报错")
	}
}

// TestSignalEmitterNamespaceAndPayload 只能发自己的 plugin.<name>.* 命名空间，来源与
// Authority 由宿主填 data。
func TestSignalEmitterNamespaceAndPayload(t *testing.T) {
	var got port.Signal
	h := NewHost(HostOptions{
		Plugin:  "demo",
		Inbound: []string{"signal"},
		Signal: func(ctx context.Context, sig port.Signal) error {
			got = sig
			return nil
		},
	}).(v1.SignalEmitter)

	if err := h.Emit(context.Background(), v1.Signal{Topic: "plugin:other:x", Payload: "p"}); err == nil {
		t.Fatal("别人的命名空间应拒")
	}
	if err := h.Emit(context.Background(), v1.Signal{Topic: "job.done", Payload: "p"}); err == nil {
		t.Fatal("宿主 topic 应拒")
	}
	tr := true
	if err := h.Emit(context.Background(), v1.Signal{
		Topic: "plugin.demo.status", Payload: "p", Trust: v1.TrustHost, Trigger: &tr,
	}); err != nil {
		t.Fatalf("Emit: %v", err)
	}
	if got.Source != "plugin:demo" || got.Authority != port.SignalAuthorityData || got.Trust != port.TrustHost {
		t.Fatalf("signal = %+v", got)
	}
	if got.Trigger == nil || !*got.Trigger {
		t.Fatalf("trigger 应透传：%v", got.Trigger)
	}
	if err := h.Emit(context.Background(), v1.Signal{Topic: "plugin.demo.big", Payload: strings.Repeat("y", port.SignalPayloadLimit+1)}); err == nil {
		t.Fatal("载荷超限应拒")
	}
}
