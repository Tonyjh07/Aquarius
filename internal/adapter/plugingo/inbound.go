package plugingo

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
	v1 "github.com/Tonyjh07/Aquarius/pluginapi"
)

// inbound.go 插件入站面的转换与 Host 可选扩展（PLGIN）。
//
// 来源由宿主盖章（plugin:<name>）、Trust/Trigger 原样透传：本文件不替插件做安全裁决，
// 只做字段映射与格式校验（大小、命名空间、投递档位）。

// toPortTrust v1 内容类别 → 内核信任级：只有显式 "host" 才是宿主事实，其余按外部内容。
func toPortTrust(t v1.Trust) port.TrustLevel {
	if t == v1.TrustHost {
		return port.TrustHost
	}
	return port.TrustExternal
}

// toV1Trust 反向（供直接比对/测试用）。
func toV1Trust(t port.TrustLevel) v1.Trust {
	if t == port.TrustHost {
		return v1.TrustHost
	}
	return v1.TrustExternal
}

// NewInputTransformer 把插件的输入改写面接成内核端口。
func NewInputTransformer(p v1.InputTransformer) port.InboundInput { return inputAdapter{p: p} }

type inputAdapter struct{ p v1.InputTransformer }

func (a inputAdapter) TransformInput(ctx context.Context, text string, atts []port.InboundAttachment) (string, error) {
	in := v1.InputDraft{Text: text}
	if len(atts) > 0 {
		in.Parts = make([]v1.InputAttachment, 0, len(atts))
		for _, a := range atts {
			in.Parts = append(in.Parts, v1.InputAttachment{Name: a.Name, MIME: a.MIME, Size: a.Size})
		}
	}
	out, err := a.p.Transform(toV1Session(ctx), in)
	if err != nil {
		return text, err
	}
	return out.Text, nil
}

// NewPromptContributor 把插件的提示词贡献面接成内核端口。
func NewPromptContributor(p v1.PromptContributor) port.InboundPrompt { return promptAdapter{p: p} }

type promptAdapter struct{ p v1.PromptContributor }

func (a promptAdapter) PromptSections(ctx context.Context) []port.InboundPromptSection {
	secs := a.p.Sections(toV1Session(ctx))
	if len(secs) == 0 {
		return nil
	}
	out := make([]port.InboundPromptSection, 0, len(secs))
	for _, s := range secs {
		out = append(out, port.InboundPromptSection{Title: s.Title, Text: s.Text})
	}
	return out
}

func (a promptAdapter) PromptNotes(ctx context.Context, info port.InboundPromptInfo) []port.InboundPromptNote {
	notes := a.p.Notes(toV1Session(ctx), v1.PromptInfo{
		Request: info.Request, Tools: info.Tools, LastUser: info.LastUser,
	})
	if len(notes) == 0 {
		return nil
	}
	out := make([]port.InboundPromptNote, 0, len(notes))
	for _, n := range notes {
		out = append(out, port.InboundPromptNote{Text: n.Text, Trust: toPortTrust(n.Trust)})
	}
	return out
}

// ---------- Host 可选扩展：Injector / SignalEmitter ----------

// injectMixin Inject 方法的转发壳：校验并组装成 port.Injection，来源由宿主盖章。
type injectMixin struct{ opts HostOptions }

func (x injectMixin) Inject(ctx context.Context, in v1.Injection) error {
	if strings.TrimSpace(in.Text) == "" {
		return errors.New("plugin injection: empty text")
	}
	if len(in.Text) > port.SignalPayloadLimit {
		return fmt.Errorf("plugin injection: text exceeds %d bytes", port.SignalPayloadLimit)
	}
	if in.Delivery != "" && in.Delivery != v1.DeliveryQueue && in.Delivery != v1.DeliverySteer {
		return fmt.Errorf("plugin injection: unknown delivery %q", in.Delivery)
	}
	if x.opts.Inject == nil {
		return errNoService("inject")
	}
	pi := port.Injection{
		Source:   "plugin:" + x.opts.Plugin,
		Trust:    toPortTrust(in.Trust),
		Delivery: port.Delivery(in.Delivery),
		Trigger:  in.Trigger,
		Parts:    []conversation.Part{{Kind: conversation.PartText, Text: in.Text}},
	}
	return x.opts.Inject(toPortSession(ctx), pi)
}

// signalMixin Emit 方法的转发壳：校验自己的命名空间与大小，Authority 填 data。
type signalMixin struct{ opts HostOptions }

func (x signalMixin) Emit(ctx context.Context, sig v1.Signal) error {
	prefix := "plugin." + x.opts.Plugin + "."
	if !strings.HasPrefix(sig.Topic, prefix) || !port.ValidSignalTopic(sig.Topic) {
		return fmt.Errorf("plugin signal: topic %q is outside the plugin.%s namespace", sig.Topic, x.opts.Plugin)
	}
	if len(sig.Payload) > port.SignalPayloadLimit {
		return fmt.Errorf("plugin signal: payload exceeds %d bytes", port.SignalPayloadLimit)
	}
	if x.opts.Signal == nil {
		return errNoService("signal")
	}
	ps := port.Signal{
		Topic:     sig.Topic,
		Source:    "plugin:" + x.opts.Plugin,
		Trust:     toPortTrust(sig.Trust),
		Authority: port.SignalAuthorityData,
		Parts:     []conversation.Part{{Kind: conversation.PartText, Text: sig.Payload}},
		Trigger:   sig.Trigger,
	}
	return x.opts.Signal(toPortSession(ctx), ps)
}

// 组合壳：只有声明了的入站通道（HostOptions.Inbound）才出现在实例方法集里，
// 未声明的通道断言落空。每个壳只多出对应方法，既有 Host/UI 扩展照常可用。
type hostInj struct {
	v1.Host
	injectMixin
}
type hostSig struct {
	v1.Host
	signalMixin
}
type hostInjSig struct {
	v1.Host
	injectMixin
	signalMixin
}
type hostExtInj struct {
	*hostExt
	injectMixin
}
type hostExtSig struct {
	*hostExt
	signalMixin
}
type hostExtInjSig struct {
	*hostExt
	injectMixin
	signalMixin
}

var (
	_ v1.Injector      = (*hostInj)(nil)
	_ v1.SignalEmitter = (*hostSig)(nil)
	_ v1.Injector      = (*hostInjSig)(nil)
	_ v1.SignalEmitter = (*hostInjSig)(nil)
	_ v1.Injector      = (*hostExtInj)(nil)
	_ v1.SignalEmitter = (*hostExtSig)(nil)
	_ v1.Injector      = (*hostExtInjSig)(nil)
	_ v1.SignalEmitter = (*hostExtInjSig)(nil)
)
