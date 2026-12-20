package boot

import (
	"os"
	"runtime/debug"
)

// 常驻内存的两个旋钮各自管什么，别混着读：
//
//   - gcPercent 压低堆的摆动倍数。Go 的 GC 目标 = 存活堆 × (1 + GOGC/100)。默认 100 即
//     1↔2 倍，实测真实 profile 的压力操作（展开/收起、设置翻页、历史管理拖节点/切会话）把
//     存活堆从 154MB 推到 454MB，工作集随之冲到 970MB。取 50 把摆动收到 1↔1.5 倍，代价是
//     同一段分配多一倍的 GC 次数（实测单次 ~5ms、0.5% CPU，闲置期几十秒才一次）。
//   - heapLimitBytes 只是**泄漏保险**，不参与日常调优：封死「存活堆无界增长」，不压低常态峰值。
//     口径是 Go 运行时整个映射（堆 + 线程栈、元数据等非堆），运行时会从上限里先扣掉非堆（实测
//     约 60–100MB）与 3% 余量，折出的堆目标低于存活堆时 Go 只能连续 GC。设 2GiB：重载实测
//     非泄漏存活堆约 455–470MB（空闲、大转写展开），任务运行中峰值约 590MB，多会话并跑更高，
//     按常态峰值可达 1GB 来规划；折后门槛约 1.9GB，GOGC=50 的 GC 目标（1.5×live）在门槛之下
//     跑满，不被上限提前压住。真有泄漏把存活堆推过门槛时，连续 GC 会把增长压回去，而不是让进程
//     一路涨（32GB 机器上内存封顶约 2–2.5GB）。
//
// 上限设得太低会适得其反：GC 目标取 min(上限, 存活×1.5)，折后门槛低于存活堆时每一项分配都
// 触发 GC。最初的 256MB 低于实测存活堆 454MB；768MB 折后门槛只有 ~660–700MB，贴着大转写展开
// 后的常态存活堆（~470MB）与任务运行峰值（~590MB），展开/收起一次瞬时 +180MB 就越线，实机
// 表现为闲置时 CPU 占满（GC worker 满核）。
const (
	gcPercent      = 50
	heapLimitBytes = 2048 << 20
)

// applyMemoryPolicy 装进程级的内存策略（main 里调一次，早于装配）。
//
// 放在 main 而不是 run：run 会被端到端测试直接调用，把进程级运行时参数写在测试路径上
// 会污染同进程的其它用例。
//
// 两个旋钮各自尊重环境变量：GOMEMLIMIT 或 GOGC 显式给出时，对应的那个不覆盖——那是用户或
// 部署方的规则。判断只能看环境变量：运行时的「未设置」与 GOMEMLIMIT=off 读数相同（都是
// math.MaxInt64），分不出意图；GOGC 同理，SetGCPercent 的返回值也分不出「默认 100」与
// 「读到显式 100」。
func applyMemoryPolicy() {
	if os.Getenv("GOMEMLIMIT") == "" {
		debug.SetMemoryLimit(heapLimitBytes)
	}
	if os.Getenv("GOGC") == "" {
		debug.SetGCPercent(gcPercent)
	}
}
