// Command aqmigrate 检查一个编译期（Tier-1）插件包能不能直接作为动态（Tier-3）插件装载，
// 并按需改写出一份可放进 plugins 目录的目录（plugin-guide.md「从编译期插件迁移到动态
// 插件」）。
//
// 用法：
//
//	go run ./cmd/aqmigrate -src ../aq-memory-plugin/memplug -merge ../aq-memory-plugin/store
//	go run ./cmd/aqmigrate -src ../aq-memory-plugin/memplug -merge ../aq-memory-plugin/store \
//	    -out ../../plugins/memory
//
// 它只做机械可验的事：语法形状、import 在不在解释器的符号表里、类型实现了哪些供给面、
// 把被 import 的兄弟包并进同一个目录。实例要怎么构造、初始化顺序对不对，它不猜——
// 生成出来的入口骨架里留一行 TODO，由作者填。
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// stdout 报告的输出去向（测试里可换掉）。
var stdout io.Writer = os.Stdout

type options struct {
	src    string   // 要迁的包目录（含 .go 源码）
	merges []string // 要并进同一个包的兄弟包目录，可重复
	out    string   // 目标插件目录；空 = 只检查
	name   string   // 插件名（缺省取目标目录名）
	pkg    string   // 目标包名（缺省沿用源包名）
	entry  string   // 入口函数名（缺省 New）
	asJSON bool     // 报告以 JSON 输出（给脚本与 CI 用）
}

// mergeFlag 可重复的 -merge：一个插件拆成「装配层 + 存储层」两个包是常见形态，两边都要
// 并进来，逗号分隔会把「路径里有逗号」变成陷阱。
type mergeFlag []string

func (m *mergeFlag) String() string { return strings.Join(*m, ",") }

func (m *mergeFlag) Set(v string) error {
	if strings.TrimSpace(v) == "" {
		return errors.New("目录为空")
	}
	*m = append(*m, v)
	return nil
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "aqmigrate:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	opt, err := parse(args)
	if err != nil {
		return err
	}
	job, err := scan(opt)
	if err != nil {
		return err
	}
	findings := job.inspect()
	if opt.asJSON {
		if err := writeJSON(findings); err != nil {
			return err
		}
	} else {
		printFindings(findings)
	}
	if n := countLevel(findings, "error"); n > 0 {
		return fmt.Errorf("%d 项检查未通过；先修掉再迁移（加 -json 看机器可读报告）", n)
	}
	if opt.out == "" {
		fmt.Fprintln(stdout, "检查通过。加 -out <目录> 生成可直接放进 plugins 的目录。")
		return nil
	}
	return migrate(opt, job)
}

func parse(args []string) (options, error) {
	var o options
	fs := flag.NewFlagSet("aqmigrate", flag.ContinueOnError)
	fs.StringVar(&o.src, "src", "", "要迁移的包目录（含 .go 源码），必填")
	fs.Var((*mergeFlag)(&o.merges), "merge", "要并进同一个包的兄弟包目录，可重复")
	fs.StringVar(&o.out, "out", "", "目标插件目录（空 = 只检查，不写文件）")
	fs.StringVar(&o.name, "name", "", "插件名（缺省取目标目录名）")
	fs.StringVar(&o.pkg, "pkg", "", "目标包名（缺省沿用源包名）")
	fs.StringVar(&o.entry, "entry", "New", "入口函数名")
	fs.BoolVar(&o.asJSON, "json", false, "报告以 JSON 输出")
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	if fs.NArg() > 0 {
		return o, fmt.Errorf("多余的参数：%s", strings.Join(fs.Args(), " "))
	}
	if strings.TrimSpace(o.src) == "" {
		return o, errors.New("缺少 -src：请给出插件包目录（含 .go 源码）")
	}
	if o.out != "" {
		if abs, err := filepath.Abs(o.out); err == nil {
			if srcAbs, serr := filepath.Abs(o.src); serr == nil && abs == srcAbs {
				return o, errors.New("-out 不能与 -src 同一个目录")
			}
		}
	}
	return o, nil
}

func writeJSON(findings []finding) error {
	type report struct {
		Findings []finding `json:"findings"`
		Errors   int       `json:"errors"`
	}
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(report{Findings: findings, Errors: countLevel(findings, "error")})
}

// printFindings 人类可读报告：错误在前、同级的按文件位置排，末尾一行汇总。
func printFindings(findings []finding) {
	if len(findings) == 0 {
		fmt.Fprintln(stdout, "没有发现问题。")
		return
	}
	for _, lv := range []string{"error", "warn", "info"} {
		for _, f := range findings {
			if f.Level != lv {
				continue
			}
			where := f.Where
			if where == "" {
				where = "-"
			}
			fmt.Fprintf(stdout, "%-5s %-20s %s\n      %s\n", strings.ToUpper(f.Level), f.Code, where, f.Msg)
		}
	}
	fmt.Fprintf(stdout, "合计：%d 错 / %d 警 / %d 提示\n",
		countLevel(findings, "error"), countLevel(findings, "warn"), countLevel(findings, "info"))
}
