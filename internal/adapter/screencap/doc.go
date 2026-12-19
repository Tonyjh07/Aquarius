// Package screencap 是 Windows 私有截屏原语（§5.24 / D178）：
// 窗口清单走 EnumWindows（含本进程窗口，无标题辅助窗口除外），抓窗口先 PrintWindow
// （PW_RENDERFULLCONTENT，不依赖是否被遮挡），失败且窗口可见时回退到屏幕区域的 BitBlt；
// 整屏 = 整个虚拟桌面。
//
// 只服务 Windows 桌面适配器（computerwin）与既有截图测试：输出 PNG 原始像素尺寸，
// 不做 DPI 缩放、不写入磁盘、不进上下文。
package screencap
