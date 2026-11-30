package yaeplug

// gofiles_test.go 目录扫描的口径：测试文件不进解释器。作者把开发目录原样拷进 plugins
// 是常见做法，而 _test.go 依赖 testing 与编译期断言，Eval 到它会把整个插件拖成拒载。

import (
	"strings"
	"testing"
)

// TestGoFilesSkipsTests 测试文件不装载：作者把开发目录原样拷进 plugins 是常见做法，
// _test.go 依赖 testing，Eval 到它会把整个插件拖成拒载。
func TestGoFilesSkipsTests(t *testing.T) {
	t.Parallel()
	files, err := goFiles("testdata/srcdir")
	if err != nil {
		t.Fatalf("goFiles: %v", err)
	}
	if len(files) == 0 {
		t.Fatal("应至少收到一个源码文件")
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			t.Fatalf("测试文件不该进装载：%s", f)
		}
	}
}
