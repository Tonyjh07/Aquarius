package yaeplug

// imports_test.go 锁 SupportedImports 的口径：它必须与符号表同步（迁移检查工具靠它
// 判定一条 import 会不会在装载时因缺符号而拒载），黑名单里的库不在其中。

import (
	"sort"
	"testing"
)

func TestSupportedImportsCoversSymbols(t *testing.T) {
	t.Parallel()
	list := SupportedImports()
	if !sort.StringsAreSorted(list) {
		t.Fatal("清单应升序")
	}
	have := make(map[string]bool, len(list))
	for _, p := range list {
		have[p] = true
	}
	// 每一类各抽一条：stdlib 无斜杠、stdlib 带斜杠、手写表（os/exec 没有上游
	// go1_22_*.go，最容易被漏掉）、pluginapi、预注册第三方。
	for _, want := range []string{"os", "path/filepath", "os/exec", "github.com/Tonyjh07/Aquarius/pluginapi", "gopkg.in/yaml.v3"} {
		if !have[want] {
			t.Errorf("清单缺 %q", want)
		}
		if !SupportedImport(want) {
			t.Errorf("SupportedImport(%q) = false", want)
		}
	}
}

func TestSupportedImportsExcludesBlacklist(t *testing.T) {
	t.Parallel()
	for _, bad := range []string{"unsafe", "syscall"} {
		if SupportedImport(bad) {
			t.Errorf("%q 不该可解释（黑名单）", bad)
		}
	}
	if SupportedImport("example.com/not-registered") {
		t.Error("未注册的库不该判为可解释")
	}
}
