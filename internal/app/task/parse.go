package task

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode"

	"gopkg.in/yaml.v3"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/common/schedule"
	"github.com/Tonyjh07/Aquarius/internal/domain/perm"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// parse.go .aqt 解析与严格校验：YAML frontmatter + Markdown 正文。
//
// 规则：`aqt: 1` 版本门；未知核心键与重复键报错；错误一律带 `文件:行:列`；
// `extensions` 是唯一扩展位（内容不解读）。单文件非法不影响其他任务。

// ParseError 带文件位置的解析/校验错误（文件:行:列: 说明）。
type ParseError struct {
	File string
	Line int
	Col  int
	Msg  string
}

func (e *ParseError) Error() string {
	file := e.File
	if file == "" {
		file = "<task>"
	}
	return fmt.Sprintf("%s:%d:%d: %s", file, e.Line, e.Col, e.Msg)
}

type parseCtx struct {
	file string
	off  int // 文件行 = yaml 节点行 + off（首行 --- 占第 1 行时 off = 1）
}

func (p *parseCtx) at(n *yaml.Node) (int, int) {
	if n == nil {
		return 1, 1
	}
	line := n.Line + p.off
	if line < 1 {
		line = 1
	}
	col := n.Column
	if col < 1 {
		col = 1
	}
	return line, col
}

func (p *parseCtx) errAt(n *yaml.Node, key string, kv ...any) error {
	line, col := p.at(n)
	return &ParseError{File: p.file, Line: line, Col: col, Msg: i18n.Tf(key, kv...)}
}

func (p *parseCtx) errTextAt(n *yaml.Node, msg string) error {
	line, col := p.at(n)
	return &ParseError{File: p.file, Line: line, Col: col, Msg: msg}
}

// mapView 一个严格映射的节点视图（保持字段一次性取出）。
type mapView struct {
	p       *parseCtx
	n       *yaml.Node
	entries map[string]*yaml.Node
	keys    map[string]*yaml.Node
}

func (v *mapView) get(k string) (*yaml.Node, bool) {
	n, ok := v.entries[k]
	return n, ok
}

// mapping 校验节点是映射、无重复键、键在 allowed 内；返回视图。
func (p *parseCtx) mapping(n *yaml.Node, field string, allowed map[string]bool) (*mapView, error) {
	if n == nil || n.Kind != yaml.MappingNode || n.Tag == "!!null" {
		return nil, p.errAt(n, "task.err.bad_type", "field", displayField(field), "type", "mapping")
	}
	v := &mapView{p: p, n: n, entries: map[string]*yaml.Node{}, keys: map[string]*yaml.Node{}}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k := n.Content[i]
		val := n.Content[i+1]
		if k.Kind != yaml.ScalarNode || k.Tag == "!!null" {
			return nil, p.errAt(k, "task.err.bad_key", "field", displayField(field))
		}
		name := k.Value
		full := name
		if field != "" {
			full = field + "." + name
		}
		if _, dup := v.entries[name]; dup {
			return nil, p.errAt(k, "task.err.duplicate_key", "field", full)
		}
		if allowed != nil && !allowed[name] {
			return nil, p.errAt(k, "task.err.unknown_key", "field", full)
		}
		v.entries[name] = val
		v.keys[name] = k
	}
	return v, nil
}

func displayField(field string) string {
	if field == "" {
		return "frontmatter"
	}
	return field
}

// seq 校验节点是列表。
func (p *parseCtx) seq(n *yaml.Node, field string) ([]*yaml.Node, error) {
	if n == nil || n.Kind != yaml.SequenceNode {
		return nil, p.errAt(n, "task.err.bad_type", "field", field, "type", "list")
	}
	return n.Content, nil
}

func (p *parseCtx) str(n *yaml.Node, field string) (string, error) {
	if n == nil {
		return "", p.errAt(nil, "task.err.bad_type", "field", field, "type", "string")
	}
	if n.Kind != yaml.ScalarNode {
		return "", p.errAt(n, "task.err.bad_type", "field", field, "type", "string")
	}
	if n.Tag == "!!null" {
		return "", p.errAt(n, "task.err.bad_type", "field", field, "type", "string")
	}
	return n.Value, nil
}

func (p *parseCtx) boolean(n *yaml.Node, field string) (bool, error) {
	if n == nil || n.Kind != yaml.ScalarNode || n.Tag != "!!bool" {
		return false, p.errAt(n, "task.err.bad_type", "field", field, "type", "bool")
	}
	var b bool
	if err := n.Decode(&b); err != nil {
		return false, p.errAt(n, "task.err.bad_type", "field", field, "type", "bool")
	}
	return b, nil
}

func (p *parseCtx) integer(n *yaml.Node, field string) (int, error) {
	if n == nil || n.Kind != yaml.ScalarNode || n.Tag != "!!int" {
		return 0, p.errAt(n, "task.err.bad_type", "field", field, "type", "int")
	}
	var i int
	if err := n.Decode(&i); err != nil {
		return 0, p.errAt(n, "task.err.bad_type", "field", field, "type", "int")
	}
	return i, nil
}

func (p *parseCtx) number(n *yaml.Node, field string) (float64, error) {
	if n == nil || n.Kind != yaml.ScalarNode || (n.Tag != "!!float" && n.Tag != "!!int") {
		return 0, p.errAt(n, "task.err.bad_type", "field", field, "type", "number")
	}
	var f float64
	if err := n.Decode(&f); err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, p.errAt(n, "task.err.bad_type", "field", field, "type", "number")
	}
	return f, nil
}

// splitFrontmatter 切出 YAML 与正文；要求首行 --- 与闭合 ---。
func splitFrontmatter(raw []byte) (fm string, off int, body string, bodyLine int, err error) {
	s := strings.ReplaceAll(string(raw), "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	// 去掉 UTF-8 BOM（用户手改文件常见）。
	s = strings.TrimPrefix(s, "\ufeff")
	lines := strings.Split(s, "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return "", 0, "", 0, &ParseError{Line: 1, Col: 1, Msg: i18n.T("task.err.no_frontmatter")}
	}
	closeIdx := -1
	for i := 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "---" {
			closeIdx = i
			break
		}
	}
	if closeIdx < 0 {
		return "", 0, "", 0, &ParseError{Line: 1, Col: 1, Msg: i18n.T("task.err.unclosed_frontmatter")}
	}
	fm = strings.Join(lines[1:closeIdx], "\n")
	off = 1 // 第 1 行 --- 占位：yaml 第 1 行 → 文件第 2 行
	body = strings.Join(lines[closeIdx+1:], "\n")
	bodyLine = closeIdx + 2
	return fm, off, body, bodyLine, nil
}

// 顶层字段词表。
var (
	topKeys = map[string]bool{
		"aqt": true, "name": true, "description": true, "enabled": true, "tz": true,
		"window": true, "triggers": true, "action": true, "script": true, "gate": true,
		"session": true, "perm": true, "model": true, "overlap": true, "missed": true,
		"limits": true, "notify": true, "extensions": true,
	}
	triggerKeys = map[string]bool{
		"schedule": true, "cron": true, "signal": true, "jitter": true, "source_prefix": true,
	}
	sessionKeys = map[string]bool{"mode": true, "title": true}
	limitKeys   = map[string]bool{
		"timeout": true, "max_per_hour": true, "max_per_day": true,
		"budget_per_run_usd": true, "budget_per_day_usd": true,
		"max_failures": true, "until": true,
	}
	notifyKeys = map[string]bool{"when": true, "quiet_hours": true}
)

// Parse 解析一个 .aqt 文件内容（id 由文件名去后缀得到）。错误带文件:行:列。
func Parse(file string, raw []byte) (*Task, error) {
	fm, off, body, bodyLine, err := splitFrontmatter(raw)
	if err != nil {
		if pe, ok := err.(*ParseError); ok {
			pe.File = file
		}
		return nil, err
	}
	var root yaml.Node
	if err := yaml.Unmarshal([]byte(fm), &root); err != nil {
		line := 1
		msg := err.Error()
		// yaml.v3 的报错常为 "yaml: line N: ..."；提取行号失败按第 1 行。
		if i := strings.Index(msg, "line "); i >= 0 {
			rest := msg[i+5:]
			if j := strings.IndexAny(rest, ": \n"); j > 0 {
				if n, e := strconv.Atoi(rest[:j]); e == nil && n > 0 {
					line = n + off
				}
			}
		}
		return nil, &ParseError{File: file, Line: line, Col: 1, Msg: i18n.Tf("task.err.yaml", "err", msg)}
	}
	if root.Kind == 0 || len(root.Content) == 0 {
		return nil, &ParseError{File: file, Line: 2, Col: 1, Msg: i18n.T("task.err.empty_frontmatter")}
	}
	p := &parseCtx{file: file, off: off}
	t, err := p.parseTask(root.Content[0], body, bodyLine)
	if err != nil {
		return nil, err
	}
	return t, nil
}

func (p *parseCtx) parseTask(n *yaml.Node, body string, bodyLine int) (*Task, error) {
	m, err := p.mapping(n, "", topKeys)
	if err != nil {
		return nil, err
	}
	t := &Task{
		Path:         p.file,
		Enabled:      true,
		Action:       ActionPrompt,
		SessionMode:  SessionFresh,
		SessionTitle: "${task}",
		Perm:         perm.ReadOnly,
		Overlap:      OverlapSkip,
		Missed:       MissedSkip,
		Timeout:      DefaultTimeout,
		MaxFailures:  DefaultMaxFailures,
		NotifyWhen:   DefaultNotifyWhen,
		Body:         body,
		BodyLine:     bodyLine,
	}
	// aqt 版本门：必填整数 1。
	vn, ok := m.get("aqt")
	if !ok {
		return nil, p.errAt(m.n, "task.err.aqt_required")
	}
	ver, err := p.integer(vn, "aqt")
	if err != nil {
		return nil, err
	}
	if ver != 1 {
		return nil, p.errAt(vn, "task.err.aqt_version", "value", ver)
	}
	steps := []func(*mapView, *Task) error{
		p.parseTaskIdentity, p.parseTaskScheduleShape, p.parseTaskSession,
		p.parseTaskPolicy, p.parseTaskExtensions, p.parseTaskTriggers,
	}
	for _, step := range steps {
		if err := step(m, t); err != nil {
			return nil, err
		}
	}
	return p.finishTaskBody(m, t, body, bodyLine)
}

// parseTaskIdentity 展示字段（name / description / enabled）。
func (p *parseCtx) parseTaskIdentity(m *mapView, t *Task) error {
	if v, ok := m.get("name"); ok {
		s, e := p.str(v, "name")
		if e != nil {
			return e
		}
		t.Name = strings.TrimSpace(s)
	}
	if v, ok := m.get("description"); ok {
		s, e := p.str(v, "description")
		if e != nil {
			return e
		}
		t.Description = strings.TrimSpace(s)
	}
	if v, ok := m.get("enabled"); ok {
		b, e := p.boolean(v, "enabled")
		if e != nil {
			return e
		}
		t.Enabled = b
	}
	return nil
}

// parseTaskScheduleShape 时区、窗口与动作形态（action / script / gate）。
func (p *parseCtx) parseTaskScheduleShape(m *mapView, t *Task) error {
	if v, ok := m.get("tz"); ok {
		s, e := p.str(v, "tz")
		if e != nil {
			return e
		}
		tz := strings.TrimSpace(s)
		if tz == "" || strings.EqualFold(tz, "local") {
			t.Loc = time.Local
		} else {
			loc, lerr := time.LoadLocation(tz)
			if lerr != nil {
				return p.errAt(v, "task.err.tz", "value", tz)
			}
			t.Loc = loc
			t.TZ = tz
		}
	} else {
		t.Loc = time.Local
	}
	if v, ok := m.get("window"); ok {
		s, e := p.str(v, "window")
		if e != nil {
			return e
		}
		w, werr := ParseWindow(s)
		if werr != nil {
			return p.errAt(v, "task.err.window", "value", s)
		}
		t.Window = w
	}
	if v, ok := m.get("action"); ok {
		s, e := p.str(v, "action")
		if e != nil {
			return e
		}
		t.Action = strings.ToLower(strings.TrimSpace(s))
		if t.Action != ActionPrompt && t.Action != ActionScript && t.Action != ActionNotify {
			return p.errAt(v, "task.err.action", "value", s)
		}
	}
	if v, ok := m.get("script"); ok {
		s, e := p.str(v, "script")
		if e != nil {
			return e
		}
		t.Script = strings.TrimSpace(s)
	}
	if t.Action == ActionScript {
		if t.Script == "" {
			return p.errAt(m.n, "task.err.script_required")
		}
	} else if t.Script != "" {
		return p.errAt(m.keys["script"], "task.err.script_not_allowed")
	}
	if v, ok := m.get("gate"); ok {
		s, e := p.str(v, "gate")
		if e != nil {
			return e
		}
		t.Gate = strings.TrimSpace(s)
		if t.Gate == "" {
			return p.errAt(v, "task.err.gate_empty")
		}
	}
	return nil
}

// parseTaskSession 会话模式与标题。
func (p *parseCtx) parseTaskSession(m *mapView, t *Task) error {
	if v, ok := m.get("session"); ok {
		sm, e := p.mapping(v, "session", sessionKeys)
		if e != nil {
			return e
		}
		if x, ok := sm.get("mode"); ok {
			s, e := p.str(x, "session.mode")
			if e != nil {
				return e
			}
			mode := strings.ToLower(strings.TrimSpace(s))
			if mode != SessionFresh && mode != SessionReuse {
				return p.errAt(x, "task.err.session_mode", "value", s)
			}
			t.SessionMode = mode
		}
		if x, ok := sm.get("title"); ok {
			s, e := p.str(x, "session.title")
			if e != nil {
				return e
			}
			if strings.TrimSpace(s) != "" {
				t.SessionTitle = s
			}
		}
	}
	return nil
}

// parseTaskPolicy 权限、模型、叠跑、错过、限额与通知口径。
func (p *parseCtx) parseTaskPolicy(m *mapView, t *Task) error {
	if v, ok := m.get("perm"); ok {
		s, e := p.str(v, "perm")
		if e != nil {
			return e
		}
		lv, perr := perm.Parse(s)
		if perr != nil {
			return p.errAt(v, "task.err.perm", "value", s)
		}
		if lv == perm.AlwaysAsk {
			return p.errAt(v, "task.err.perm_always_ask")
		}
		t.Perm = lv
	}
	if v, ok := m.get("model"); ok {
		s, e := p.str(v, "model")
		if e != nil {
			return e
		}
		t.Model = strings.TrimSpace(s)
	}
	if v, ok := m.get("overlap"); ok {
		s, e := p.str(v, "overlap")
		if e != nil {
			return e
		}
		val := strings.ToLower(strings.TrimSpace(s))
		if val != OverlapSkip && val != OverlapQueue {
			return p.errAt(v, "task.err.overlap", "value", s)
		}
		t.Overlap = val
	}
	if v, ok := m.get("missed"); ok {
		s, e := p.str(v, "missed")
		if e != nil {
			return e
		}
		val := strings.ToLower(strings.TrimSpace(s))
		if val != MissedSkip && val != MissedOnce {
			return p.errAt(v, "task.err.missed", "value", s)
		}
		t.Missed = val
	}
	if v, ok := m.get("limits"); ok {
		if err := p.parseLimits(v, t); err != nil {
			return err
		}
	}
	if v, ok := m.get("notify"); ok {
		if err := p.parseNotify(v, t); err != nil {
			return err
		}
	}
	return nil
}

// parseTaskExtensions 插件私有段只校验形状（内容按命名空间由插件自取）。
func (p *parseCtx) parseTaskExtensions(m *mapView, t *Task) error {
	if v, ok := m.get("extensions"); ok {
		if v.Kind != yaml.MappingNode {
			return p.errAt(v, "task.err.bad_type", "field", "extensions", "type", "mapping")
		}
		t.Extensions = true
	}
	return nil
}

// parseTaskTriggers 必填 1–16 项，每项三选一。
func (p *parseCtx) parseTaskTriggers(m *mapView, t *Task) error {
	vt, ok := m.get("triggers")
	if !ok {
		return p.errAt(m.n, "task.err.triggers_required")
	}
	items, err := p.seq(vt, "triggers")
	if err != nil {
		return err
	}
	if len(items) == 0 || len(items) > MaxTriggers {
		return p.errAt(vt, "task.err.trigger_count", "min", 1, "max", MaxTriggers)
	}
	for i, it := range items {
		tr, e := p.parseTrigger(it, i, t)
		if e != nil {
			return e
		}
		t.Triggers = append(t.Triggers, tr)
	}
	return nil
}

// finishTaskBody 正文规则（prompt/notify 必填，script 必须为空）与插值模板校验。
func (p *parseCtx) finishTaskBody(m *mapView, t *Task, body string, bodyLine int) (*Task, error) {
	trimmedBody := strings.TrimSpace(body)
	if t.Action == ActionScript {
		if trimmedBody != "" {
			return nil, &ParseError{File: p.file, Line: bodyLine, Col: 1, Msg: i18n.T("task.err.body_not_allowed")}
		}
	} else if trimmedBody == "" {
		return nil, &ParseError{File: p.file, Line: bodyLine, Col: 1, Msg: i18n.T("task.err.body_required")}
	}
	// 插值模板校验（正文与标题）：未知变量加载报错，定位到具体行。
	bodyOff := bodyLine - 1 // 正文 split 后的第 1 行对应文件 bodyLine
	for i, line := range strings.Split(body, "\n") {
		if err := ValidateTemplate(line); err != nil {
			return nil, &ParseError{File: p.file, Line: bodyOff + i + 1, Col: 1, Msg: err.Error()}
		}
	}
	if err := ValidateTemplate(t.SessionTitle); err != nil {
		return nil, p.errTextAt(m.keys["session"], err.Error())
	}
	return t, nil
}

func (p *parseCtx) parseLimits(v *yaml.Node, t *Task) error {
	lm, err := p.mapping(v, "limits", limitKeys)
	if err != nil {
		return err
	}
	if x, ok := lm.get("timeout"); ok {
		s, e := p.str(x, "limits.timeout")
		if e != nil {
			return e
		}
		d, derr := ParseDuration(s, true)
		if derr != nil {
			return p.errAt(x, "task.err.timeout", "value", s)
		}
		t.Timeout = d
	}
	if x, ok := lm.get("max_per_hour"); ok {
		n, e := p.integer(x, "limits.max_per_hour")
		if e != nil {
			return e
		}
		if n < 0 {
			return p.errAt(x, "task.err.limit_negative", "field", "limits.max_per_hour")
		}
		t.MaxPerHour = n
	}
	if x, ok := lm.get("max_per_day"); ok {
		n, e := p.integer(x, "limits.max_per_day")
		if e != nil {
			return e
		}
		if n < 0 {
			return p.errAt(x, "task.err.limit_negative", "field", "limits.max_per_day")
		}
		t.MaxPerDay = n
	}
	if x, ok := lm.get("budget_per_run_usd"); ok {
		f, e := p.number(x, "limits.budget_per_run_usd")
		if e != nil {
			return e
		}
		if f < 0 {
			return p.errAt(x, "task.err.limit_negative", "field", "limits.budget_per_run_usd")
		}
		t.BudgetPerRunUSD = f
	}
	if x, ok := lm.get("budget_per_day_usd"); ok {
		f, e := p.number(x, "limits.budget_per_day_usd")
		if e != nil {
			return e
		}
		if f < 0 {
			return p.errAt(x, "task.err.limit_negative", "field", "limits.budget_per_day_usd")
		}
		t.BudgetPerDayUSD = f
	}
	if x, ok := lm.get("max_failures"); ok {
		n, e := p.integer(x, "limits.max_failures")
		if e != nil {
			return e
		}
		if n < 0 {
			return p.errAt(x, "task.err.limit_negative", "field", "limits.max_failures")
		}
		t.MaxFailures = n
	}
	if x, ok := lm.get("until"); ok {
		s, e := p.str(x, "limits.until")
		if e != nil {
			return e
		}
		until, uerr := parseUntil(strings.TrimSpace(s), t.Loc)
		if uerr != nil {
			return p.errAt(x, "task.err.until", "value", s)
		}
		t.Until = until
	}
	return nil
}

func (p *parseCtx) parseNotify(v *yaml.Node, t *Task) error {
	nm, err := p.mapping(v, "notify", notifyKeys)
	if err != nil {
		return err
	}
	if x, ok := nm.get("when"); ok {
		s, e := p.str(x, "notify.when")
		if e != nil {
			return e
		}
		val := strings.ToLower(strings.TrimSpace(s))
		switch val {
		case NotifyFindings, NotifyAlways, NotifyFailure, NotifyNever:
			t.NotifyWhen = val
		default:
			return p.errAt(x, "task.err.notify_when", "value", s)
		}
	}
	if x, ok := nm.get("quiet_hours"); ok {
		s, e := p.str(x, "notify.quiet_hours")
		if e != nil {
			return e
		}
		w, werr := ParseWindow(s)
		if werr != nil {
			return p.errAt(x, "task.err.quiet_hours", "value", s)
		}
		t.QuietHours = w
	}
	return nil
}

func (p *parseCtx) parseTrigger(n *yaml.Node, idx int, t *Task) (Trigger, error) {
	field := fmt.Sprintf("triggers[%d]", idx)
	m, err := p.mapping(n, field, triggerKeys)
	if err != nil {
		return Trigger{}, err
	}
	sched, hasSched := m.get("schedule")
	cron, hasCron := m.get("cron")
	sig, hasSig := m.get("signal")
	count := 0
	for _, has := range []bool{hasSched, hasCron, hasSig} {
		if has {
			count++
		}
	}
	if count != 1 {
		return Trigger{}, p.errAt(m.n, "task.err.trigger_spec")
	}
	var jitterRaw string
	if x, ok := m.get("jitter"); ok {
		s, e := p.str(x, "jitter")
		if e != nil {
			return Trigger{}, e
		}
		jitterRaw = strings.TrimSpace(s)
	}
	var prefix string
	if x, ok := m.get("source_prefix"); ok {
		s, e := p.str(x, "source_prefix")
		if e != nil {
			return Trigger{}, e
		}
		prefix = s
	}
	if hasSig {
		sv, e := p.str(sig, field+".signal")
		if e != nil {
			return Trigger{}, e
		}
		topic := strings.TrimSpace(sv)
		if !port.SubscribableSignalTopic(topic) {
			return Trigger{}, p.errAt(sig, "task.err.signal_topic", "value", topic)
		}
		if jitterRaw != "" {
			return Trigger{}, p.errAt(m.keys["jitter"], "task.err.trigger_jitter_not_allowed")
		}
		if prefix != "" {
			prefix = strings.TrimSpace(prefix)
		}
		return Trigger{Kind: TriggerSignal, Raw: "signal " + topic, Topic: topic, SourcePrefix: prefix}, nil
	}
	if prefix != "" {
		return Trigger{}, p.errAt(m.keys["source_prefix"], "task.err.source_prefix_not_allowed")
	}
	if hasCron {
		cv, e := p.str(cron, field+".cron")
		if e != nil {
			return Trigger{}, e
		}
		expr := strings.TrimSpace(cv)
		cfg := schedule.Config{Preset: "cron", Cron: expr, TZ: t.TZ, Jitter: jitterRaw}
		rule, perr := schedule.Parse(cfg)
		if perr != nil {
			return Trigger{}, p.errTextAt(cron, i18n.Tf("task.err.cron_invalid", "value", expr, "err", perr.Error()))
		}
		return Trigger{Kind: TriggerCron, Raw: "cron " + expr, Rule: rule, Jitter: rule.Jitter()}, nil
	}
	sv, e := p.str(sched, field+".schedule")
	if e != nil {
		return Trigger{}, e
	}
	raw := strings.TrimSpace(sv)
	tr, perr := parseScheduleValue(raw, t, jitterRaw)
	if perr != nil {
		return Trigger{}, p.errTextAt(sched, perr.Error())
	}
	return tr, nil
}

// parseScheduleValue 解析 `schedule:` 字符串写法（every / hourly / daily / weekly / monthly / once）。
func parseScheduleValue(raw string, t *Task, jitterRaw string) (Trigger, error) {
	toks := strings.Fields(raw)
	if len(toks) == 0 {
		return Trigger{}, errors.New(i18n.T("task.err.schedule_empty"))
	}
	kind := strings.ToLower(toks[0])
	switch kind {
	case "once":
		if len(toks) != 3 {
			return Trigger{}, errors.New(i18n.Tf("task.err.once_invalid", "value", raw))
		}
		at, err := time.ParseInLocation("2006-01-02 15:04", toks[1]+" "+toks[2], t.Loc)
		if err != nil {
			return Trigger{}, errors.New(i18n.Tf("task.err.once_invalid", "value", raw))
		}
		var jit time.Duration
		if jitterRaw != "" {
			d, derr := ParseDuration(jitterRaw, false)
			if derr != nil || d < 0 || d > time.Hour {
				return Trigger{}, errors.New(i18n.Tf("task.err.jitter", "value", jitterRaw))
			}
			jit = d
		}
		return Trigger{Kind: TriggerOnce, Raw: raw, Once: at, Jitter: jit}, nil
	}
	cfg := schedule.Config{TZ: t.TZ, Jitter: jitterRaw}
	switch kind {
	case "every":
		if len(toks) != 2 {
			return Trigger{}, errors.New(i18n.Tf("task.err.schedule_invalid", "value", raw))
		}
		cfg.Preset, cfg.Every = "every", toks[1]
	case "hourly":
		if len(toks) > 2 {
			return Trigger{}, errors.New(i18n.Tf("task.err.schedule_invalid", "value", raw))
		}
		cfg.Preset = "hourly"
		if len(toks) == 2 {
			cfg.At = toks[1]
		}
	case "daily":
		if len(toks) != 2 {
			return Trigger{}, errors.New(i18n.Tf("task.err.schedule_invalid", "value", raw))
		}
		cfg.Preset, cfg.At = "daily", toks[1]
	case "weekly":
		if len(toks) != 3 {
			return Trigger{}, errors.New(i18n.Tf("task.err.schedule_invalid", "value", raw))
		}
		cfg.Preset, cfg.Day, cfg.At = "weekly", toks[1], toks[2]
	case "monthly":
		if len(toks) != 3 {
			return Trigger{}, errors.New(i18n.Tf("task.err.schedule_invalid", "value", raw))
		}
		cfg.Preset, cfg.Day, cfg.At = "monthly", toks[1], toks[2]
	default:
		return Trigger{}, errors.New(i18n.Tf("task.err.schedule_invalid", "value", raw))
	}
	rule, err := schedule.Parse(cfg)
	if err != nil {
		return Trigger{}, errors.New(i18n.Tf("task.err.schedule_invalid", "value", raw, "err", err.Error()))
	}
	return Trigger{Kind: TriggerSchedule, Raw: raw, Rule: rule, Jitter: rule.Jitter()}, nil
}

// ParseWindow 解析 `"HH:MM-HH:MM"`，支持跨午夜（Start > End）。
func ParseWindow(raw string) (*Window, error) {
	s := strings.TrimSpace(raw)
	parts := strings.Split(s, "-")
	if len(parts) != 2 {
		return nil, errors.New(i18n.Tf("task.err.window_format", "value", raw))
	}
	start, err1 := parseClockMinutes(parts[0])
	end, err2 := parseClockMinutes(parts[1])
	if err1 != nil || err2 != nil {
		return nil, errors.New(i18n.Tf("task.err.window_format", "value", raw))
	}
	if start == end {
		return nil, errors.New(i18n.Tf("task.err.window_empty", "value", raw))
	}
	return &Window{Start: start, End: end, Raw: s}, nil
}

func parseClockMinutes(s string) (int, error) {
	parts := strings.Split(strings.TrimSpace(s), ":")
	if len(parts) != 2 {
		return 0, errors.New("bad clock")
	}
	h, err1 := strconv.Atoi(parts[0])
	m, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, errors.New("bad clock")
	}
	return h*60 + m, nil
}

// ParseDuration 解析 `<n>s|m|h|d`（也接受 Go 复合写法）；allowZero 时 "0" 合法。
func ParseDuration(raw string, allowZero bool) (time.Duration, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, errors.New("empty duration")
	}
	if s == "0" {
		if allowZero {
			return 0, nil
		}
		return 0, errors.New("zero duration")
	}
	if strings.HasSuffix(s, "d") {
		n, err := strconv.Atoi(strings.TrimSuffix(s, "d"))
		if err != nil || n < 0 || (n == 0 && !allowZero) {
			return 0, errors.New("bad duration")
		}
		return time.Duration(n) * 24 * time.Hour, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d < 0 || (d == 0 && !allowZero) {
		return 0, errors.New("bad duration")
	}
	return d, nil
}

func parseUntil(raw string, loc *time.Location) (time.Time, error) {
	if loc == nil {
		loc = time.Local
	}
	if t, err := time.ParseInLocation("2006-01-02 15:04", raw, loc); err == nil {
		return t, nil
	}
	if t, err := time.ParseInLocation("2006-01-02", raw, loc); err == nil {
		// 只写日期 = 当天结束前有效（23:59:59）。
		return t.Add(24*time.Hour - time.Second), nil
	}
	return time.Time{}, errors.New("bad until")
}

// ValidTaskID 校验文件名去后缀得到的任务 id：非空、不以点开头、无空白/控制/路径分隔符、≤128 字节。
func ValidTaskID(id string) bool {
	if id == "" || len(id) > 128 {
		return false
	}
	first := true
	for _, r := range id {
		if r == '/' || r == '\\' || r == '.' && first {
			return false
		}
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return false
		}
		first = false
	}
	return true
}
