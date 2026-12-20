package app

// session_env.go 运行环境绑定与注记（SRV4b）。
//
// 会话默认环境存在会话元数据（Environment/EnvChosen）里，不进 Settings、不进节点；
// 模型只通过 RoleInject + TrustHost + Source=env[:id] 的独立注记节点知道当前站在哪。
// 注记只在绑定变化（含首次绑定与首次空绑定）时追加，段内不变；换绑不改 system 前缀。

import (
	"context"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/common/modeltext"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// EnvBindAudit 绑定留痕（kind=bind）；nil = 不记。
type EnvBindAudit interface {
	EnvBind(sessionID, envID, source, actor, client string)
}

const envNoteSourceBase = "env"

func envNoteSource(id string) string {
	if id == "" {
		return envNoteSourceBase
	}
	return envNoteSourceBase + ":" + id
}

// envBindingFromNoteSource 从注记 Source 还原绑定的环境 ID；非环境注记返回 false。
func envBindingFromNoteSource(src string) (string, bool) {
	if src == envNoteSourceBase {
		return "", true
	}
	if strings.HasPrefix(src, envNoteSourceBase+":") {
		return strings.TrimPrefix(src, envNoteSourceBase+":"), true
	}
	return "", false
}

// lastEnvNote 当前路径上最近一条环境注记的绑定 ID 与正文；没有注记返回 false。
func lastEnvNote(c *conversation.Conversation) (id, text string, ok bool) {
	if c == nil {
		return "", "", false
	}
	path := c.Path()
	for i := len(path) - 1; i >= 0; i-- {
		m := path[i]
		if m.Role != conversation.RoleInject {
			continue
		}
		if nid, is := envBindingFromNoteSource(m.Source); is {
			t := ""
			if len(m.Content) > 0 {
				t = m.Content[0].Text
			}
			return nid, t, true
		}
	}
	return "", "", false
}

func bindingOfInfo(info port.EnvInfo) port.EnvBinding {
	return port.EnvBinding{
		ID: info.ID, Name: info.Name, Platform: info.Platform,
		WorkDir: info.WorkDir, PathStyle: info.PathStyle, Online: info.Online,
	}
}

func sameBinding(a, b port.EnvBinding) bool { return a == b }

// storeEnvLive 更新镜像；变化时通知界面（环境 chip / 快照刷新）。
func (s *Session) storeEnvLive(ctx context.Context, b port.EnvBinding) {
	var prev port.EnvBinding
	if p := s.envLive.Load(); p != nil {
		prev = *p
	}
	cp := b
	s.envLive.Store(&cp)
	if sameBinding(prev, b) || s.ui == nil || s.cur == nil {
		return
	}
	_ = s.ui.Emit(ctx, port.EnvChangedEvent{Session: s.cur.ID, Binding: b, Chosen: s.cur.EnvChosen})
}

func (s *Session) envBindingFor(id string) port.EnvBinding {
	if id == "" {
		return port.EnvBinding{}
	}
	if s.envDir != nil {
		if info, ok := s.envDir.Lookup(id); ok {
			return bindingOfInfo(info)
		}
	}
	return port.EnvBinding{ID: id, Name: id}
}

// refreshEnvLive 把会话元数据里的绑定发布到原子镜像（切会话时也调用）。
func (s *Session) refreshEnvLive() {
	if s.envDir == nil || s.cur == nil {
		s.envLive.Store(nil)
		return
	}
	var b port.EnvBinding
	if s.cur.EnvChosen && s.cur.Environment != "" {
		b = s.envBindingFor(s.cur.Environment)
	}
	s.envLive.Store(&b)
}

// EnvBindingSnapshot 界面后端只读当前绑定（无环境子系统或未接入时 ok=false）。
func (s *Session) EnvBindingSnapshot() (port.EnvBinding, bool) {
	if s.envDir == nil {
		return port.EnvBinding{}, false
	}
	if p := s.envLive.Load(); p != nil {
		return *p, true
	}
	return port.EnvBinding{}, true
}

// EnvDirectory 环境目录（服务器后端快照用；无环境子系统返回 nil）。
func (s *Session) EnvDirectory() port.EnvDirectory { return s.envDir }

// ensureEnvNote 比较当前绑定与路径上最近一条环境注记的正文；不同（或还没有）就追加一条
// 独立 RoleInject 节点并通知界面。静默：不触发一轮、不改 system 前缀。
// 正文比较也覆盖同一环境 ID 换了名字/平台/工作目录的情况——旧注记不能继续冒充当前事实。
func (s *Session) ensureEnvNote(ctx context.Context, b port.EnvBinding) error {
	prevID, prevText, has := lastEnvNote(s.cur)
	text := modeltext.EnvEmptyNote
	if b.ID != "" {
		base := modeltext.EnvNote(b.Name, b.Platform, b.WorkDir, false)
		withSwitch := modeltext.EnvNote(b.Name, b.Platform, b.WorkDir, true)
		if has && prevID == b.ID && (prevText == base || prevText == withSwitch) {
			return nil
		}
		if has && prevID != "" {
			text = withSwitch
		} else {
			text = base
		}
	} else if has && prevID == b.ID && prevText == text {
		return nil
	}
	node := conversation.Message{
		ID:        s.ids.MessageID(),
		Parent:    s.cur.Head,
		Role:      conversation.RoleInject,
		Content:   []conversation.Part{{Kind: conversation.PartText, Text: text}},
		Source:    envNoteSource(b.ID),
		Trust:     conversation.TrustHost,
		CreatedAt: s.clock.Now(),
	}
	if err := s.cur.AppendCommitted(node); err != nil {
		return wrapSession("err.append", err)
	}
	if s.ui != nil {
		_ = s.ui.Emit(ctx, port.HistoryEvent{Message: node})
	}
	return nil
}

// syncEnvBinding 解析本段应绑定的环境并落注记。
func (s *Session) syncEnvBinding(ctx context.Context) (port.EnvBinding, error) {
	if s.envDir == nil || s.cur == nil {
		return port.EnvBinding{}, nil
	}
	var b port.EnvBinding
	if s.cur.EnvChosen {
		b = s.envBindingFor(s.cur.Environment)
	} else if def, ok := s.envDir.Default(); ok {
		old := s.cur.Environment
		s.cur.Environment = def.ID
		s.cur.EnvChosen = true
		b = bindingOfInfo(def)
		if old != def.ID && s.envAudit != nil {
			s.envAudit.EnvBind(string(s.cur.ID), def.ID, "auto", s.actor, s.client)
		}
	}
	if err := s.ensureEnvNote(ctx, b); err != nil {
		return port.EnvBinding{}, err
	}
	s.storeEnvLive(ctx, b)
	return b, nil
}

// envTurnContext 解析绑定并放进 ctx（段内不变）；无环境子系统原样返回。
func (s *Session) envTurnContext(ctx context.Context) (context.Context, error) {
	if s.envDir == nil {
		return ctx, nil
	}
	b, err := s.syncEnvBinding(ctx)
	if err != nil {
		return ctx, err
	}
	return port.WithEnvBinding(ctx, b), nil
}

// bindEnvironment 显式换绑原语：用户 /bind 与未来模型 env_switch 共用。
// target="" 表示明确空绑定。只允许绑定在线且已知的环境；unknown/offline 报错不改状态。
func (s *Session) bindEnvironment(ctx context.Context, target, source string) error {
	if s.envDir == nil {
		return sessionErr("session.err.bind_unavailable")
	}
	var info port.EnvInfo
	if target != "" {
		var ok bool
		info, ok = s.envDir.Lookup(target)
		if !ok {
			return sessionErr("session.err.bind_unknown")
		}
		if !info.Online {
			return sessionErr("session.err.bind_offline")
		}
	}
	oldID := ""
	if s.cur.EnvChosen {
		oldID = s.cur.Environment
	}
	s.cur.Environment = target
	s.cur.EnvChosen = true
	b := bindingOfInfo(info)
	if err := s.ensureEnvNote(ctx, b); err != nil {
		return err
	}
	s.storeEnvLive(ctx, b)
	if err := s.persist(ctx); err != nil {
		return err
	}
	if oldID != target && s.envAudit != nil {
		s.envAudit.EnvBind(string(s.cur.ID), target, source, s.actor, s.client)
	}
	return nil
}

func bindingStatusText(b port.EnvBinding) string {
	if b.ID == "" {
		return i18n.T("cmd.bind.none")
	}
	status := i18n.T("cmd.bind.offline")
	if b.Online {
		status = i18n.T("cmd.bind.online")
	}
	parts := []string{b.Name}
	if b.Name != b.ID {
		parts = append(parts, b.ID)
	}
	parts = append(parts, status)
	if b.Platform != "" {
		parts = append(parts, b.Platform)
	}
	if b.WorkDir != "" {
		parts = append(parts, b.WorkDir)
	}
	return strings.Join(parts, " · ")
}

// execBind /bind：无参列出环境，/bind <id|name> 换绑，/bind none 清空。
// 命令走会话串行输入路径，天然只在 turn 边界执行，不会打断在跑的轮。
func (s *Session) execBind(ctx context.Context, cmd port.Command) (string, error) {
	if s.envDir == nil {
		return "", sessionErr("session.err.bind_unavailable")
	}
	args := cmd.Args
	if len(args) == 0 {
		var b strings.Builder
		cur := i18n.T("cmd.bind.none")
		if s.cur.EnvChosen && s.cur.Environment != "" {
			cur = bindingStatusText(s.envBindingFor(s.cur.Environment))
		}
		b.WriteString(i18n.Tf("cmd.bind.current", "env", cur))
		envs := s.envDir.List()
		if len(envs) == 0 {
			b.WriteString("\n" + i18n.T("cmd.bind.empty"))
			return b.String(), nil
		}
		for _, e := range envs {
			b.WriteString("\n  " + bindingStatusText(bindingOfInfo(e)))
		}
		return b.String(), nil
	}
	if len(args) > 1 {
		return "", sessionErr("session.err.bind_usage")
	}
	arg := strings.TrimSpace(args[0])
	if arg == "" {
		return "", sessionErr("session.err.bind_usage")
	}
	if strings.EqualFold(arg, "none") || arg == "-" {
		if err := s.bindEnvironment(ctx, "", "user"); err != nil {
			return "", err
		}
		return i18n.T("cmd.bind.cleared"), nil
	}
	id := arg
	if _, ok := s.envDir.Lookup(id); !ok {
		var matches []port.EnvInfo
		for _, e := range s.envDir.List() {
			if strings.EqualFold(e.Name, arg) {
				matches = append(matches, e)
			}
		}
		if len(matches) == 0 {
			return "", sessionErr("session.err.bind_unknown")
		}
		if len(matches) > 1 {
			return "", sessionErr("session.err.bind_ambiguous")
		}
		id = matches[0].ID
	}
	if err := s.bindEnvironment(ctx, id, "user"); err != nil {
		return "", err
	}
	return i18n.Tf("cmd.bind.ok", "env", bindingStatusText(s.envBindingFor(id))), nil
}
