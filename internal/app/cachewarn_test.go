package app

// cachewarn_test.go CACHEWARN（掉缓存提示）：修订前段/中段并保留后段历史、切预设且已有
// 历史时先告知并允许取消；取消后树、绑定与下一次请求前缀不变；不吃后段历史（Fresh、
// 改末尾节点、空会话切预设）不提示。

import (
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
)

// TestCacheWarnEditCancel 修订中段（--keep）先确认；拒绝 → 输出已取消、树与 Head 不变。
func TestCacheWarnEditCancel(t *testing.T) {
	store := newMemStore()
	s, conf := newConfirmedSession(t, store, []bool{false})
	c := buildTree(t, s)
	before := c.NodeCount()
	head := c.Head
	orig := personaText(nodeOf(t, c, "u1"))
	out, err := handleCmd(s, "edit", "u1", "--keep", "新问题")
	if err != nil {
		t.Fatalf("edit: %v", err)
	}
	if out != i18n.T("cachewarn.canceled") {
		t.Fatalf("out = %q", out)
	}
	if len(conf.asked) != 1 || conf.asked[0].prompt != i18n.T("cachewarn.edit_prompt") {
		t.Fatalf("确认提示不对: %+v", conf.asked)
	}
	if c.NodeCount() != before || s.Current().Head != head {
		t.Fatalf("取消后树变了: nodes=%d head=%s", c.NodeCount(), s.Current().Head)
	}
	if got := personaText(nodeOf(t, c, "u1")); got != orig {
		t.Fatalf("取消后 u1 文本 = %q", got)
	}
}

// TestCacheWarnEditAllowed 同意后正常修订。
func TestCacheWarnEditAllowed(t *testing.T) {
	store := newMemStore()
	s, conf := newConfirmedSession(t, store, []bool{true})
	c := buildTree(t, s)
	newText := "新问题"
	if _, err := handleCmd(s, "edit", "u1", "--keep", newText); err != nil {
		t.Fatalf("edit: %v", err)
	}
	if len(conf.asked) != 1 {
		t.Fatalf("应确认一次: %+v", conf.asked)
	}
	if got := personaText(nodeOf(t, c, revisedID(c, "u1"))); got != newText {
		t.Fatalf("修订文本 = %q", got)
	}
}

// TestCacheWarnNoPromptWhenNoLaterHistory Fresh 不吃后段历史、末尾节点没有后段：都不提示
// （脚本确认器无剩余应答，一旦多问就失败）。
func TestCacheWarnNoPromptWhenNoLaterHistory(t *testing.T) {
	store := newMemStore()
	s, _ := newConfirmedSession(t, store, nil)
	buildTree(t, s)
	// u2 是 Head：--keep 没有后段历史，不提示。
	if _, err := handleCmd(s, "edit", "u2", "--keep", "新问题"); err != nil {
		t.Fatalf("edit tail: %v", err)
	}
	// Fresh 改中段（assistant a1）：不吃后段历史，不提示。
	if _, err := handleCmd(s, "edit", "a1", "改写回答"); err != nil {
		t.Fatalf("edit fresh: %v", err)
	}
}

// TestCacheWarnPreset 切预设：空会话不提示；有历史先确认，拒绝后绑定与人格不变。
func TestCacheWarnPreset(t *testing.T) {
	s, _ := presetSession(t)
	s.confirmer = &scriptConfirmer{t: t} // 无应答：空会话切预设不应提问
	if _, err := handleCmd(s, "preset", "work"); err != nil {
		t.Fatalf("preset on empty session: %v", err)
	}
	// 制造一条历史消息（persona 之后还有消息）。
	if _, err := s.cur.Append(conversation.RoleUser, []conversation.Part{{Kind: conversation.PartText, Text: "hi"}}); err != nil {
		t.Fatalf("append: %v", err)
	}
	conf := &scriptConfirmer{t: t, answers: []bool{false}}
	s.confirmer = conf
	personaBefore := personaText(s.Current().Path()[1])
	out, err := handleCmd(s, "preset", "global")
	if err != nil {
		t.Fatalf("preset cancel: %v", err)
	}
	if out != i18n.T("cachewarn.canceled") {
		t.Fatalf("out = %q", out)
	}
	wantPrompt := i18n.Tf("cachewarn.preset_prompt", "n", 1)
	if len(conf.asked) != 1 || conf.asked[0].prompt != wantPrompt {
		t.Fatalf("确认提示不对: %+v", conf.asked)
	}
	if got := s.Current().Settings.Preset; got != "work" {
		t.Fatalf("取消后绑定 = %q", got)
	}
	if got := personaText(s.Current().Path()[1]); got != personaBefore {
		t.Fatalf("取消后人格 = %q", got)
	}
	// 再切一次并同意：正常生效。
	conf.answers = []bool{true}
	if _, err := handleCmd(s, "preset", "global"); err != nil {
		t.Fatalf("preset allow: %v", err)
	}
	if got := s.Current().Settings.Preset; got != "" {
		t.Fatalf("同意后绑定 = %q, want 空", got)
	}
}
