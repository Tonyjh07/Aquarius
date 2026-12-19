package app

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/common/modeltext"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// execSkill 实现 /skill（D201）：无参/`list` 列清单，带名字 = 把该技能正文注入上下文。
//
// 载入不触发新一轮：用户载入技能之后紧接着要说自己的要求，替用户把那轮跑掉只会浪费一次
// 生成（与 /inject --no-trigger 同规则）。注入实现后走「清屏 + 回放」（移 Head 类命令
// 统一规则，D81/D92），让转写区与 Head 恒一致。
func (s *Session) execSkill(ctx context.Context, args []string) (string, error) {
	// 安装面（D202）：install / remove / update 先分派，避免被「带名字 = 载入」吃掉；
	// 也不依赖清单（装之前可能一个技能都没有）。
	if out, handled, err := s.execSkillAdmin(ctx, args); handled {
		return out, err
	}
	if s.skills == nil {
		return "", errors.New("session: " + i18n.T("skill.unavailable"))
	}
	name := joinArgs(args)
	if name == "" || name == "list" {
		if name == "list" && len(args) > 1 {
			return "", errors.New(skillAdminUsage())
		}
		return s.skillList(ctx)
	}
	if strings.ContainsAny(name, " \t") {
		return "", errors.New(skillAdminUsage() + i18n.T("skill.no_space"))
	}

	doc, err := s.skills.Load(ctx, name)
	if err != nil {
		if errors.Is(err, port.ErrSkillNotFound) {
			return "", errors.New(i18n.Tf("skill.not_found", "name", fmt.Sprintf("%q", name)))
		}
		return "", err
	}

	var b strings.Builder
	if doc.Info.Builtin {
		b.WriteString(modeltext.SkillInjectBuiltin(doc.Info.Name))
		b.WriteString(doc.Body)
		b.WriteString(modeltext.SkillInjectBuiltinTail)
	} else {
		b.WriteString(modeltext.SkillInjectNote(doc.Info.Name))
		b.WriteString(doc.Body)
		b.WriteString(modeltext.SkillInjectDir(doc.Info.Dir))
	}

	noTrigger := false
	in := port.Injection{
		Source: "skill:" + doc.Info.Name,
		// 用户亲手载入 → 宿主事实（D170）：技能正文正是「要遵循的指令」，不该被当成
		// 外部数据套围栏（与 /inject 同规则）。
		Trust:   port.TrustHost,
		Parts:   []conversation.Part{{Kind: conversation.PartText, Text: b.String()}},
		Trigger: &noTrigger,
	}
	if err := s.Inject(ctx, in); err != nil {
		return "", err
	}
	// 队列里此刻只可能有本条刚入队的技能正文（Trigger 显式 false）。外部生产者攒下的注入
	// 已在 Handle 入口的排空点①实现——用户输入优先，注入不抢手输入。故这里不会有该起一轮
	// 的注入，wantTurn 恒为 false。
	landed, _, err := s.drainInjections(ctx, drainBeforeReplay)
	if err != nil {
		return "", err
	}
	if len(landed) == 0 {
		return i18n.T("skill.queued"), nil
	}
	if err := s.emitClear(ctx); err != nil {
		return "", err
	}
	if _, err := s.replayHistory(ctx, "replay.verb.skill_loaded"); err != nil {
		return "", err
	}
	if doc.Info.Builtin {
		return i18n.Tf("skill.loaded_builtin", "name", doc.Info.Name), nil
	}
	return i18n.Tf("skill.loaded", "name", doc.Info.Name, "dir", doc.Info.Dir), nil
}

// skillList 清单（面向用户的中文输出）：名字、一句说明、来源；坏条目单列原因。
func (s *Session) skillList(ctx context.Context) (string, error) {
	list, err := s.skills.List(ctx)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	if len(list) == 0 {
		b.WriteString(i18n.T("skill.list.empty_head"))
		b.WriteString(i18n.T("skill.list.empty_hint"))
	} else {
		b.WriteString(i18n.Tf("skill.list.head", "n", len(list)))
		for _, sk := range list {
			name := sk.Name
			source := sk.Source
			if sk.Builtin {
				name += " " + i18n.T("skill.list.builtin_tag")
				source = i18n.T("skill.list.builtin_source")
			}
			b.WriteString(i18n.Tf("skill.list.item", "name", name, "desc", oneLineUser(sk.Description)))
			b.WriteString(i18n.Tf("skill.list.source", "source", source))
		}
		b.WriteString(i18n.T("skill.list.hint"))
	}
	// 被隐藏的技能（HOST-4；2026-12-03 起磁盘技能同一套规则）：清单里看不见它们才是对的，
	// 但用户要能找到恢复入口，所以这里单列一段并说明去哪儿恢复。可选能力——只有
	// skillfs.Catalog 实现，测试假件不必。
	var hidden []port.SkillInfo
	if h, ok := s.skills.(interface {
		Hidden() []port.SkillInfo
	}); ok {
		hidden = h.Hidden()
	}
	if len(hidden) > 0 {
		b.WriteString(i18n.Tf("skill.list.hidden_head", "n", len(hidden)))
		for _, sk := range hidden {
			name := sk.Name
			if sk.Builtin {
				// 标签按条目自己的来源打：磁盘技能标成内置，用户会去内置里找一个根本不在那儿的开关。
				name += " " + i18n.T("skill.list.builtin_tag")
			}
			name += " " + i18n.T("skill.list.hidden_tag")
			b.WriteString(i18n.Tf("skill.list.item", "name", name, "desc", oneLineUser(sk.Description)))
			b.WriteString(i18n.T("skill.list.hidden_hint"))
		}
	}
	if warns := s.skills.Warnings(ctx); len(warns) > 0 {
		b.WriteString(i18n.Tf("skill.list.warnings_head", "n", len(warns)))
		for _, w := range warns {
			b.WriteString(i18n.Tf("skill.list.warning_item", "text", w))
		}
	}
	return strings.TrimRight(b.String(), "\n"), nil
}

// oneLineUser 把技能说明压成一行（用户面展示；回车换行会把列表撑成两行）。
func oneLineUser(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	runes := []rune(s)
	if len(runes) <= 120 {
		return s
	}
	return strings.TrimSpace(string(runes[:120])) + "..."
}
