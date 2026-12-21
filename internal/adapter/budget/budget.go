// Package budget 实现每日花费预算台账（BUDGET）：按日分桶的 quota-YYYY-MM-DD.json，
// 软线提前停、硬线上限、跨币种只计数不换算。
package budget

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/adapter/atomicfile"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

const (
	quotaVersion     = 1
	quotaFilePattern = "quota-%s.json"
	defaultSoftRatio = 0.8
	dayLayout        = "2006-01-02"
)

// wallClock New 未注入时钟时的兜底（启动期单线程用；测试注入固定时钟）。
type wallClock struct{}

func (wallClock) Now() time.Time { return time.Now() }

// Guard 每日预算台账（port.Budget 的实现）。所有方法并发安全。
type Guard struct {
	mu     sync.Mutex
	dir    string
	clock  port.Clock
	limits port.BudgetLimits
	day    string
	data   dayFile
}

// dayFile 一天的用量桶：按币种分开存，金额不做汇率换算。
type dayFile struct {
	Version    int                        `json:"version"`
	Day        string                     `json:"day"`
	Currencies map[string]*currencyBucket `json:"currencies"`
}

type currencyBucket struct {
	Total    float64            `json:"total"`
	Calls    int                `json:"calls"`
	Sessions map[string]float64 `json:"sessions,omitempty"`
}

// New 打开或创建当日的预算台账。dir 是会话存储目录（quota 文件与会话 JSON 同目录，
// 存储层会跳过 quota-*.json）。已有文件损坏时启动失败，避免静默忘掉今天已花的钱。
func New(dir string, clock port.Clock, limits port.BudgetLimits) (*Guard, error) {
	if clock == nil {
		clock = wallClock{}
	}
	limits.Currency = port.NormalizeCurrency(limits.Currency)
	if limits.SoftRatio <= 0 {
		limits.SoftRatio = defaultSoftRatio
	}
	g := &Guard{dir: dir, clock: clock, limits: limits}
	g.day = g.today()
	data, err := loadDay(dir, g.day)
	if err != nil {
		return nil, err
	}
	g.data = data
	return g, nil
}

// Check 在下一次模型请求前检查预算；stop != nil 表示必须停，不再发请求。
func (g *Guard) Check(session conversation.ID) (port.BudgetStatus, *port.BudgetStop, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := g.ensureDayLocked(); err != nil {
		return port.BudgetStatus{}, nil, err
	}
	st := g.statusLocked(session)
	return st, g.stopLocked(st), nil
}

// Status 返回当日用量与预算快照（不触发停止判断）。
func (g *Guard) Status(session conversation.ID) (port.BudgetStatus, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := g.ensureDayLocked(); err != nil {
		return port.BudgetStatus{}, err
	}
	return g.statusLocked(session), nil
}

// Record 记录一次模型生成的用量：金额非零才入账；非预算币种也落桶（展示与排除计数用）。
//
// CostMixed 的标量只覆盖 CostCurrency 那一种币（另一种没有折算进来），仍按该币种记入
// 它自己的桶，至少不把这次花费整笔漏掉。
func (g *Guard) Record(session conversation.ID, usage conversation.Usage) error {
	if usage.CostUSD == 0 {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := g.ensureDayLocked(); err != nil {
		return err
	}
	cur := port.NormalizeCurrency(usage.Currency())
	prev := g.data.Currencies[cur]
	next := &currencyBucket{
		Total:    usage.CostUSD,
		Calls:    1,
		Sessions: map[string]float64{},
	}
	if prev != nil {
		next.Total += prev.Total
		next.Calls += prev.Calls
		for id, amt := range prev.Sessions {
			next.Sessions[id] = amt
		}
	}
	if session != "" {
		next.Sessions[string(session)] += usage.CostUSD
	}
	g.data.Currencies[cur] = next
	if err := g.saveLocked(); err != nil {
		// 落盘失败时回滚内存，避免账本显示的钱与实际文件分家。
		if prev == nil {
			delete(g.data.Currencies, cur)
		} else {
			g.data.Currencies[cur] = prev
		}
		return err
	}
	return nil
}

// today 当前本机日期（YYYY-MM-DD）。
func (g *Guard) today() string {
	return g.clock.Now().Local().Format(dayLayout)
}

// ensureDayLocked 跨日时切到新的日文件；昨天的文件原样留在盘上供账目/排障。
func (g *Guard) ensureDayLocked() error {
	day := g.today()
	if day == g.day {
		return nil
	}
	data, err := loadDay(g.dir, day)
	if err != nil {
		return err
	}
	g.day = day
	g.data = data
	return nil
}

// statusLocked 组装当前快照：只把预算币种计入上限，其余币种单列次数。
func (g *Guard) statusLocked(session conversation.ID) port.BudgetStatus {
	cur := g.limits.Currency
	st := port.BudgetStatus{
		Day:          g.day,
		Currency:     cur,
		SoftRatio:    g.limits.SoftRatio,
		GlobalDaily:  g.limits.Daily,
		SessionDaily: g.limits.SessionDaily,
	}
	if b := g.data.Currencies[cur]; b != nil {
		st.GlobalSpent = b.Total
		if session != "" {
			st.SessionSpent = b.Sessions[string(session)]
		}
	}
	today := make([]port.UsageMoney, 0, len(g.data.Currencies))
	for c, b := range g.data.Currencies {
		if b == nil || b.Total == 0 {
			continue
		}
		today = append(today, port.UsageMoney{Currency: port.NormalizeCurrency(c), Amount: b.Total})
		if port.NormalizeCurrency(c) != cur {
			st.ExcludedCalls += b.Calls
		}
	}
	sort.Slice(today, func(i, j int) bool {
		if today[i].Amount != today[j].Amount {
			return today[i].Amount > today[j].Amount
		}
		return today[i].Currency < today[j].Currency
	})
	st.Today = today
	return st
}

// stopLocked 取最紧的一档已触发上限；软线与硬线都按「已花/上限」比较，比例高者优先，
// 同比例时硬线优先、会话档优先。
func (g *Guard) stopLocked(st port.BudgetStatus) *port.BudgetStop {
	var best *port.BudgetStop
	bestFrac := -1.0
	consider := func(scope string, spent, limit float64) {
		if limit <= 0 {
			return
		}
		var stop *port.BudgetStop
		switch {
		case spent >= limit:
			stop = &port.BudgetStop{
				Scope: scope, Level: port.BudgetLevelHard, Currency: st.Currency,
				Spent: spent, Limit: limit, Threshold: limit,
			}
		case spent >= limit*g.limits.SoftRatio:
			stop = &port.BudgetStop{
				Scope: scope, Level: port.BudgetLevelSoft, Currency: st.Currency,
				Spent: spent, Limit: limit, Threshold: limit * g.limits.SoftRatio,
			}
		default:
			return
		}
		frac := spent / limit
		rank := func(s *port.BudgetStop) int {
			n := 0
			if s.Level == port.BudgetLevelHard {
				n += 2
			}
			if s.Scope == port.BudgetScopeSession {
				n++
			}
			return n
		}
		if best == nil || frac > bestFrac || (frac == bestFrac && rank(stop) > rank(best)) {
			best, bestFrac = stop, frac
		}
	}
	consider(port.BudgetScopeGlobal, st.GlobalSpent, st.GlobalDaily)
	consider(port.BudgetScopeSession, st.SessionSpent, st.SessionDaily)
	return best
}

// quotaPath 某一天的台账文件路径。
func quotaPath(dir, day string) string {
	return filepath.Join(dir, fmt.Sprintf(quotaFilePattern, day))
}

// loadDay 读取某天的台账；文件不存在 = 当天尚未发生模型花费。
func loadDay(dir, day string) (dayFile, error) {
	empty := dayFile{Version: quotaVersion, Day: day, Currencies: map[string]*currencyBucket{}}
	path := quotaPath(dir, day)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return empty, nil
	}
	if err != nil {
		return dayFile{}, fmt.Errorf("%s: %w", i18n.Tf("budget.err.read", "path", path), err)
	}
	var df dayFile
	if err := json.Unmarshal(data, &df); err != nil {
		return dayFile{}, fmt.Errorf("%s: %w", i18n.Tf("budget.err.parse", "path", path), err)
	}
	if df.Version > quotaVersion {
		return dayFile{}, fmt.Errorf("%s", i18n.Tf("budget.err.version", "path", path, "v", df.Version))
	}
	if df.Day != "" && df.Day != day {
		return dayFile{}, fmt.Errorf("%s", i18n.Tf("budget.err.day", "path", path, "day", df.Day, "want", day))
	}
	if df.Currencies == nil {
		df.Currencies = map[string]*currencyBucket{}
	}
	return df, nil
}

// saveLocked 原子写回当天台账（临时文件 + 替换，崩溃不留下半份 JSON）。
func (g *Guard) saveLocked() error {
	g.data.Version = quotaVersion
	g.data.Day = g.day
	data, err := json.MarshalIndent(g.data, "", "  ")
	if err != nil {
		return fmt.Errorf("%s: %w", i18n.T("budget.err.encode"), err)
	}
	path := quotaPath(g.dir, g.day)
	if err := atomicfile.WriteFile(path, append(data, '\n'), 0o644); err != nil {
		return fmt.Errorf("%s: %w", i18n.Tf("budget.err.write", "path", path), err)
	}
	return nil
}
