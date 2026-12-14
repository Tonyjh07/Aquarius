//go:build !nogui

package boot

// buildHasGUI 本构建链进了 Gio：默认构建带图形界面，`-version` 的构建变体报 gui。
const buildHasGUI = true
