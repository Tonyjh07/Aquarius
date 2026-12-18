package main

import (
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// profile 是门禁档位。每一档包含前一档的全部 job：档位越低跑得越勤，
// 高的一档用来补低档刻意省掉的重活。
type profile int

const (
	profFast profile = iota
	profDefault
	profFull
)

var profileNames = [...]string{"fast", "default", "full"}

func (p profile) String() string {
	if p < 0 || int(p) >= len(profileNames) {
		return "unknown"
	}
	return profileNames[p]
}

func parseProfile(s string) (profile, bool) {
	for i, n := range profileNames {
		if n == s {
			return profile(i), true
		}
	}
	return 0, false
}

// capability 是 job 需要的外部条件。探测不到时记 skip 而不是 fail：换一台机器
// 或者换一个 runner 就可能有，而「本机没装」不等于「代码坏了」。
type capability string

const (
	capCGO     capability = "cgo"     // C 工具链：-race 走 cgo，Windows 上必须显式指定 CC
	capWSL     capability = "wsl"     // WSL：非 Windows 目标要在 Linux 工具链上构建
	capNetwork capability = "network" // 出网：拉 govulncheck 与依赖
)

// verifier 决定一次 job 算不算过。
type verifier int

const (
	verifyExit  verifier = iota // 退出码为 0
	verifyQuiet                 // 退出码为 0 且没有任何输出（gofmt -l 这种「列表即不合格」）
)

// job 一条门禁。steps 顺序执行，任一步失败即整条失败。
type job struct {
	name     string
	min      profile
	group    string // 相邻且同组的 job 可并行；空 = 自成一组、串行
	requires []capability
	env      []string // 追加在继承环境之上（KEY=VALUE）
	cleanEnv bool     // 只保留白名单环境，用来模拟别人的机器
	optional bool     // 失败降级为 skip：出网这类环境问题不该判红
	timeout  time.Duration
	// dir 工作目录（相对仓库根）：空 = 根模块。同仓多模块时用来进另一个 go.mod
	// 所在目录跑——根模块的 ./... 扫不到独立模块。
	dir    string
	steps  [][]string
	verify verifier
	note   string // 一句话说明这条挡什么
}

// defaultJobs 是门禁全表。顺序即执行顺序（同组的会被并行）。
func defaultJobs(root, tmpDir string) []job {
	bin := filepath.Join(tmpDir, "aquarius")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	jobs := lintJobs(bin)
	jobs = append(jobs, mergeJobs()...)
	jobs = append(jobs, fullJobs()...)
	return jobs
}

// lintJobs fast 档：格式、文档标记、静态检查，加一条构建产物（default 起）。
func lintJobs(bin string) []job {
	return []job{
		// ---- fast：pre-push 跑的就是这四条 ----
		{
			name: "fmt", min: profFast, group: "lint",
			timeout: time.Minute,
			steps:   [][]string{{"gofmt", "-l", "."}},
			verify:  verifyQuiet,
			note:    "格式：gofmt 列出的文件即不合格",
		},
		{
			name: "docsync", min: profFast, group: "lint",
			timeout: 2 * time.Minute,
			steps:   [][]string{{"go", "run", "./cmd/docsync", "-check"}},
			note:    "文档头标记与当前基线一致",
		},
		{
			name: "modelsurface", min: profFast, group: "lint",
			timeout: 2 * time.Minute,
			steps:   [][]string{{"go", "run", "./cmd/modelsurface", "-check"}},
			note:    "模型面文案旁表与生成文档和代码一致",
		},
		{
			// fast 档而不是 default：这只错在**推之前**才有救。工作副本被写成 CRLF
			// 时 git status 报干净（`eol=lf` 在比对时把 CRLF 折回去），可构建读的是
			// 盘上的字节——v1.4.0 就是这么发出去的：两个内嵌 md 变 CRLF，同一提交
			// 构建出的产物比从 tag clean clone 的大 512 字节。
			name: "eol", min: profFast, group: "lint",
			timeout: 2 * time.Minute,
			steps: [][]string{
				{"go", "test", "./internal/arch", "-run", "TestTrackedTextFilesUseLF", "-count=1"},
			},
			note: "受控文本文件在工作副本里是 LF（CRLF 会被静默嵌进二进制）",
		},
		{
			name: "vet", min: profFast, group: "lint",
			timeout: 5 * time.Minute,
			steps:   [][]string{{"go", "vet", "./..."}},
			note:    "静态检查（含测试文件的类型检查）",
		},
		{
			// 放在 default 而不是 fast：vet 已经类型检查过全部非测试代码，pre-push
			// 再链一次二进制只是多等八秒的链接。发版前那次才需要见到产物。
			name: "build", min: profDefault, group: "lint",
			timeout: 5 * time.Minute,
			steps:   [][]string{{"go", "build", "-o", bin, "./cmd/aquarius"}},
			note:    "主程序能构建出单二进制",
		},
	}
}

// mergeJobs default 档（合入前）：两种界面语言的全量测试、独立模块测试，加整树自检、
// 性质测试与干净环境复查。
func mergeJobs() []job {
	return []job{
		// ---- default：合入前 ----
		{
			name: "test:zh", min: profDefault, group: "test",
			timeout: 15 * time.Minute,
			steps:   [][]string{{"go", "test", "./..."}},
			note:    "全量测试（缺省界面语言）",
		},
		{
			name: "test:en", min: profDefault, group: "test",
			env:     []string{"AQUARIUS_UI_LANG=en"},
			timeout: 15 * time.Minute,
			steps:   [][]string{{"go", "test", "./..."}},
			note:    "全量测试（英文界面语言，挡住只按中文写死的期望值）",
		},
		{
			// 根模块的 ./... 扫不到同仓独立模块：pluginapi 自带 go.mod，契约测试
			//（零依赖、接口形状）必须进它自己的目录跑，否则新加的门禁等于没加。
			name: "test:pluginapi", min: profDefault, group: "test",
			dir:     "pluginapi",
			timeout: 5 * time.Minute,
			steps: [][]string{
				{"go", "vet", "./..."},
				{"go", "test", "./..."},
			},
			note: "独立模块 pluginapi 的契约测试与静态检查",
		},
		{
			name: "aqvalidate", min: profDefault,
			timeout: 15 * time.Minute,
			steps:   [][]string{{"go", "test", "-tags", "aqvalidate", "./..."}},
			note:    "整树自检构建：每次变更后校验会话树不变量",
		},
		{
			name: "property", min: profDefault,
			timeout: 10 * time.Minute,
			steps: [][]string{
				{"go", "test", "./internal/domain/...", "-run", "TestProperty", "-count=50"},
			},
			note: "领域性质测试加密跑（50 轮随机序列）",
		},
		{
			name: "envclean", min: profDefault, cleanEnv: true,
			timeout: 10 * time.Minute,
			steps: [][]string{
				{"go", "test", "./cmd/aquarius/... ./internal/boot/...", "./internal/adapter/probe/...",
					"./internal/plugin/...", "./internal/app/..."},
			},
			note: "清空本机环境变量后重跑组装与探针：挡「测试偷偷依赖本机配好的密钥」",
		},
	}
}

// fullJobs 发版前那一档：竞态、非 Windows 目标、依赖漏洞体检。
func fullJobs() []job {
	return []job{
		// ---- full：发版前 ----
		{
			name: "race", min: profFull, requires: []capability{capCGO},
			timeout: 20 * time.Minute,
			steps:   [][]string{{"go", "test", "-race", "./..."}},
			note:    "竞态检测（需要 C 工具链）",
		},
		{
			name: "linuxgate", min: profFull, requires: []capability{capWSL},
			timeout: 20 * time.Minute,
			steps:   [][]string{{"go", "run", "./cmd/linuxgate"}},
			note:    "非 Windows 目标：Linux 工具链上的 build + vet",
		},
		{
			name: "vuln", min: profFull, requires: []capability{capNetwork}, optional: true,
			timeout: 15 * time.Minute,
			steps: [][]string{
				{"go", "run", "golang.org/x/vuln/cmd/govulncheck@latest", "./..."},
			},
			note: "依赖漏洞体检（按调用栈判可达；连不上网记跳过，不算失败）",
		},
	}
}

// goVersion 只取一次：每个 job 的输出里都可能要 goVersion，反复起进程不值。
var (
	goVersionOnce sync.Once
	goVersionVal  string
)

func goVersion() string {
	goVersionOnce.Do(func() {
		out, err := exec.Command("go", "env", "GOVERSION").Output()
		if err != nil {
			goVersionVal = "go?"
			return
		}
		goVersionVal = strings.TrimSpace(string(out))
	})
	return goVersionVal
}
