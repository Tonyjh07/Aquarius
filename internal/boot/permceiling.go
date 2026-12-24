package boot

// permceiling.go 部署级权限上限（PERM）在装配根这一半：活值、运行期热更、磁盘会话
// 扫描收口，以及给被降档的在跑会话发 config.changed 注入。
//
// 规则与 app.Session.ForcePermCeilingHot 同一口径：
//   - 收紧：有效档超过新上限的会话把存储的 permission 写成新上限，并留审计
//     （kind=session，actor=system，client=permissions.max）。
//   - 放宽：只换上限，不自动放宽任何会话；旧上限压住的存储值会因放宽自动生效时钉回
//     原来的生效档。
//   - 在跑（含空闲活槽）且实际被降档的会话收到 config.changed 注入：steer，只注入不唤醒。

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/boot/logging"
	"github.com/Tonyjh07/Aquarius/internal/common/modeltext"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/perm"
	"github.com/Tonyjh07/Aquarius/internal/port"
	"github.com/Tonyjh07/Aquarius/internal/port/uiapi"
)

// permCeilingNow 当前生效的部署上限；空 = 不设上限。holder 未建时按空处理。
func (w *wiring) permCeilingNow() perm.Level {
	if w.permCeiling == nil {
		return ""
	}
	return w.permCeiling.Get()
}

// setPermCeiling 写部署上限活值（holder 未建时补建）。
func (w *wiring) setPermCeiling(l perm.Level) {
	if w.permCeiling == nil {
		w.permCeiling = newLevelHolder(l)
		return
	}
	w.permCeiling.Set(l)
}

// defaultPermission 部署默认档（未加上限裁决）：新会话物化与离线扫描都用它。
func (w *wiring) defaultPermission() perm.Level {
	if w.defLevel != nil {
		if lv := w.defLevel.Get(); lv != "" {
			return lv
		}
	}
	return perm.DefaultLevel
}

// parsePermMax 权限上限文本 → 档位；空 = 不设上限，词表外报因。
func parsePermMax(raw string) (perm.Level, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	return perm.Parse(s)
}

// rawPermMax 从高级页整文件替换的 JSON 里取 permissions.max 并校验；语法错留给
// writeRawConfig 报原文错误，这里只拦「JSON 合法但上限档位非法」。
func rawPermMax(raw string) (perm.Level, error) {
	var probe struct {
		Permissions struct {
			Max string `json:"max"`
		} `json:"permissions"`
	}
	if err := json.Unmarshal([]byte(raw), &probe); err != nil {
		return "", nil
	}
	return parsePermMax(probe.Permissions.Max)
}

// normalizePatchPermMax 设置窗写回前的上限校验与归一（PERM）：PermMaxSet 时把
// PermMax 归一成规范档名（空 = 不设上限）；未设但高级页整文件替换带 permissions.max
// 时先校验原始 JSON 里的上限值（非法不落盘）。
func normalizePatchPermMax(p *uiapi.SettingsPatch) error {
	if p.PermMaxSet {
		lv, err := parsePermMax(p.PermMax)
		if err != nil {
			return err
		}
		p.PermMax = string(lv)
		return nil
	}
	if p.RawJSON != "" {
		_, err := rawPermMax(p.RawJSON)
		return err
	}
	return nil
}

// ceilingAuditValue 上限在审计里的字符串：空 = 不设上限（不写空串让人猜）。
func ceilingAuditValue(l perm.Level) string {
	if l == "" {
		return "none"
	}
	return string(l)
}

// isNarrower 生效档 new 是否比 old 更严；old 不认识时只要 new 合法就算收紧。
func isNarrower(new, old perm.Level) bool {
	if new == old {
		return false
	}
	rn, ro := perm.Rank(new), perm.Rank(old)
	return rn >= 0 && (ro < 0 || rn < ro)
}

// effectiveStored 按给定上限算一个存储档位的生效值（离线会话扫描用）。
func effectiveStored(stored, def, ceiling perm.Level) perm.Level {
	lv := stored
	if perm.Rank(lv) < 0 {
		lv = def
	}
	if ceiling != "" {
		lv = perm.Narrower(lv, ceiling)
	}
	return lv
}

// changePermCeiling 同步换上限：写活值、记配置审计、热更在跑会话，随后（同步）扫描磁盘
// 上的离线会话。启动期预检与测试走这条；界面保存走 changePermCeilingDeferred。
func (w *wiring) changePermCeiling(ctx context.Context, next perm.Level) {
	prev, changed := w.applyPermCeilingLive(ctx, next)
	if !changed {
		return
	}
	if err := w.enforceStoredCeilings(ctx, prev, next, w.liveSessionIDs()); err != nil {
		w.note(logging.LevelWarn, logging.Perm, "log.perm.ceiling_enforce_failed",
			"log.act.enforced", "id", "", "err", err)
	}
}

// changePermCeilingDeferred 界面保存路径：活值与在跑会话即时生效，磁盘离线会话扫描
// 放后台（整库读改写不应卡住保存响应）。只执行最近一次上限变更；旧目标的后台扫描在
// 抢到锁后看到序号已过期就直接退出。返回值在后台扫描收尾后关闭，供调用方等待结果。
func (w *wiring) changePermCeilingDeferred(ctx context.Context, next perm.Level) <-chan struct{} {
	done := make(chan struct{})
	prev, changed := w.applyPermCeilingLive(ctx, next)
	if !changed {
		close(done)
		return done
	}
	seq := w.permScanSeq.Add(1)
	go func() {
		defer close(done)
		w.permScanMu.Lock()
		defer w.permScanMu.Unlock()
		if w.permScanSeq.Load() != seq {
			return // 已有更新的上限变更，旧目标不再写盘
		}
		if err := w.enforceStoredCeilings(context.Background(), prev, next, w.liveSessionIDs()); err != nil {
			w.note(logging.LevelWarn, logging.Perm, "log.perm.ceiling_enforce_failed",
				"log.act.enforced", "id", "", "err", err)
		}
	}()
	return done
}

// applyPermCeilingLive 上限变更的即时部分：写活值、记审计与日志、热更在跑会话。
// 返回旧值与是否真的变了（新旧相同 = 什么都不做）。
func (w *wiring) applyPermCeilingLive(ctx context.Context, next perm.Level) (perm.Level, bool) {
	prev := w.permCeilingNow()
	if prev == next {
		return prev, false
	}
	w.setPermCeiling(next)
	actor, client := w.actorAttribution()
	if w.audit != nil {
		w.audit.ConfigSetting("permissions.max", ceilingAuditValue(prev), ceilingAuditValue(next), actor, client)
	}
	w.note(logging.LevelInfo, logging.Perm, "log.perm.ceiling_changed", "log.act.ceiling_written",
		"old", ceilingAuditValue(prev), "new", ceilingAuditValue(next))
	w.enforceLiveCeiling(ctx, next)
	return prev, true
}

// enforceLiveCeiling 对所有在跑会话执行上限热更；实际被降档的会话推一条 config.changed。
func (w *wiring) enforceLiveCeiling(ctx context.Context, level perm.Level) {
	if w.sessHost == nil {
		return
	}
	for _, r := range w.sessHost.snapshot() {
		oldEff, newEff := r.sess.ForcePermCeilingHot(level)
		if !isNarrower(newEff, oldEff) {
			continue
		}
		id := r.sess.LiveID()
		w.note(logging.LevelInfo, logging.Perm, "log.perm.ceiling_downgraded", "log.act.downgraded",
			"id", string(id), "old", oldEff.String(), "new", newEff.String())
		trigger := false
		err := r.sess.Inject(ctx, port.Injection{
			Source:   "config.changed",
			Trust:    port.TrustHost,
			Parts:    []conversation.Part{{Kind: conversation.PartText, Text: modeltext.ConfigChangedNote}},
			Delivery: port.DeliverySteer,
			Trigger:  &trigger,
			Session:  id,
		})
		if err != nil {
			w.note(logging.LevelWarn, logging.Perm, "log.perm.ceiling_enforce_failed",
				"log.act.enforced", "id", string(id), "err", err)
		}
	}
}

// liveSessionIDs 当前有活槽的会话 ID 集合（离线扫描要跳过它们，避免整树覆盖活会话）。
func (w *wiring) liveSessionIDs() map[conversation.ID]bool {
	out := map[conversation.ID]bool{}
	if w.sessHost == nil {
		return out
	}
	for _, r := range w.sessHost.snapshot() {
		if id := r.sess.LiveID(); id != "" {
			out[id] = true
		}
	}
	return out
}

// enforceStoredCeilings 扫描磁盘上的会话并执行上限裁决（排除 live 槽里的会话）。
//
// oldCeil 是改动前的上限（启动扫描传空，表示按未加上限的存储值比较）。单条会话读写
// 失败只告警继续，不因一条坏记录拖垮整次上限变更或启动。
func (w *wiring) enforceStoredCeilings(ctx context.Context, oldCeil, newCeil perm.Level, skip map[conversation.ID]bool) error {
	if w.store == nil {
		return nil
	}
	items, err := w.store.List(ctx)
	if err != nil {
		return err
	}
	def := w.defaultPermission()
	for _, it := range items {
		if it.ID == "" || skip[it.ID] {
			continue
		}
		c, err := w.store.Load(ctx, it.ID)
		if err != nil {
			w.note(logging.LevelWarn, logging.Perm, "log.perm.ceiling_enforce_failed",
				"log.act.enforced", "id", string(it.ID), "err", err)
			continue
		}
		stored := perm.Level(strings.TrimSpace(c.Settings.Permission))
		oldEff := effectiveStored(stored, def, oldCeil)
		newEff := effectiveStored(stored, def, newCeil)
		var target perm.Level
		switch {
		case isNarrower(newEff, oldEff):
			target = newCeil
			if target == "" {
				target = newEff
			}
		case isNarrower(oldEff, newEff):
			target = oldEff // 放宽会让旧值自动生效：钉回旧生效档
		default:
			continue
		}
		if string(target) == c.Settings.Permission {
			continue
		}
		oldStored := c.Settings.Permission
		c.Settings.Permission = string(target)
		if err := w.store.Save(ctx, c); err != nil {
			w.note(logging.LevelWarn, logging.Perm, "log.perm.ceiling_enforce_failed",
				"log.act.enforced", "id", string(it.ID), "err", err)
			continue
		}
		if w.audit != nil {
			w.audit.SessionSetting(string(it.ID), "permission", oldStored, string(target), "system", "permissions.max")
		}
		if isNarrower(newEff, oldEff) {
			w.note(logging.LevelInfo, logging.Perm, "log.perm.ceiling_downgraded", "log.act.downgraded",
				"id", string(it.ID), "old", oldEff.String(), "new", newEff.String())
		}
	}
	return nil
}
