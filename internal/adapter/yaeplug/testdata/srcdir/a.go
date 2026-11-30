// Package srcdir 是 goFiles 的夹具目录：一个普通源码文件加一个测试文件，
// 用来锁「测试文件不进装载」这条口径。
package srcdir

// Hello 占位，不参与任何测试。
func Hello() string { return "hi" }
