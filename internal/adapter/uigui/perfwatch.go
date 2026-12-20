package uigui

// perfwatch.go 常驻性能自省（默认关闭，`AQ_PERF_LOG=<文件路径>` 开启）。
//
// 存在的理由：现场出现的「长时间挂着、CPU 占满全核、内存过 GB、重启即消失」在干净
// 实例上复现不出来，只能靠症状发生时的连续读数定位。每 5 秒一行，回答四个问题：
// 帧率是多少、每帧花多久、分配率多大、GC 占了多少 CPU。这四项一摆出来，就能把
// 「帧源不停」「分配过猛」「GC 连续跑」「goroutine 泄漏」四类原因分开。
//
// 只读 runtime 指标，不碰 UI 字段：帧循环的字段归窗口 goroutine 独占（§15.7），
// 跨 goroutine 直读是数据竞争。帧数与耗时用原子量，帧循环侧只做两次原子加。

import (
	"fmt"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
)

var (
	perfOn       = os.Getenv("AQ_PERF_LOG") != ""
	perfFrames   atomic.Int64 // 累计帧数
	perfCostNs   atomic.Int64 // 累计帧耗时（ns）
	perfWatchOne sync.Once
)

// perfBegin 帧计时起点（未启用返回 0，调用方据此跳过收尾）。
func perfBegin() int64 {
	if !perfOn {
		return 0
	}
	return time.Now().UnixNano()
}

// perfEnd 帧计时收尾。
func perfEnd(t0 int64) {
	if t0 == 0 {
		return
	}
	perfFrames.Add(1)
	perfCostNs.Add(time.Now().UnixNano() - t0)
}

// startPerfWatch 起自省循环（幂等；runWindow 在 Gio 循环前调一次）。
func startPerfWatch() {
	path := os.Getenv("AQ_PERF_LOG")
	if path == "" {
		return
	}
	perfWatchOne.Do(func() {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			return
		}
		fmt.Fprintf(f, "# perfwatch: GOMAXPROCS=%d GOGC=%s GOMEMLIMIT=%s\n",
			runtime.GOMAXPROCS(0), envOr("GOGC", "50(default)"), envOr("GOMEMLIMIT", "2048MiB(default)"))
		go func() {
			defer f.Close()
			var ms runtime.MemStats
			var prevAlloc uint64
			var prevFrames, prevCost int64
			prevAt := time.Now()
			t := time.NewTicker(5 * time.Second)
			defer t.Stop()
			for range t.C {
				runtime.ReadMemStats(&ms)
				now := time.Now()
				dt := now.Sub(prevAt).Seconds()
				if dt <= 0 {
					continue
				}
				frames := perfFrames.Load()
				cost := perfCostNs.Load()
				dn, dc := frames-prevFrames, cost-prevCost
				fps, perFrame, allocRate := 0.0, 0.0, 0.0
				if dn > 0 {
					fps = float64(dn) / dt
					perFrame = float64(dc) / float64(dn) / 1e6
				}
				allocRate = float64(ms.TotalAlloc-prevAlloc) / dt / (1 << 20)
				fmt.Fprintf(f,
					"%s fps=%6.1f frame=%6.2fms alloc=%7.1fMB/s gc=%5d gcCPU=%5.1f%% "+
						"heapInuse=%6.0fMB heapLive=%6.0fMB sys=%6.0fMB goroutines=%4d threads=%3d\n",
					now.Format("15:04:05"), fps, perFrame, allocRate, ms.NumGC,
					ms.GCCPUFraction*100,
					float64(ms.HeapInuse)/(1<<20), float64(ms.HeapAlloc)/(1<<20),
					float64(ms.Sys)/(1<<20), runtime.NumGoroutine(), runtime.NumCPU())
				prevAt, prevAlloc, prevFrames, prevCost = now, ms.TotalAlloc, frames, cost
				f.Sync() // 现场可能被直接杀掉，不攒
			}
		}()
	})
}

// envOr 环境变量为空时给内置值（自省首行标注实际生效的口径；日志文本一律 ASCII，
// 它不是界面文案，不进 i18n 表）。
func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
