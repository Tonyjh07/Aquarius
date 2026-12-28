package boot

import (
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/adapter/outputfile"
)

// applyOutputFile 把设置窗保存的 output.file 热生效：空路径停写并摘除输出器；非空
// 挂上或切换目标文件，后续回答立即按新路径走（已在进行的投递由适配器互斥锁串行收尾）。
func (w *wiring) applyOutputFile(raw string) {
	if w.presenter == nil {
		return
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		if w.fileOut != nil {
			w.fileOut.SetPath("")
			w.presenter.RemoveOutput(w.fileOut.Name())
		}
		return
	}
	if w.fileOut == nil {
		w.fileOut = outputfile.New(w.profileDir, raw)
	} else {
		w.fileOut.SetPath(raw)
	}
	w.presenter.AddOutput(w.fileOut)
}
