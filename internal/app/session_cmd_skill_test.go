package app

// session_cmd_skill_test.go /skill（D201）：清单展示、按名载入的注入规则（宿主信任、
// 不触发、来源可读）、名字打错与未接线的报错。

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// fakeSkills 技能清单替身（端口只读三方法）。
type fakeSkills struct {
	list   []port.SkillInfo
	bodies map[string]string
	warns  []string
	// hidden 被用户隐藏的内置技能（HOST-4）；与 list 分开，模拟真实清单只列可见项。
	hidden []port.SkillInfo
}

func (f *fakeSkills) List(context.Context) ([]port.SkillInfo, error) { return f.list, nil }

func (f *fakeSkills) Load(_ context.Context, name string) (port.SkillContent, error) {
	body, ok := f.bodies[name]
	if !ok {
		return port.SkillContent{}, fmt.Errorf("%w: %q", port.ErrSkillNotFound, name)
	}
	for _, s := range f.list {
		if s.Name == name {
			path := ""
			if s.Dir != "" {
				path = s.Dir + "/SKILL.md"
			}
			return port.SkillContent{Info: s, Body: body, Path: path, BodyLine: 6}, nil
		}
	}
	return port.SkillContent{}, port.ErrSkillNotFound
}

func (f *fakeSkills) Warnings(context.Context) []string { return f.warns }

func (f *fakeSkills) Hidden() []port.SkillInfo { return f.hidden }

// skillSession 造一个带技能清单的会话（其余同 newTestSession）。
func skillSession(t *testing.T, cat port.SkillCatalog, streams ...*scriptStream) (*Session, *scriptLLM, *recorder) {
	t.Helper()
	rec := &recorder{}
	llm := &scriptLLM{t: t, streams: streams}
	agent := newAgent(t, llm, rec, Deps{}, Config{})
	s, err := NewSession(context.Background(), SessionDeps{
		Store:  newMemStore(),
		Agent:  agent,
		IDs:    &seqIDs{},
		Clock:  fixedClock{testTime},
		UI:     rec,
		Skills: cat,
	})
	if err != nil {
		t.Fatalf("new session: %v", err)
	}
	return s, llm, rec
}

// pdfSkills 一个技能 + 一条被跳过的坏条目。
func pdfSkills() *fakeSkills {
	return &fakeSkills{
		list:   []port.SkillInfo{{Name: "pdf", Description: "Fill PDF\nforms.", Dir: `/skills/pdf`, Source: `/skills`}},
		bodies: map[string]string{"pdf": "# PDF\n\nUse pdftk."},
		warns:  []string{"技能 /skills/broken 已跳过：frontmatter 缺少必填的 name"},
	}
}

// TestSkillCommandList /skill 无参与 list 同义：列名字、说明、来源与未加载条目。
func TestSkillCommandList(t *testing.T) {
	s, _, _ := skillSession(t, pdfSkills())
	for _, args := range [][]string{nil, {"list"}} {
		out, err := s.execSkill(context.Background(), args)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{
			i18n.Tf("skill.list.head", "n", 1),
			i18n.Tf("skill.list.item", "name", "pdf", "desc", "Fill PDF forms."),
			i18n.Tf("skill.list.source", "source", "/skills"),
			i18n.Tf("skill.list.warnings_head", "n", 1),
		} {
			if !strings.Contains(out, want) {
				t.Fatalf("清单缺 %q：\n%s", want, out)
			}
		}
	}
}

// TestSkillCommandLoadInjectsText /skill <名字>：正文进上下文（宿主信任、不触发），清屏回放。
func TestSkillCommandLoadInjectsText(t *testing.T) {
	s, llm, rec := skillSession(t, pdfSkills(), textStream("不应该被调用"))
	s.Handle(context.Background(), port.UserInput{Text: "hi"})
	baseReqs := len(llm.requests)

	out, err := handleCmd(s, "skill", "pdf")
	if err != nil {
		t.Fatalf("skill: %v", err)
	}
	if !strings.Contains(out, i18n.Tf("skill.loaded", "name", "pdf", "dir", `/skills/pdf`)) {
		t.Fatalf("out = %q", out)
	}
	if len(llm.requests) != baseReqs {
		t.Fatalf("载入技能不应起轮：requests = %d, want %d", len(llm.requests), baseReqs)
	}
	last := s.Current().Path()[len(s.Current().Path())-1]
	if last.Role != conversation.RoleInject || last.Trigger || last.Source != "skill:pdf" {
		t.Fatalf("注入 = %+v（role/source/trigger）", last)
	}
	if last.Trust != conversation.TrustHost {
		t.Fatalf("Trust = %q, want host", last.Trust)
	}
	text := last.Content[0].Text
	for _, want := range []string{`Skill "pdf" loaded by the user`, "# PDF", "Use pdftk.", "Skill directory: /skills/pdf"} {
		if !strings.Contains(text, want) {
			t.Fatalf("注入正文缺 %q：\n%s", want, text)
		}
	}
	names := eventNames(rec.events)
	ci, hi := -1, -1
	for i, n := range names {
		if n == "clear" && ci < 0 {
			ci = i
		}
		if n == "history" && hi < 0 {
			hi = i
		}
	}
	if ci < 0 || hi < 0 || hi < ci {
		t.Fatalf("应清屏后回放: %v", names)
	}
	if err := s.Current().Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
}

// TestSkillCommandIgnoresQueueAtDrain /skill 的排空点拿到的一定只有本条技能正文：外部生产者
// 攒下的注入已在 `Handle` 入口的排空点①实现（用户输入优先）。所以命令面在这里不必再判
// 「该不该起一轮」——这条测试钉住的是那个前提，前提变了就会红。
func TestSkillCommandIgnoresQueueAtDrain(t *testing.T) {
	s, llm, _ := skillSession(t, pdfSkills(), textStream("本轮回复"))
	if err := s.Inject(context.Background(), port.Injection{
		Source: "job:j1",
		Parts:  injectPart("任务 j1 完成"),
	}); err != nil {
		t.Fatalf("inject: %v", err)
	}
	baseReqs := len(llm.requests)
	// 走命令入口（不是直接调 execSkill）：排空点①要先把这个任务报告送达成未触发。
	if _, err := handleCmd(s, "skill", "pdf"); err != nil {
		t.Fatalf("skill: %v", err)
	}
	if len(llm.requests) != baseReqs {
		t.Fatalf("载入技能不应替队列里的报告起一轮：requests = %d, want %d", len(llm.requests), baseReqs)
	}
	path := s.Current().Path()
	var report conversation.Message
	for _, m := range path {
		if m.Source == "job:j1" {
			report = m
		}
	}
	if report.Role != conversation.RoleInject || report.Trigger {
		t.Fatalf("排队注入 = %+v（应已由排空点①送达、Trigger=false）", report)
	}
}

// TestSkillCommandUnknownName 名字打错报中文原因（不泄露内部编号）。
func TestSkillCommandUnknownName(t *testing.T) {
	s, _, _ := skillSession(t, pdfSkills())
	if _, err := handleCmd(s, "skill", "pfd"); err == nil ||
		err.Error() != i18n.Tf("skill.not_found", "name", `"pfd"`) {
		t.Fatalf("err = %v", err)
	}
	if _, err := handleCmd(s, "skill", "pdf", "extra"); err == nil ||
		!strings.Contains(err.Error(), i18n.T("usage.skill")+i18n.T("skill.no_space")) {
		t.Fatalf("多余参数 err = %v", err)
	}
}

// TestSkillCommandUnavailable 未接线时报「未配置技能目录」。
func TestSkillCommandUnavailable(t *testing.T) {
	s, _, _ := newTestSession(t, newMemStore())
	if _, err := handleCmd(s, "skill"); err == nil || !strings.Contains(err.Error(), i18n.T("skill.unavailable")) {
		t.Fatalf("err = %v", err)
	}
}

// TestSkillCommandBuiltin /skill 对内置技能（HOST-3）：清单里标 [内置] 且来源写明随程序发布，
// 载入提示不给目录（它没有目录，正文就是全部）。
func TestSkillCommandBuiltin(t *testing.T) {
	cat := &fakeSkills{
		list: []port.SkillInfo{{
			Name: "aquarius-diagrams", Description: "Draw diagrams that render.",
			Source: "builtin", Builtin: true,
		}},
		bodies: map[string]string{"aquarius-diagrams": "# Drawing diagrams\n\nAsk host_help.\n"},
	}
	s, _, _ := skillSession(t, cat)

	out, err := s.execSkill(context.Background(), []string{"list"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		i18n.T("skill.list.builtin_tag"),
		i18n.T("skill.list.builtin_source"),
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("清单缺 %q：\n%s", want, out)
		}
	}

	loaded, err := s.execSkill(context.Background(), []string{"aquarius-diagrams"})
	if err != nil {
		t.Fatal(err)
	}
	if loaded != i18n.Tf("skill.loaded_builtin", "name", "aquarius-diagrams") {
		t.Fatalf("载入提示 = %q，want 不提目录", loaded)
	}
}

// TestSkillListShowsHiddenBuiltins /skill list 单列隐藏的内置技能（HOST-4）：模型侧看不见
// 它们是对的，但用户得知道「它还在、只是关掉了」，以及去哪儿恢复。
func TestSkillListShowsHiddenBuiltins(t *testing.T) {
	cat := &fakeSkills{
		list: []port.SkillInfo{{Name: "pdf", Description: "Read PDFs.", Dir: "/skills/pdf", Source: "/skills"}},
		hidden: []port.SkillInfo{{
			Name: "aquarius-diagrams", Description: "Draw diagrams.", Source: "builtin", Builtin: true,
		}},
	}
	s, _, _ := skillSession(t, cat)
	out, err := s.execSkill(context.Background(), []string{"list"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, i18n.Tf("skill.list.hidden_head", "n", 1)) {
		t.Fatalf("清单没有隐藏段：\n%s", out)
	}
	if !strings.Contains(out, "aquarius-diagrams") || !strings.Contains(out, i18n.T("skill.list.hidden_tag")) {
		t.Fatalf("隐藏段没列出技能名与标记：\n%s", out)
	}
	// 清单整体 TrimRight 掉了行尾换行，比较时也去掉。
	if !strings.Contains(out, strings.TrimSpace(i18n.T("skill.list.hidden_hint"))) {
		t.Fatalf("隐藏段没给出恢复入口：\n%s", out)
	}
	// 计数只算可见项：隐藏的不该混进「共 N 个可用技能」。
	if !strings.Contains(out, i18n.Tf("skill.list.head", "n", 1)) {
		t.Fatalf("可见计数把隐藏的也算进去了：\n%s", out)
	}
}
