package port

// currency.go 金额的币种（D392）。币种是**每条单价的属性**，不是全局设置：同一份配置里
// 可以既有按美元报价的模型、也有按人民币报价的，汇总时按币种分开累加，**不跨币种相加、
// 不乘汇率**（换算发生在写节点的那一刻，见 D205；历史行不能按今天的汇率重算）。
//
// 这里是「币种是什么、怎么显示」的唯一出处：端口、app 汇总、界面金额位、`/model` 的单价
// 标签都从这里取，避免三处各写一套符号表。

import "strings"

// CurrencyUSD 未声明币种时的缺省。旧配置与旧节点都没有币种字段，它们按美元解释——
// 加币种之前算出来的每一个数都是这个口径，改缺省就是改历史账（D392 决策 2）。
const CurrencyUSD = "USD"

// NormalizeCurrency 规范成大写三字母代码；空串给 CurrencyUSD。
//
// 不校验长度与字母：调用方（配置校验）才该拒绝写错的值，读取路径遇到怪值只要保证
// 「同一份配置里的同一个币种，拼写一致就能归到一组」——大小写混写是最容易发生的那种。
func NormalizeCurrency(cur string) string {
	cur = strings.ToUpper(strings.TrimSpace(cur))
	if cur == "" {
		return CurrencyUSD
	}
	return cur
}

// CurrencySymbol 展示用符号；认不出的币种退回代码本身（`CHF 0.32` 比一个错的符号好）。
//
// 只用各家通用符号，不区分语言：`$` / `¥` 在中英文界面里写法一致，所以它不进 i18n。
func CurrencySymbol(cur string) string {
	switch NormalizeCurrency(cur) {
	case "USD":
		return "$"
	case "CNY", "RMB":
		return "¥"
	case "EUR":
		return "€"
	case "GBP":
		return "£"
	case "JPY":
		return "¥"
	case "KRW":
		return "₩"
	case "HKD":
		return "HK$"
	case "TWD":
		return "NT$"
	}
	return NormalizeCurrency(cur)
}

// UsageMoney 某个币种下的金额小计。
//
// 一份用量可以带多个：混用币种的 provider 各记各的，**永远不合成一个数**。展示侧按
// 切片的顺序渲染（金额降序，见 app 汇总），单币种时视觉上就是原来那一个数。
type UsageMoney struct {
	Currency string  // ISO-4217 三字母（大写）
	Amount   float64 // 该币种下的合计
}
