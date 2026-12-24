// Package backupkey 校验备份仓库逻辑 key：POSIX 相对路径，无空段、回退段或控制字符。
package backupkey

import "strings"

// Valid 判断 key 是否是合法的仓库逻辑 key。仓库只认常规相对路径，不接受盘符、
// 反斜杠、空段、当前目录段或回退段。
func Valid(key string) bool {
	if key == "" || strings.HasPrefix(key, "/") || strings.HasSuffix(key, "/") {
		return false
	}
	if strings.ContainsAny(key, "\\\x00") {
		return false
	}
	for _, r := range key {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	segs := strings.Split(key, "/")
	for _, seg := range segs {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
		if len(seg) >= 2 && seg[1] == ':' {
			return false
		}
	}
	return true
}
