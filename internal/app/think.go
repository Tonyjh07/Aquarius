package app

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

// EffortLevels /effort 合法档位（D34）；"off" 表示清除（不发送）。
var EffortLevels = []string{"minimal", "low", "medium", "high"}

// ParseEffort 校验档位：off → ""（清除态），枚举外报错。装配根启动校验与
// /effort 命令共用同一套规则（单一事实源）。
func ParseEffort(raw string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	switch s {
	case "off":
		return "", nil
	case "minimal", "low", "medium", "high":
		return s, nil
	default:
		return "", errors.New(i18n.Tf("think.effort_invalid", "value", fmt.Sprintf("%q", raw)))
	}
}

// execThink /think [on|off]（D34）：无参显示原生思考开关与当前档位；有参先写回
// config 再切 Agent 热态（同 /permission"写回失败不动运行态"规则）。
// 语义：总开关——off 时 reasoning_effort 与 enable_thinking 一律不发（覆盖 /effort）。
// D173：整条链没有思考能力时，即便开着也不发送，无参显示里要说明——否则用户会
// 以为「设了档位却没生效」是 bug。
func (s *Session) execThink(ctx context.Context, args []string) (string, error) {
	// reasoningOn 当前链是否声明了思考能力（未注入 = 不判断，按老规则走）。
	reasoningOn := func() bool {
		st := s.status()
		return st.Caps == nil || st.Caps.Reasoning
	}
	if len(args) == 0 {
		out := i18n.Tf("think.state", "state", onOff(s.agent.ThinkOn()))
		if !reasoningOn() {
			out += "\n" + i18n.T("think.no_reasoning")
			return out, nil
		}
		if s.agent.ThinkOn() {
			if e := s.agent.Effort(); e != "" {
				out += "\n" + i18n.Tf("think.effort_line", "effort", e)
			} else {
				out += "\n" + i18n.T("think.effort_unset")
			}
		}
		return out, nil
	}
	if len(args) != 1 {
		return "", errors.New(i18n.T("usage.think"))
	}
	want := strings.EqualFold(strings.TrimSpace(args[0]), "on")
	if !strings.EqualFold(strings.TrimSpace(args[0]), "on") && !strings.EqualFold(strings.TrimSpace(args[0]), "off") {
		return "", errors.New(i18n.Tf("think.usage_state", "value", fmt.Sprintf("%q", args[0])))
	}
	// 开关的回执说的是命令里那个词（on / off），不是展示规则的「开 / 关」：
	// 用户敲的是哪个词，回执就照哪个词说。
	token := map[bool]string{true: "on", false: "off"}[want]
	if cur := s.agent.thinkState(); cur != nil && *cur == want {
		return i18n.Tf("think.already", "state", token), nil
	}
	// CFGSC：写进**本会话**，不写 config——部署那份是「新会话的初值」，会话内改的是
	// 「这个会话怎么跑」。改完立即生效，不用重启、不影响别的会话。
	if err := s.SetSessionSettings(ctx, SessionSettingsPatch{Think: &token}); err != nil {
		return "", err
	}
	out := i18n.Tf("think.switched", "state", token)
	if want && !reasoningOn() {
		out += "\n" + i18n.T("think.warn_no_reasoning")
	}
	return out, nil
}

// execEffort /effort [档位]（D34）：无参显示当前档位；有参交给 SetEffort。
// **只存值**：是否真发由 /think 总开关决定。
func (s *Session) execEffort(ctx context.Context, args []string) (string, error) {
	if len(args) == 0 {
		if e := s.agent.Effort(); e != "" {
			return i18n.Tf("think.effort_only", "effort", e), nil
		}
		return i18n.T("think.effort_unset_usage"), nil
	}
	if len(args) != 1 {
		return "", errors.New(i18n.T("usage.effort"))
	}
	return s.SetEffort(ctx, args[0])
}

// SetEffort 推理档位（`/effort` 命令路径，落盘之后才生效）。
// 空串 = 恢复模型默认（清除态）；"off" 同样落到空串。
func (s *Session) SetEffort(ctx context.Context, raw string) (string, error) {
	return s.setEffort(raw, func(p SessionSettingsPatch) error { return s.SetSessionSettings(ctx, p) })
}

// SetEffortHot 界面刻度面板与输入栏面板的热路径（CFGSC）：立即生效，落盘交给会话
// goroutine（与 SetModeHot 同一条理由——UI 线程不能整树写盘）。
func (s *Session) SetEffortHot(raw string) (string, error) {
	return s.setEffort(raw, func(p SessionSettingsPatch) error { return s.SetSessionSettingsHot(p) })
}

// setEffort 两条路径共用的校验与回执；apply 决定「同步落盘」还是「攒待写」。
func (s *Session) setEffort(raw string, apply func(SessionSettingsPatch) error) (string, error) {
	v := ""
	if raw != "" {
		parsed, err := ParseEffort(raw)
		if err != nil {
			return "", err
		}
		v = parsed
	}
	if v == s.agent.Effort() {
		if v == "" {
			return i18n.T("think.effort_cleared"), nil
		}
		return i18n.Tf("think.effort_already", "effort", v), nil
	}
	if err := apply(SessionSettingsPatch{Effort: &v}); err != nil {
		return "", err
	}
	note := ""
	if st := s.status(); st.Caps != nil && !st.Caps.Reasoning {
		note = "\n" + i18n.T("think.effort_warn")
	}
	if v == "" {
		return i18n.T("think.effort_cleared_note"), nil
	}
	return i18n.Tf("think.effort_switched", "effort", v, "note", note), nil
}
