//go:build !windows

package jobproc

// consoleCodePage 非 Windows 平台没有「代码页」这回事：输出正常是 UTF-8，走解码器
// 的快路径；真出现非 UTF-8 字节（少见，多半是用户命令自己吐的旧编码）按 GBK 解释，
// 与升级前一致。返回 0 由 encodingForCodePage 映射到 GBK。
func consoleCodePage() uint32 { return 0 }
