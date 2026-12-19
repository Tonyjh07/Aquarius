// Package perm 定义权限等级与免确认矩阵的纯函数策略（§9 / D22）。
//
// 两列分工、互不叠加（D22）：
//   - 文件类操作只看路径格：读全等级免确认；写看该格是否 rw（r 格写入 = 矩阵外 → 逐次确认）。
//   - 执行类工具只看工具列：Risk=Safe 免确认；Risk=Confirm 仅 full-access 免、其余逐次确认。
//   - 矩阵格 = 免确认范围；矩阵外一律 ask（Confirmer），无 deny 出口。
//
// 本包是领域级纯规则：零 IO、零端口依赖；执行接入在 adapter/toolrun（D25），
// 展示（/permission）与配置（config permissions.level）消费本包。
package perm

import (
	"errors"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
)

// Level 权限等级（config permissions.level 的合法取值）。
type Level string

const (
	// AlwaysAsk 任何工具调用都逐次确认（读、写、Safe 工具一律 ask），唯一的例外是
	// Risk=Inert 的会话内动作（think/sleep/ask_user）；同时忽略例外表，不可「以后都允许」。
	AlwaysAsk Level = "always-ask"
	// ReadOnly 特权目录 r、其他目录 r、工具 Confirm 逐次——读全免、写全要确认。
	ReadOnly Level = "read-only"
	// Strict 特权目录 rw、其他目录 r、工具 Confirm 逐次（默认，D22）。
	Strict Level = "strict"
	// Permissive 特权目录 rw、其他目录 rw、工具 Confirm 逐次。
	Permissive Level = "permissive"
	// FullAccess 全部 rw、工具全免确认。
	FullAccess Level = "full-access"
)

// DefaultLevel 首次/未配置时的默认等级（D22）。
const DefaultLevel = Strict

// Levels 全部合法等级（供 /permission 展示与校验），声明顺序从最严到最宽
// （Rank/Narrower 与 permissions.max 上限裁决依赖这个顺序）。
var Levels = []Level{AlwaysAsk, ReadOnly, Strict, Permissive, FullAccess}

// Parse 解析等级名（大小写不敏感、去首尾空白）。
func Parse(s string) (Level, error) {
	v := Level(strings.ToLower(strings.TrimSpace(s)))
	for _, l := range Levels {
		if v == l {
			return l, nil
		}
	}
	return "", errors.New(i18n.Tf("perm.err.unknown_level", "level", s))
}

// String 实现 fmt.Stringer。
func (l Level) String() string { return string(l) }

// Rank 档位的宽窄序号（Levels 下标，越大越宽）；词表外的值返回 -1。
//
// 部署上限的裁决要比较两个档位谁更宽，而这个比较不能靠字符串——`perm.Levels` 的
// 声明顺序就是「从最严到最宽」，把它变成函数，比较规则就只有一处。
func Rank(l Level) int {
	for i, x := range Levels {
		if x == l {
			return i
		}
	}
	return -1
}

// Narrower 取两个档位里更严的那个（上限裁决用）。任一侧不认识时取另一侧；
// 两侧都不认识返回 DefaultLevel——宁可落到默认档，也不把解析失败当成「不设限」。
func Narrower(a, b Level) Level {
	ra, rb := Rank(a), Rank(b)
	switch {
	case ra < 0 && rb < 0:
		return DefaultLevel
	case ra < 0:
		return b
	case rb < 0:
		return a
	case ra <= rb:
		return a
	default:
		return b
	}
}

// Op 文件操作类型。
type Op int

const (
	OpRead Op = iota
	OpWrite
)

// String 实现 fmt.Stringer。
func (o Op) String() string {
	if o == OpWrite {
		return "write"
	}
	return "read"
}

// Decision 判定结果：Allow = 免确认执行；Ask = 逐次确认；Assist = 先问决策模型，
// 拿不准再问用户（D280 四态里的一档）。矩阵本身只产出 Allow / Ask，「矩阵外一律
// ask」这条（D22）不因 Assist 改变——Assist 只能来自用户显式设的例外。
type Decision int

const (
	// Allow 免确认执行。
	Allow Decision = iota
	// Ask 逐次确认。
	Ask
	// Assist 先问决策模型，拿不准再问用户；决策模型未接时等同 Ask。
	Assist
)

// String 实现 fmt.Stringer。
func (d Decision) String() string {
	switch d {
	case Ask:
		return "ask"
	case Assist:
		return "assist"
	}
	return "allow"
}

// File 路径格判定（文件类工具唯一判据，两列分工不叠加 Risk，D22）。
// inSandbox = 目标路径位于特权目录 <dataDir>/sandbox 内。
//
// always-ask 连读也要确认：它不是矩阵里的又一行，而是「没有免确认格」的一档。
func (l Level) File(inSandbox bool, op Op) Decision {
	if l == AlwaysAsk {
		return Ask
	}
	if op == OpRead {
		return Allow // 其余四档矩阵读格恒为 r：读全盘免确认
	}
	switch l {
	case Permissive, FullAccess:
		return Allow // 特权 rw + 其他 rw
	case Strict:
		if inSandbox {
			return Allow // 特权 rw；其他 r → 写在矩阵外
		}
		return Ask
	default: // ReadOnly：特权 r、其他 r，写一律矩阵外
		return Ask
	}
}

// Tool 执行类工具判定（job_run 的唯一判据，D22）：
// Inert（think/sleep/ask_user）全等级免确认；Safe 仅 always-ask 外免确认；
// Confirm 仅 full-access 免、其余逐次；always-ask 下除 Inert 外全部逐次。
func (l Level) Tool(risk tool.Risk) Decision {
	if risk == tool.Inert {
		return Allow
	}
	if l == AlwaysAsk {
		return Ask
	}
	if risk == tool.Safe {
		return Allow
	}
	if l == FullAccess {
		return Allow
	}
	return Ask
}

// SecretRef 密钥引用位（SEC-6）：回答「这次要不要问」，与可用位分工不同——
// 可用位（按名、默认关）由密钥库的读面回答「能不能用」，判定层管不着。
//
// full-access 免确认，其余逐次。它从不单独生效：调用带引用时与工具位/路径位合取。
func (l Level) SecretRef() Decision {
	if l == FullAccess {
		return Allow
	}
	return Ask
}

// SecretToolKey 策略表里代表「密钥引用」的虚拟键（没有同名真工具）。
// 「以后都允许」在含引用时只写这一条，不放宽命令位——命令内容每次不同。
const SecretToolKey = "secret"

// Conjoin 两位合取：都 allow 才免确认，否则一次确认（SEC-6）。
//
// Assist 夹在中间：一侧 allow、另一侧 assist 时得 assist（比 allow 严、比 ask 宽），
// 只有任一侧明确 ask 才落回 ask。这样用户显式设的 assist 不会被另一侧的 allow 抹掉。
func Conjoin(a, b Decision) Decision {
	if a == Allow {
		return b
	}
	if b == Allow {
		return a
	}
	if a == Ask || b == Ask {
		return Ask
	}
	return Assist
}

// Cell 矩阵格显示值。
type Cell string

const (
	// CellR 只读格。
	CellR Cell = "r"
	// CellRW 读写格。
	CellRW Cell = "rw"
)

// Matrix 返回等级的三格展示值（特权目录 / 其他目录 / 工具全免与否）。
// 展示值由 File/Tool 判定推导，与执行策略单一事实源不漂移。
// always-ask 与 read-only 的三格同形（r / r / false）；读操作是否逐次确认由 File 判定
// 另取（/permission 报告单列读格），不要从这三格反推。
func (l Level) Matrix() (sandbox, other Cell, toolsFree bool) {
	sandbox = CellR
	if l.File(true, OpWrite) == Allow {
		sandbox = CellRW
	}
	other = CellR
	if l.File(false, OpWrite) == Allow {
		other = CellRW
	}
	toolsFree = l.Tool(tool.Confirm) == Allow
	return sandbox, other, toolsFree
}
