package app

import (
	"context"
	"errors"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// execInject 实现 /inject：手动注入一条上下文（D150）。
//
// 用法：/inject [--source <名>] [--no-trigger] [--steer] <文本>。与 /respond 同形（移 Head 类命令）：
// 入队 → **驱动式排空**（触发则自己跑一轮）→ 清屏回放把新路径（含注入节点）铺开。
//
// 契约要点：
//   - `--source <名>` 任意名（不设白名单）：缺省 `user`——手动注入是用户自己的动作，
//     默认该起一轮（与外部来源的默认表同表，见 session_inject.go）。
//   - `--no-trigger` 显式不起响应（只把上下文塞进树，等下一次输入）；`--source` 给的来源
//     若默认该触发，没有 `--no-trigger` 就会起一轮。
//   - `--steer` 显式声明 steer 档（Turn 活跃时下一请求边界插入并续跑同一轮）；缺省 queue。
//   - 入队前的校验由 Inject 做（坏包当场拒），本命令只负责把参数拼成 Injection。
func (s *Session) execInject(ctx context.Context, cmd port.Command) (string, error) {
	source, noTrigger, steer, text, err := parseInjectArgs(cmd.Args)
	if err != nil {
		return "", err
	}
	in := port.Injection{
		Source: source,
		// 手动注入是用户自己的动作 → 宿主事实（D170）。`--source` 给任意名也不改信任级：
		// 来源名只影响展示与触发默认，不是提权开关。
		Trust: port.TrustHost,
		Parts: []conversation.Part{{Kind: conversation.PartText, Text: text}},
	}
	if steer {
		in.Delivery = port.DeliverySteer
	}
	if noTrigger {
		v := false
		in.Trigger = &v
	}
	if err := s.Inject(ctx, in); err != nil {
		return "", err
	}
	// 驱动式排空：本条触发的注入实现后起一轮（Trigger 记 true），不触发的只写入。
	// 本条命令移动了 Head，注入随下面的清屏回放一起呈现，故按「命令点」排空。
	landed, wantTurn, err := s.drainInjections(ctx, drainBeforeReplay)
	if err != nil {
		return "", err
	}
	if len(landed) == 0 {
		return i18n.T("inject.queued"), nil
	}
	node := landed[len(landed)-1]
	// 移 Head 类命令统一规则（D81/D92）：清屏 + 回放新路径，转写区恒与 Head 一致；
	// 回放在跑轮之前——先让用户看到「注入已就位」，再跑生成。
	if err := s.emitClear(ctx); err != nil {
		return "", err
	}
	if _, err := s.replayHistory(ctx, "replay.verb.injected"); err != nil {
		return "", err
	}
	if wantTurn {
		if err := s.runTurn(ctx); err != nil {
			return "", err
		}
	}
	state := i18n.T("inject.state.no_trigger")
	if node.Trigger {
		state = i18n.T("inject.state.triggered")
	}
	return i18n.Tf("inject.done",
		"source", port.InjectSourceLabel(node.Source), "state", state, "head", s.cur.Head), nil
}

// injectUsage /inject 的用法文案（缺参、缺文本共用一份）。
func injectUsage() string { return i18n.T("usage.inject") }

// injectFlags /inject 认识的 flag：选项可写在文本前后任意位置（flagsAnywhere）。
var injectFlags = []flagDecl{
	{name: "--source", value: true},
	{name: "--no-trigger"},
	{name: "--steer"},
}

// parseInjectArgs 解析 /inject 参数：`[--source <名>] [--no-trigger] [--steer] <文本>`
// （顺序自由、选项可在文本任意位置）。文本为剩余参数空格拼接。
func parseInjectArgs(args []string) (source string, noTrigger, steer bool, text string, err error) {
	// 缺省来源：手动注入（默认触发、queue 档）
	source = "user"
	flags, rest, err := scanFlags(args, flagScan{pos: flagsAnywhere}, injectFlags)
	if err != nil {
		return "", false, false, "", errors.New(i18n.Tf("inject.usage_error", "usage", injectUsage(), "reason", err))
	}
	for _, f := range flags {
		switch f.name {
		case "--no-trigger":
			noTrigger = true
		case "--steer":
			steer = true
		case "--source":
			source = f.value
		}
	}
	if text = joinArgs(rest); text == "" {
		return "", false, false, "", errors.New(injectUsage())
	}
	return source, noTrigger, steer, text, nil
}

// 来源友好化表在 port.InjectSourceLabel——命令输出与 GUI 展示共用同一张表（D166）。
