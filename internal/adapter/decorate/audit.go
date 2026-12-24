package decorate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// defaultAuditCap 审计文件大小上限（超出轮转一代到 <path>.1，§8）。
const defaultAuditCap = 4 << 20 // 4 MiB

// errAuditClosed 审计文件已关闭/不可写的内部错误（调用方静默忽略）。
// 零宽结构体：errors.Is 照旧，Error() 每次取词（§7.2）。
type auditClosedError struct{}

func (auditClosedError) Error() string { return i18n.T("tool.err.audit_closed") }

var errAuditClosed error = auditClosedError{}

// Audit 审计日志（§8 audit.log）：JSONL 追加写、超限轮转一代、并发安全。
// 任何写失败静默——审计不得打断对话。
type Audit struct {
	mu   sync.Mutex
	path string
	f    *os.File
	size int64
	cap  int64
}

// auditLine 单条审计记录（一行 JSON）。
type auditLine struct {
	TS   string `json:"ts"`   // RFC3339Nano（UTC）
	Kind string `json:"kind"` // "llm" | "tool" | "policy" | "decide" | "secret" | "session" | "config" | "turn" | "confirm" | "bind" | "plugin"
	// 归属字段（多端）：哪个会话、哪一轮、谁（角色）、哪个客户端（稳定 ID 与名字快照）、
	// 什么动作。只记标识与动作，不记输入正文、工具参数或确认目标内容。
	SessionID  string `json:"session_id,omitempty"`
	Turn       string `json:"turn,omitempty"`
	Actor      string `json:"actor,omitempty"`
	Client     string `json:"client,omitempty"`
	ClientName string `json:"client_name,omitempty"`
	Action     string `json:"action,omitempty"`
	Model      string `json:"model,omitempty"` // kind=llm：目标模型
	Name       string `json:"name,omitempty"`  // kind=tool/policy：工具名
	Msgs       int    `json:"msgs,omitempty"`  // kind=llm：请求消息条数
	DurMS      int64  `json:"dur_ms"`
	OK         bool   `json:"ok"`
	Err        string `json:"err,omitempty"`
	In         int    `json:"in,omitempty"`  // usage.input_tokens（流末）
	Out        int    `json:"out,omitempty"` // usage.output_tokens（流末）
	// kind=policy：「以后都允许」写进策略表的那一条（D282）。谁、哪个工具、放宽到
	// 哪一档、范围多宽，以及促使该策略写入的那次调用（操作 + 目标）——确认疲劳最容易发生在
	// 这一刻，事后要能看出「这条是第 N 次弹窗时点的」。
	Origin string `json:"origin,omitempty"`
	Mode   string `json:"mode,omitempty"`
	Dir    string `json:"dir,omitempty"`
	Op     string `json:"op,omitempty"`
	Target string `json:"target,omitempty"`
	// kind=bind / tool：执行环境 ID 与绑定来源（auto/user）。
	// 工具行的 env 记的是本轮/段绑定的环境（不区分内核工具与环境代理工具），
	// 用于追溯「这条调用发生时站在哪台环境上」，不代表它一定经环境代理执行。
	// omitempty 兼容旧记录：全量端本地模式的行不长出这两个字段。
	Env       string `json:"env,omitempty"`
	EnvSource string `json:"source,omitempty"`
	// kind=decide：这一次本来怎么判、依据是哪三个数（D290）。嵌套成对象是为了让
	// 其余 kind 的行不长出五个零值字段——风险 0.00 与「没拿到分数」在审计里必须
	// 可区分，`scored` 就是那道分界。
	Decide *decideAudit `json:"decide,omitempty"`
	// kind=session：会话级设置改了什么（CFGSC）。嵌套成对象，理由同上——其余 kind 的
	// 行不该长出五个零值字段。
	Session *sessionAudit `json:"session,omitempty"`
	// kind=config：部署级配置改了什么（PERM 起记 permissions.max 的变更）。
	Config *configAudit `json:"config,omitempty"`
	// kind=plugin 入站动作：哪个 hook、前后字节数（只记长度不记正文，PLGIN）。
	Hook        string `json:"hook,omitempty"`
	BeforeBytes int    `json:"before_bytes,omitempty"`
	AfterBytes  int    `json:"after_bytes,omitempty"`
	// kind=secret 的插件命名空间写删：哪个插件、值有多少字节（只记长度不记值，PLGSEC）。
	Plugin string `json:"plugin,omitempty"`
	Bytes  int    `json:"bytes,omitempty"`
}

// configAudit kind=config 的载荷：哪个部署键、从什么改到什么、谁改的。
type configAudit struct {
	Key    string `json:"key"`
	Old    string `json:"old"`
	New    string `json:"new"`
	Actor  string `json:"actor,omitempty"`
	Client string `json:"client,omitempty"`
}

// sessionAudit kind=session 的载荷：哪个会话、哪个字段、从什么改到什么、谁改的。
//
// 只有设置项（档位、模型名、阈值），没有消息内容、没有凭证。这份记录要回答的是
// 「这个会话为什么放行得比别人宽」——权限下放之后，这句话必须查得到。
type sessionAudit struct {
	ID    string `json:"id"`
	Field string `json:"field"`
	Old   string `json:"old"`
	New   string `json:"new"`
	Actor string `json:"actor,omitempty"`
	// Client 从哪个端改的（gui / tui / repl）：「谁改的」在单机场景下永远是自己，
	// 有区分度的是这一列。
	Client string `json:"client,omitempty"`
}

// decideAudit kind=decide 的载荷。
type decideAudit struct {
	Verdict string `json:"verdict"` // allow | ask | deny | error
	Model   string `json:"model,omitempty"`
	// Scored 是否真拿到了分数。false 时下面三个数是零值，别读成「风险 0」。
	Scored   bool    `json:"scored"`
	Risk     float64 `json:"risk"`
	Human    float64 `json:"human"`
	Allow    float64 `json:"allow"`
	ThrRisk  float64 `json:"thr_risk"`
	ThrHuman float64 `json:"thr_human"`
}

// NewAudit 打开（不存在则创建）审计文件；capBytes <=0 用默认上限。
func NewAudit(path string, capBytes int64) (*Audit, error) {
	if capBytes <= 0 {
		capBytes = defaultAuditCap
	}
	a := &Audit{path: path, cap: capBytes}
	if err := a.open(); err != nil {
		return nil, err
	}
	return a, nil
}

// open 打开（或重建）底层文件并校准已写字节数。
func (a *Audit) open() error {
	f, err := os.OpenFile(a.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		a.f = nil
		return err
	}
	var size int64
	if st, err := f.Stat(); err == nil {
		size = st.Size()
	}
	a.f, a.size = f, size
	return nil
}

// Close 关闭底层文件（幂等）。nil 接收者安全：审计开不出来时装配层留的就是 nil，
// 调用方不必每处判空。
func (a *Audit) Close() error {
	if a == nil {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.f == nil {
		return nil
	}
	err := a.f.Close()
	a.f = nil
	return err
}

// record 追加一行；失败静默返回错误供测试断言，调用方不处理。
//
// nil 接收者 = 审计没能打开（路径不可写、权限不足）：这里吞掉整条记录。审计是旁路，
// 丢掉的是事后可查性，不该反过来打断对话，更不该让调用方到处判空。
func (a *Audit) record(line auditLine) error {
	if a == nil {
		return errAuditClosed
	}
	data, err := json.Marshal(line)
	if err != nil {
		return err
	}
	data = append(data, '\n')

	a.mu.Lock()
	defer a.mu.Unlock()
	if a.f == nil {
		return errAuditClosed
	}
	if a.size+int64(len(data)) > a.cap {
		_ = a.rotate() // 轮转失败则回开原文件继续追加（不丢写）
		if a.f == nil {
			return errAuditClosed
		}
	}
	n, err := a.f.Write(data)
	a.size += int64(n)
	return err
}

// rotate 轮转一代：<path> → <path>.1（覆盖旧代），新开空文件继续。
func (a *Audit) rotate() error {
	_ = a.f.Close()
	a.f = nil
	backup := a.path + ".1"
	_ = os.Remove(backup) // Windows 的 rename 不覆盖既有目标
	_ = os.Rename(a.path, backup)
	return a.open() // rename 失败时 O_APPEND 回开原文件，等价于未轮转
}

// ---------------------------------------------------------------------------
// LLM 调用审计
// ---------------------------------------------------------------------------

// AuditLLM LLM 生成审计装饰器：每次 Generate 记一行（发起失败立即记；
// 成功流在 EOF/中断/错误时带 usage 记终态）。Models 透传不记。
func AuditLLM(inner port.LLM, a *Audit) port.LLM { return &auditLLM{inner: inner, a: a} }

type auditLLM struct {
	inner port.LLM
	a     *Audit
}

func (l *auditLLM) Generate(ctx context.Context, req port.GenerateRequest) (port.Stream, error) {
	start := time.Now()
	stream, err := l.inner.Generate(ctx, req)
	if err != nil {
		_ = l.a.record(auditLine{
			TS: tsNow(), Kind: "llm", Model: req.Model, Msgs: len(req.Messages),
			DurMS: time.Since(start).Milliseconds(), OK: false, Err: err.Error(),
		})
		return nil, err
	}
	return &auditStream{
		inner: stream,
		done: func(u conversation.Usage, err error) {
			_ = l.a.record(auditLine{
				TS: tsNow(), Kind: "llm", Model: req.Model, Msgs: len(req.Messages),
				DurMS: time.Since(start).Milliseconds(), OK: err == nil, Err: errText(err),
				In: u.InputTokens, Out: u.OutputTokens,
			})
		},
	}, nil
}

func (l *auditLLM) Models(ctx context.Context) ([]port.ModelInfo, error) { return l.inner.Models(ctx) }

// auditStream 包装生成流：捕获流末 usage，EOF/错误/中断时记一行终态（只记一次）。
type auditStream struct {
	inner port.Stream
	done  func(conversation.Usage, error)

	mu    sync.Mutex
	usage conversation.Usage
	once  sync.Once
}

func (s *auditStream) Recv() (port.Delta, error) {
	d, err := s.inner.Recv()
	if d.Usage != nil {
		s.mu.Lock()
		s.usage = *d.Usage
		s.mu.Unlock()
	}
	switch {
	case err == nil:
	case errors.Is(err, io.EOF):
		s.finish(nil) // 正常结束：ok=true、err 留空
	default:
		s.finish(err)
	}
	return d, err
}

func (s *auditStream) Close() error {
	err := s.inner.Close()
	// 未见 EOF 的关闭 = 中断生成：仍记终态（err 视内层返回，nil 时标 closed）。
	if err == nil {
		err = errors.New("closed before eof")
	}
	s.finish(err)
	return err
}

// finish 幂等记账。
func (s *auditStream) finish(err error) {
	s.once.Do(func() {
		s.mu.Lock()
		u := s.usage
		s.mu.Unlock()
		s.done(u, err)
	})
}

// ---------------------------------------------------------------------------
// 工具调用审计
// ---------------------------------------------------------------------------

// ToolCallLine 审计日志中一条工具调用行（D143 日志查看面的解码形态）。
type ToolCallLine struct {
	TS    string `json:"ts"`
	Name  string `json:"name"`
	DurMS int64  `json:"dur_ms"`
	OK    bool   `json:"ok"`
	Err   string `json:"err,omitempty"`
}

// TailToolCalls 读审计文件尾部的工具调用行（D143）：只取最后 last 行内 kind=tool
// 且 Name 以 "mcp:" 开头的行；mcpName 非空时再按前缀 "mcp:<mcpName>:" 过滤。
// 文件不存在 = 空结果（无记录，非错误）；解析失败的行跳过（防御：日志轮转/截断）。
func TailToolCalls(path, mcpName string, last int) ([]ToolCallLine, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("%s: %w", i18n.T("tool.err.read_audit"), err)
	}
	lines := strings.Split(string(data), "\n")
	if last > 0 && len(lines) > last {
		lines = lines[len(lines)-last:]
	}
	prefix := "mcp:"
	if mcpName != "" {
		prefix = "mcp:" + mcpName + ":"
	}
	out := make([]ToolCallLine, 0)
	for _, ln := range lines {
		ln = strings.TrimSpace(ln)
		if ln == "" {
			continue
		}
		var probe struct {
			Kind string `json:"kind"`
			Name string `json:"name"`
		}
		if err := json.Unmarshal([]byte(ln), &probe); err != nil || probe.Kind != "tool" ||
			!strings.HasPrefix(probe.Name, prefix) {
			continue
		}
		var row ToolCallLine
		if err := json.Unmarshal([]byte(ln), &row); err != nil {
			continue
		}
		out = append(out, row)
	}
	return out, nil
}

// AuditTool 工具执行审计装饰器：Execute 每次记一行（工具名/耗时/结果状态）。
func AuditTool(inner port.ToolRunner, a *Audit) port.ToolRunner {
	return &auditTool{inner: inner, a: a}
}

type auditTool struct {
	inner port.ToolRunner
	a     *Audit
}

func (t *auditTool) Specs(ctx context.Context) ([]tool.Spec, error) { return t.inner.Specs(ctx) }

// Catalog 透传可选能力（TSC-4）：装饰器只包 Execute，不能让下层的隐藏工具目录在包装
// 之后消失——否则装配根套上审计，模型就再也看不到被折叠的工具。
func (t *auditTool) Catalog(ctx context.Context, excluded []string) (string, error) {
	if c, ok := t.inner.(port.ToolCatalog); ok {
		return c.Catalog(ctx, excluded)
	}
	return "", nil
}

// CatalogStats 透传可选能力（TSC-5）：/context 的目录规模行同样不能被包装吃掉。
func (t *auditTool) CatalogStats(ctx context.Context) (port.ToolCatalogStats, bool) {
	if c, ok := t.inner.(port.ToolCatalogReporter); ok {
		return c.CatalogStats(ctx)
	}
	return port.ToolCatalogStats{}, false
}

func (t *auditTool) Execute(ctx context.Context, call tool.Call) (tool.Result, error) {
	start := time.Now()
	res, err := t.inner.Execute(ctx, call)
	errMsg := ""
	switch {
	case err != nil:
		errMsg = err.Error()
	case !res.OK:
		errMsg = res.Err
		if errMsg == "" {
			errMsg = "ok=false"
		}
	}
	line := auditLine{
		TS: tsNow(), Kind: "tool", Name: call.Name,
		DurMS: time.Since(start).Milliseconds(), OK: err == nil && res.OK, Err: errMsg,
	}
	if b, ok := port.EnvBindingFrom(ctx); ok && b.ID != "" {
		line.Env = b.ID
	}
	_ = t.a.record(line)
	return res, err
}

// Secret 记一次模型密钥操作（SEC-7）：kind=secret，只有名字与来源，**不含值**。
//
// 与 kind=tool 那一行并存是有意的：tool 行回答「这个工具调用多久、成没成」，secret 行
// 回答「库被谁动过」。后者按名字可查，前者只认工具名。
func (a *Audit) Secret(name, source string, ok bool, errMsg string) {
	_ = a.record(auditLine{
		TS: tsNow(), Kind: "secret", Name: name, Origin: source, OK: ok, Err: errMsg,
	})
}

// PluginSecret 记一次插件密钥写入或删除（PLGSEC）：kind=secret，带插件名、键名、动作
// 与字节数，**不记值**；读取不落审计。
func (a *Audit) PluginSecret(plugin, key, action string, bytes int, ok bool, errMsg string) {
	_ = a.record(auditLine{
		TS: tsNow(), Kind: "secret", Plugin: plugin, Name: key, Origin: "plugin",
		Action: action, Bytes: bytes, OK: ok, Err: errMsg,
	})
}

// SessionSetting 记一次会话级设置改动（CFGSC）：kind=session，一行一个字段。
//
// 按字段拆而不是整份快照：读的人要能直接看到「哪个字段动了」，而不是自己 diff 两份设置。
func (a *Audit) SessionSetting(id, field, oldValue, newValue, actor, client string) {
	_ = a.record(auditLine{
		TS: tsNow(), Kind: "session", Name: field, OK: true,
		Actor: actor, Client: client, Action: oldValue + " -> " + newValue,
		Session: &sessionAudit{ID: id, Field: field, Old: oldValue, New: newValue, Actor: actor, Client: client},
	})
}

// ConfigSetting 记一次部署级配置变更（PERM）：kind=config，记键名、新旧值与归属。
// 上限变更本身要能回答「什么时候、从哪端、从哪档改到哪档」。
func (a *Audit) ConfigSetting(key, oldValue, newValue, actor, client string) {
	if a == nil {
		return
	}
	_ = a.record(auditLine{
		TS: tsNow(), Kind: "config", Name: key, OK: true,
		Actor: actor, Client: client, Action: oldValue + " -> " + newValue,
		Config: &configAudit{Key: key, Old: oldValue, New: newValue, Actor: actor, Client: client},
	})
}

// Plugin 记一次插件启停（含依赖级联）：kind=plugin，action 为 enable/disable/
// auto-enable/auto-disable，actor 为 user 或 system，client 标明来源端。
func (a *Audit) Plugin(name, action, actor, client string, ok bool, errMsg string) {
	if a == nil {
		return
	}
	_ = a.record(auditLine{
		TS: tsNow(), Kind: "plugin", Name: name, OK: ok, Err: errMsg,
		Actor: actor, Client: client, Action: action,
	})
}

// PluginInput 记一次插件输入改写（kind=plugin，hook=input）：只记插件名与会话、
// 前后字节数，不记原文（改写常见用途就是脱敏）。
func (a *Audit) PluginInput(plugin, session string, oldLen, newLen int, ok bool, errMsg string) {
	if a == nil {
		return
	}
	_ = a.record(auditLine{
		TS: tsNow(), Kind: "plugin", Name: plugin, SessionID: session,
		Action: "input", Hook: "input", BeforeBytes: oldLen, AfterBytes: newLen,
		OK: ok, Err: errMsg,
	})
}

// TurnAudit 一轮用户输入/停止的归属记录（kind=turn）。
type TurnAudit struct {
	SessionID  string
	Turn       string
	Actor      string
	Client     string
	ClientName string
	Action     string
	OK         bool
	Err        string
}

// Turn 记一次按会话的用户动作（输入提交、停止）；只记动作与归属，不记消息正文。
func (a *Audit) Turn(rec TurnAudit) {
	if a == nil {
		return
	}
	_ = a.record(auditLine{
		TS: tsNow(), Kind: "turn", OK: rec.OK, Err: rec.Err,
		SessionID: rec.SessionID, Turn: rec.Turn, Actor: rec.Actor,
		Client: rec.Client, ClientName: rec.ClientName, Action: rec.Action,
	})
}

// EnvBind 记一次会话环境绑定变更（kind=bind）：哪个会话、哪个环境（空 = 空绑定）、
// 来源（auto/user）、谁从哪个端触发。
func (a *Audit) EnvBind(sessionID, envID, source, actor, clientID string) {
	if a == nil {
		return
	}
	_ = a.record(auditLine{
		TS: tsNow(), Kind: "bind", Action: "bind", OK: true,
		SessionID: sessionID, Env: envID, EnvSource: source, Actor: actor, Client: clientID,
	})
}

// ConfirmLost 重启后待确认丢失的收尾记录（kind=confirm）：哪条会话、哪个 Head 被收尾。
func (a *Audit) ConfirmLost(sessionID, oldHead, newHead string) {
	if a == nil {
		return
	}
	_ = a.record(auditLine{
		TS: tsNow(), Kind: "confirm", Name: "pending confirm lost after restart",
		Action: "lost_after_restart", OK: true, SessionID: sessionID, Target: oldHead,
		Err: newHead,
	})
}

// Confirm 记一次确认裁决的归属（kind=confirm）：谁在哪个会话上批/拒了哪个工具。
func (a *Audit) Confirm(sessionID, tool string, allow bool, actor, clientID, clientName string) {
	if a == nil {
		return
	}
	_ = a.record(auditLine{
		TS: tsNow(), Kind: "confirm", Name: tool, OK: allow, SessionID: sessionID,
		Actor: actor, Client: clientID, ClientName: clientName, Action: "resolve",
	})
}

// SessionAction 记一次会话管理动作（kind=session：新建、改名、删除）。
func (a *Audit) SessionAction(sessionID, action, actor, clientID, clientName string, ok bool, errMsg string) {
	if a == nil {
		return
	}
	_ = a.record(auditLine{
		TS: tsNow(), Kind: "session", Name: action, Action: action, OK: ok, Err: errMsg,
		SessionID: sessionID, Actor: actor, Client: clientID, ClientName: clientName,
	})
}

// Policy 记一条策略写入（D282「以后都允许」）：规范化的范围 + 触发该策略写入的那次调用。
// applied=false 表示这次没写进配置（目标命中硬名单、或写盘失败），errMsg 说明原因——
// 「用户以为放宽了、其实没有」必须能从审计里读出来。
func (a *Audit) Policy(origin, tool, mode, dir, op, target string, applied bool, errMsg string) {
	_ = a.record(auditLine{
		TS: tsNow(), Kind: "policy", Name: tool, OK: applied, Err: errMsg,
		Origin: origin, Mode: mode, Dir: dir, Op: op, Target: target,
	})
}

// Decide 记一次决策模型判定（D290）：结论、三个分数、当时生效的两个阈值与延迟。
//
// 落一条**判定**而不是一次请求：`shadow` 下用户照样点了确认，这里记的是「如果开着
// 会怎么判」，两边对照着看才知道默认值该往哪挪。`should_allow` 也一并记下——该字段不参与
// 判定，但正是重标定时要重新算相关系数的那一列。
func (a *Audit) Decide(rec DecideRecord) {
	op := ""
	if rec.Request.HasOp {
		op = rec.Request.Op.String()
	}
	_ = a.record(auditLine{
		TS: tsNow(), Kind: "decide", Name: rec.Request.Tool, OK: rec.Scored, Err: rec.Err,
		DurMS:  rec.Decision.Latency.Milliseconds(),
		Origin: string(rec.Request.Origin), Mode: string(rec.Mode),
		Op: op, Target: rec.Request.Target,
		Decide: &decideAudit{
			Verdict: string(rec.Verdict), Model: rec.Decision.Model, Scored: rec.Scored,
			Risk: rec.Decision.Risk, Human: rec.Decision.NeedsHuman,
			Allow:   rec.Decision.ShouldAllow,
			ThrRisk: rec.Policy.AllowRiskBelow, ThrHuman: rec.Policy.AllowHumanBelow,
		},
	})
}

// ---------------------------------------------------------------------------
// 小工具
// ---------------------------------------------------------------------------

// tsNow 审计时间戳（RFC3339Nano，UTC）。
func tsNow() string { return time.Now().UTC().Format(time.RFC3339Nano) }

// errText 错误链转审计文本；nil 为空串。
func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
