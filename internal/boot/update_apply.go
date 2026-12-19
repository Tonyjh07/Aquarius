package boot

// update_apply.go 启动最早期把待换的程序文件换上（UPDATE-U2）。
//
// 位置很关键：必须在日志打开之后（换文件的结果得留痕）、在这个进程真正开始干活之前。
// Windows 上覆盖正在运行的 exe 会被拒绝，但**改名**允许——所以顺序是「旧文件改名、新文件
// 就位、删旧的」，任何一步失败都能把旧文件改回来，程序照常启动。
//
// 这里不做任何联网与判断：要不要换、换成什么，都是关于页在上一轮跑完后留下的 `.new` 与
// 元数据说了算。没有待换文件就是零成本的一条 stat。

import (
	"os"

	"github.com/Tonyjh07/Aquarius/internal/adapter/upgrade"
	"github.com/Tonyjh07/Aquarius/internal/boot/logging"
)

// applyPendingUpdate 有待换文件就换上并留痕；没有就什么都不做。
func (w *wiring) applyPendingUpdate() {
	exe, err := os.Executable()
	if err != nil {
		return // 拿不到自己的路径：没有什么可换的，也不必为此报错
	}
	res, err := upgrade.Apply(exe)
	if err != nil {
		w.note(logging.LevelWarn, logging.Boot, "log.boot.update_failed",
			"log.act.update_rolled_back", "err", err)
		return
	}
	if !res.Applied {
		return
	}
	w.note(logging.LevelInfo, logging.Boot, "log.boot.update_applied",
		"log.act.update_applied", "version", res.Version)
}
