package secretref

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// getter 从固定表取值，记录被查过的名字（用来断言同名的取值次数）。
func getter(m map[string]string, calls *[]string) Getter {
	return func(_ context.Context, name string) (string, error) {
		if calls != nil {
			*calls = append(*calls, name)
		}
		v, ok := m[name]
		if !ok {
			return "", errors.New("no such secret")
		}
		return v, nil
	}
}

func mustLine(t *testing.T, line string, style Style, m map[string]string) Line {
	t.Helper()
	got, err := ResolveLine(context.Background(), line, style, getter(m, nil))
	if err != nil {
		t.Fatalf("ResolveLine(%q) 报错：%v", line, err)
	}
	return got
}

// TestNoReferenceUnchanged 没有引用时逐字节不变，也不读库。
//
// 这条是「零变化」的底线：绝大多数命令不含引用，它们必须走得和加引用之前
// 完全一样，连 Env 都不能多出来一个空 map。
func TestNoReferenceUnchanged(t *testing.T) {
	line := `printf '%s\n' "a b" && echo $HOME`
	var calls []string
	got, err := ResolveLine(context.Background(), line, StylePOSIX, getter(map[string]string{"K": "v"}, &calls))
	if err != nil {
		t.Fatalf("报错：%v", err)
	}
	if got.Text != line {
		t.Fatalf("文本变了：%q", got.Text)
	}
	if len(got.Names) != 0 || got.Env != nil {
		t.Fatalf("不该有名字或环境变量：%+v", got)
	}
	if len(calls) != 0 {
		t.Fatalf("没有引用却读了库：%v", calls)
	}
}

// TestPlainSubstitution 裸上下文：单引号包裹。
func TestPlainSubstitution(t *testing.T) {
	got := mustLine(t, `curl -H "X: @@secret:KEY@@" https://x`, StylePOSIX, map[string]string{"KEY": "sk-1"})
	// 这条在双引号内，走另一档；先锁裸上下文那档。
	plain := mustLine(t, `echo @@secret:KEY@@`, StylePOSIX, map[string]string{"KEY": "sk-1"})
	if plain.Text != `echo 'sk-1'` {
		t.Fatalf("裸上下文 = %q", plain.Text)
	}
	if len(plain.Names) != 1 || plain.Names[0] != "KEY" {
		t.Fatalf("名字 = %v", plain.Names)
	}
	_ = got
}

// TestSingleQuoteEscaped 值里的单引号按 '\” 折出，命令语义不被破坏。
func TestSingleQuoteEscaped(t *testing.T) {
	got := mustLine(t, `echo @@secret:KEY@@`, StylePOSIX, map[string]string{"KEY": "a'b"})
	if got.Text != `echo 'a'\''b'` {
		t.Fatalf("转义 = %q", got.Text)
	}
}

// TestDoubleQuotedContext 双引号内不套外层引号，只转义 shell 仍会解释的字符。
//
// 这里若沿用单引号那档，shell 拿到的是带引号的值（"a'sk-1'"），不是真值——
// 所以两档必须分开。
func TestDoubleQuotedContext(t *testing.T) {
	got := mustLine(t, `curl -H "Authorization: Bearer @@secret:KEY@@" https://x`, StylePOSIX,
		map[string]string{"KEY": `sk-${HOME}$x"y\z`})
	want := `curl -H "Authorization: Bearer sk-\${HOME}\$x\"y\\z" https://x`
	if got.Text != want {
		t.Fatalf("转义 = %q\nwant %q", got.Text, want)
	}
}

// TestSingleQuotedRefused POSIX 单引号内无法安全替换：整条拒，并说明往哪改。
func TestSingleQuotedRefused(t *testing.T) {
	_, err := ResolveLine(context.Background(), `echo '@@secret:KEY@@'`, StylePOSIX,
		getter(map[string]string{"KEY": "s3cret-value"}, nil))
	if !errors.Is(err, ErrQuoted) {
		t.Fatalf("错误 = %v, want ErrQuoted", err)
	}
	var e *Error
	if !errors.As(err, &e) || e.Name != "KEY" {
		t.Fatalf("错误没点名：%v", err)
	}
	if strings.Contains(err.Error(), "s3cret-value") {
		t.Fatalf("错误串里带出了值：%v", err)
	}
}

// TestBackslashEscapedQuote POSIX 裸上下文的反斜杠转义要让状态机认出 `\'` 是字面引号，
// 后面那个引用仍在裸上下文。
func TestBackslashEscapedQuote(t *testing.T) {
	got := mustLine(t, `echo \'x @@secret:KEY@@`, StylePOSIX, map[string]string{"KEY": "v"})
	if got.Text != `echo \'x 'v'` {
		t.Fatalf("= %q", got.Text)
	}
}

// TestDoubleQuoteContextAfterEscapedQuote 双引号内的 `\"` 不结束引号。
func TestDoubleQuoteContextAfterEscapedQuote(t *testing.T) {
	got := mustLine(t, `echo "a\"b @@secret:KEY@@"`, StylePOSIX, map[string]string{"KEY": `$x`})
	if got.Text != `echo "a\"b \$x"` {
		t.Fatalf("= %q", got.Text)
	}
}

// TestUnclosedIsPlainText 没有闭合的序列原样留下，不报错：模型写 grep 不能误伤。
func TestUnclosedIsPlainText(t *testing.T) {
	for _, line := range []string{
		`grep "@@secret:" .`,
		`echo @@secret:KEY`,
		`echo '@@secret:KEY'`,
	} {
		got := mustLine(t, line, StylePOSIX, map[string]string{"KEY": "v"})
		if got.Text != line {
			t.Fatalf("%q 被改了：%q", line, got.Text)
		}
	}
}

// TestIllegalNameIsPlainText 名字不合规（含空格、冒号、空）一律当普通文本。
func TestIllegalNameIsPlainText(t *testing.T) {
	for _, line := range []string{
		`echo @@secret:@@`,
		`echo @@secret:A B@@`,
		`echo @@secret:a:b@@`,
	} {
		var calls []string
		got, err := ResolveLine(context.Background(), line, StylePOSIX, getter(nil, &calls))
		if err != nil {
			t.Fatalf("%q 报错：%v", line, err)
		}
		if got.Text != line {
			t.Fatalf("%q 被改了：%q", line, got.Text)
		}
		if len(calls) != 0 {
			t.Fatalf("%q 不该读库：%v", line, calls)
		}
	}
}

// TestMissingRef 取不到就整条拒，不做半截替换。
func TestMissingRef(t *testing.T) {
	got, err := ResolveLine(context.Background(), `echo a@@secret:NOPE@@b`, StylePOSIX, getter(nil, nil))
	if !errors.Is(err, ErrMissing) {
		t.Fatalf("错误 = %v, want ErrMissing", err)
	}
	if got.Text != "" {
		t.Fatalf("出错还返回了半截结果：%q", got.Text)
	}
}

// TestSameNameReadOnce 同名多处只读一次库，名字去重。
func TestSameNameReadOnce(t *testing.T) {
	var calls []string
	got, err := ResolveLine(context.Background(), `echo @@secret:K@@ @@secret:K@@`, StylePOSIX,
		getter(map[string]string{"K": "v"}, &calls))
	if err != nil {
		t.Fatalf("报错：%v", err)
	}
	if len(calls) != 1 {
		t.Fatalf("读了 %d 次：%v", len(calls), calls)
	}
	if len(got.Names) != 1 {
		t.Fatalf("名字 = %v", got.Names)
	}
	if got.Text != `echo 'v' 'v'` {
		t.Fatalf("= %q", got.Text)
	}
}

// TestNamesKeepOrder 多个名字按首次出现顺序给，确认面照着念。
func TestNamesKeepOrder(t *testing.T) {
	got := mustLine(t, `echo @@secret:B@@ @@secret:A@@ @@secret:B@@`, StylePOSIX,
		map[string]string{"A": "1", "B": "2"})
	if strings.Join(got.Names, ",") != "B,A" {
		t.Fatalf("名字 = %v", got.Names)
	}
}

// TestValueHardChars 值与平台的硬约束：违反即拒，不尝试修补。
//
// 每条都给了位置合法的写法：位置检查先于取值，裸的 Windows 引用会先报
// ErrUnquoted，测不到值这一层。
func TestValueHardChars(t *testing.T) {
	cases := []struct {
		name  string
		line  string
		value string
		style Style
	}{
		{"NUL", `echo @@secret:K@@`, "a\x00b", StylePOSIX},
		{"换行", `echo @@secret:K@@`, "a\nb", StylePOSIX},
		{"回车", `echo "@@secret:K@@"`, "a\rb", StylePOSIX},
		{"Windows 双引号", `echo "@@secret:K@@"`, `a"b`, StyleWindows},
	}
	for _, c := range cases {
		_, err := ResolveLine(context.Background(), c.line, c.style,
			getter(map[string]string{"K": c.value}, nil))
		if !errors.Is(err, ErrValue) {
			t.Fatalf("%s: 错误 = %v, want ErrValue", c.name, err)
		}
	}
	if _, err := ResolveArgv(context.Background(), []string{"a", "@@secret:K@@"},
		getter(map[string]string{"K": "x\x00y"}, nil)); !errors.Is(err, ErrValue) {
		t.Fatalf("argv NUL: 错误 = %v", err)
	}
	if _, err := ResolveArgv(context.Background(), []string{"a", "@@secret:K@@"},
		getter(map[string]string{"K": "x\ny"}, nil)); !errors.Is(err, ErrValue) {
		t.Fatalf("argv 换行: 错误 = %v", err)
	}
}

// TestWindowsNeedsDoubleQuotes Windows 走环境变量展开，裸引用会让值里的 & 断命令。
func TestWindowsNeedsDoubleQuotes(t *testing.T) {
	_, err := ResolveLine(context.Background(), `curl @@secret:KEY@@`, StyleWindows,
		getter(map[string]string{"KEY": "a&b"}, nil))
	if !errors.Is(err, ErrUnquoted) {
		t.Fatalf("错误 = %v, want ErrUnquoted", err)
	}
}

// TestWindowsEnvChannel 双引号内换成 %AQ_n%，真值走 Env；值里的 & 在引号内安全。
func TestWindowsEnvChannel(t *testing.T) {
	got := mustLine(t, `curl -H "X: @@secret:KEY@@" https://x`, StyleWindows,
		map[string]string{"KEY": `a&b`})
	if got.Text != `curl -H "X: %AQ_1%" https://x` {
		t.Fatalf("= %q", got.Text)
	}
	if got.Env["AQ_1"] != `a&b` {
		t.Fatalf("Env = %v", got.Env)
	}
}

// TestWindowsSharesVariable 同一个名字多处只占一个变量。
func TestWindowsSharesVariable(t *testing.T) {
	got := mustLine(t, `echo "@@secret:A@@" "@@secret:B@@" "@@secret:A@@"`, StyleWindows,
		map[string]string{"A": "1", "B": "2"})
	if got.Text != `echo "%AQ_1%" "%AQ_2%" "%AQ_1%"` {
		t.Fatalf("= %q", got.Text)
	}
	if len(got.Env) != 2 {
		t.Fatalf("Env = %v", got.Env)
	}
}

// TestWindowsCaretIsLiteral 引号外的 `^"` 是字面引号，不切状态：引用仍在裸上下文。
func TestWindowsCaretIsLiteral(t *testing.T) {
	_, err := ResolveLine(context.Background(), `echo ^"@@secret:K@@`, StyleWindows,
		getter(map[string]string{"K": "v"}, nil))
	if !errors.Is(err, ErrUnquoted) {
		t.Fatalf("错误 = %v, want ErrUnquoted", err)
	}
}

// TestArgvNoQuoteSemantics argv 不经 shell：引号只是字符，值原样放入。
func TestArgvNoQuoteSemantics(t *testing.T) {
	got, err := ResolveArgv(context.Background(),
		[]string{"-H", `Authorization: Bearer @@secret:K@@`, `'@@secret:K@@'`},
		getter(map[string]string{"K": `a;b$(id)`}, nil))
	if err != nil {
		t.Fatalf("报错：%v", err)
	}
	want := []string{"-H", `Authorization: Bearer a;b$(id)`, `'a;b$(id)'`}
	if len(got.Args) != len(want) {
		t.Fatalf("参数个数 = %d", len(got.Args))
	}
	for i := range want {
		if got.Args[i] != want[i] {
			t.Fatalf("第 %d 个 = %q, want %q", i, got.Args[i], want[i])
		}
	}
	if len(got.Names) != 1 || got.Names[0] != "K" {
		t.Fatalf("名字 = %v", got.Names)
	}
}

// TestArgvKeepsEmptyArgs 空字符串参数原样保留（argv 里它有语义）。
func TestArgvKeepsEmptyArgs(t *testing.T) {
	got, err := ResolveArgv(context.Background(), []string{"", "x"}, getter(nil, nil))
	if err != nil {
		t.Fatalf("报错：%v", err)
	}
	if len(got.Args) != 2 || got.Args[0] != "" || got.Args[1] != "x" {
		t.Fatalf("argv = %#v", got.Args)
	}
}

// TestValueNotReexpanded 值里自带引用序列不被二次展开：单次扫描，不是循环替换。
func TestValueNotReexpanded(t *testing.T) {
	got := mustLine(t, `echo @@secret:K@@`, StylePOSIX, map[string]string{
		"K":     `@@secret:OTHER@@`,
		"OTHER": "leak",
	})
	if got.Text != `echo '@@secret:OTHER@@'` {
		t.Fatalf("= %q", got.Text)
	}
	if len(got.Names) != 1 || got.Names[0] != "K" {
		t.Fatalf("名字 = %v", got.Names)
	}
}

// TestHasRef 快速判断：只认语法完整且名字合规的引用。
func TestHasRef(t *testing.T) {
	cases := map[string]bool{
		`echo @@secret:K@@`:        true,
		`echo @@secret:K`:          false,
		`echo @@secret:@@`:         false,
		`echo @@secret:A B@@`:      false,
		`echo plain`:               false,
		`@@secret:K@@@@secret:L@@`: true,
	}
	for text, want := range cases {
		if got := HasRef(text); got != want {
			t.Fatalf("HasRef(%q) = %v, want %v", text, got, want)
		}
	}
}

// TestPiecesLiteralOnly 纯文本切成一条字面量，不再细分。
func TestPiecesLiteralOnly(t *testing.T) {
	pieces, err := Pieces("echo hi", StylePOSIX)
	if err != nil {
		t.Fatalf("报错：%v", err)
	}
	if len(pieces) != 1 || pieces[0].Name != "" || pieces[0].Text != "echo hi" {
		t.Fatalf("pieces = %+v", pieces)
	}
}

// TestPiecesSplitsAroundRef 引用两侧的字面量各自成段，引号字符留在字面量里。
func TestPiecesSplitsAroundRef(t *testing.T) {
	pieces, err := Pieces(`a"@@secret:K@@"b`, StylePOSIX)
	if err != nil {
		t.Fatalf("报错：%v", err)
	}
	if len(pieces) != 3 {
		t.Fatalf("pieces = %+v", pieces)
	}
	if pieces[0].Text != `a"` || pieces[1].Name != "K" || !pieces[1].Quoted || pieces[2].Text != `"b` {
		t.Fatalf("pieces = %+v", pieces)
	}
}

// TestPiecesRejectsBeforeReading 位置不合法在扫描阶段就报错，不先读库。
func TestPiecesRejectsBeforeReading(t *testing.T) {
	var calls []string
	_, err := Pieces(`'@@secret:K@@'`, StylePOSIX)
	if !errors.Is(err, ErrQuoted) {
		t.Fatalf("错误 = %v", err)
	}
	if len(calls) != 0 {
		t.Fatalf("扫描阶段读了库：%v", calls)
	}
}

// TestCheckName 键名规则与密钥库写入侧同源。
func TestCheckName(t *testing.T) {
	ok := []string{"AQUARIUS_OPENAI_KEY", "m/some-slug", "中文名", "a.b_c-d"}
	for _, name := range ok {
		if err := CheckName(name); err != nil {
			t.Fatalf("%q 应合法：%v", name, err)
		}
	}
	bad := []struct {
		name   string
		reason NameReason
	}{
		{"", NameEmpty},
		{" a", NameSpace},
		{"a ", NameSpace},
		{strings.Repeat("x", MaxNameLen+1), NameTooLong},
		{"a:b", NameChars},
		{"a b", NameChars},
		{"a\tb", NameChars},
		{"a\x01b", NameControl},
		{"a\x7fb", NameControl},
	}
	for _, c := range bad {
		e := CheckName(c.name)
		if e == nil {
			t.Fatalf("%q 应被拒", c.name)
		}
		if e.Reason != c.reason {
			t.Fatalf("%q 原因 = %s, want %s", c.name, e.Reason, c.reason)
		}
	}
	// 边界：恰好 MaxNameLen 合法。
	if err := CheckName(strings.Repeat("x", MaxNameLen)); err != nil {
		t.Fatalf("边界长度应合法：%v", err)
	}
}

// TestErrorIsByReason 调用方按原因判断，不解析错误串。
func TestErrorIsByReason(t *testing.T) {
	err := &Error{Name: "K", Reason: ReasonValue, Detail: "NUL"}
	if !errors.Is(err, ErrValue) {
		t.Fatalf("ErrValue 未匹配")
	}
	if errors.Is(err, ErrMissing) {
		t.Fatalf("原因串了")
	}
	if !strings.Contains(err.Error(), "K") {
		t.Fatalf("错误串缺席名字：%v", err)
	}
}

// TestUnwrapKeepsCause 取用失败保留底层原因（它也不含值）。
func TestUnwrapKeepsCause(t *testing.T) {
	cause := errors.New("store closed")
	_, err := ResolveLine(context.Background(), `echo @@secret:K@@`, StylePOSIX,
		func(context.Context, string) (string, error) { return "", cause })
	if !errors.Is(err, cause) {
		t.Fatalf("底层原因丢了：%v", err)
	}
}
