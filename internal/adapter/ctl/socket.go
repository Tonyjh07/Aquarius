package ctl

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

// DefaultInstance 未指定实例标识时使用的名字。
const DefaultInstance = "default"

// maxSocketPath 本地 socket 的路径上限：Windows AF_UNIX 与多数 Unix 平台都是 107 字符。
const maxSocketPath = 107

// ErrInstanceRunning 该实例的 socket 上已经有人在监听。
var ErrInstanceRunning = errors.New("control instance already running")

// SocketDir 控制台 socket 所在目录。
// Windows 走 %LOCALAPPDATA%\Aquarius，其余平台走 $XDG_RUNTIME_DIR；
// XDG_RUNTIME_DIR 未设置时退回临时目录，仍只给当前用户使用。
func SocketDir() (string, error) {
	if runtime.GOOS == "windows" {
		base := strings.TrimSpace(os.Getenv("LOCALAPPDATA"))
		if base == "" {
			var err error
			base, err = os.UserCacheDir()
			if err != nil {
				return "", err
			}
		}
		return filepath.Join(base, "Aquarius"), nil
	}
	if d := strings.TrimSpace(os.Getenv("XDG_RUNTIME_DIR")); d != "" {
		return d, nil
	}
	return os.TempDir(), nil
}

// SanitizeInstance 把实例名收敛成文件名安全的形式；空名回落 default。
func SanitizeInstance(instance string) string {
	s := strings.TrimSpace(instance)
	if s == "" {
		return DefaultInstance
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return DefaultInstance
	}
	return b.String()
}

// SocketPathIn 在指定目录下算实例 socket 路径；总长超过 107 字符时改用实例名的哈希短名。
func SocketPathIn(dir, instance string) (string, error) {
	name := SanitizeInstance(instance)
	path := filepath.Join(dir, "aquarius-"+name+".sock")
	if len(path) <= maxSocketPath {
		return path, nil
	}
	sum := sha256.Sum256([]byte(name))
	short := "aquarius-" + hex.EncodeToString(sum[:6]) + ".sock"
	path = filepath.Join(dir, short)
	if len(path) > maxSocketPath {
		return "", fmt.Errorf("%s", i18n.Tf("cmd.ctl.err.path_too_long", "path", path, "max", maxSocketPath))
	}
	return path, nil
}

// SocketPath 默认目录下的实例 socket 路径。
func SocketPath(instance string) (string, error) {
	dir, err := SocketDir()
	if err != nil {
		return "", err
	}
	return SocketPathIn(dir, instance)
}

// ListSockets 列出目录下所有控制台 socket，按文件名排序。
func ListSockets(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if strings.HasPrefix(name, "aquarius-") && strings.HasSuffix(name, ".sock") {
			out = append(out, filepath.Join(dir, name))
		}
	}
	sort.Strings(out)
	return out
}

// probeSocket 判断 path 上是否有活实例。
func probeSocket(path string) bool {
	conn, err := net.DialTimeout("unix", path, 300*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// CleanStaleSocket 先拨后删：能拨通说明有活实例，保持原样；拨不通且文件在就删掉残留。
func CleanStaleSocket(path string) error {
	if _, err := os.Lstat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if probeSocket(path) {
		return ErrInstanceRunning
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
