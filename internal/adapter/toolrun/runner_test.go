package toolrun

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/perm"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
	"sort"
)

// ---------------------------------------------------------------------------
// 测试替身
// ---------------------------------------------------------------------------

// stubTool 固定返回的工具；可选实现 FileTarget / SecretRefs。
type stubTool struct {
	spec        tool.Spec
	target      string  // 非空 = 申报文件目标（op 恒 write，够用）
	op          perm.Op // 申报的操作（默认 write）
	secrets     []string
	out         string
	delay       time.Duration // 模拟慢工具
	err         error
	interactive bool // 申报 port.Interactive（D184）
}

func (s *stubTool) Spec() tool.Spec { return s.spec }

// SecretRefs 可选能力（SEC-6）：回报本次调用引用的密钥名（测试直接给）。
func (s *stubTool) SecretRefs(context.Context, tool.Call) []string { return s.secrets }

// Interactive 可选能力（D184）：等人应答的工具不吃默认超时。
func (s *stubTool) Interactive() bool { return s.interactive }

func (s *stubTool) Execute(ctx context.Context, _ tool.Call) (tool.Result, error) {
	if s.delay > 0 {
		select {
		case <-time.After(s.delay):
		case <-ctx.Done():
			return tool.Result{}, ctx.Err()
		}
	}
	if s.err != nil {
		return tool.Result{}, s.err
	}
	return tool.Result{OK: true, Output: s.out}, nil
}

func (s *stubTool) Target(context.Context, tool.Call) (string, perm.Op, bool) {
	if s.target == "" {
		return "", 0, false
	}
	op := s.op
	return s.target, op, true
}

// scriptConf 记录提示并按脚本应答的确认器。
type scriptConf struct {
	answers    []bool
	levels     []string // D282：逐次的「直选档位」（与 answers 同步前进；空串 = 普通应答）
	persists   []bool   // D282：逐次的「以后都允许」（同上）
	denyReason string   // D86：拒绝时附带的原因（空 = 干拒）
	asked      []string
	reqs       []port.ConfirmRequest // 结构化请求原样留档（D280 地基）
	err        error
}

func (c *scriptConf) Confirm(_ context.Context, req port.ConfirmRequest) (port.ConfirmAnswer, error) {
	prompt := req.Prompt
	if c.err != nil {
		return port.ConfirmAnswer{}, c.err
	}
	c.asked = append(c.asked, prompt)
	c.reqs = append(c.reqs, req)
	if len(c.answers) == 0 {
		return port.ConfirmAnswer{}, errors.New("scriptConf: 没有对应脚本的确认请求")
	}
	a := c.answers[0]
	c.answers = c.answers[1:]
	var lv string
	if len(c.levels) > 0 {
		lv, c.levels = c.levels[0], c.levels[1:]
	}
	var keep bool
	if len(c.persists) > 0 {
		keep, c.persists = c.persists[0], c.persists[1:]
	}
	return port.ConfirmAnswer{Allow: a, Reason: c.denyReason, Level: lv, Persist: keep}, nil
}

func fileTool(name, path string, op perm.Op, risk tool.Risk, out string) *stubTool {
	return &stubTool{spec: tool.Spec{Name: name, Risk: risk}, target: path, op: op, out: out}
}

func execTool(name string, risk tool.Risk, out string) *stubTool {
	return &stubTool{spec: tool.Spec{Name: name, Risk: risk}, out: out}
}

func c(name, args string) tool.Call {
	return tool.Call{ID: tool.CallID("c1"), Name: name, Args: json.RawMessage(args)}
}

func levelFn(l perm.Level) func(context.Context) perm.Level {
	return func(context.Context) perm.Level { return l }
}

// ---------------------------------------------------------------------------
// 查找与回填
// ---------------------------------------------------------------------------

func TestExecuteUnknownTool(t *testing.T) {
	r := New(Options{})
	res, err := r.Execute(context.Background(), c("nope", `{}`))
	if err != nil || res.OK || !strings.Contains(res.Err, "unknown tool") {
		t.Fatalf("res=%+v err=%v", res, err)
	}
}

func TestSpecsRegistrationOrderAndReplace(t *testing.T) {
	a := execTool("a", tool.Safe, "a")
	b := execTool("b", tool.Safe, "b")
	b2 := execTool("b", tool.Safe, "b2")
	r := New(Options{Tools: []port.Tool{a, b}})
	r.Add(b2) // 同名覆盖
	specs, err := r.Specs(context.Background())
	if err != nil || len(specs) != 2 || specs[0].Name != "a" || specs[1].Name != "b" {
		t.Fatalf("specs=%+v err=%v", specs, err)
	}
	res, _ := r.Execute(context.Background(), c("b", `{}`))
	if res.Output != "b2" {
		t.Fatalf("覆盖未生效: %+v", res)
	}
}

// TestExecuteToolErrorFeedsBack 工具自身报错（参数非法等）转 OK=false 照常回填，
// 不作为 error 上抛——error 通道只留给装配级故障（§10/§14）；
// 错误文本同样按 tool_output_chars 裁剪（§9 统一截断）。
func TestExecuteToolErrorFeedsBack(t *testing.T) {
	r := New(Options{Tools: []port.Tool{&stubTool{
		spec: tool.Spec{Name: "boom", Risk: tool.Safe}, err: errors.New("炸了"),
	}}})
	res, err := r.Execute(context.Background(), c("boom", `{}`))
	if err != nil {
		t.Fatalf("工具自身报错不应作为 error 上抛: %v", err)
	}
	if res.OK || !strings.Contains(res.Err, "炸了") {
		t.Fatalf("res = %+v, want OK=false 回填工具错误", res)
	}

	// 超长错误同样被裁剪。
	long := New(Options{
		Tools:     []port.Tool{&stubTool{spec: tool.Spec{Name: "boom", Risk: tool.Safe}, err: errors.New(strings.Repeat("x", 500))}},
		MaxOutput: 50,
	})
	res2, err := long.Execute(context.Background(), c("boom", `{}`))
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if n := len([]rune(res2.Err)); n > 50+80 { // 50 + 截断标注余量
		t.Fatalf("Err 长度 = %d, 未按 MaxOutput 裁剪", n)
	}
	if !strings.Contains(res2.Err, "original 500 chars") {
		t.Fatalf("missing truncation marker: %q", res2.Err)
	}
}

// ---------------------------------------------------------------------------
// 权限矩阵（D22 两列分工）
// ---------------------------------------------------------------------------

// TestFileColumnMatrix 文件类只看路径格：sandbox 内/外 × 四档等级。
func TestFileColumnMatrix(t *testing.T) {
	sbx := mustAbs(t, "sandbox")
	inside := filepath.Join(sbx, "new.txt")
	outside := mustAbs(t, "elsewhere.txt")

	cases := []struct {
		name    string
		level   perm.Level
		path    string
		wantAsk bool
	}{
		{"strict sandbox 内免确认", perm.Strict, inside, false},
		{"strict sandbox 外询问", perm.Strict, outside, true},
		{"read-only 任何写询问", perm.ReadOnly, inside, true},
		{"permissive 任何写免", perm.Permissive, outside, false},
		{"full-access 任何写免", perm.FullAccess, outside, false},
		{"always-ask sandbox 内也问", perm.AlwaysAsk, inside, true},
		{"always-ask 任何写都问", perm.AlwaysAsk, outside, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			conf := &scriptConf{answers: []bool{true}}
			r := New(Options{
				Tools:       []port.Tool{fileTool("fw", tc.path, perm.OpWrite, tool.Confirm, "ok")},
				Confirmer:   conf,
				Level:       levelFn(tc.level),
				SandboxPath: sbx,
			})
			res, err := r.Execute(context.Background(), c("fw", `{}`))
			if err != nil {
				t.Fatalf("execute: %v", err)
			}
			if gotAsk := len(conf.asked) > 0; gotAsk != tc.wantAsk {
				t.Fatalf("ask = %v, want %v（asked=%v res=%+v）", gotAsk, tc.wantAsk, conf.asked, res)
			}
		})
	}
}

// TestFileReadMatrix 文件读：除 always-ask 外全等级免确认（读格恒 r）；
// always-ask 连读也要问（它没有免确认格）。
func TestFileReadMatrix(t *testing.T) {
	for _, l := range perm.Levels {
		conf := &scriptConf{answers: []bool{true}}
		r := New(Options{
			Tools:     []port.Tool{fileTool("fr", mustAbs(t, "any.txt"), perm.OpRead, tool.Safe, "data")},
			Confirmer: conf, Level: levelFn(l), SandboxPath: mustAbs(t, "sbx"),
		})
		res, err := r.Execute(context.Background(), c("fr", `{}`))
		wantAsk := l == perm.AlwaysAsk
		if err != nil || !res.OK || (len(conf.asked) > 0) != wantAsk {
			t.Fatalf("%s: res=%+v err=%v asked=%v wantAsk=%v", l, res, err, conf.asked, wantAsk)
		}
	}
}

// TestExecColumnMatrix 执行类只看工具列：Safe 全免；Confirm 仅 full-access 免。
func TestExecColumnMatrix(t *testing.T) {
	wantAsk := map[perm.Level]bool{
		perm.AlwaysAsk: true, perm.ReadOnly: true, perm.Strict: true, perm.Permissive: true, perm.FullAccess: false,
	}
	for _, l := range perm.Levels {
		conf := &scriptConf{answers: []bool{true}}
		r := New(Options{
			Tools:     []port.Tool{execTool("term", tool.Confirm, "ran")},
			Confirmer: conf, Level: levelFn(l),
		})
		if _, err := r.Execute(context.Background(), c("term", `{}`)); err != nil {
			t.Fatalf("%s: %v", l, err)
		}
		if got := len(conf.asked) > 0; got != wantAsk[l] {
			t.Fatalf("%s: ask = %v, want %v", l, got, wantAsk[l])
		}
		// Safe：除 always-ask 外免确认。
		conf2 := &scriptConf{answers: []bool{true}}
		r2 := New(Options{
			Tools:     []port.Tool{execTool("read", tool.Safe, "ok")},
			Confirmer: conf2, Level: levelFn(l),
		})
		if _, err := r2.Execute(context.Background(), c("read", `{}`)); err != nil {
			t.Fatalf("%s safe: %v", l, err)
		}
		if got := len(conf2.asked) > 0; got != (l == perm.AlwaysAsk) {
			t.Fatalf("%s safe: ask = %v, want %v", l, got, l == perm.AlwaysAsk)
		}
		// Inert（think/sleep/ask_user）：全等级免确认，含 always-ask。
		conf3 := &scriptConf{}
		r3 := New(Options{
			Tools:     []port.Tool{execTool("think", tool.Inert, "ok")},
			Confirmer: conf3, Level: levelFn(l),
		})
		if _, err := r3.Execute(context.Background(), c("think", `{}`)); err != nil {
			t.Fatalf("%s inert: %v", l, err)
		}
		if len(conf3.asked) != 0 {
			t.Fatalf("%s inert 不应确认", l)
		}
	}
}

// TestConfirmLevelRejudge D282：确认框里直选档位，runner 按新档重判本次——新档判
// Allow 就放行（不再问第二次），判 Ask 就回到确认态再问一次，且第二轮不再重判。
func TestConfirmLevelRejudge(t *testing.T) {
	sbx := mustAbs(t, "sbx")
	outside := mustAbs(t, "elsewhere/a.txt")
	run := func(t *testing.T, lv string) (*scriptConf, tool.Result) {
		t.Helper()
		conf := &scriptConf{answers: []bool{true, true}, levels: []string{lv, "permissive"}}
		r := New(Options{
			Tools:       []port.Tool{fileTool("fw", outside, perm.OpWrite, tool.Confirm, "ok")},
			Confirmer:   conf,
			Level:       levelFn(perm.Strict),
			SandboxPath: sbx,
		})
		res, err := r.Execute(context.Background(), c("fw", `{}`))
		if err != nil {
			t.Fatalf("execute: %v", err)
		}
		return conf, res
	}

	// strict 下越界写要问；选 permissive（越界写免确认）→ 直接放行。
	conf, res := run(t, "permissive")
	if !res.OK || len(conf.asked) != 1 {
		t.Fatalf("选放宽档应放行：res=%+v asked=%d", res, len(conf.asked))
	}

	// 选 read-only（越界写仍要问）→ 回到确认态；第二轮明确答了才走，且第二轮带的
	// 档位不再重判（否则会来回弹）。
	conf, res = run(t, "read-only")
	if !res.OK || len(conf.asked) != 2 {
		t.Fatalf("选收紧档应再问一次：res=%+v asked=%d", res, len(conf.asked))
	}
	if want := i18n.Tf("tool.confirm.level_still_asks", "level", "read-only"); !strings.HasPrefix(conf.asked[1], want) {
		t.Fatalf("第二问 = %q, want 前缀 %q", conf.asked[1], want)
	}

	// 档名解析不出（界面 bug）：不静默放行，照问一次。
	conf, res = run(t, "bogus")
	if !res.OK || len(conf.asked) != 2 {
		t.Fatalf("未知档应回到确认态：res=%+v asked=%d", res, len(conf.asked))
	}
}

// TestConfirmLevelDeniedAfterRejudge 回到确认态后用户拒绝：按拒绝回填，不再执行。
func TestConfirmLevelDeniedAfterRejudge(t *testing.T) {
	sbx := mustAbs(t, "sbx")
	conf := &scriptConf{answers: []bool{false, false}, levels: []string{"read-only"}}
	r := New(Options{
		Tools:       []port.Tool{fileTool("fw", mustAbs(t, "elsewhere/a.txt"), perm.OpWrite, tool.Confirm, "ok")},
		Confirmer:   conf,
		Level:       levelFn(perm.Strict),
		SandboxPath: sbx,
	})
	res, err := r.Execute(context.Background(), c("fw", `{}`))
	if err != nil || res.OK || !strings.Contains(res.Err, "user denied") {
		t.Fatalf("res=%+v err=%v", res, err)
	}
}

// TestConfirmPersist D282：确认框里点了「以后都允许」——本次照常放行，范围交给
// Permit（文件类收窄到目标所在目录、执行类落到工具级），界面不参与判定。
func TestConfirmPersist(t *testing.T) {
	sbx := mustAbs(t, "sbx")
	target := filepath.Join(mustAbs(t, "proj"), "a.txt")

	var got []perm.Override
	var reqs []port.ConfirmRequest
	r := New(Options{
		Tools:       []port.Tool{fileTool("fw", target, perm.OpWrite, tool.Confirm, "ok")},
		Confirmer:   &scriptConf{answers: []bool{true}, persists: []bool{true}},
		Level:       levelFn(perm.Strict),
		SandboxPath: sbx,
		Permit: func(ov perm.Override, req port.ConfirmRequest) {
			got = append(got, ov)
			reqs = append(reqs, req)
		},
	})
	res, err := r.Execute(context.Background(), c("fw", `{}`))
	if err != nil || !res.OK {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if len(got) != 1 {
		t.Fatalf("Permit 调用 %d 次, want 1", len(got))
	}
	if want := filepath.Dir(target); got[0].Dir != want || got[0].Mode != perm.ModeAllow || got[0].Tool != "fw" {
		t.Fatalf("override = %+v, want dir=%s", got[0], want)
	}
	// 请求要带上判定依据（Op/Target），审计靠该依据说清「是哪一次调用促使的」。
	if reqs[0].Op != perm.OpWrite || reqs[0].Target != target {
		t.Fatalf("req = %+v, want op=write target=%s", reqs[0], target)
	}

	// 执行类：命令没有可收窄的维度，落工具级。
	var execOv perm.Override
	r2 := New(Options{
		Tools:     []port.Tool{execTool("term_exec", tool.Confirm, "ok")},
		Confirmer: &scriptConf{answers: []bool{true}, persists: []bool{true}},
		Level:     levelFn(perm.Strict),
		Permit:    func(ov perm.Override, _ port.ConfirmRequest) { execOv = ov },
	})
	if _, err := r2.Execute(context.Background(), c("term_exec", `{}`)); err != nil {
		t.Fatalf("exec: %v", err)
	}
	if execOv.Dir != "" || execOv.Mode != perm.ModeAllow {
		t.Fatalf("执行类 override = %+v, want 工具级", execOv)
	}

	// 没装 Permit（测试/未装配）：照常放行，不报错、不写任何东西。
	r3 := New(Options{
		Tools:       []port.Tool{fileTool("fw", target, perm.OpWrite, tool.Confirm, "ok")},
		Confirmer:   &scriptConf{answers: []bool{true}, persists: []bool{true}},
		Level:       levelFn(perm.Strict),
		SandboxPath: sbx,
	})
	if res, err := r3.Execute(context.Background(), c("fw", `{}`)); err != nil || !res.OK {
		t.Fatalf("无 Permit 应照常放行：res=%+v err=%v", res, err)
	}
}

// TestConfirmPersistHardTarget 目标命中硬名单时，请求不标 CanPersist：写了也不会
// 生效（判定侧照样降回询问），界面据此不显示那颗钮。
func TestConfirmPersistHardTarget(t *testing.T) {
	secrets := mustAbs(t, "secrets")
	target := filepath.Join(secrets, "key.txt")
	conf := &scriptConf{answers: []bool{true}}
	r := New(Options{
		Tools:     []port.Tool{fileTool("fw", target, perm.OpWrite, tool.Confirm, "ok")},
		Confirmer: conf, Level: levelFn(perm.Strict),
		Sensitive: []string{secrets},
	})
	if _, err := r.Execute(context.Background(), c("fw", `{}`)); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if len(conf.reqs) != 1 || conf.reqs[0].CanPersist {
		t.Fatalf("硬名单目标的确认不该提供「以后都允许」：%+v", conf.reqs)
	}

	// 普通目标反过来要置位。
	plain := filepath.Join(mustAbs(t, "proj"), "a.txt")
	conf2 := &scriptConf{answers: []bool{true}}
	r2 := New(Options{
		Tools:     []port.Tool{fileTool("fw", plain, perm.OpWrite, tool.Confirm, "ok")},
		Confirmer: conf2, Level: levelFn(perm.Strict),
		Sensitive: []string{secrets},
	})
	if _, err := r2.Execute(context.Background(), c("fw", `{}`)); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if !conf2.reqs[0].CanPersist {
		t.Fatal("普通目标应提供「以后都允许」")
	}
}

// TestConfirmDeny 报 OK=false 且带"用户拒绝"（回填模型，§10）。
func TestConfirmDeny(t *testing.T) {
	conf := &scriptConf{answers: []bool{false}}
	toolRan := false
	r := New(Options{
		Tools:     []port.Tool{&stubTool{spec: tool.Spec{Name: "fw", Risk: tool.Confirm}}},
		Confirmer: conf, Level: levelFn(perm.Strict),
	})
	_ = toolRan
	res, err := r.Execute(context.Background(), c("fw", `{"p":1}`))
	if err != nil || res.OK || !strings.Contains(res.Err, "user denied") {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if len(conf.asked) != 1 || !strings.Contains(conf.asked[0], "fw") {
		t.Fatalf("asked=%v", conf.asked)
	}
}

// TestConfirmDenyReason D86：拒绝原因原样回填给模型（用户自填文本不翻译）；
// 空原因保持干拒原文；超长原因按 200 rune 截断加省略号。
func TestConfirmDenyReason(t *testing.T) {
	mk := func(reason string) (*scriptConf, *Runner) {
		conf := &scriptConf{answers: []bool{false}, denyReason: reason}
		return conf, New(Options{
			Tools:     []port.Tool{&stubTool{spec: tool.Spec{Name: "fw", Risk: tool.Confirm}}},
			Confirmer: conf, Level: levelFn(perm.Strict),
		})
	}
	t.Run("带原因", func(t *testing.T) {
		conf, r := mk("  路径越界，换个 sandbox 内的目标  ")
		res, err := r.Execute(context.Background(), c("fw", `{"p":1}`))
		if err != nil || res.OK {
			t.Fatalf("res=%+v err=%v", res, err)
		}
		if want := "user denied fw: 路径越界，换个 sandbox 内的目标"; res.Err != want {
			t.Fatalf("Err = %q, want %q（TrimSpace 后原样回传）", res.Err, want)
		}
		if len(conf.asked) != 1 {
			t.Fatalf("asked=%v", conf.asked)
		}
	})
	t.Run("空原因干拒", func(t *testing.T) {
		_, r := mk("   ")
		res, err := r.Execute(context.Background(), c("fw", `{"p":1}`))
		if err != nil || res.OK || res.Err != "user denied fw" {
			t.Fatalf("res=%+v err=%v", res, err)
		}
	})
	t.Run("超长截断", func(t *testing.T) {
		_, r := mk(strings.Repeat("长", 250))
		res, err := r.Execute(context.Background(), c("fw", `{"p":1}`))
		if err != nil || res.OK {
			t.Fatalf("res=%+v err=%v", res, err)
		}
		want := "user denied fw: " + strings.Repeat("长", 200) + "..."
		if res.Err != want {
			t.Fatalf("Err 长度 = %d runes, want %d", len([]rune(res.Err)), len([]rune(want)))
		}
	})
}

// TestConfirmPromptCarriesPath 确认提示带目标路径与参数（用户看得见）。
func TestConfirmPromptCarriesPath(t *testing.T) {
	conf := &scriptConf{answers: []bool{false}}
	r := New(Options{
		Tools:       []port.Tool{fileTool("memory_write", mustAbs(t, "m.md"), perm.OpWrite, tool.Confirm, "")},
		Confirmer:   conf,
		Level:       levelFn(perm.Strict),
		SandboxPath: mustAbs(t, "sbx"),
	})
	_, _ = r.Execute(context.Background(), c("memory_write", `{"name":"memories.md"}`))
	if len(conf.asked) != 1 ||
		!strings.Contains(conf.asked[0], "m.md") ||
		!strings.Contains(conf.asked[0], "memories.md") {
		t.Fatalf("prompt=%v", conf.asked)
	}
}

// TestAskWithoutConfirmerFailClosed 未配置确认器：报错而非静默放行。
func TestAskWithoutConfirmerFailClosed(t *testing.T) {
	r := New(Options{
		Tools: []port.Tool{&stubTool{spec: tool.Spec{Name: "fw", Risk: tool.Confirm}}},
		Level: levelFn(perm.Strict),
	})
	if _, err := r.Execute(context.Background(), c("fw", `{}`)); err == nil ||
		!strings.Contains(err.Error(), "Confirmer") {
		t.Fatalf("err=%v", err)
	}
}

// TestConfirmErrorPropagates 确认器报错（含 ctx 取消）原样上抛。
func TestConfirmErrorPropagates(t *testing.T) {
	r := New(Options{
		Tools:     []port.Tool{&stubTool{spec: tool.Spec{Name: "fw", Risk: tool.Confirm}}},
		Confirmer: &scriptConf{err: context.Canceled},
		Level:     levelFn(perm.Strict),
	})
	if _, err := r.Execute(context.Background(), c("fw", `{}`)); !errors.Is(err, context.Canceled) {
		t.Fatalf("err=%v", err)
	}
}

// TestLevelSwitchLive Level 是函数：运行时切换立即生效（/permission 语义）。
func TestLevelSwitchLive(t *testing.T) {
	cur := perm.Strict
	conf := &scriptConf{}
	r := New(Options{
		Tools:     []port.Tool{&stubTool{spec: tool.Spec{Name: "fw", Risk: tool.Confirm}}},
		Confirmer: conf, Level: func(context.Context) perm.Level { return cur },
	})
	// strict → 询问（脚本走尽即报错，先给一个答案）
	conf.answers = []bool{true}
	if _, err := r.Execute(context.Background(), c("fw", `{}`)); err != nil {
		t.Fatalf("strict: %v", err)
	}
	cur = perm.FullAccess
	if _, err := r.Execute(context.Background(), c("fw", `{}`)); err != nil {
		t.Fatalf("full-access: %v", err)
	}
	if len(conf.asked) != 1 {
		t.Fatalf("切到 full-access 后不应再问: %v", conf.asked)
	}
}

// TestPluginToolUsesSamePermissionMatrix PERM 验收口径（D401）：插件命名空间工具与
// 内置工具走同一张判定矩阵——权限档只决定要不要确认，不裁剪工具面；strict 下要问、
// full-access 免问；拒答即拒执行。插件声明未知 Risk 在 plugingo 映射成 Confirm，
// 模型插件只能发 ToolCall，执行由内核按会话档判定，没有旁路。
func TestPluginToolUsesSamePermissionMatrix(t *testing.T) {
	cur := perm.Strict
	conf := &scriptConf{answers: []bool{true}}
	r := New(Options{
		Tools:     []port.Tool{&stubTool{spec: tool.Spec{Name: "plugin:notes:write", Risk: tool.Confirm}}},
		Confirmer: conf, Level: func(context.Context) perm.Level { return cur },
	})
	if res, err := r.Execute(context.Background(), c("plugin:notes:write", `{}`)); err != nil || !res.OK {
		t.Fatalf("strict 第一次执行：res=%+v err=%v", res, err)
	}
	if len(conf.asked) != 1 {
		t.Fatalf("strict 下插件工具应先确认：asked=%d", len(conf.asked))
	}

	cur = perm.FullAccess
	if res, err := r.Execute(context.Background(), c("plugin:notes:write", `{}`)); err != nil || !res.OK {
		t.Fatalf("full-access 执行：res=%+v err=%v", res, err)
	}
	if len(conf.asked) != 1 {
		t.Fatalf("full-access 下插件工具不应再确认：asked=%d", len(conf.asked))
	}

	cur = perm.Strict
	conf.answers = []bool{false}
	if res, err := r.Execute(context.Background(), c("plugin:notes:write", `{}`)); err != nil || res.OK {
		t.Fatalf("拒答应拒绝执行：res=%+v err=%v", res, err)
	}
	if len(conf.asked) != 2 {
		t.Fatalf("拒答路径应问第二次：asked=%d", len(conf.asked))
	}
}

// ---------------------------------------------------------------------------
// 超时与裁剪
// ---------------------------------------------------------------------------

// blockTool 无视 ctx 的阻塞工具（模拟卡死的系统调用/慢盘）。
type blockTool struct {
	spec tool.Spec
	d    time.Duration
}

func (s *blockTool) Spec() tool.Spec { return s.spec }

func (s *blockTool) Execute(context.Context, tool.Call) (tool.Result, error) {
	time.Sleep(s.d)
	return tool.Result{OK: true, Output: "late"}, nil
}

// TestExecuteHardTimeout 工具无视 ctx 阻塞时，runner 仍在超时点回填 OK=false 返回
// 协作式超时对阻塞型 IO 无效 → 旁路 goroutine 硬超时。
func TestExecuteHardTimeout(t *testing.T) {
	r := New(Options{
		Tools:   []port.Tool{&blockTool{spec: tool.Spec{Name: "blocked", Risk: tool.Safe}, d: time.Second}},
		Timeout: 30 * time.Millisecond,
	})
	start := time.Now()
	res, err := r.Execute(context.Background(), c("blocked", `{}`))
	if err != nil {
		t.Fatalf("超时应作结果回填而非错误: %v", err)
	}
	if res.OK || !strings.Contains(res.Err, "timed out") {
		t.Fatalf("res=%+v", res)
	}
	if time.Since(start) > 500*time.Millisecond {
		t.Fatalf("硬超时未生效: %s", time.Since(start))
	}
	// 迟到的结果落进带缓冲通道：无接收方也不阻塞（goroutine 可自行结束）。
}

// TestExecuteTimeout 慢工具超时 → OK=false 带"超时"；父 ctx 未被误伤。
func TestExecuteTimeout(t *testing.T) {
	r := New(Options{
		Tools:   []port.Tool{&stubTool{spec: tool.Spec{Name: "slow", Risk: tool.Safe}, delay: time.Second}},
		Timeout: 30 * time.Millisecond,
	})
	start := time.Now()
	res, err := r.Execute(context.Background(), c("slow", `{}`))
	if err != nil {
		t.Fatalf("超时应作结果回填而非错误: %v", err)
	}
	if res.OK || !strings.Contains(res.Err, "timed out") {
		t.Fatalf("res=%+v", res)
	}
	if time.Since(start) > 500*time.Millisecond {
		t.Fatalf("未按超时返回: %s", time.Since(start))
	}
}

// ---------------------------------------------------------------------------
// 单次调用超时覆盖（D38）
// ---------------------------------------------------------------------------

// spyArgsTool 记录收到的 Args（验证保留参数剥离/透传）；可选延迟。
type spyArgsTool struct {
	spec  tool.Spec
	got   json.RawMessage
	delay time.Duration
}

func (s *spyArgsTool) Spec() tool.Spec { return s.spec }

func (s *spyArgsTool) Execute(ctx context.Context, call tool.Call) (tool.Result, error) {
	s.got = call.Args
	if s.delay > 0 {
		select {
		case <-time.After(s.delay):
		case <-ctx.Done():
			return tool.Result{}, ctx.Err()
		}
	}
	return tool.Result{OK: true, Output: "done"}, nil
}

// TestCallTimeoutOverrideShortens 缩短：timeout_sec=1 覆盖 5s 缺省，1s 即超时回填。
func TestCallTimeoutOverrideShortens(t *testing.T) {
	r := New(Options{
		Tools:   []port.Tool{&stubTool{spec: tool.Spec{Name: "slow", Risk: tool.Safe}, delay: 5 * time.Second}},
		Timeout: 5 * time.Second,
	})
	start := time.Now()
	res, err := r.Execute(context.Background(), c("slow", `{"timeout_sec":1}`))
	if err != nil {
		t.Fatalf("超时应作结果回填: %v", err)
	}
	if res.OK || !strings.Contains(res.Err, "timed out (1s)") {
		t.Fatalf("res=%+v, want 按 1s 超时", res)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("override 未生效: %s", d)
	}
}

// TestCallTimeoutOverrideExceedsDefault 高于 config：缺省 50ms、覆盖 1s，200ms 的工具成功
// 且保留参数已从 Args 剥离、其余参数原样下传。
func TestCallTimeoutOverrideExceedsDefault(t *testing.T) {
	spy := &spyArgsTool{spec: tool.Spec{Name: "t", Risk: tool.Safe}, delay: 200 * time.Millisecond}
	r := New(Options{Tools: []port.Tool{spy}, Timeout: 50 * time.Millisecond})
	res, err := r.Execute(context.Background(), c("t", `{"timeout_sec":1,"path":"x"}`))
	if err != nil || !res.OK {
		t.Fatalf("res=%+v err=%v, want 覆盖高于缺省后成功", res, err)
	}
	if strings.Contains(string(spy.got), "timeout_sec") {
		t.Fatalf("保留参数应剥离: %s", spy.got)
	}
	if !strings.Contains(string(spy.got), `"path"`) {
		t.Fatalf("其余参数应原样下传: %s", spy.got)
	}
}

// TestCallTimeoutValidation 值域外/非整数 → OK=false 纠错回填（不静默夹取），工具不被调用。
func TestCallTimeoutValidation(t *testing.T) {
	for _, args := range []string{
		`{"timeout_sec":0}`,
		`{"timeout_sec":-5}`,
		`{"timeout_sec":3601}`,
		`{"timeout_sec":"10"}`,
		`{"timeout_sec":1.5}`,
	} {
		spy := &spyArgsTool{spec: tool.Spec{Name: "t", Risk: tool.Safe}}
		r := New(Options{Tools: []port.Tool{spy}, Timeout: time.Second})
		res, err := r.Execute(context.Background(), c("t", args))
		if err != nil || res.OK || spy.got != nil {
			t.Fatalf("args=%s res=%+v err=%v got=%s, want 纠错回填且不调用工具", args, res, err, spy.got)
		}
		if !strings.Contains(res.Err, "timeout_sec") {
			t.Fatalf("args=%s err=%q, want 点名 timeout_sec", args, res.Err)
		}
	}
}

// TestCallTimeoutDeclaredSchemaPassThrough schema 自声明 timeout_sec 的工具（job_start 的
// 任务超时语义）不参与保留参数：原样下传、不做值域校验、用缺省超时。
func TestCallTimeoutDeclaredSchemaPassThrough(t *testing.T) {
	spy := &spyArgsTool{spec: tool.Spec{
		Name:   "job_start",
		Risk:   tool.Safe,
		Schema: json.RawMessage(`{"type":"object","properties":{"timeout_sec":{"type":"integer"}}}`),
	}}
	r := New(Options{Tools: []port.Tool{spy}, Timeout: time.Second})
	res, err := r.Execute(context.Background(), c("job_start", `{"timeout_sec":0}`))
	if err != nil || !res.OK {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if !strings.Contains(string(spy.got), `"timeout_sec":0`) {
		t.Fatalf("声明工具应收到原参数: %s", spy.got)
	}
}

// TestExecuteParentCancelPropagates 父 ctx 取消原样上抛（区别于超时）。
func TestExecuteParentCancelPropagates(t *testing.T) {
	r := New(Options{
		Tools:   []port.Tool{&stubTool{spec: tool.Spec{Name: "slow", Risk: tool.Safe}, delay: time.Second}},
		Timeout: 5 * time.Second,
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := r.Execute(ctx, c("slow", `{}`)); !errors.Is(err, context.Canceled) {
		t.Fatalf("err=%v", err)
	}
}

// ---------------------------------------------------------------------------
// 交互工具的超时豁免（D184）
// ---------------------------------------------------------------------------

// TestInteractiveSkipsDefaultTimeout 等人应答不是「卡住」：声明 Interactive 的工具
// 不吃缺省超时，慢于缺省也照常完成。
func TestInteractiveSkipsDefaultTimeout(t *testing.T) {
	r := New(Options{
		Tools: []port.Tool{&stubTool{
			spec:        tool.Spec{Name: "ask", Risk: tool.Safe},
			delay:       150 * time.Millisecond,
			out:         "answered",
			interactive: true,
		}},
		Timeout: 20 * time.Millisecond,
	})
	res, err := r.Execute(context.Background(), c("ask", `{}`))
	if err != nil || !res.OK || res.Output != "answered" {
		t.Fatalf("res=%+v err=%v, want 豁免缺省超时", res, err)
	}
	// 对照：同样延迟的非交互工具仍按缺省超时回填。
	r = New(Options{
		Tools:   []port.Tool{&stubTool{spec: tool.Spec{Name: "slow", Risk: tool.Safe}, delay: 150 * time.Millisecond}},
		Timeout: 20 * time.Millisecond,
	})
	res, err = r.Execute(context.Background(), c("slow", `{}`))
	if err != nil || res.OK || !strings.Contains(res.Err, "timed out") {
		t.Fatalf("res=%+v err=%v, want 非交互工具仍超时", res, err)
	}
}

// TestInteractiveHonoursExplicitTimeout 模型自己要求的期限要认：显式 timeout_sec
// 对交互工具照样生效（只是缺省值不再套）。
func TestInteractiveHonoursExplicitTimeout(t *testing.T) {
	r := New(Options{
		Tools: []port.Tool{&stubTool{
			spec:        tool.Spec{Name: "ask", Risk: tool.Safe},
			delay:       3 * time.Second,
			interactive: true,
		}},
		Timeout: 20 * time.Millisecond,
	})
	start := time.Now()
	res, err := r.Execute(context.Background(), c("ask", `{"timeout_sec":1}`))
	if err != nil {
		t.Fatalf("超时应作结果回填: %v", err)
	}
	if res.OK || !strings.Contains(res.Err, "timed out (1s)") {
		t.Fatalf("res=%+v, want 按显式 1s 超时", res)
	}
	if d := time.Since(start); d > 2500*time.Millisecond {
		t.Fatalf("显式超时未生效: %s", d)
	}
}

// TestTrimOutput 结果按 rune 截断并标注原长；Err 同样裁剪；上限为 0 不裁剪。
func TestTrimOutput(t *testing.T) {
	long := strings.Repeat("あ", 100)
	r := New(Options{Tools: []port.Tool{&stubTool{
		spec: tool.Spec{Name: "t", Risk: tool.Safe}, out: long,
	}}, MaxOutput: 10})
	res, err := r.Execute(context.Background(), c("t", `{}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := []rune(strings.Split(res.Output, "\n")[0]); len(got) != 10 {
		t.Fatalf("trimmed 前段 = %d runes", len(got))
	}
	if !strings.Contains(res.Output, "original 100 chars") {
		t.Fatalf("missing truncation marker: %q", res.Output)
	}

	r2 := New(Options{Tools: []port.Tool{&stubTool{
		spec: tool.Spec{Name: "t", Risk: tool.Safe}, out: long,
	}}})
	res2, _ := r2.Execute(context.Background(), c("t", `{}`))
	if res2.Output != long {
		t.Fatal("maxOut=0 不应裁剪")
	}
}

// TestTrimErrToo Err 文本同样受裁剪保护。
func TestTrimErrToo(t *testing.T) {
	r := New(Options{MaxOutput: 5})
	if got := trim(strings.Repeat("x", 50), r.maxOut); len([]rune(strings.Split(got, "\n")[0])) != 5 {
		t.Fatalf("trim err = %q", got)
	}
}

// TestInSandboxBoundary 前缀判定含边界：sandbox 与 sandbox2 不互相覆盖。
func TestInSandboxBoundary(t *testing.T) {
	r := New(Options{SandboxPath: mustAbs(t, "sbx")})
	if !r.inSandbox(mustAbs(t, "sbx") + "/a.txt") {
		t.Fatal("sandbox 内应命中")
	}
	if r.inSandbox(mustAbs(t, "sbx2") + "/a.txt") {
		t.Fatal("sbx2 不在 sandbox 内")
	}
	if !r.inSandbox(mustAbs(t, "sbx")) {
		t.Fatal("sandbox 自身应命中")
	}
	if r.inSandbox("") {
		t.Fatal("空路径不在 sandbox")
	}
}

// TestInSandboxNonexistentPath 尚不存在的路径按最长存在前缀解析：
// sandbox 内的新文件（file_write 写新文件）必须命中，外部新路径不命中。
func TestInSandboxNonexistentPath(t *testing.T) {
	base := t.TempDir()
	sbx := filepath.Join(base, "sbx")
	if err := os.MkdirAll(sbx, 0o755); err != nil {
		t.Fatalf("mkdir sandbox: %v", err)
	}
	r := New(Options{SandboxPath: sbx})

	if !r.inSandbox(filepath.Join(sbx, "new", "deep", "f.txt")) {
		t.Fatal("sandbox 内尚不存在的深层路径应命中")
	}
	if r.inSandbox(filepath.Join(base, "outside", "new", "f.txt")) {
		t.Fatal("sandbox 外尚不存在的路径不应命中")
	}
}

// TestInSandboxResolvesSymlinks §14 遗留：词法判定不解析符号链接——
// sandbox 内链到外部的链接（逃逸面）不算特权；外部链进 sandbox 的链接落点在特权格内。
// 本机无法创建符号链接（Windows 非开发者模式/无权限）时跳过。
func TestInSandboxResolvesSymlinks(t *testing.T) {
	base := t.TempDir()
	sbx := filepath.Join(base, "sbx")
	outside := filepath.Join(base, "outside")
	for _, d := range []string{sbx, outside} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
	}
	escape := filepath.Join(sbx, "escape") // sandbox 内 → 外部
	if err := os.Symlink(outside, escape); err != nil {
		t.Skipf("本机无法创建符号链接: %v", err)
	}
	enter := filepath.Join(base, "enter") // 外部 → sandbox
	if err := os.Symlink(sbx, enter); err != nil {
		t.Skipf("本机无法创建符号链接: %v", err)
	}
	r := New(Options{SandboxPath: sbx})

	if r.inSandbox(filepath.Join(escape, "f.txt")) {
		t.Fatal("sandbox 内链接指向外部，写出落点在外，不应算特权目录")
	}
	if !r.inSandbox(filepath.Join(enter, "f.txt")) {
		t.Fatal("外部链接指向 sandbox，落点在特权目录内应命中")
	}
	if r.inSandbox(filepath.Join(escape, "new", "f.txt")) {
		t.Fatal("经链接逃逸的尚不存在路径不应命中（尾部段拼回后仍在外部）")
	}
}

// TestInSandboxDanglingLink 复现审查发现的 fail-open：悬空链接（目标尚不存在）
// 经 EvalSymlinks 解析失败，若按字面拼回会被误判为 sandbox 内——必须按链接目标判定。
func TestInSandboxDanglingLink(t *testing.T) {
	base := t.TempDir()
	sbx := filepath.Join(base, "sbx")
	outside := filepath.Join(base, "outside") // 故意不创建（悬空）
	if err := os.MkdirAll(sbx, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	dangle := filepath.Join(sbx, "dangle")
	if err := os.Symlink(outside, dangle); err != nil {
		t.Skipf("本机无法创建符号链接: %v", err)
	}
	r := New(Options{SandboxPath: sbx})

	if r.inSandbox(filepath.Join(dangle, "f.txt")) {
		t.Fatal("sandbox 内悬空链接指向外部，不应算特权目录")
	}
	if r.inSandbox(dangle) {
		t.Fatal("sandbox 内悬空链接自身不应算特权目录（落点在外）")
	}
}

// TestInSandboxJunctionWindows 复现审查发现的 junction 绕过：目录 junction
// （mklink /J，无需管理员）不被 EvalSymlinks 解析，须按 reparse point 识别。
// 仅 Windows；创建失败（无权限等）跳过。
func TestInSandboxJunctionWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("junction 仅存在于 Windows")
	}
	base := t.TempDir()
	sbx := filepath.Join(base, "sbx")
	outside := filepath.Join(base, "outside")
	for _, d := range []string{sbx, outside} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
	}
	escape := filepath.Join(sbx, "jescape")
	if err := exec.Command("cmd", "/c", "mklink", "/J", escape, outside).Run(); err != nil {
		t.Skipf("无法创建 junction: %v", err)
	}
	r := New(Options{SandboxPath: sbx})
	if r.inSandbox(filepath.Join(escape, "f.txt")) {
		t.Fatal("sandbox 内 junction 指向外部，不应算特权目录")
	}
	// 反向：外部 junction 指进 sandbox，落点在特权格内应命中。
	enter := filepath.Join(base, "jenter")
	if err := exec.Command("cmd", "/c", "mklink", "/J", enter, sbx).Run(); err != nil {
		t.Skipf("无法创建 junction: %v", err)
	}
	if !r.inSandbox(filepath.Join(enter, "f.txt")) {
		t.Fatal("外部 junction 指向 sandbox，落点在特权目录内应命中")
	}
}

// mustAbs 绝对化测试路径。
func mustAbs(t *testing.T, p string) string {
	t.Helper()
	abs, err := filepath.Abs(p)
	if err != nil {
		t.Fatalf("abs: %v", err)
	}
	return abs
}

// TestRunnerRemove 注销工具（M4 插件停用路径）：Specs 与 Execute 同步移除、
// 未知名无操作；注册/注销与并发读（Specs）经内部锁互斥。
func TestRunnerRemove(t *testing.T) {
	r := New(Options{})
	r.Add(&stubTool{spec: tool.Spec{Name: "mcp:a:t1"}})
	r.Add(&stubTool{spec: tool.Spec{Name: "builtin"}})

	specs, err := r.Specs(context.Background())
	if err != nil || len(specs) != 2 {
		t.Fatalf("specs = %v, %v, want 2", specs, err)
	}
	r.Remove("mcp:a:t1")
	specs, _ = r.Specs(context.Background())
	if len(specs) != 1 || specs[0].Name != "builtin" {
		t.Fatalf("specs = %+v, want 仅 builtin", specs)
	}
	res, err := r.Execute(context.Background(), tool.Call{ID: "c1", Name: "mcp:a:t1"})
	if err != nil || res.OK || !strings.Contains(res.Err, "unknown tool") {
		t.Fatalf("execute 已移除工具 = %+v, %v", res, err)
	}
	r.Remove("不存在的工具") // 无操作不 panic
}

// TestDisabledSet D143：禁用集过滤 Specs、Execute 按 unknown 拒绝、SetDisabled
// 热更（空集 = 全部启用；恢复禁用 = 重新过滤）。
func TestDisabledSet(t *testing.T) {
	ctx := context.Background()
	r := New(Options{
		Tools:     []port.Tool{execTool("think", tool.Safe, "ok"), execTool("memory_read", tool.Safe, "m"), execTool("file_read", tool.Safe, "f")},
		Disabled:  map[string]bool{"think": true},
		Level:     levelFn(perm.Strict),
		Confirmer: &scriptConf{},
	})

	specs, err := r.Specs(ctx)
	if err != nil {
		t.Fatalf("specs: %v", err)
	}
	got := map[string]bool{}
	for _, s := range specs {
		got[s.Name] = true
	}
	if !got["memory_read"] || !got["file_read"] || got["think"] {
		t.Fatalf("Specs 过滤错误: %v（think 应被过滤）", got)
	}
	// Execute：禁用工具按 unknown 拒绝（与未注册不可区分）。
	res, err := r.Execute(ctx, c("think", `{}`))
	if err != nil || res.OK || !strings.Contains(res.Err, "unknown tool \"think\"") {
		t.Fatalf("禁用工具执行 = %+v, %v（want unknown 拒绝）", res, err)
	}
	// 未禁用工具照常。
	res, err = r.Execute(ctx, c("memory_read", `{}`))
	if err != nil || !res.OK {
		t.Fatalf("未禁用工具执行 = %+v, %v", res, err)
	}

	// 热更：全部启用 → think 恢复可见可执行；再禁用 → 又过滤。
	r.SetDisabled(nil)
	specs, _ = r.Specs(ctx)
	if len(specs) != 3 {
		t.Fatalf("全部启用后 specs = %d, want 3", len(specs))
	}
	if res, err = r.Execute(ctx, c("think", `{}`)); err != nil || !res.OK {
		t.Fatalf("启用后 think 执行 = %+v, %v", res, err)
	}
	r.SetDisabled(map[string]bool{"think": true, "file_read": true})
	specs, _ = r.Specs(ctx)
	if len(specs) != 1 || specs[0].Name != "memory_read" {
		t.Fatalf("再禁用后 specs = %+v, want 仅 memory_read", specs)
	}
	if got := r.Disabled(); !got["think"] || !got["file_read"] || len(got) != 2 {
		t.Fatalf("Disabled() = %v", got)
	}
}

// TestConfirmPromptUsesDescribe 工具自报摘要时，确认提示用摘要而不是原始参数。
//
// 这条守的是「用户看得见要允许什么」：默认提示把参数压成一行截到 160 字，参数里带长
// 文本的调用（delegate 的 task）会把真正该判断的字段挤出去。
func TestConfirmPromptUsesDescribe(t *testing.T) {
	t.Parallel()
	longTask := strings.Repeat("把这一段很长的任务描述重复很多遍。", 40)
	call := tool.Call{ID: "c1", Name: "delegate", Args: json.RawMessage(
		`{"agent":"opencode","task":"` + longTask + `","roots":["/srv/data"]}`)}

	spec := tool.Spec{Name: "delegate", Risk: tool.Confirm, Describe: func(args json.RawMessage) string {
		var a struct {
			Agent string   `json:"agent"`
			Roots []string `json:"roots"`
		}
		_ = json.Unmarshal(args, &a)
		return "代理 " + a.Agent + "；范围 " + strings.Join(a.Roots, " / ")
	}}
	got := confirmPrompt(call, "", spec)
	if !strings.Contains(got, "/srv/data") {
		t.Fatalf("摘要里的范围被丢了: %q", got)
	}
	if !strings.Contains(got, "opencode") {
		t.Fatalf("摘要里的代理被丢了: %q", got)
	}
	if strings.Contains(got, longTask[:40]) {
		t.Fatalf("不该退回原始参数: %q", got)
	}
	if r := []rune(got); len(r) > 200 {
		t.Fatalf("摘要不该被截断也没必要这么长（%d 字）: %q", len(r), got)
	}

	// 带目标路径时两者都在。
	if got := confirmPrompt(call, "/tmp/x", spec); !strings.Contains(got, "/tmp/x") || !strings.Contains(got, "/srv/data") {
		t.Fatalf("目标与摘要应同时出现: %q", got)
	}
}

// TestConfirmPromptFallsBack Describe 返回空串或没设时，退回原始参数预览（行为不变）。
func TestConfirmPromptFallsBack(t *testing.T) {
	t.Parallel()
	call := tool.Call{ID: "c1", Name: "term", Args: json.RawMessage(`{"command":"ls"}`)}

	plain := confirmPrompt(call, "", tool.Spec{Name: "term", Risk: tool.Confirm})
	if !strings.Contains(plain, "ls") || !strings.Contains(plain, "term") {
		t.Fatalf("无 Describe 时应给参数预览: %q", plain)
	}
	empty := confirmPrompt(call, "", tool.Spec{Name: "term", Risk: tool.Confirm,
		Describe: func(json.RawMessage) string { return "   " }})
	if empty != plain {
		t.Fatalf("Describe 返回空串应退回默认: %q vs %q", empty, plain)
	}
}

// TestConfirmCarriesStructure 确认请求带着判定依据（D280 第 7 条）：来源、工具、
// 操作、目标、风险都在结构体里，界面与策略表不必从句子里反解。
func TestConfirmCarriesStructure(t *testing.T) {
	sbx := mustAbs(t, "sbx")
	outside := mustAbs(t, "outside/w.txt")

	conf := &scriptConf{answers: []bool{true}}
	r := New(Options{
		Tools:       []port.Tool{fileTool("fw", outside, perm.OpWrite, tool.Confirm, "ok")},
		Confirmer:   conf,
		Level:       levelFn(perm.Strict),
		SandboxPath: sbx,
	})
	if _, err := r.Execute(context.Background(), c("fw", `{}`)); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if len(conf.reqs) != 1 {
		t.Fatalf("确认次数 = %d, want 1", len(conf.reqs))
	}
	got := conf.reqs[0]
	if got.Origin != port.OriginTool || got.Tool != "fw" {
		t.Fatalf("来源/工具 = %q/%q", got.Origin, got.Tool)
	}
	if !got.HasOp || got.Op != perm.OpWrite {
		t.Fatalf("操作 = %v/%v, want write", got.Op, got.HasOp)
	}
	if got.Target != outside {
		t.Fatalf("目标 = %q, want %q", got.Target, outside)
	}
	if !got.HasRisk || got.Risk != tool.Confirm {
		t.Fatalf("风险 = %v/%v, want confirm", got.Risk, got.HasRisk)
	}
	if got.Prompt == "" {
		t.Fatal("Prompt 不应为空（现有界面只读它）")
	}

	// 执行类工具没有文件目标：HasOp 为 false，Target 留空，风险照填。
	conf2 := &scriptConf{answers: []bool{true}}
	r2 := New(Options{
		Tools: []port.Tool{execTool("term", tool.Confirm, "ran")}, Confirmer: conf2,
		Level: levelFn(perm.Strict),
	})
	if _, err := r2.Execute(context.Background(), c("term", `{}`)); err != nil {
		t.Fatalf("execute term: %v", err)
	}
	got2 := conf2.reqs[0]
	if got2.HasOp || got2.Target != "" {
		t.Fatalf("执行类不该带文件目标: op=%v target=%q", got2.HasOp, got2.Target)
	}
	if !got2.HasRisk || got2.Risk != tool.Confirm {
		t.Fatalf("执行类风险 = %v/%v", got2.Risk, got2.HasRisk)
	}
}

// TestPolicyOverrides 例外表覆盖矩阵两个方向（D280），并受硬名单约束。
func TestPolicyOverrides(t *testing.T) {
	sbx := mustAbs(t, "sbx")
	outside := mustAbs(t, "outside/w.txt")
	inside := mustAbs(t, "sbx/w.txt")
	hooks := mustAbs(t, ".git/hooks/pre-commit")

	cases := []struct {
		name      string
		path      string
		mode      perm.Mode
		sensitive []string
		wantAsk   bool
	}{
		{"放宽：矩阵 Ask → allow", outside, perm.ModeAllow, nil, false},
		{"收紧：矩阵 Allow → ask", inside, perm.ModeAsk, nil, true},
		{"模型辅助：本版按 ask 处理", outside, perm.ModeAssist, nil, true},
		{"硬名单：自动放行失效", hooks, perm.ModeAllow, nil, true},
		{"敏感根：自动放行失效", outside, perm.ModeAllow, []string{mustAbs(t, "outside")}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			conf := &scriptConf{answers: []bool{true}}
			r := New(Options{
				Tools:       []port.Tool{fileTool("fw", tc.path, perm.OpWrite, tool.Confirm, "ok")},
				Confirmer:   conf,
				Level:       levelFn(perm.Strict),
				SandboxPath: sbx,
				Sensitive:   tc.sensitive,
				Overrides: func() perm.Overrides {
					return perm.Overrides{{Origin: perm.OriginTool, Tool: "fw", Mode: tc.mode}}
				},
			})
			if _, err := r.Execute(context.Background(), c("fw", `{}`)); err != nil {
				t.Fatalf("execute: %v", err)
			}
			if got := len(conf.asked) > 0; got != tc.wantAsk {
				t.Fatalf("ask = %v, want %v（asked=%v）", got, tc.wantAsk, conf.asked)
			}
		})
	}
}

// ———— 命名空间与短名（D358）———

// shortSet 命名空间形状的工具源替身：Specs 直接给全名，Lookup 按全名或裸名认。
type shortSet struct {
	name  string
	tools map[string]tool.Spec // 全名 → spec
}

func (s *shortSet) Name() string { return s.name }
func (s *shortSet) Specs(context.Context) ([]tool.Spec, error) {
	names := make([]string, 0, len(s.tools))
	for n := range s.tools {
		names = append(names, n)
	}
	sort.Strings(names)
	out := make([]tool.Spec, 0, len(names))
	for _, n := range names {
		out = append(out, s.tools[n])
	}
	return out, nil
}
func (s *shortSet) Lookup(_ context.Context, name string) (port.Tool, error) {
	for full := range s.tools {
		if full == name || full[len(full)-len(name):] == name && strings.HasSuffix(full, ":"+name) {
			return &stubTool{spec: s.tools[full]}, nil
		}
	}
	return nil, nil
}

func stubToolFor(spec tool.Spec) port.Tool { return &stubTool{spec: spec} }

// TestShortNameWhenUnique 末段唯一：模型侧用短名，Execute 用短名也能命中（别名换回全名）。
func TestShortNameWhenUnique(t *testing.T) {
	r := New(Options{})
	r.AddSet(&shortSet{name: "a", tools: map[string]tool.Spec{
		"plugin:a:echo": {Name: "plugin:a:echo", Risk: tool.Safe},
	}})
	specs, err := r.Specs(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(specs) != 1 || specs[0].Name != "echo" {
		t.Fatalf("唯一末段应给短名：%+v", specs)
	}
	res, err := r.Execute(context.Background(), tool.Call{ID: "c1", Name: "echo"})
	if err != nil {
		t.Fatal(err)
	}
	if !res.OK {
		t.Fatalf("短名执行失败：%v", res.Err)
	}
}

// TestShortNameCollisionKeepsFullName 两个源的末段撞名：都不给短名、以全名可达，谁也不丢。
func TestShortNameCollisionKeepsFullName(t *testing.T) {
	r := New(Options{})
	r.AddSet(&shortSet{name: "a", tools: map[string]tool.Spec{
		"plugin:a:echo": {Name: "plugin:a:echo", Risk: tool.Safe},
	}})
	r.AddSet(&shortSet{name: "d", tools: map[string]tool.Spec{
		"plugin:d:echo": {Name: "plugin:d:echo", Risk: tool.Safe},
	}})
	specs, err := r.Specs(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(specs) != 2 {
		t.Fatalf("两条都该在列：%+v", specs)
	}
	for _, s := range specs {
		if s.Name != "plugin:a:echo" && s.Name != "plugin:d:echo" {
			t.Fatalf("撞名末段不该有短名：%+v", specs)
		}
	}
}

// TestHostWinsBareName 内置工具占住裸名：插件的同名工具拿不到短名，以全名可达。
func TestHostWinsBareName(t *testing.T) {
	r := New(Options{Tools: []port.Tool{stubToolFor(tool.Spec{Name: "echo", Risk: tool.Safe})}})
	r.AddSet(&shortSet{name: "a", tools: map[string]tool.Spec{
		"plugin:a:echo": {Name: "plugin:a:echo", Risk: tool.Safe},
	}})
	specs, err := r.Specs(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var host, plug string
	for _, s := range specs {
		switch s.Name {
		case "echo":
			host = s.Name
		case "plugin:a:echo":
			plug = s.Name
		default:
			t.Fatalf("意外的名字 %q", s.Name)
		}
	}
	if host == "" || plug == "" {
		t.Fatalf("内置与插件都该在列：host=%q plugin=%q", host, plug)
	}
}

// TestStaleShortNameFallsBackToUnknown 别名表是上一轮的：名字这轮不在可见集合里，
// 按 unknown 拒绝（与未注册不可区分），不会误命中。
func TestStaleShortNameFallsBackToUnknown(t *testing.T) {
	r := New(Options{})
	r.AddSet(&shortSet{name: "a", tools: map[string]tool.Spec{
		"plugin:a:echo": {Name: "plugin:a:echo", Risk: tool.Safe},
	}})
	if _, err := r.Specs(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.RemoveSet(r.SetSources()[0])
	res, err := r.Execute(context.Background(), tool.Call{ID: "c1", Name: "echo"})
	if err != nil {
		t.Fatal(err)
	}
	if res.OK || !strings.Contains(res.Err, "unknown tool") {
		t.Fatalf("摘除源后短名应按 unknown 拒绝：%+v", res)
	}
}

// ---------------------------------------------------------------------------
// 密钥引用位与执行位合取（SEC-6）
// ---------------------------------------------------------------------------

// TestSecretDecisionConjunction 四象限：工具位与密钥位都 allow 才免确认。
//
// 「无引用」只看工具位（零次）；「有引用」再与密钥位合取——任一侧不是 allow
// 就恰好一次确认，且同一次请求里问完（不拆成命令与密钥两次）。
func TestSecretDecisionConjunction(t *testing.T) {
	toolAllow := perm.Overrides{{Origin: perm.OriginTool, Tool: "run", Mode: perm.ModeAllow}}
	bothAllow := append(append(perm.Overrides{}, toolAllow...),
		perm.Override{Origin: perm.OriginTool, Tool: perm.SecretToolKey, Mode: perm.ModeAllow})
	cases := []struct {
		name      string
		level     perm.Level
		refs      []string
		overrides perm.Overrides
		wantAsks  int
	}{
		{"strict 无引用", perm.Strict, nil, nil, 1},
		{"strict 有引用", perm.Strict, []string{"K"}, nil, 1},
		{"full-access 无引用", perm.FullAccess, nil, nil, 0},
		{"full-access 有引用", perm.FullAccess, []string{"K"}, nil, 0},
		{"工具放行，无引用", perm.Strict, nil, toolAllow, 0},
		{"工具放行，有引用", perm.Strict, []string{"K"}, toolAllow, 1},
		{"两位放行，有引用", perm.Strict, []string{"K"}, bothAllow, 0},
	}
	for _, tc := range cases {
		conf := &scriptConf{answers: []bool{true, true}}
		r := New(Options{
			Tools:     []port.Tool{&stubTool{spec: tool.Spec{Name: "run", Risk: tool.Confirm}, secrets: tc.refs, out: "ok"}},
			Confirmer: conf,
			Level:     levelFn(tc.level),
			Overrides: func() perm.Overrides { return tc.overrides },
		})
		res, err := r.Execute(context.Background(), c("run", `{}`))
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if !res.OK {
			t.Fatalf("%s: 应放行，res = %+v", tc.name, res)
		}
		if len(conf.reqs) != tc.wantAsks {
			t.Fatalf("%s: 确认 %d 次, want %d", tc.name, len(conf.reqs), tc.wantAsks)
		}
	}
}

// TestSecretRefDeniedFeedsBack 带引用的调用被拒：按普通拒绝回填（不抛错、不执行）。
func TestSecretRefDeniedFeedsBack(t *testing.T) {
	conf := &scriptConf{answers: []bool{false}, denyReason: "no"}
	r := New(Options{
		Tools:     []port.Tool{&stubTool{spec: tool.Spec{Name: "run", Risk: tool.Confirm}, secrets: []string{"K"}, out: "ok"}},
		Confirmer: conf,
		Level:     levelFn(perm.Strict),
	})
	res, err := r.Execute(context.Background(), c("run", `{}`))
	if err != nil {
		t.Fatalf("拒绝不该抛错: %v", err)
	}
	if res.OK || !strings.Contains(res.Err, "user denied") {
		t.Fatalf("res = %+v, want 拒绝回填", res)
	}
}

// TestSecretPersistWritesSecretKey 含引用时「以后都允许」只写 secret 这一条：
// 命令位保持原样，下一次同工具仍要问（命令内容每次不同）。
func TestSecretPersistWritesSecretKey(t *testing.T) {
	var got perm.Override
	conf := &scriptConf{answers: []bool{true}, persists: []bool{true}}
	r := New(Options{
		Tools:     []port.Tool{&stubTool{spec: tool.Spec{Name: "run", Risk: tool.Confirm}, secrets: []string{"K"}, out: "ok"}},
		Confirmer: conf,
		Level:     levelFn(perm.Strict),
		Permit:    func(ov perm.Override, _ port.ConfirmRequest) { got = ov },
	})
	if _, err := r.Execute(context.Background(), c("run", `{}`)); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if got.Tool != perm.SecretToolKey || got.Mode != perm.ModeAllow || got.Dir != "" {
		t.Fatalf("override = %+v, want 只放宽 secret", got)
	}
	// 写进去的是 secret 条目，不是 run：策略表里没有 run 的放行，下一次照样问。
	if ov, ok := (perm.Overrides{got}).Resolve(perm.OriginTool, "run", ""); ok {
		t.Fatalf("不该命中命令位：%+v", ov)
	}
}

// TestLevelFollowsSessionInCtx 档位按 ctx 里的会话取：同一份 Runner 服务两个会话时各判
// 各的——一个调到 full-access 不该让另一个的调用也免问（档位是会话级设置）。
func TestLevelFollowsSessionInCtx(t *testing.T) {
	t.Parallel()
	conf := &scriptConf{}
	r := New(Options{
		Tools:     []port.Tool{execTool("fw", tool.Confirm, "ok")},
		Confirmer: conf,
		Level: func(ctx context.Context) perm.Level {
			id, _ := port.SessionIDFrom(ctx)
			switch string(id) {
			case "a":
				return perm.FullAccess
			case "b":
				return perm.Strict
			}
			return perm.DefaultLevel
		},
	})

	// full-access 那个会话：确认级工具直接放行，不问。
	if _, err := r.Execute(port.WithSessionID(context.Background(), "a"), c("fw", `{}`)); err != nil {
		t.Fatalf("full-access: %v", err)
	}
	if len(conf.asked) != 0 {
		t.Fatalf("full-access 下不该问：%v", conf.asked)
	}
	// strict 那个会话：同一次调用要问。
	conf.answers = []bool{true}
	if _, err := r.Execute(port.WithSessionID(context.Background(), "b"), c("fw", `{}`)); err != nil {
		t.Fatalf("strict: %v", err)
	}
	if len(conf.asked) != 1 {
		t.Fatalf("strict 下应当问一次，问了 %d 次", len(conf.asked))
	}
}

// TestAlwaysAskIgnoresOverrides always-ask 下例外表不参与：之前点过的「以后都允许」
// 不能绕开这一档（要放宽先切档）。
func TestAlwaysAskIgnoresOverrides(t *testing.T) {
	conf := &scriptConf{answers: []bool{true}}
	r := New(Options{
		Tools:     []port.Tool{execTool("run", tool.Confirm, "ok")},
		Confirmer: conf,
		Level:     levelFn(perm.AlwaysAsk),
		Overrides: func() perm.Overrides {
			return perm.Overrides{{Origin: perm.OriginTool, Tool: "run", Mode: perm.ModeAllow}}
		},
	})
	res, err := r.Execute(context.Background(), c("run", `{}`))
	if err != nil || !res.OK {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if len(conf.asked) != 1 {
		t.Fatalf("asked %d 次, want 1（例外表不应在 always-ask 生效）", len(conf.asked))
	}
}

// TestAlwaysAskNoPersist always-ask 下不提供「以后都允许」：请求 CanPersist=false，
// 即使应答伪称 Persist 也不写策略表。
func TestAlwaysAskNoPersist(t *testing.T) {
	conf := &scriptConf{answers: []bool{true}, persists: []bool{true}}
	wrote := false
	r := New(Options{
		Tools:     []port.Tool{execTool("run", tool.Confirm, "ok")},
		Confirmer: conf,
		Level:     levelFn(perm.AlwaysAsk),
		Permit:    func(perm.Override, port.ConfirmRequest) { wrote = true },
	})
	if res, err := r.Execute(context.Background(), c("run", `{}`)); err != nil || !res.OK {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if len(conf.reqs) != 1 || conf.reqs[0].CanPersist {
		t.Fatalf("always-ask 不应提供「以后都允许」: %+v", conf.reqs)
	}
	if wrote {
		t.Fatal("always-ask 下 Persist 应答不应写策略表")
	}
}
