package releaseasset

// name.go 发布附件的命名约定（UPDATE，1.6）：一条规则，两处消费。
//
//	Aquarius[-<role>]-v<ver>-<os>-<arch>[.zip|.exe]
//
// 例：
//
//	Aquarius-v1.6.0-windows-amd64.exe               全量端，单文件
//	Aquarius-v1.6.0-windows-amd64.zip               全量端，压缩包（一键更新用这个）
//	Aquarius-server-v1.6.0-linux-amd64.zip          服务器角色
//
// 为什么从右往左读：`os` 与 `arch` 是取值最受约束的两段（GOOS / GOARCH 的固定词表），
// 拿它们当锚最稳；`role` 则是「产品名之后、版本号之前」的剩余部分，加新角色不用改解析。
//
// 这个包是叶子：只有纯函数，不 import 本项目任何东西，发布工具与更新器共用同一份判据。

import "strings"

// Product 附件名的固定前缀（大小写不敏感比较）。
const Product = "Aquarius"

// Name 一份附件的解析结果。
type Name struct {
	// Role 角色；空 = 全量端（`server` / `ui` / `runtime` 与构建期角色同名）。
	Role string
	// OS / Arch 目标平台（`GOOS` / `GOARCH` 的取值）。
	OS   string
	Arch string
	// Version 形如 `v1.6.0`（保留 `v`，与 tag 同名）。
	Version string
	// Packed 是压缩包（`.zip`）；false = 单文件产物。
	Packed bool
	// Ext 后缀，空 = 无后缀（Unix 单文件）。
	Ext string
}

// Split 解析一份附件名；`ok=false` 表示这个名字不守约定。
func Split(raw string) (Name, bool) {
	s := strings.TrimSpace(raw)
	base, ext, ok := splitExt(s)
	if !ok {
		return Name{}, false
	}
	parts := strings.Split(base, "-")
	// 最少四段：产品名、版本、os、arch。角色是「产品名之后、版本号之前」的可有可无一段。
	if len(parts) < 4 || !strings.EqualFold(parts[0], Product) {
		return Name{}, false
	}
	n := Name{
		Arch:    parts[len(parts)-1],
		OS:      parts[len(parts)-2],
		Version: parts[len(parts)-3],
		Role:    strings.Join(parts[1:len(parts)-3], "-"),
		Packed:  ext == ".zip",
		Ext:     ext,
	}
	if n.Arch == "" || n.OS == "" || !strings.HasPrefix(strings.ToLower(n.Version), "v") {
		return Name{}, false
	}
	return n, true
}

// Match 判定一份产物是否就是「这份构建要的那个」：角色、平台、形状三样都对。
func (n Name) Match(role, goos, goarch string) bool {
	return n.Role == role && n.OS == goos && n.Arch == goarch
}

// splitExt 只认两种形状：打包的 `.zip` 与单文件产物（Windows 的 `.exe`、Unix 无后缀）。
// 别的后缀不认——`.tar.gz` 这类要先在文档里约定清楚再加。
func splitExt(name string) (base, ext string, ok bool) {
	lower := strings.ToLower(name)
	for _, e := range []string{".zip", ".exe"} {
		if strings.HasSuffix(lower, e) {
			return name[:len(name)-len(e)], e, true
		}
	}
	if strings.Contains(lower, ".") {
		return "", "", false
	}
	return name, "", true
}

// File 拼一份附件名（发布工具用）。
func File(role, version, goos, goarch, ext string) string {
	parts := []string{Product}
	if role != "" {
		parts = append(parts, role)
	}
	parts = append(parts, version, goos, goarch)
	return strings.Join(parts, "-") + ext
}

// Member 压缩包里的主文件名，与构建产物同名：`aquarius` / `aquarius-server`，
// Windows 再加 `.exe`。这样「包里该取哪个文件」不需要另一张对照表。
func Member(role, goos string) string {
	name := "aquarius"
	if role != "" {
		name += "-" + role
	}
	if goos == "windows" {
		name += ".exe"
	}
	return name
}
