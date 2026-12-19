package app

import (
	"context"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// TestCommandTableSelfCheck 注册表自检（D245）：名字不重复、每条记录有描述与处理函数、
// 别名与主名指向同一条记录。此前这里从 execCommand 的 switch 反推分支名做双向断言——
// switch 已随注册表退役，断言对象改成表自己。
func TestCommandTableSelfCheck(t *testing.T) {
	if len(commandTable) == 0 {
		t.Fatal("命令注册表为空，自检无意义")
	}
	seen := map[string]int{}
	for i, e := range commandTable {
		if len(e.Names) == 0 {
			t.Fatalf("第 %d 条记录没有名字", i)
		}
		if e.Desc == "" {
			t.Fatalf("命令 %v 缺描述（help 行与补全浮层都要用）", e.Names)
		}
		if e.Run == nil {
			t.Fatalf("命令 %v 没有处理函数（不可执行的幽灵命令）", e.Names)
		}
		for _, n := range e.Names {
			if strings.ContainsAny(n, " \t/") {
				t.Fatalf("命令名 %q 含空白或斜杠（命令名不含斜杠，见 port.CommandInfo）", n)
			}
			if j, dup := seen[n]; dup {
				t.Fatalf("命令名 %q 在第 %d 与第 %d 条记录里重复", n, j, i)
			}
			seen[n] = i
		}
	}

	// 索引与表一致：每个名字都能查回自己的那条记录（别名与主名同记录）。
	for i, e := range commandTable {
		for _, n := range e.Names {
			got, ok := commandIndex[n]
			if !ok {
				t.Fatalf("索引里的名字 %q 查不到", n)
			}
			if got != &commandTable[i] {
				t.Fatalf("名字 %q 指向了别的记录", n)
			}
		}
	}
	if len(commandIndex) != len(seen) {
		t.Fatalf("索引 %d 个名字, want %d", len(commandIndex), len(seen))
	}

	// 参数声明自检（D250）：参数相的候选来自这里，声明不全会让浮层列出点不上的空行。
	//
	// 逐语言查投影后的形状：表里是取词 key，`--` 前缀、枚举值这类判断只有翻完才成立。
	eachUILang(t, func(t *testing.T) {
		for _, ci := range commandInfos(commandTable) {
			for j, p := range ci.Params {
				if p.Name == "" {
					t.Fatalf("命令 %v 第 %d 个参数没有名字（浮层靠它显示）", ci.Names, j)
				}
				switch p.Kind {
				case port.ParamChoice:
					if len(p.Values) == 0 {
						t.Fatalf("命令 %v 的参数 %q 是枚举却没给 Values（浮层将一行都列不出）", ci.Names, p.Name)
					}
				case port.ParamModel:
					// 模型名参数：候选来自 ModelCandidateSource，Desc 是「这一位填什么」的唯一说明。
					if p.Desc == "" {
						t.Fatalf("命令 %v 的参数 %q 是模型名，必须有一句提示", ci.Names, p.Name)
					}
				case port.ParamText:
					if p.Desc == "" {
						t.Fatalf("命令 %v 的参数 %q 是自由文本，必须有一句提示（无候选可填，提示是唯一信息）", ci.Names, p.Name)
					}
				case port.ParamFlag:
					if !strings.HasPrefix(p.Name, "--") {
						t.Fatalf("命令 %v 的参数 %q 标为开关，但名字不是 -- 开头（浮层按 -- 前缀取候选）", ci.Names, p.Name)
					}
				default:
					t.Fatalf("命令 %v 的参数 %q 有未知性质 %q", ci.Names, p.Name, p.Kind)
				}
			}
		}
	})
}

// eachUILang 在两种界面语言下各跑一遍 f，跑完恢复 zh。
//
// 命令面的文案是 key，投影出去才是文字（D275）。只按当前语言查一遍等于另一半表没有任何
// 测试照着——英文表的 Usage 与参数名一旦对不上，用户看到提示却写不进命令。
func eachUILang(t *testing.T, f func(t *testing.T)) {
	t.Helper()
	for _, lang := range []i18n.Lang{i18n.LangZh, i18n.LangEn} {
		t.Run(string(lang), func(t *testing.T) {
			i18n.Use(i18n.Selection(lang))
			t.Cleanup(func() { i18n.Use(i18n.SelectionZh) })
			f(t)
		})
	}
}

// TestCommandParamsMatchUsage 参数声明与 Usage 对账（D250）：Usage 是给人一眼看全的
// 那句速记（含 `[--keep|--copy]` 这类分组写法），Params 是逐条可填项——两份事实同一
// 来源，任何一个参数在 Usage 里找不到代表两者已经分叉（用户看到提示却写不进命令）。
//
// 逐语言跑：两份文案表各有一份 Usage 与一份参数名，任何一边翻走样都会在这里现形
// （中文提示配英文占位词，用户照着敲进去是不认的）。
func TestCommandParamsMatchUsage(t *testing.T) {
	eachUILang(t, func(t *testing.T) {
		for _, e := range commandInfos(commandTable) {
			if len(e.Params) == 0 {
				continue
			}
			if e.Usage == "" {
				t.Fatalf("命令 %v 声明了 %d 个参数，Usage 却是空的", e.Names, len(e.Params))
			}
			for _, p := range e.Params {
				// 三种性质的比对规则不同：开关按字面量；自由文本按占位名（去掉尖括号）；
				// 枚举按「参数名或任一可选值」——`[on|off]` 这种写法里放的是值不是名。
				var want string
				switch p.Kind {
				case port.ParamFlag:
					want = p.Name
				case port.ParamChoice:
					want = strings.Trim(p.Name, "<>")
					for _, v := range p.Values {
						if strings.Contains(e.Usage, v) {
							want = v
							break
						}
					}
				default:
					want = strings.Trim(p.Name, "<>")
				}
				if !strings.Contains(e.Usage, want) {
					t.Fatalf("命令 %v 的参数 %q 没出现在 Usage %q 里（两处事实已分叉）", e.Names, p.Name, e.Usage)
				}
			}
		}
	})
}

// TestCommandUsageHasNoName Usage 只写参数速记，不重复命令名：`/help` 与补全浮层都在
// 外面拼「/名字 」，自己再带一遍就印成 `/code /code —— 查看…` 这种双份。
func TestCommandUsageHasNoName(t *testing.T) {
	eachUILang(t, func(t *testing.T) {
		for _, e := range commandInfos(commandTable) {
			if e.Usage == "" || strings.HasPrefix(e.Usage, "-") || strings.HasPrefix(e.Usage, "[") ||
				strings.HasPrefix(e.Usage, "<") {
				continue // 空、开关、方括号/尖括号占位：都不可能撞名字
			}
			for _, n := range e.Names {
				if e.Usage == n || strings.HasPrefix(e.Usage, n+" ") {
					t.Fatalf("命令 %v 的 Usage %q 自己带了命令名（渲染侧会再拼一次）", e.Names, e.Usage)
				}
			}
		}
	})
}

// TestCommandKeysExist 注册表里出现的每个 cmd.* key 都必须在两份文案表里。
//
// 拼错一个 key 不会报错：T 找不到就把 key 原样返回，界面上直接印出 `cmd.edit.p5.desc`。
// 这种错只有人凑近看才发现，所以在这里按集合对账。
func TestCommandKeysExist(t *testing.T) {
	used := map[string]bool{}
	note := func(k string) {
		if strings.HasPrefix(k, "cmd.") {
			used[k] = true
		}
	}
	for _, e := range commandTable {
		note(e.Desc)
		note(e.Usage)
		for _, p := range e.Params {
			note(p.Name)
			note(p.ValueName)
			note(p.Desc)
		}
	}
	for _, lang := range []i18n.Lang{i18n.LangZh, i18n.LangEn} {
		table := i18n.Table(lang)
		for k := range used {
			if _, ok := table[k]; !ok {
				t.Fatalf("%s 表缺命令面 key %q（界面会原样印出这串 key）", lang, k)
			}
		}
	}
}

// TestHelpFollowsLanguage /help 行随语言变（D275）：表里是 key，渲染必须取词，
// 否则切到 en 之后整列帮助还是中文——那正是这次搬迁要解决的问题本身。
func TestHelpFollowsLanguage(t *testing.T) {
	s, _, _ := newTestSession(t, newMemStore())
	i18n.Use(i18n.SelectionEn)
	defer i18n.Use(i18n.SelectionZh)

	out, err := s.Handle(context.Background(), port.UserInput{Command: &port.Command{Name: "help"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"/quit, /exit", "Quit", "cmd.quit.desc"} {
		if want == "cmd.quit.desc" {
			if strings.Contains(out, want) {
				t.Fatalf("help 里印出了未取词的 key %q:\n%s", want, out)
			}
			continue
		}
		if !strings.Contains(out, want) {
			t.Fatalf("en 的 help 缺 %q:\n%s", want, out)
		}
	}
	for _, unwanted := range []string{"退出", "<路径>"} {
		if strings.Contains(out, unwanted) {
			t.Fatalf("en 的 help 里还留着中文 %q:\n%s", unwanted, out)
		}
	}
}

// TestCommandNamesAreDispatched 表里每条命令（含每个别名）都能经 Handle 分派到——
// 不认识的名字会落到「未知命令」分支，那说明记录与索引脱节。
func TestCommandNamesAreDispatched(t *testing.T) {
	s, _, _ := newTestSession(t, newMemStore())
	for _, e := range commandTable {
		for _, n := range e.Names {
			if _, ok := commandIndex[n]; !ok {
				t.Fatalf("命令 %q 不在索引里", n)
			}
		}
	}
	// /help 是最安全的探针：该命令只读表、不碰会话状态，且必须能命中。
	out, err := s.execCommand(context.Background(), port.Command{Name: "help"})
	if err != nil {
		t.Fatalf("execCommand(help) = %v", err)
	}
	if !strings.Contains(out, "/help") {
		t.Fatalf("help 输出里没有 /help 自己:\n%s", out)
	}
	if _, err := s.execCommand(context.Background(), port.Command{Name: "不存在的命令"}); err == nil ||
		err.Error() != i18n.Tf("session.unknown_command", "name", "不存在的命令") {
		t.Fatalf("未知命令 err = %v, want 未知命令", err)
	}
}

// TestCommandAliasesAreEquivalent 别名与主名走同一条记录：/exit 与 /quit 都返回退出请求，
// 参数与行为不分叉（D245：别名是同一记录的多名字，不是第二条记录）。
func TestCommandAliasesAreEquivalent(t *testing.T) {
	s, _, _ := newTestSession(t, newMemStore())
	quit, exit := commandIndex["quit"], commandIndex["exit"]
	if quit == nil || exit == nil {
		t.Fatal("quit/exit 未同时入索引")
	}
	if quit != exit {
		t.Fatal("quit 与 exit 应是同一条记录（别名不是第二条命令）")
	}
	for _, name := range []string{"quit", "exit"} {
		if _, err := s.execCommand(context.Background(), port.Command{Name: name}); err != ErrQuit {
			t.Fatalf("/%s err = %v, want ErrQuit", name, err)
		}
	}
}

// TestSessionCommandsPort Commands() 快照（D103②）：静态在前；动态缀尾按名排序；
// 未带 meta 的动态命令按名生成无描述条目。
func TestSessionCommandsPort(t *testing.T) {
	s := &Session{}
	if got := s.Commands(); len(got) != len(commandTable) {
		t.Fatalf("静态清单 %d 条, want %d", len(got), len(commandTable))
	}
	s.SetDynamicCommands(map[string]CommandHandler{
		"mcp:beta:probe": func(context.Context, []string) (string, error) { return "", nil },
		"mcp:alpha:ask":  func(context.Context, []string) (string, error) { return "", nil },
	}, map[string]port.CommandInfo{
		"mcp:beta:probe": {Names: []string{"mcp:beta:probe"}, Desc: "探测"},
	})
	got := s.Commands()
	if len(got) != len(commandTable)+2 {
		t.Fatalf("清单 %d 条, want %d（静态+2 动态）", len(got), len(commandTable)+2)
	}
	dyn := got[len(commandTable):]
	if dyn[0].Names[0] != "mcp:alpha:ask" || dyn[1].Names[0] != "mcp:beta:probe" {
		t.Fatalf("动态序 = %s, %s", dyn[0].Names[0], dyn[1].Names[0])
	}
	if dyn[0].Desc != "" || dyn[1].Desc != "探测" {
		t.Fatalf("动态描述 = %q / %q", dyn[0].Desc, dyn[1].Desc)
	}
}

// TestCommandsNameSlicesAreCopies 清单里的 Names 是拷贝：UI 顺手改一个名字不该污染注册表。
//
// 表是包级只读量，而清单每帧都会被补全浮层拿走——交底层切片等于把「只读」变成君子协定。
func TestCommandsNameSlicesAreCopies(t *testing.T) {
	s := &Session{}
	got := CommandCatalog() // 静态清单（不经 Session，直接投影）
	for _, ci := range got {
		for i := range ci.Names {
			ci.Names[i] = "改坏了"
		}
	}
	for i, e := range commandTable {
		for _, n := range e.Names {
			if n == "改坏了" {
				t.Fatalf("表里的名字被改写了（记录 %d）", i)
			}
		}
	}
	// 动态命令带 meta 的那条同样要拷贝。
	s.SetDynamicCommands(map[string]CommandHandler{
		"mcp:srv:ask": func(context.Context, []string) (string, error) { return "", nil },
	}, map[string]port.CommandInfo{
		"mcp:srv:ask": {Names: []string{"mcp:srv:ask"}, Desc: "问"},
	})
	s.Commands()
	for _, ci := range s.Commands() {
		if len(ci.Names) > 0 {
			ci.Names[0] = "改坏了"
		}
	}
	s.dynMu.Lock()
	meta := s.dynamicMeta["mcp:srv:ask"]
	s.dynMu.Unlock()
	if meta.Names[0] != "mcp:srv:ask" {
		t.Fatalf("动态命令元数据被改写了: %q", meta.Names[0])
	}
}

// TestHostCommandNamespaceForms 内置命令的两种地址都能用（D358）：主名是 `host:<名>`，
// 裸名是别名；`/help` 只列裸名，把 `host:` 形态留给补全浮层。
func TestHostCommandNamespaceForms(t *testing.T) {
	s, _, _ := newTestSession(t, newMemStore())

	// 清单里两种形态都在，且指向同一条记录（只在静态段出现一次）。
	forms := map[string]int{}
	for _, ci := range s.Commands() {
		for _, n := range ci.Names {
			forms[n]++
		}
	}
	for _, want := range []string{"help", "host:help", "quit", "host:quit"} {
		if forms[want] != 1 {
			t.Fatalf("清单里 %q 出现 %d 次，want 1", want, forms[want])
		}
	}

	// 分派：全名与裸名落到同一条命令。
	bare, err := s.Handle(context.Background(), port.UserInput{Command: &port.Command{Name: "help"}})
	if err != nil {
		t.Fatal(err)
	}
	full, err := s.Handle(context.Background(), port.UserInput{Command: &port.Command{Name: "host:help"}})
	if err != nil {
		t.Fatalf("全名形态没分派到命令: %v", err)
	}
	if bare != full {
		t.Fatal("两种形态的输出不一致（应落到同一条命令）")
	}

	// /help 不列 `host:` 形态：命令表每行都缀一个等价全名只会撑宽版面。
	if strings.Contains(full, "/host:") {
		t.Fatalf("/help 不应列出 host: 形态：\n%s", full)
	}
}

// TestCommandsDedupesStaticNames 动态命令与静态同名时不出第二条：分派是静态优先，
// 补全浮层里列两个看起来一样的东西、选哪个都只走静态那条，是纯粹的噪声。
func TestCommandsDedupesStaticNames(t *testing.T) {
	s := &Session{}
	s.SetDynamicCommands(map[string]CommandHandler{
		"help":   func(context.Context, []string) (string, error) { return "动态 help", nil },
		"custom": func(context.Context, []string) (string, error) { return "", nil },
	}, map[string]port.CommandInfo{
		"help":   {Names: []string{"help"}, Desc: "动态的 help"},
		"custom": {Names: []string{"custom"}, Desc: "自定义"},
	})
	got := s.Commands()
	// 按名字计数而不是按主名：静态条目的主名已是全名 `host:<名>`（D358），裸名只是它的
	// 别名，两种形态都算「这条命令出列了」。
	names := map[string]int{}
	for _, ci := range got {
		for _, n := range ci.Names {
			names[n]++
		}
	}
	if names["help"] != 1 {
		t.Fatalf("/help 出现了 %d 次（静态与动态同名时只该列一次）:\n%v", names["help"], names)
	}
	if names["custom"] != 1 {
		t.Fatalf("不重名的动态命令应照常列出: %v", names)
	}
	// 总量 = 静态 + 1 条（只多了 custom）。
	if len(got) != len(commandTable)+1 {
		t.Fatalf("清单 %d 条, want %d", len(got), len(commandTable)+1)
	}
	// 分派仍是静态优先（动态那条永远轮不到）。
	out, err := s.execCommand(context.Background(), port.Command{Name: "help"})
	if err != nil {
		t.Fatalf("execCommand(help) = %v", err)
	}
	if strings.Contains(out, "动态 help") {
		t.Fatal("同名动态命令抢走了分派")
	}
}

// TestHelpFromCatalog /help 表驱动渲染（D103②）：别名一行、家族尾行、动态逐条列出。
func TestHelpFromCatalog(t *testing.T) {
	s, _, _ := newTestSession(t, newMemStore())
	s.SetDynamicCommands(map[string]CommandHandler{
		"mcp:srv:probe": func(context.Context, []string) (string, error) { return "", nil },
	}, map[string]port.CommandInfo{
		"mcp:srv:probe": {Names: []string{"mcp:srv:probe"}, Desc: "探测一下"},
	})
	out, err := s.Handle(context.Background(), port.UserInput{Command: &port.Command{Name: "help"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"/quit, /exit", i18n.T("cmd.quit.desc"),
		"/edit " + i18n.T("cmd.edit.usage"),
		mcpFamilyLine(),
		"/mcp:srv:probe", "探测一下",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("help 缺 %q:\n%s", want, out)
		}
	}
}

// TestHiddenCommandsLookNonexistent 隐藏 = 不存在（D337：记忆被插件接管时 /memory 退出）：
// 清单里不出现，分派按未知命令报错，交还后原样回来。
func TestHiddenCommandsLookNonexistent(t *testing.T) {
	s := &Session{}
	s.SetHiddenCommands([]string{"memory"})

	// 主名是全名 `host:memory`，裸名在别名里（D358）：按名集合判定，两种形态都认。
	for _, ci := range s.Commands() {
		if hasName(ci.Names, "memory") {
			t.Fatal("隐藏的命令不该出现在清单里")
		}
	}
	if _, err := s.execCommand(context.Background(), port.Command{Name: "memory"}); err == nil ||
		!strings.Contains(err.Error(), "memory") {
		t.Fatalf("隐藏后应按未知命令报错，实际 %v", err)
	}

	s.SetHiddenCommands(nil)
	found := false
	for _, ci := range s.Commands() {
		if hasName(ci.Names, "memory") {
			found = true
		}
	}
	if !found {
		t.Fatal("交还后 /memory 应回来")
	}
}

// hasName 名字集合里有没有这一项（静态条目的主名带 `host:` 前缀，裸名在别名里）。
func hasName(names []string, want string) bool {
	for _, n := range names {
		if n == want {
			return true
		}
	}
	return false
}
