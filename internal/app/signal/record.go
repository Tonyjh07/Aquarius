package signal

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// record.go 流水与 dead letter 的落盘与查询（append-only JSONL，按日轮转）。
//
// 流水是进程级信号流水：只服务 `/signal`、dead letter 定位与对账，不进任何会话上下文。
// 落盘失败只记日志（不阻断发布）；dead letter 与会话流水共用同一根目录。

const (
	// recordSummaryRunes 流水里保存的载荷摘要上限：只作定位，不是完整内容。
	recordSummaryRunes = 120
	// deadLetterFile dead letter 文件名（同一目录、append-only）。
	deadLetterFile = "deadletter.jsonl"
	// historyDaysDefault / historyDaysMax：不传 Since 时的回溯窗口与上限。
	historyDaysDefault = 7
	historyDaysMax     = 30
	// historyLimitDefault / historyLimitMax：查询条数缺省与上限。
	historyLimitDefault = 200
	historyLimitMax     = 1000
)

// dayFileRe 按日流水文件名：YYYY-MM-DD.jsonl。
var dayFileRe = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}\.jsonl$`)

// dayFileName 某天的流水文件名。
func dayFileName(day string) string { return day + ".jsonl" }

// pruneRecords 清掉超过保留天数的按日流水文件（启动时调用一次；失败只记日志）。
func (h *Hub) pruneRecords() {
	entries, err := os.ReadDir(h.opts.Dir)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			h.logf(port.LogWarn, "log.signal.record_failed", "log.act.continue", "path", h.opts.Dir, "err", err)
		}
		return
	}
	cutoff := h.now().AddDate(0, 0, -h.retainDays()).Format("2006-01-02")
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !dayFileRe.MatchString(name) {
			continue
		}
		day := strings.TrimSuffix(name, ".jsonl")
		if day < cutoff {
			if err := os.Remove(filepath.Join(h.opts.Dir, name)); err != nil {
				h.logf(port.LogWarn, "log.signal.record_failed", "log.act.continue",
					"path", filepath.Join(h.opts.Dir, name), "err", err)
			}
		}
	}
}

// appendRecord 追加一条流水到当天的文件；超过当日上限后当日不再写（记一次日志）。
func (h *Hub) appendRecord(rec port.SignalRecord) {
	if h.opts.Dir == "" {
		return // 未配置落盘目录：只保留内存/接口行为，不碰文件系统
	}
	line, err := json.Marshal(rec)
	if err != nil {
		return
	}
	day := h.now().Format("2006-01-02")
	path := filepath.Join(h.opts.Dir, dayFileName(day))
	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	if h.recordDay != day {
		h.recordDay = day
		h.recordLines = h.countLines(path)
		h.limitLogged = false
	}
	if h.recordLines >= h.maxPerDay() {
		if !h.limitLogged {
			h.limitLogged = true
			h.logf(port.LogWarn, "log.signal.limit", "log.act.drop_rest", "day", day)
		}
		return
	}
	if err := os.MkdirAll(h.opts.Dir, 0o755); err != nil {
		h.logRecordError(path, err)
		return
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		h.logRecordError(path, err)
		return
	}
	_, werr := f.Write(append(line, '\n'))
	cerr := f.Close()
	if werr == nil {
		werr = cerr
	}
	if werr != nil {
		h.logRecordError(path, werr)
		return
	}
	h.recordLines++
	h.recordErrLogged = false
}

// countLines 数一份文件的现有行数（重启后接着当日上限算）。
func (h *Hub) countLines(path string) int {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	n := 0
	for _, b := range data {
		if b == '\n' {
			n++
		}
	}
	return n
}

// logRecordError 写盘失败记日志（同一天只记一次，避免每行刷屏）。
func (h *Hub) logRecordError(path string, err error) {
	if h.recordErrLogged {
		return
	}
	h.recordErrLogged = true
	h.logf(port.LogWarn, "log.signal.record_failed", "log.act.continue", "path", path, "err", err)
}

// appendDeadLetter 追加一条 dead letter 记录（投递失败：不缓存、不重放，只留证据）。
func (h *Hub) appendDeadLetter(dl port.SignalDeadLetter) {
	if h.opts.Dir == "" {
		return
	}
	line, err := json.Marshal(dl)
	if err != nil {
		return
	}
	path := filepath.Join(h.opts.Dir, deadLetterFile)
	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	if err := os.MkdirAll(h.opts.Dir, 0o755); err != nil {
		h.logf(port.LogWarn, "log.signal.record_failed", "log.act.continue", "path", path, "err", err)
		return
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		h.logf(port.LogWarn, "log.signal.record_failed", "log.act.continue", "path", path, "err", err)
		return
	}
	_, werr := f.Write(append(line, '\n'))
	cerr := f.Close()
	if werr == nil {
		werr = cerr
	}
	if werr != nil {
		h.logf(port.LogWarn, "log.signal.record_failed", "log.act.continue", "path", path, "err", werr)
	}
}

// History 实现 port.SignalHistory：按时间倒序读全局流水（只读；缺目录 = 空）。
func (h *Hub) History(ctx context.Context, q port.SignalQuery) ([]port.SignalRecord, error) {
	if h == nil || h.opts.Dir == "" {
		return nil, nil
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	limit := q.Limit
	if limit <= 0 {
		limit = historyLimitDefault
	}
	if limit > historyLimitMax {
		limit = historyLimitMax
	}
	days := q.Days
	if days <= 0 {
		days = historyDaysDefault
	}
	if days > historyDaysMax {
		days = historyDaysMax
	}
	// 起始日期：给了 Since 就按它所在日，否则按最近 days 天（含今天）。
	cutoffDay := h.now().AddDate(0, 0, -days+1).Format("2006-01-02")
	if !q.Since.IsZero() {
		cutoffDay = q.Since.Format("2006-01-02")
	}
	names, err := h.dayFiles()
	if err != nil {
		return nil, err
	}
	needle := strings.ToLower(strings.TrimSpace(q.Text))
	topic := strings.TrimSpace(q.Topic)
	out := make([]port.SignalRecord, 0, 16)
	for _, name := range names { // 新日期在前
		if ctx != nil {
			if err := ctx.Err(); err != nil {
				return out, err
			}
		}
		day := strings.TrimSuffix(name, ".jsonl")
		if day < cutoffDay {
			continue
		}
		data, err := os.ReadFile(filepath.Join(h.opts.Dir, name))
		if err != nil {
			continue
		}
		lines := strings.Split(string(data), "\n")
		for i := len(lines) - 1; i >= 0; i-- { // 同一日内也新记录在前
			line := strings.TrimSpace(lines[i])
			if line == "" {
				continue
			}
			var rec port.SignalRecord
			if json.Unmarshal([]byte(line), &rec) != nil {
				continue
			}
			if !q.Since.IsZero() && rec.At.Before(q.Since) {
				continue
			}
			if topic != "" && rec.Topic != topic {
				continue
			}
			if needle != "" && !recordMatches(rec, needle) {
				continue
			}
			out = append(out, rec)
			if len(out) >= limit {
				return out, nil
			}
		}
	}
	return out, nil
}

// recordMatches 摘要/来源/topic 的大小写不敏感子串匹配。
func recordMatches(rec port.SignalRecord, needle string) bool {
	for _, field := range []string{rec.Text, rec.Source, rec.Topic} {
		if strings.Contains(strings.ToLower(field), needle) {
			return true
		}
	}
	return false
}

// dayFiles 列出目录下的按日流水文件名（新日期在前；缺目录 = 空）。
func (h *Hub) dayFiles() ([]string, error) {
	entries, err := os.ReadDir(h.opts.Dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && dayFileRe.MatchString(e.Name()) {
			names = append(names, e.Name())
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(names)))
	return names, nil
}

// DeadLetters 实现 port.SignalHistory：最近 limit 条投递失败记录（时间倒序）。
func (h *Hub) DeadLetters(ctx context.Context, limit int) ([]port.SignalDeadLetter, error) {
	if h == nil || h.opts.Dir == "" {
		return nil, nil
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	if limit <= 0 {
		limit = historyLimitDefault
	}
	if limit > historyLimitMax {
		limit = historyLimitMax
	}
	data, err := os.ReadFile(filepath.Join(h.opts.Dir, deadLetterFile))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	lines := strings.Split(string(data), "\n")
	out := make([]port.SignalDeadLetter, 0, 8)
	for i := len(lines) - 1; i >= 0 && len(out) < limit; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			continue
		}
		var dl port.SignalDeadLetter
		if json.Unmarshal([]byte(line), &dl) != nil {
			continue
		}
		out = append(out, dl)
	}
	return out, nil
}

// payloadBytes 载荷的文本字节数（截断判定用）。
func payloadBytes(parts []conversation.Part) int {
	n := 0
	for _, p := range parts {
		if p.Kind == conversation.PartText {
			n += len(p.Text)
		}
	}
	return n
}

// truncateParts 把文本分片截到 limit 字节（按 rune 边界，不切坏 UTF-8）；超出的部分丢弃，
// 后续分片不再保留（载荷是一整条事件，留住前半段即可定位）。
func truncateParts(parts []conversation.Part, limit int) ([]conversation.Part, bool) {
	out := make([]conversation.Part, 0, len(parts))
	used := 0
	cut := false
	for _, p := range parts {
		if p.Kind != conversation.PartText {
			if !cut {
				out = append(out, p)
			}
			continue
		}
		if cut {
			continue
		}
		remain := limit - used
		if remain <= 0 {
			cut = true
			continue
		}
		if len(p.Text) > remain {
			// 退到最后一个完整 rune 的起点。
			n := remain
			for n > 0 && !utf8.RuneStart(p.Text[n]) {
				n--
			}
			if n > 0 {
				cp := p
				cp.Text = p.Text[:n]
				out = append(out, cp)
				used += n
			}
			cut = true
			continue
		}
		out = append(out, p)
		used += len(p.Text)
	}
	return out, cut
}

// summarize 载荷摘要（流水/错误里用）：文本拼成一行、去控制字符、截到 recordSummaryRunes。
func summarize(parts []conversation.Part) string {
	var b strings.Builder
	for _, p := range parts {
		if p.Kind != conversation.PartText {
			continue
		}
		text := cleanControl(p.Text)
		text = strings.Join(strings.Fields(text), " ")
		if text == "" {
			continue
		}
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(text)
	}
	r := []rune(b.String())
	if len(r) > recordSummaryRunes {
		return string(r[:recordSummaryRunes]) + "…"
	}
	return string(r)
}

// cleanControl 去掉 C0/DEL/C1 控制字符（载荷可能来自模型或外部进程；流水只留可读摘要）。
func cleanControl(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			b.WriteByte(' ')
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}
