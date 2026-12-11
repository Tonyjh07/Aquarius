package decorate

import (
	"context"
	"errors"
	"io"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

// PriceFunc 按模型名取费率（**每百万 token** 的五格 + 币种，D205/D392）。
//
// 用函数而不是价格表：单价是装配根从 config 里读出来的属性，装饰器不该知道
// config 的形状；同一张表也要给 /model 展示用，两处取值必须是同一个来源。
//
// 回落（缓存价没填 → 全价）由配置层解析完，这里拿到的每一格都是可直接乘的数。
type PriceFunc func(model string) port.ModelRate

// Cost 费用折算装饰器（D205 规则三）：适配器只把响应映射成 Usage，价格由这一层补。
//
// 位置在**每个 provider 的内链里**（降级装饰器之内）：降级会改写请求模型，成本要用
// 实际跑的那家单价——放在降级外面就只能看到 primary 的名字。
//
// 折算规则：输入与输出两格都声明了才算（缺一侧就不折算，不拿单侧价格猜另一侧）。
// 结果写进流末那条 Delta 的 Usage（金额 + 计价币种），随后既有的累加路径（turnbuffer /
// 会话汇总）自然生效，不另立一份统计。
type Cost struct {
	inner port.LLM
	price PriceFunc
}

// NewCost 构造费用折算装饰器；price 为 nil = 不折算（等价于不装）。
func NewCost(inner port.LLM, price PriceFunc) *Cost {
	return &Cost{inner: inner, price: price}
}

func (c *Cost) Generate(ctx context.Context, req port.GenerateRequest) (port.Stream, error) {
	s, err := c.inner.Generate(ctx, req)
	if err != nil {
		return nil, err
	}
	var rate port.ModelRate
	if c.price != nil {
		rate = c.price(req.Model)
	}
	if !rate.Declared() {
		return s, nil // 单价未声明 = 不显示费用（不是「免费」）
	}
	return &costStream{inner: s, rate: rate}, nil
}

// Models 委派内层（列表拉取不涉费用）。
func (c *Cost) Models(ctx context.Context) ([]port.ModelInfo, error) { return c.inner.Models(ctx) }

// CountTokens 三级计数链②透传（D26）：折算层不碰计数。
func (c *Cost) CountTokens(ctx context.Context, text string) (int, error) {
	return countVia(ctx, c.inner, text)
}

// costStream 把流末用量的金额补上。
type costStream struct {
	inner port.Stream
	rate  port.ModelRate // 每百万 token 的五格费率 + 币种
}

func (s *costStream) Recv() (port.Delta, error) {
	d, err := s.inner.Recv()
	if errors.Is(err, io.EOF) || d.Usage == nil {
		return d, err
	}
	u := *d.Usage // 值拷贝：端口传入的 Usage 指针可能被适配器复用
	u.CostUSD = s.rate.Amount(u)
	// 币种只在非美元时落键：美元是缺省形态（空 = USD），写出来只是给每一条旧口径的
	// 节点加一个不携带信息的字段。
	if cur := port.NormalizeCurrency(s.rate.Currency); cur != port.CurrencyUSD {
		u.CostCurrency = cur
	}
	d.Usage = &u
	return d, nil
}

func (s *costStream) Close() error { return s.inner.Close() }
