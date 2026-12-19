package app

// clock.go Agent 的时间感知（D317）：`clock.mode` 三档——off 不注入；live 每次请求末尾一条
// 时间戳注记；tree 在 live 之上给历史 user 消息补各自 CreatedAt。戳**装配时生成**（每个
// 工具轮拿到当下时刻，所以「本轮已跑多久」「上一批工具耗时」是真的在动），文本进模型上下文
// ——按 D275 口径用英文代码字面量，不进 i18n 表。/clock [mode] 查看与切换（会话级，不写配置）。
//
// 注记的**形态**是 D394 的核心：一条带 Ephemeral 标记的 user 消息，不是尾部 system。原因在
// Messages API 那边——system 全被提到顶层，注记跟在系统段末尾就等于每轮改一次 system，
// 对话尾那个缓存断点的前缀轮轮失配，一整条历史都要按 1.25× 重写。改成末尾的临时 user 后，
// 它落在最后一个断点**之后**：只写不命中，代价恰好是它自己那几十个 token。

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/common/modeltext"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// 时间感知的三个档位名：off 不注入、live 请求末尾一条时间戳、tree 再给历史用户消息
// 补各自时刻（clock.mode 的取值词表，D317）。
const (
	modeClockOff  = "off"
	modeClockLive = "live"
	modeClockTree = "tree"
)

// clockStamp 生成时钟段的文本（进模型上下文，英文——D275 口径，同 modeltext.DateChangeNote）。
//
// 三段：日期时刻（时区偏移 + 星期）、本 Turn 已跑多久、第二轮起附上一批工具各自耗时。
// 模型要的是「现在几点、刚才那步等了多久」，不是全程流水——耗时只报上一批。
func clockStamp(now time.Time, buf *turnBuffer, mode string) string {
	var b strings.Builder
	b.WriteString(modeltext.ClockCurrent(
		now.Local().Format("2006-01-02 15:04:05"),
		now.Local().Format("-07:00"),
		now.Local().Weekday().String()))
	if buf == nil { // buildRequest 无缓冲的调用方（UsageReport 一类）：只有时刻，没有计时
		return b.String()
	}
	if !buf.turnStart.IsZero() {
		b.WriteString(modeltext.ClockTurnElapsed(elapsedHuman(now.Sub(buf.turnStart))))
	}
	if len(buf.lastBatch) > 0 {
		items := make([]string, 0, len(buf.lastBatch))
		for _, d := range buf.lastBatch {
			items = append(items, d.name+" "+elapsedHuman(d.d))
		}
		b.WriteString(modeltext.ClockLastBatch(strings.Join(items, ", ")))
	}
	return b.String()
}

// appendClockTail 在请求最末追加时间感知那条注记并记下标签（D317 的文本，D394 的形态）。
// off 档不加消息也不加 mark（请求体与旧形状逐字节相同，app 零值即 off）。
//
// 两个字段都是刻意的：Ephemeral 让适配器把它排除在缓存断点之外；role 取 user 是因为
// Messages API 的消息只有 user/assistant 两个角色，写 system 会被提到顶层去——那就又回到
// 「每轮改一次系统段」的老问题上了。末尾那条档位 system 仍排在它后面（MODE-1 的「位置必须在
// 所有缓存前缀之后」照旧成立）。
func (a *Agent) appendClockTail(buf *turnBuffer, msgs []port.PromptMessage, marks []sectionMark) ([]port.PromptMessage, []sectionMark) {
	m := a.clockState()
	if m == modeClockOff {
		return msgs, marks
	}
	msgs = append(msgs, port.PromptMessage{
		Role:      port.PromptUser,
		Ephemeral: true,
		Content:   []port.PromptPart{{Kind: port.PromptText, Text: clockStamp(a.clock.Now(), buf, m)}},
	})
	return msgs, append(marks, sectionMark{Msg: len(msgs) - 1, Part: 0, Kind: labelClock})
}

// elapsedHuman 时长的读法：不到 1s 显示毫秒级粒度、其余分秒——模型读相对刻度比读
// 纳秒更有用。
func elapsedHuman(d time.Duration) string {
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	return d.Round(100 * time.Millisecond).String()
}

// userClockSuffix tree 模式给历史 user 消息末尾拼的时刻行（D317：装配期投影，不落节点）。
func userClockSuffix(at time.Time) string {
	return modeltext.UserClockSuffix(
		at.Local().Format("2006-01-02 15:04"),
		at.Local().Format("-07:00"),
		at.Local().Weekday().String())
}

// execClock 实现 /clock：无参显示当前档；有参切换（会话级，不写配置——D317 决策 5）。
func (s *Session) execClock(_ context.Context, args []string) (string, error) {
	if len(args) == 0 {
		return i18n.Tf("clock.show", "mode", s.agent.clockState()), nil
	}
	mode := strings.ToLower(strings.TrimSpace(args[0]))
	switch mode {
	case modeClockOff, modeClockLive, modeClockTree:
		s.agent.setClockMode(mode)
		return i18n.Tf("clock.switched", "mode", mode), nil
	default:
		return "", errors.New(i18n.T("usage.clock"))
	}
}
