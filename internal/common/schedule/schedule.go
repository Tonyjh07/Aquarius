// Package schedule 定义配置驱动的定时规则：预设周期与 5 段 cron 的最小求值器。
//
// 本包只依赖标准库与 i18n 文案表，备份服务与主动任务共用同一套解析与求值规则，
// 避免两处各写一份触发时间计算而在边界上分叉。
package schedule

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	// 内嵌 IANA 时区库：Windows 发布构建带 -trimpath 后没有系统 zoneinfo 可读，
	// 不嵌入会让 tz 配置在启动校验时就失败。
	_ "time/tzdata"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

// Config 一条定时规则的配置形状（与配置 JSON 对应）。
type Config struct {
	// Preset 预设：every / hourly / daily / weekly / monthly / cron；空且 Cron 非空按 cron。
	Preset string `json:"preset,omitempty"`
	// Every preset=every 时的固定间隔，如 30m、2h。
	Every string `json:"every,omitempty"`
	// Day weekly 为 mon..sun，monthly 为 1..28。
	Day string `json:"day,omitempty"`
	// At 时刻 HH:MM；hourly 可只写分钟 MM。
	At string `json:"at,omitempty"`
	// Cron 5 段 cron 表达式（分 时 日 月 周）。
	Cron string `json:"cron,omitempty"`
	// TZ local 或 IANA 时区名；空按 local。
	TZ string `json:"tz,omitempty"`
	// Jitter 随机推迟上限（如 10m），仅调度触发时生效。
	Jitter string `json:"jitter,omitempty"`
}

// Rule 校验并归一后的规则。
type Rule struct {
	cfg      Config
	loc      *time.Location
	preset   string
	every    time.Duration
	atHour   int
	atMin    int
	weekday  time.Weekday
	monthDay int
	cron     *cronSpec
	jitter   time.Duration
	minGap   time.Duration
}

// minInterval 定时规则允许的最小相邻触发间隔。
const minInterval = 15 * time.Minute

// Parse 校验配置并返回可求值的规则。任何字段写错都返回带原因的错，不静默取默认。
func Parse(c Config) (*Rule, error) {
	r := &Rule{cfg: c}
	locName := strings.TrimSpace(c.TZ)
	if locName == "" || strings.EqualFold(locName, "local") {
		r.loc = time.Local
	} else {
		loc, err := time.LoadLocation(locName)
		if err != nil {
			return nil, fmt.Errorf("%s", i18n.Tf("backup.schedule.err.tz", "tz", c.TZ))
		}
		r.loc = loc
	}
	if err := r.applyConfig(c); err != nil {
		return nil, err
	}
	return r, nil
}

// applyConfig 校验预设与间隔并写入规则字段。
func (r *Rule) applyConfig(c Config) error {
	r.preset = strings.ToLower(strings.TrimSpace(c.Preset))
	if r.preset == "" && strings.TrimSpace(c.Cron) != "" {
		r.preset = "cron"
	}
	if r.preset == "cron" && strings.TrimSpace(c.Cron) == "" {
		return fmt.Errorf("%s", i18n.T("backup.schedule.err.cron_missing"))
	}
	if r.preset != "cron" && strings.TrimSpace(c.Cron) != "" {
		return fmt.Errorf("%s", i18n.T("backup.schedule.err.cron_conflict"))
	}
	switch r.preset {
	case "every":
		d, err := parseDuration(c.Every)
		if err != nil || d <= 0 {
			return fmt.Errorf("%s", i18n.Tf("backup.schedule.err.every", "value", c.Every))
		}
		if d < minInterval {
			return fmt.Errorf("%s", i18n.T("backup.schedule.err.min_interval"))
		}
		r.every = d
		r.minGap = d
	case "hourly":
		r.atHour, r.atMin = -1, 0
		if s := strings.TrimSpace(c.At); s != "" {
			m, err := strconv.Atoi(s)
			if err != nil || m < 0 || m > 59 {
				return fmt.Errorf("%s", i18n.Tf("backup.schedule.err.at", "value", c.At))
			}
			r.atMin = m
		}
		r.minGap = time.Hour
	case "daily":
		h, m, err := parseClock(c.At)
		if err != nil {
			return err
		}
		r.atHour, r.atMin = h, m
		r.minGap = 24 * time.Hour
	case "weekly":
		wd, ok := parseWeekday(c.Day)
		if !ok {
			return fmt.Errorf("%s", i18n.Tf("backup.schedule.err.day", "value", c.Day))
		}
		h, m, err := parseClock(c.At)
		if err != nil {
			return err
		}
		r.weekday, r.atHour, r.atMin = wd, h, m
		r.minGap = 7 * 24 * time.Hour
	case "monthly":
		d, err := strconv.Atoi(strings.TrimSpace(c.Day))
		if err != nil || d < 1 || d > 28 {
			return fmt.Errorf("%s", i18n.Tf("backup.schedule.err.day", "value", c.Day))
		}
		h, m, err := parseClock(c.At)
		if err != nil {
			return err
		}
		r.monthDay, r.atHour, r.atMin = d, h, m
		r.minGap = 28 * 24 * time.Hour
	case "cron":
		cs, err := parseCron(c.Cron)
		if err != nil {
			return err
		}
		r.cron = cs
		for _, base := range []time.Time{time.Date(2026, 1, 1, 0, 0, 0, 0, r.loc), time.Date(2026, 6, 1, 0, 0, 0, 0, r.loc)} {
			a := r.nextCron(base)
			if a.IsZero() {
				return fmt.Errorf("%s", i18n.T("backup.schedule.err.cron_empty"))
			}
			b := r.nextCron(a)
			if b.IsZero() || b.Sub(a) < minInterval {
				return fmt.Errorf("%s", i18n.T("backup.schedule.err.min_interval"))
			}
		}
		r.minGap = minInterval
	default:
		return fmt.Errorf("%s", i18n.Tf("backup.schedule.err.preset", "value", c.Preset))
	}
	if s := strings.TrimSpace(c.Jitter); s != "" {
		d, err := parseDuration(s)
		if err != nil || d < 0 {
			return fmt.Errorf("%s", i18n.Tf("backup.schedule.err.jitter", "value", c.Jitter))
		}
		if d > time.Hour || d >= r.minGap {
			return fmt.Errorf("%s", i18n.T("backup.schedule.err.jitter_range"))
		}
		r.jitter = d
	}
	return nil
}

// Jitter 抖动上限（零 = 不抖动）。
func (r *Rule) Jitter() time.Duration { return r.jitter }

// Next 严格晚于 after 的下一次触发时刻（已换到配置时区）。
func (r *Rule) Next(after time.Time) time.Time {
	after = after.In(r.loc)
	switch r.preset {
	case "every":
		return nextEvery(after, r.every)
	case "hourly":
		// 必须按本地钟点构造：Truncate 按绝对时间取整，在半小时偏移的时区会落回过去。
		year, month, day := after.Date()
		t := time.Date(year, month, day, after.Hour(), r.atMin, 0, 0, r.loc)
		if !t.After(after) {
			t = time.Date(year, month, day, after.Hour()+1, r.atMin, 0, 0, r.loc)
		}
		return t
	case "daily":
		y, m, d := after.Date()
		t := time.Date(y, m, d, r.atHour, r.atMin, 0, 0, r.loc)
		if !t.After(after) {
			t = time.Date(y, m, d+1, r.atHour, r.atMin, 0, 0, r.loc)
		}
		return t
	case "weekly":
		y, m, d := after.Date()
		t := time.Date(y, m, d, r.atHour, r.atMin, 0, 0, r.loc)
		delta := (int(r.weekday) - int(t.Weekday()) + 7) % 7
		t = time.Date(y, m, d+delta, r.atHour, r.atMin, 0, 0, r.loc)
		if !t.After(after) {
			t = time.Date(y, m, d+delta+7, r.atHour, r.atMin, 0, 0, r.loc)
		}
		return t
	case "monthly":
		y, m, _ := after.Date()
		t := time.Date(y, m, r.monthDay, r.atHour, r.atMin, 0, 0, r.loc)
		if !t.After(after) {
			t = time.Date(y, m+1, r.monthDay, r.atHour, r.atMin, 0, 0, r.loc)
		}
		return t
	case "cron":
		return r.nextCron(after)
	}
	return time.Time{}
}

// Latest 不晚于 now 的最近一次触发时刻；找不到（cron 空集）返回零值。
func (r *Rule) Latest(now time.Time) time.Time {
	now = now.In(r.loc)
	switch r.preset {
	case "every":
		secs := int64(r.every / time.Second)
		if secs <= 0 {
			return time.Time{}
		}
		n := now.Unix() / secs * secs
		return time.Unix(n, 0).In(r.loc)
	case "cron":
		return r.prevCron(now)
	default:
		// 预设周期的间隔至少 15 分钟，从当前分钟往前找 40 天必命中最后一次。
		for t := now.Truncate(time.Minute); t.After(now.AddDate(0, 0, -400)); t = t.Add(-time.Minute) {
			if r.match(t) {
				return t
			}
		}
		return time.Time{}
	}
}

func nextEvery(after time.Time, d time.Duration) time.Time {
	secs := int64(d / time.Second)
	if secs <= 0 {
		return time.Time{}
	}
	n := after.Unix()/secs*secs + secs
	return time.Unix(n, 0).In(after.Location())
}

func parseClock(s string) (int, int, error) {
	parts := strings.Split(strings.TrimSpace(s), ":")
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("%s", i18n.Tf("backup.schedule.err.at", "value", s))
	}
	h, e1 := strconv.Atoi(parts[0])
	m, e2 := strconv.Atoi(parts[1])
	if e1 != nil || e2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, 0, fmt.Errorf("%s", i18n.Tf("backup.schedule.err.at", "value", s))
	}
	return h, m, nil
}

func parseWeekday(s string) (time.Weekday, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "sun":
		return time.Sunday, true
	case "mon":
		return time.Monday, true
	case "tue":
		return time.Tuesday, true
	case "wed":
		return time.Wednesday, true
	case "thu":
		return time.Thursday, true
	case "fri":
		return time.Friday, true
	case "sat":
		return time.Saturday, true
	}
	return 0, false
}

func parseDuration(raw string) (time.Duration, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, fmt.Errorf("%s", i18n.T("backup.schedule.err.duration"))
	}
	if strings.HasSuffix(s, "d") {
		n, err := strconv.Atoi(strings.TrimSuffix(s, "d"))
		if err != nil || n < 0 {
			return 0, fmt.Errorf("%s", i18n.Tf("backup.schedule.err.duration_value", "value", raw))
		}
		return time.Duration(n) * 24 * time.Hour, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d < 0 {
		return 0, fmt.Errorf("%s", i18n.Tf("backup.schedule.err.duration_value", "value", raw))
	}
	return d, nil
}

// cronSpec 5 段 cron：每段是允许值集合。
type cronSpec struct {
	min, hour, dom, month, dow [64]bool
	domAny, dowAny             bool
}

func parseCron(raw string) (*cronSpec, error) {
	fields := strings.Fields(strings.TrimSpace(raw))
	if len(fields) != 5 {
		return nil, fmt.Errorf("%s", i18n.Tf("backup.schedule.err.cron", "value", raw))
	}
	cs := &cronSpec{}
	sets := []struct {
		dst  *[64]bool
		min  int
		max  int
		name string
	}{
		{&cs.min, 0, 59, "minute"},
		{&cs.hour, 0, 23, "hour"},
		{&cs.dom, 1, 31, "day-of-month"},
		{&cs.month, 1, 12, "month"},
		{&cs.dow, 0, 6, "day-of-week"},
	}
	for i, f := range fields {
		if i == 4 {
			// 周字段允许 7 表示周日，归一落回 0。
			var tmp [64]bool
			if err := parseCronField(f, &tmp, 0, 7); err != nil {
				return nil, fmt.Errorf("%s", i18n.Tf("backup.schedule.err.cron_field", "field", sets[i].name, "value", f))
			}
			for v := range tmp {
				if tmp[v] {
					if v == 7 {
						cs.dow[0] = true
					} else {
						cs.dow[v] = true
					}
				}
			}
			continue
		}
		if err := parseCronField(f, sets[i].dst, sets[i].min, sets[i].max); err != nil {
			return nil, fmt.Errorf("%s", i18n.Tf("backup.schedule.err.cron_field", "field", sets[i].name, "value", f))
		}
	}
	cs.domAny = fields[2] == "*"
	cs.dowAny = fields[4] == "*"
	return cs, nil
}

func parseCronField(field string, dst *[64]bool, min, max int) error {
	for _, part := range strings.Split(field, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			return fmt.Errorf("empty")
		}
		step := 1
		hasStep := false
		if i := strings.Index(part, "/"); i >= 0 {
			n, err := strconv.Atoi(part[i+1:])
			if err != nil || n <= 0 {
				return fmt.Errorf("step")
			}
			step = n
			hasStep = true
			part = part[:i]
		}
		var lo, hi int
		switch {
		case part == "*":
			lo, hi = min, max
		case strings.Contains(part, "-"):
			bits := strings.SplitN(part, "-", 2)
			a, e1 := strconv.Atoi(bits[0])
			b, e2 := strconv.Atoi(bits[1])
			if e1 != nil || e2 != nil {
				return fmt.Errorf("range")
			}
			lo, hi = a, b
		default:
			n, err := strconv.Atoi(part)
			if err != nil {
				return fmt.Errorf("number")
			}
			lo, hi = n, n
			if hasStep {
				hi = max
			}
		}
		if lo < min || hi > max || lo > hi {
			return fmt.Errorf("bounds")
		}
		for v := lo; v <= hi; v += step {
			dst[v] = true
		}
	}
	return nil
}

func (r *Rule) match(t time.Time) bool {
	switch r.preset {
	case "every":
		secs := int64(r.every / time.Second)
		return secs > 0 && t.Unix()%secs == 0
	case "hourly":
		return t.Minute() == r.atMin
	case "daily":
		return t.Hour() == r.atHour && t.Minute() == r.atMin
	case "weekly":
		return t.Weekday() == r.weekday && t.Hour() == r.atHour && t.Minute() == r.atMin
	case "monthly":
		return t.Day() == r.monthDay && t.Hour() == r.atHour && t.Minute() == r.atMin
	case "cron":
		return r.cronMatch(t)
	}
	return false
}

func (r *Rule) cronMatch(t time.Time) bool {
	c := r.cron
	if c == nil || !c.min[t.Minute()] || !c.hour[t.Hour()] || !c.month[int(t.Month())] {
		return false
	}
	dom := c.dom[t.Day()]
	dow := c.dow[int(t.Weekday())]
	switch {
	case c.domAny && c.dowAny:
		return true
	case c.domAny:
		return dow
	case c.dowAny:
		return dom
	default:
		return dom || dow
	}
}

func (r *Rule) nextCron(after time.Time) time.Time {
	t := after.In(r.loc).Truncate(time.Minute).Add(time.Minute)
	limit := t.AddDate(1, 0, 0)
	for !t.After(limit) {
		if r.cronMatch(t) {
			return t
		}
		t = t.Add(time.Minute)
	}
	return time.Time{}
}

func (r *Rule) prevCron(now time.Time) time.Time {
	t := now.In(r.loc).Truncate(time.Minute)
	limit := t.AddDate(-1, 0, 0)
	for !t.Before(limit) {
		if r.cronMatch(t) {
			return t
		}
		t = t.Add(-time.Minute)
	}
	return time.Time{}
}

// Config 返回归一后的配置副本。
func (r *Rule) Config() Config { return r.cfg }
