package perm

import (
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
)

// TestFileMatrix 用户矩阵（§9 / D22）全表覆盖：四档 × {特权, 其他} × {读, 写}。
func TestFileMatrix(t *testing.T) {
	cases := []struct {
		level     Level
		inSandbox bool
		op        Op
		want      Decision
	}{
		// always-ask：没有免确认格——读写都 ask（Inert 工具另算）。
		{AlwaysAsk, true, OpRead, Ask},
		{AlwaysAsk, false, OpRead, Ask},
		{AlwaysAsk, true, OpWrite, Ask},
		{AlwaysAsk, false, OpWrite, Ask},
		// read-only：特权 r、其他 r —— 读全免，写全 ask。
		{ReadOnly, true, OpRead, Allow},
		{ReadOnly, false, OpRead, Allow},
		{ReadOnly, true, OpWrite, Ask},
		{ReadOnly, false, OpWrite, Ask},
		// strict：特权 rw、其他 r。
		{Strict, true, OpRead, Allow},
		{Strict, false, OpRead, Allow},
		{Strict, true, OpWrite, Allow},
		{Strict, false, OpWrite, Ask},
		// permissive：特权 rw、其他 rw。
		{Permissive, true, OpWrite, Allow},
		{Permissive, false, OpWrite, Allow},
		// full-access：全 rw。
		{FullAccess, true, OpWrite, Allow},
		{FullAccess, false, OpWrite, Allow},
	}
	for _, tc := range cases {
		if got := tc.level.File(tc.inSandbox, tc.op); got != tc.want {
			t.Errorf("File(%s, sandbox=%v, %s) = %s, want %s",
				tc.level, tc.inSandbox, tc.op, got, tc.want)
		}
	}
}

// TestToolColumn 工具列：Inert 全等级免；Safe 除 always-ask 外免；
// Confirm 仅 full-access 免、其余逐次（D22）。
func TestToolColumn(t *testing.T) {
	for _, l := range Levels {
		if got := l.Tool(tool.Inert); got != Allow {
			t.Errorf("Tool(%s, Inert) = %s, want allow", l, got)
		}
		wantSafe := Allow
		if l == AlwaysAsk {
			wantSafe = Ask
		}
		if got := l.Tool(tool.Safe); got != wantSafe {
			t.Errorf("Tool(%s, Safe) = %s, want %s", l, got, wantSafe)
		}
		want := Ask
		if l == FullAccess {
			want = Allow
		}
		if got := l.Tool(tool.Confirm); got != want {
			t.Errorf("Tool(%s, Confirm) = %s, want %s", l, got, want)
		}
	}
}

// TestMatrixDisplay 展示格由判定推导，与矩阵表一致。
func TestMatrixDisplay(t *testing.T) {
	cases := []struct {
		level          Level
		sandbox, other Cell
		toolsFree      bool
	}{
		{AlwaysAsk, CellR, CellR, false},
		{ReadOnly, CellR, CellR, false},
		{Strict, CellRW, CellR, false},
		{Permissive, CellRW, CellRW, false},
		{FullAccess, CellRW, CellRW, true},
	}
	for _, tc := range cases {
		s, o, free := tc.level.Matrix()
		if s != tc.sandbox || o != tc.other || free != tc.toolsFree {
			t.Errorf("Matrix(%s) = (%s,%s,%v), want (%s,%s,%v)",
				tc.level, s, o, free, tc.sandbox, tc.other, tc.toolsFree)
		}
	}
}

func TestParseAndDefault(t *testing.T) {
	if DefaultLevel != Strict {
		t.Fatalf("default = %s, want strict", DefaultLevel)
	}
	for _, in := range []string{"always-ask", "read-only", " STRICT ", "Permissive", "full-access"} {
		if _, err := Parse(in); err != nil {
			t.Errorf("Parse(%q) = %v, want ok", in, err)
		}
	}
	if _, err := Parse("root"); err == nil || err.Error() != i18n.Tf("perm.err.unknown_level", "level", "root") {
		t.Fatalf("Parse(root) = %v, want 报因并列出可用等级", err)
	}
}

// TestSecretRef 密钥位：full-access 免确认，其余逐次（与可用位分工不同）。
func TestSecretRef(t *testing.T) {
	cases := map[Level]Decision{
		AlwaysAsk:  Ask,
		FullAccess: Allow,
		Strict:     Ask,
		Permissive: Ask,
		ReadOnly:   Ask,
	}
	for level, want := range cases {
		if got := level.SecretRef(); got != want {
			t.Errorf("%s.SecretRef() = %s, want %s", level, got, want)
		}
	}
}

// TestConjoin 两位合取：都 allow 才免；assist 夹在中间，任一侧 ask 落回 ask。
func TestConjoin(t *testing.T) {
	cases := []struct {
		a, b, want Decision
	}{
		{Allow, Allow, Allow},
		{Allow, Ask, Ask},
		{Ask, Allow, Ask},
		{Ask, Ask, Ask},
		{Allow, Assist, Assist},
		{Assist, Allow, Assist},
		{Assist, Ask, Ask},
		{Ask, Assist, Ask},
	}
	for _, tc := range cases {
		if got := Conjoin(tc.a, tc.b); got != tc.want {
			t.Errorf("Conjoin(%s, %s) = %s, want %s", tc.a, tc.b, got, tc.want)
		}
		// 交换律：谁先谁后不影响结果。
		if got := Conjoin(tc.b, tc.a); got != tc.want {
			t.Errorf("Conjoin(%s, %s) = %s, want %s", tc.b, tc.a, got, tc.want)
		}
	}
}
