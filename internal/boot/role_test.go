package boot

// 角色与构建变体（SRV2）：固定角色的产物不注册 -mode，全量构建按参数落地，
// -version 第二行说清手上是哪份。测试只碰参数解析与前端选择，不真起进程。

import (
	"bytes"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/adapter/httplink"
)

// TestModeFlagRejectedInFixedRole 固定角色产物收到 -mode 时按参数错退出，
// 报文里点名产物，用户知道该换哪一份。
func TestModeFlagRejectedInFixedRole(t *testing.T) {
	for _, role := range []Role{RoleServer, RoleRuntime, RoleUI} {
		var stderr bytes.Buffer
		_, code, done := parseFlags([]string{"-mode=server"}, &stderr, role)
		if !done || code != 2 {
			t.Fatalf("%s: done=%v code=%d, want done=true code=2", role, done, code)
		}
		if !strings.Contains(stderr.String(), role.artifact()) ||
			!strings.Contains(stderr.String(), "-mode") {
			t.Fatalf("%s: 报错未点名产物：%q", role, stderr.String())
		}
	}
}

// TestModeFlagParsedInFullBuild 全量构建接受 -mode 四态，未知值留给 run 报。
func TestModeFlagParsedInFullBuild(t *testing.T) {
	cases := map[string]Role{
		"":        RoleFull,
		"full":    RoleFull,
		"server":  RoleServer,
		"ui":      RoleUI,
		"runtime": RoleRuntime,
	}
	for in, want := range cases {
		var stderr bytes.Buffer
		f, code, done := parseFlags([]string{"-mode=" + in}, &stderr, RoleFull)
		if done || code != 0 {
			t.Fatalf("mode=%q: done=%v code=%d, err=%q", in, done, code, stderr.String())
		}
		got, ok := parseMode(f.mode)
		if !ok || got != want {
			t.Fatalf("mode=%q → (%q, %v), want %q", in, got, ok, want)
		}
	}
	if _, ok := parseMode("nope"); ok {
		t.Fatalf("未知角色应判非法")
	}
}

// TestModeFlagAfterDoubleDash -mode 只在前置参数区生效：`--` 之后是子命令参数，
// 不该被当成角色开关拦下。
func TestModeFlagAfterDoubleDash(t *testing.T) {
	var stderr bytes.Buffer
	_, code, done := parseFlags([]string{"--", "-mode=server"}, &stderr, RoleServer)
	if done || code != 0 {
		t.Fatalf("-- 之后的 -mode 被误拦：done=%v code=%d err=%q", done, code, stderr.String())
	}
}

// TestRoleArtifactAndVersionLine 文件名即角色，-version 第二行给出角色与构建变体。
func TestRoleArtifactAndVersionLine(t *testing.T) {
	cases := map[Role]string{
		RoleFull:    "aquarius",
		RoleServer:  "aquarius-server",
		RoleRuntime: "aquarius-runtime",
		RoleUI:      "aquarius-ui",
	}
	for role, want := range cases {
		if got := role.artifact(); got != want {
			t.Fatalf("%q artifact = %q, want %q", role, got, want)
		}
		line := role.versionSuffix()
		if !strings.Contains(line, role.roleName()) || !strings.Contains(line, buildVariant()) {
			t.Fatalf("%q 版本行 = %q", role, line)
		}
	}
}

// TestRolePendingAllowsAllRoles SRV4b：运行端已接通，四个角色都不再被「模式未上线」拦。
func TestRolePendingAllowsAllRoles(t *testing.T) {
	old := procRole
	defer func() { procRole = old }()
	for _, role := range []Role{RoleFull, RoleServer, RoleRuntime, RoleUI} {
		procRole = role
		if code, done := rolePending(&bytes.Buffer{}); done || code != 0 {
			t.Fatalf("%s role should pass rolePending: code=%d done=%v", role, code, done)
		}
	}
}

// TestRuntimeFlagsParsed 运行端接受 -connect / -name / -token，不接受只属于服务器的 -listen。
func TestRuntimeFlagsParsed(t *testing.T) {
	var stderr bytes.Buffer
	f, code, done := parseFlags([]string{"-connect", "http://127.0.0.1:8765", "-name", "win-box", "-token", "t"}, &stderr, RoleRuntime)
	if done || code != 0 {
		t.Fatalf("runtime flags rejected: done=%v code=%d err=%q", done, code, stderr.String())
	}
	if f.connect != "http://127.0.0.1:8765" || f.name != "win-box" || f.token != "t" {
		t.Fatalf("parsed = %+v", f)
	}
	stderr.Reset()
	_, code, done = parseFlags([]string{"-listen", "127.0.0.1:0"}, &stderr, RoleRuntime)
	if !done || code != 2 {
		t.Fatalf("-listen on runtime: done=%v code=%d, want usage error", done, code)
	}
}

// TestUIFlagsParsed 界面端接受 -connect / -name / -token，不接受只属于服务器的 -listen。
func TestUIFlagsParsed(t *testing.T) {
	var stderr bytes.Buffer
	f, code, done := parseFlags([]string{"-connect", "http://127.0.0.1:8765", "-name", "laptop", "-token", "t"}, &stderr, RoleUI)
	if done || code != 0 {
		t.Fatalf("ui flags rejected: done=%v code=%d err=%q", done, code, stderr.String())
	}
	if f.connect != "http://127.0.0.1:8765" || f.name != "laptop" || f.token != "t" {
		t.Fatalf("parsed = %+v", f)
	}
	stderr.Reset()
	_, code, done = parseFlags([]string{"-listen", "127.0.0.1:0"}, &stderr, RoleUI)
	if !done || code != 2 {
		t.Fatalf("-listen on ui: done=%v code=%d, want usage error", done, code)
	}
}

// TestServerRoleForcesHeadlessFrontend 服务器角色不看 ui.kind：配置写着 gui 也不开窗，
// 起的是 HTTP + SSE 端点（协议 v1）。
func TestServerRoleForcesHeadlessFrontend(t *testing.T) {
	w := &wiring{role: RoleServer, cfg: &fileConfig{UI: uiConfig{Kind: "gui"}}, listenAddr: "127.0.0.1:0"}
	if err := w.newUI(strings.NewReader(""), &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	srv, ok := w.ui.(*httplink.Server)
	if !ok {
		t.Fatalf("服务器前端 = %T, want *httplink.Server", w.ui)
	}
	if err := srv.Close(); err != nil {
		t.Fatal(err)
	}
}
