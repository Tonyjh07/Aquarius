package port

import "context"

// ModelGroup 一组同 provider 的模型名（D383）：界面按 provider 分组呈现候选，
// 组内是可直接填进命令或设置项的模型名。
//
// 分组而不是扁平清单，是因为同名模型在两家都有的情况很常见（`shared`、`gpt-4o-mini`
// 这类网关镜像）——扁平的候选让人看不出自己挑的是哪一家的那一个。
type ModelGroup struct {
	// Provider provider 名；空 = 不挂在任何 provider 上（不该出现在这里，留作防御）。
	Provider string
	// Models 该 provider 下的模型名（不含前缀），按配置声明序 / 服务端返回序。
	Models []string
}

// ModelCandidateSource 模型候选只读端口（D383）：设置窗的「选」与命令补全的参数位
// 共用这一份清单。
//
// 分两个方法是因为两边的时序不同：界面每帧都要有东西可画（Local，同步、离线可用），
// 服务端多出来的名字只能异步补（Fetch，会连网）。实现方负责合并与去重，调用方只管
// 呈现——两处各写一遍合并规则，迟早会有一处漏掉去重。
//
// 并发（§15.5）：实现在装配根（配置读盘 + 各家客户端），UI 事件循环 goroutine 与设置窗
// goroutine 都会调，实现方须自行加锁。
type ModelCandidateSource interface {
	// Local 本地候选：配置里已启用的声明模型 + 降级链上出现过的名字。不连网，
	// 帧循环里可每帧调用（实现方自行节流）。
	Local() []ModelGroup
	// Fetch 拉各 provider 的服务端清单并与本地合并；返回合并后的完整清单。
	// 单家失败不影响其余各家，全部失败才返回错误——调用方遇到错误就继续用 Local。
	Fetch(ctx context.Context) ([]ModelGroup, error)
}
