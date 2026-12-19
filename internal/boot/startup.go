package boot

// 启动耗时观测（常驻设施，不是一次性埋点）：把「从进程起步到窗口可交互」拆成阶段，
// 每阶段一行 debug，启动末尾一行 info 总账（总时长 + 最慢三段）。
//
// 为什么常驻：启动慢是复发性问题——插件数量、MCP 子进程、字体与图形初始化都会随配置和
// 磁盘状态漂移。一次性的临时埋点测完就删，下次「怎么又慢了」又要重新插桩；点位固定之后，
// 任何一次回归都能直接从日志回答「慢在哪一段」。
//
// 为什么明细是 debug：级别过滤发生在建行之前（logging.write 先比 level 再 render），
// info 档下这些点位既不格式化也不落盘，默认代价只有一次函数调用加一次加锁。要看明细，
// 把 ui.log_level 设成 debug 重启即可——那本来就是配置里最详细的一档。总账走 info，
// 所以默认档也能看到总时长与最慢的三段。
//
// 为什么基准取包初始化时刻：runtime 起步与依赖链 init（图形库、字体、编码表）都属于
// 启动成本，从 main 开始计会漏掉前面那几十到几百毫秒，而那正是「感觉慢却说不清」的部分。

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/boot/logging"
)

// startT0 进程内可测的最早时刻（本包初始化）。所有阶段时间都相对它。
var startT0 = time.Now()

// startMark 一个阶段名的到达时刻。
type startMark struct {
	name string
	at   time.Time
}

// startupMarks 已记录的阶段。带锁：首帧那条来自界面 goroutine，与装配期不同线程。
type startupMarks struct {
	mu   sync.Mutex
	list []startMark
}

// stage 记一笔阶段并写一行 debug。
//
// name 用短标识（flags / bootstrap / llm / ui / plugins …），它同时进日志 kv：全链路固定
// 词表意味着两次启动的日志能逐行对比，而不是每次换一批自述。
func (w *wiring) stage(name string) {
	at := time.Now()
	w.startup.mu.Lock()
	w.startup.list = append(w.startup.list, startMark{name: name, at: at})
	w.startup.mu.Unlock()
	w.note(logging.LevelDebug, logging.Boot, "log.boot.stage", "log.act.boot_continue",
		"stage", name, "ms", at.Sub(startT0).Milliseconds())
}

// markStartup 界面首帧回调（Options.StartupMark）：记一笔并收总账。
//
// 首帧在界面 goroutine 里，与装配期不是同一线程——stage 内部加锁正是为这一步。
func (w *wiring) markStartup(name string) {
	w.stage(name)
	w.finishStartup()
}

// finishStartup 打总账，只一次。
//
// 两条收尾路径：有界面时等**首帧揭示**（那是用户真正「能用」的时刻，含窗口创建、
// 字体测量、GPU 首提交），没有界面时在主循环前收。用 CAS 而不是 sync.Once 是为了
// 不再多引一个包——这个文件之外没人需要它。
func (w *wiring) finishStartup() {
	if !w.startupDone.CompareAndSwap(false, true) {
		return
	}
	w.startupSummary()
}

// startupSummary 总账（info）：总时长 + 最慢三段。
//
// 为什么要「最慢三段」而不是逐段列全：默认档只有这一行可看，一行塞十六条会没人读；
// 明细在 debug 里都在，这里只回答「值不值得继续查、该查哪段」。
func (w *wiring) startupSummary() {
	marks := w.startup.snapshot()
	if len(marks) == 0 {
		return
	}
	spans := startupSpans(marks)
	slowest := startupSlowest(spans, 3)
	// t0 是绝对时刻，给「进程创建 → 包初始化」这段留对照点：那一段（exe 加载、runtime
	// 起步、依赖链 init）发生在好本函数之外，只有拿外部看到的进程创建时间比才能算出来。
	w.note(logging.LevelInfo, logging.Boot, "log.boot.startup", "log.act.boot_ready",
		"total", marks[len(marks)-1].at.Sub(startT0).Milliseconds(),
		"slowest", strings.Join(slowest, ", "),
		"t0", startT0.UnixMilli())
}

// snapshot 拷一份已记阶段（调用方不再持锁遍历）。
func (m *startupMarks) snapshot() []startMark {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]startMark(nil), m.list...)
}

// startupSpans 相邻阶段之间的跨度（第一段从 startT0 起算）。
type startupSpan struct {
	name string
	ms   int64
}

func startupSpans(marks []startMark) []startupSpan {
	out := make([]startupSpan, 0, len(marks))
	prev := startT0
	for _, mk := range marks {
		out = append(out, startupSpan{name: mk.name, ms: mk.at.Sub(prev).Milliseconds()})
		prev = mk.at
	}
	return out
}

// startupSlowest 耗时最长的 n 段（降序，形如 "ui 1840ms"）。保持装配顺序的稳定性：
// 同毫秒的两段不会因为排序而互换位置，两次启动的日志才可比。
func startupSlowest(spans []startupSpan, n int) []string {
	sorted := append([]startupSpan(nil), spans...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].ms > sorted[j].ms })
	if len(sorted) > n {
		sorted = sorted[:n]
	}
	out := make([]string, 0, len(sorted))
	for _, s := range sorted {
		out = append(out, fmt.Sprintf("%s %dms", s.name, s.ms))
	}
	return out
}
