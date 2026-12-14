//go:build nogui

package boot

// buildHasGUI 本构建没有 Gio：服务器与 runtime 用 `-tags nogui` 编，`-version` 的
// 构建变体报 nogui——产物混用时看这一行就知道手上这份是怎么编的。
const buildHasGUI = false
