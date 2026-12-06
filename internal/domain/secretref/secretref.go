// Package secretref 解析命令里的密钥引用。
//
// 语法是 @@secret:NAME@@：首尾双分隔符把引用和普通文本分开，NAME 沿用密钥库的
// 键名规则（与 config 的 secret:NAME 共用名字空间）。选 @@ 是因为 sh 和 cmd 都
// 把它当普通字符，绕开了 ${VAR} 与 %VAR% 两种原生展开语法，而模型写命令、URL、
// 模板时极少自然产出这个序列。
//
// 非法引用当普通文本：名字不合规、没有闭合的序列一律不替换也不报错——否则模型
// 写 grep "@@secret:" . 会误伤自己。只有「看起来合法但用不了」才报错：取不到值、
// 引用位置在单引号内（POSIX）、不在双引号内（Windows）、值含禁区字符。
//
// 本包只做文本处理，不碰 IO：真值由调用方经 Getter 提供，取到的值只出现在返回
// 结果里，不进日志、不进错误串。
//
// 出错时返回零值结果：不做半截替换，调用方拿到错误就整条不执行。
package secretref

import (
	"context"
	"fmt"
	"runtime"
	"strings"
)

// Open 与 Close 是引用语法的首尾标记。
const (
	Open  = "@@secret:"
	Close = "@@"
)

// MaxNameLen 引用名长度上限，与密钥库写入规则一致（字节）。
const MaxNameLen = 128

// Style 引用所在的上下文：决定转义档与位置约束。
type Style int

const (
	// StylePOSIX 是 sh -c 的命令行：单引号内无法安全替换，其余位置都成立。
	StylePOSIX Style = iota
	// StyleWindows 是 cmd 的行内命令：走环境变量通道，引用必须在双引号内。
	StyleWindows
	// StyleArgv 是不经 shell 的参数数组：没有引号语义，值原样放进去。
	StyleArgv
)

// PlatformStyle 本机命令行所在的 shell 方言：命令行走哪个 shell 就用哪套转义。
//
// 只区分两类：Windows 是 cmd，其余按 POSIX 处理（argv 通道与平台无关，不在此列）。
func PlatformStyle() Style {
	if runtime.GOOS == "windows" {
		return StyleWindows
	}
	return StylePOSIX
}

// Getter 按名取真值。返回错误表示这个名字用不了（不存在，或未开放给模型）。
// 错误串由调用方产出，本包只转述，不读它的内容。
type Getter func(ctx context.Context, name string) (string, error)

// Piece 文本的一段：Name 非空是引用，否则是字面量（Text 为原文）。
// Quoted 表示引用出现在双引号内——POSIX 靠它选转义档，Windows 靠它在扫描
// 阶段判合法性（不合法直接报错，不会走到渲染）。
type Piece struct {
	Name   string
	Text   string
	Quoted bool
}

// Line 拼装好的命令行。
type Line struct {
	Text  string
	Names []string          // 实际用到的名字，去重、按出现顺序；给确认面与日志
	Env   map[string]string // Windows 内联通道要追加的环境变量；POSIX 下为 nil
}

// Argv 拼装好的参数数组。
type Argv struct {
	Args  []string
	Names []string
}

// Pieces 把文本切成字面量与引用片段，同时按风格校验引用位置。
//
// 引号状态机与合法性判定只在这里有一份：三条通道共用，行为不会各自漂移。
func Pieces(text string, style Style) ([]Piece, error) {
	var (
		out []Piece
		b   strings.Builder
		q   quoteState
		i   int
	)
	flush := func() {
		if b.Len() > 0 {
			out = append(out, Piece{Text: b.String()})
			b.Reset()
		}
	}
	for i < len(text) {
		if style != StyleArgv {
			if nq, w := stepQuote(text, i, style, q); w > 0 {
				b.WriteString(text[i : i+w])
				q = nq
				i += w
				continue
			}
		}
		if name, w, ok := parseRef(text[i:]); ok {
			if err := positionOK(style, q, name); err != nil {
				return nil, err
			}
			flush()
			out = append(out, Piece{Name: name, Quoted: q == quoteDouble})
			i += w
			continue
		}
		b.WriteByte(text[i])
		i++
	}
	flush()
	return out, nil
}

// ResolveLine 处理一条 shell 命令行：扫描、取真值、按风格转义、替换。
func ResolveLine(ctx context.Context, line string, style Style, get Getter) (Line, error) {
	pieces, err := Pieces(line, style)
	if err != nil {
		return Line{}, err
	}
	return RenderLine(ctx, pieces, style, get)
}

// RenderLine 拼装 Pieces 的结果。分两步是为了让语法检查不依赖取值：
// 位置不合法的引用在扫描阶段就报错，不会先触发一次读库。
func RenderLine(ctx context.Context, pieces []Piece, style Style, get Getter) (Line, error) {
	l := &lookup{ctx: ctx, get: get, values: map[string]string{}}
	var b strings.Builder
	env := map[string]string{}
	envKeys := map[string]string{}
	var envSeq int
	for _, p := range pieces {
		if p.Name == "" {
			b.WriteString(p.Text)
			continue
		}
		v, err := l.value(p.Name, style)
		if err != nil {
			return Line{}, err
		}
		if style == StyleWindows {
			key, ok := envKeys[p.Name]
			if !ok {
				envSeq++
				key = fmt.Sprintf("AQ_%d", envSeq)
				envKeys[p.Name] = key
				env[key] = v
			}
			b.WriteString("%" + key + "%")
			continue
		}
		if p.Quoted {
			b.WriteString(escapeDouble(v))
			continue
		}
		b.WriteString(escapeSingle(v))
	}
	out := Line{Text: b.String(), Names: l.names}
	if len(env) > 0 {
		out.Env = env
	}
	return out, nil
}

// ResolveArgv 处理参数数组：每个元素单独扫描，真值原样放入，不加引号。
func ResolveArgv(ctx context.Context, args []string, get Getter) (Argv, error) {
	l := &lookup{ctx: ctx, get: get, values: map[string]string{}}
	out := make([]string, 0, len(args))
	var b strings.Builder
	for _, arg := range args {
		pieces, err := Pieces(arg, StyleArgv)
		if err != nil {
			return Argv{}, err
		}
		b.Reset()
		for _, p := range pieces {
			if p.Name == "" {
				b.WriteString(p.Text)
				continue
			}
			v, err := l.value(p.Name, StyleArgv)
			if err != nil {
				return Argv{}, err
			}
			// argv 不过 shell，值里的分号、$() 都只是字符：原样放。
			b.WriteString(v)
		}
		out = append(out, b.String())
	}
	return Argv{Args: out, Names: l.names}, nil
}

// HasRef 报告文本里是否含一个语法完整、名字合规的引用。
//
// 给调用方做「这里有没有引用」的快速判断（比如决定要不要读库、要不要进确认面），
// 不用于替换——它不检查引用位置是否合法，那条留给 Pieces。
func HasRef(text string) bool {
	for from := 0; from < len(text); {
		j := strings.Index(text[from:], Open)
		if j < 0 {
			return false
		}
		if _, _, ok := parseRef(text[from+j:]); ok {
			return true
		}
		from += j + 1
	}
	return false
}

// lookup 一次解析内的取值缓存：同名多处只读一次库，名字按首次出现顺序记下。
type lookup struct {
	ctx    context.Context
	get    Getter
	values map[string]string
	names  []string
}

func (l *lookup) value(name string, style Style) (string, error) {
	if v, ok := l.values[name]; ok {
		return v, nil
	}
	if l.get == nil {
		return "", &Error{Name: name, Reason: ReasonMissing}
	}
	v, err := l.get(l.ctx, name)
	if err != nil {
		return "", &Error{Name: name, Reason: ReasonMissing, Err: err}
	}
	if detail, bad := valueBad(v, style); bad {
		return "", &Error{Name: name, Reason: ReasonValue, Detail: detail}
	}
	l.values[name] = v
	l.names = append(l.names, name)
	return v, nil
}

// valueBad 值与平台的硬约束：违反即整条拒绝，不尝试修补。
//
// 三条通道共用同一套禁区，包括 argv——同一引用在三条通道上表现一致，多行值请走
// env 对象，那里没有 shell 解析也就不受这些限制。
func valueBad(v string, style Style) (string, bool) {
	if strings.IndexByte(v, 0) >= 0 {
		return "NUL", true
	}
	if strings.ContainsAny(v, "\r\n") {
		return "a line break", true
	}
	if style == StyleWindows && strings.IndexByte(v, '"') >= 0 {
		return "a double quote", true
	}
	return "", false
}

// escapeSingle 裸上下文与命令位置：单引号包裹，值内的单引号按 '\” 折出。
//
// 单引号里除单引号本身没有任何字符需要转义，所以这是唯一对任意值都成立的包装。
func escapeSingle(v string) string {
	if !strings.ContainsRune(v, '\'') {
		return "'" + v + "'"
	}
	return "'" + strings.ReplaceAll(v, "'", `'\''`) + "'"
}

// escapeDouble 双引号内：不加外层引号，只把 shell 在双引号里仍会解释的四个
// 字符转义。这里不能沿用 escapeSingle——那会把引号变成值的一部分
// （"a@@ref@@" 换成 "a'v'" 时，shell 拿到的是 a'v' 而不是 av）。
func escapeDouble(v string) string {
	var b strings.Builder
	b.Grow(len(v) + 8)
	for i := 0; i < len(v); i++ {
		switch v[i] {
		case '\\', '"', '$', '`':
			b.WriteByte('\\')
		}
		b.WriteByte(v[i])
	}
	return b.String()
}

// parseRef 从以 Open 开头的文本解析一个引用：名字、总宽度、是否成立。
//
// 不成立的两种情形都当普通文本继续扫描：没有闭合的 @@，或名字不合规。
// 名字里若含 @@ 会被提前截断（那正是闭合符），实际取到的是前一段——这是语法
// 的边界，密钥库允许 @ 但引用语法表达不了这种名字，写入侧不会产生它。
func parseRef(s string) (string, int, bool) {
	if !strings.HasPrefix(s, Open) {
		return "", 0, false
	}
	body := s[len(Open):]
	n := strings.Index(body, Close)
	if n < 0 {
		return "", 0, false
	}
	name := body[:n]
	if !ValidName(name) {
		return "", 0, false
	}
	return name, len(Open) + n + len(Close), true
}

// positionOK 引用位置按风格的硬约束。
func positionOK(style Style, q quoteState, name string) error {
	switch {
	case style == StylePOSIX && q == quoteSingle:
		// 单引号里无法插入任何被 shell 解释的东西：替换只会让引号错配。
		return &Error{Name: name, Reason: ReasonQuoted}
	case style == StyleWindows && q != quoteDouble:
		// Windows 走 %AQ_n% 展开，展开结果不再二次转义：& 只在引号内安全，
		// 所以引用必须整个落在双引号里。
		return &Error{Name: name, Reason: ReasonUnquoted}
	}
	return nil
}

// quoteState shell 引号状态（只关心「引用出现时在不在引号里」）。
type quoteState int

const (
	quoteNone quoteState = iota
	quoteSingle
	quoteDouble
)

// stepQuote 处理一个影响引号状态的字节：返回新状态与消耗的宽度，0 表示不是
// 引号相关字符（交给引用解析或原样抄写）。
//
// 两套规则按各自平台的真实语义写，不做「大致差不多」的合并：误判引号状态会
// 把一个合法命令判成非法。
func stepQuote(s string, i int, style Style, q quoteState) (quoteState, int) {
	c := s[i]
	if style == StyleWindows {
		switch c {
		case '^':
			// cmd 的转义符只在引号外生效；引号内它是字面量。
			if q == quoteNone && i+1 < len(s) {
				return q, 2
			}
			return q, 1
		case '"':
			// "" 在引号内表示字面引号：翻转两次回到原状态，等价。
			if q == quoteDouble {
				return quoteNone, 1
			}
			return quoteDouble, 1
		}
		return q, 0
	}
	switch c {
	case '\'':
		if q == quoteDouble {
			return q, 1 // 双引号内的单引号是字面量
		}
		if q == quoteSingle {
			return quoteNone, 1
		}
		return quoteSingle, 1
	case '"':
		if q == quoteSingle {
			return q, 1 // 单引号内的一切都是字面量
		}
		if q == quoteDouble {
			return quoteNone, 1
		}
		return quoteDouble, 1
	case '\\':
		switch q {
		case quoteSingle:
			return q, 1 // 单引号内反斜杠是字面量
		case quoteDouble:
			// 双引号内反斜杠只对 $ ` " \ 和换行有转义效果，其余保留字面反斜杠。
			if i+1 < len(s) && strings.IndexByte("$`\"\\\n", s[i+1]) >= 0 {
				return q, 2
			}
			return q, 1
		default:
			if i+1 < len(s) {
				return q, 2
			}
			return q, 1
		}
	}
	return q, 0
}

// Collect 文本里全部语法合法引用的名字，去重、按首次出现顺序。
//
// 不判位置、不取值、不报错：给确认面列「这次会用到哪些密钥」用，非法引用
// （未闭合、名字不合规）在那里只是普通文本，不必让用户看见一条用不上的名字。
func Collect(text string) []string {
	var (
		names []string
		seen  map[string]bool
	)
	for from := 0; from < len(text); {
		j := strings.Index(text[from:], Open)
		if j < 0 {
			return names
		}
		if name, w, ok := parseRef(text[from+j:]); ok {
			if !seen[name] {
				if seen == nil {
					seen = make(map[string]bool, 4)
				}
				seen[name] = true
				names = append(names, name)
			}
			from += j + w
			continue
		}
		from += j + 1
	}
	return names
}

// NameReason 名字不合规的原因。与密钥库写入规则一一对应。
type NameReason string

const (
	NameEmpty   NameReason = "empty"
	NameSpace   NameReason = "space"
	NameTooLong NameReason = "too_long"
	NameChars   NameReason = "chars"
	NameControl NameReason = "control"
)

// NameError 名字不合规。Limit 只在 NameTooLong 时有意义。
type NameError struct {
	Name   string
	Reason NameReason
	Limit  int
}

func (e *NameError) Error() string {
	switch e.Reason {
	case NameEmpty:
		return "secret name is empty"
	case NameSpace:
		return fmt.Sprintf("secret name %q has leading or trailing space", e.Name)
	case NameTooLong:
		return fmt.Sprintf("secret name is longer than %d bytes", e.Limit)
	case NameChars:
		return fmt.Sprintf("secret name %q contains a colon or whitespace", e.Name)
	}
	return fmt.Sprintf("secret name %q contains a control character", e.Name)
}

// CheckName 键名约束：非空、无首尾空白、无控制字符、无 :（会和 secret: 前缀
// 读混）、长度不超 MaxNameLen。与密钥库的写入规则同源——这里改，写入侧跟着变。
func CheckName(name string) *NameError {
	switch {
	case name == "":
		return &NameError{Reason: NameEmpty}
	case name != strings.TrimSpace(name):
		return &NameError{Name: name, Reason: NameSpace}
	case len(name) > MaxNameLen:
		return &NameError{Name: name, Reason: NameTooLong, Limit: MaxNameLen}
	}
	if strings.ContainsAny(name, ": \t\r\n") {
		// 空白在这里就够：首尾已被上面挡掉，剩下的都是夹在中间。
		return &NameError{Name: name, Reason: NameChars}
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return &NameError{Name: name, Reason: NameControl}
		}
	}
	return nil
}

// ValidName 名字能否当引用用。
func ValidName(name string) bool { return CheckName(name) == nil }

// Reason 引用用不了的原因。
type Reason string

const (
	// ReasonQuoted POSIX 单引号内，替换会错配引号。
	ReasonQuoted Reason = "quoted"
	// ReasonUnquoted Windows 不在双引号内，值里的 & 会断命令。
	ReasonUnquoted Reason = "unquoted"
	// ReasonMissing 取不到值：不存在，或未开放给模型。
	ReasonMissing Reason = "missing"
	// ReasonValue 值含当前平台过不去的字符。
	ReasonValue Reason = "value"
)

// Error 一条引用用不了。只带名字与原因：值不进错误串。
type Error struct {
	Name   string
	Reason Reason
	Detail string // ReasonValue 时指出是哪个字符
	Err    error  // ReasonMissing 时保留底层原因（它也不含值）
}

func (e *Error) Error() string {
	switch e.Reason {
	case ReasonQuoted:
		return fmt.Sprintf("secret %q is inside single quotes, where a value cannot be substituted safely; move the reference into double quotes or pass it through env", e.Name)
	case ReasonUnquoted:
		return fmt.Sprintf("secret %q must sit inside double quotes on Windows, otherwise characters in the value would break the command", e.Name)
	case ReasonMissing:
		return fmt.Sprintf("secret %q is not usable: it does not exist, or it is not enabled for the model", e.Name)
	case ReasonValue:
		return fmt.Sprintf("secret %q contains %s, which cannot be passed on this platform", e.Name, e.Detail)
	}
	return fmt.Sprintf("secret %q cannot be used", e.Name)
}

// Unwrap 保住底层错误链（取用失败的具体原因）。
func (e *Error) Unwrap() error { return e.Err }

// Is 让调用方按原因判断，不必解析错误串。
func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	if !ok {
		return false
	}
	return t.Reason == e.Reason
}

// 常用哨兵：errors.Is(err, secretref.ErrQuoted) 等。名字统一以 Err 开头。
var (
	ErrQuoted   error = &Error{Reason: ReasonQuoted}
	ErrUnquoted error = &Error{Reason: ReasonUnquoted}
	ErrMissing  error = &Error{Reason: ReasonMissing}
	ErrValue    error = &Error{Reason: ReasonValue}
)
