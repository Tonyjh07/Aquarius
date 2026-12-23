package tierone

// semver.go 插件版本与依赖约束的最小实现：只认 MAJOR.MINOR.PATCH 数字三元组，
// 只比「声明版本 ≥ MinVersion」，不做范围求解。版本是插件间的声明信息，不是
// 完整 semver 解析器；预发布后缀、构建元数据都不在词表里。

import (
	"strconv"
	"strings"
)

// semver 三段非负整数版本。
type semver struct {
	major int
	minor int
	patch int
}

// parseSemver 严格解析三段数字：每段非空、纯数字，除单独的 0 外不允许前导零。
func parseSemver(s string) (semver, bool) {
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return semver{}, false
	}
	nums := make([]int, 3)
	for i, part := range parts {
		if part == "" {
			return semver{}, false
		}
		if len(part) > 1 && part[0] == '0' {
			return semver{}, false
		}
		for j := 0; j < len(part); j++ {
			if part[j] < '0' || part[j] > '9' {
				return semver{}, false
			}
		}
		n, err := strconv.Atoi(part)
		if err != nil {
			return semver{}, false
		}
		nums[i] = n
	}
	return semver{major: nums[0], minor: nums[1], patch: nums[2]}, true
}

// compareSemver 返回 a 相对 b 的大小（负数 = a 较低）。
func compareSemver(a, b semver) int {
	if a.major != b.major {
		if a.major < b.major {
			return -1
		}
		return 1
	}
	if a.minor != b.minor {
		if a.minor < b.minor {
			return -1
		}
		return 1
	}
	switch {
	case a.patch < b.patch:
		return -1
	case a.patch > b.patch:
		return 1
	default:
		return 0
	}
}

// versionAtLeast 判断声明版本是否满足最低版本约束。空的最小版本 = 不约束；
// 声明版本为空（按 0.0.0 展示但「不能被版本约束」）时，任何非空约束都不满足。
func versionAtLeast(declared, min string) bool {
	if min == "" {
		return true
	}
	if declared == "" {
		return false
	}
	d, ok := parseSemver(declared)
	if !ok {
		return false
	}
	m, ok := parseSemver(min)
	if !ok {
		return false
	}
	return compareSemver(d, m) >= 0
}

// displayVersion 把清单版本转成展示值：空 = 0.0.0。
func displayVersion(version string) string {
	if version == "" {
		return "0.0.0"
	}
	return version
}
