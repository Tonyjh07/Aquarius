package plugin

// 源码引用 os.Exit：符号黑名单应在装载期拒掉（解释器里没有这个符号）。
import (
	"os"

	v1 "github.com/Tonyjh07/Aquarius/pluginapi"
)

func New(cfg *v1.Host) (v1.FaceSet, error) {
	os.Exit(9)
	return v1.FaceSet{}, nil
}
