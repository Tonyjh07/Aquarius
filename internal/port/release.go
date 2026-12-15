package port

// release.go 版本清单的来源（UPDATE）：关于页与启动检查读同一份「最新版本」事实。
//
// 端口只有一条方法——取最新一条。比较版本、缓存多久、要不要查，都属于消费方，不进端口：
// 换一个发布源（镜像、企业内网）只换实现，判据不动。
//
// 默认实现读 GitHub 的 releases API（`internal/adapter/releasegh`）：版本号是 `tag_name`，
// 每个附件的哈希是 API 给的 `digest`。所以发布侧不需要另做一份清单文件——附件命名守约定
// 就够了。

import (
	"context"
	"time"
)

// Release 发布源报的一条版本记录。
type Release struct {
	// Version 语义版本，允许带 `v` 前缀（`v1.6.0`）；解析与比较由消费方做。
	Version string
	// Notes 发布说明（可空）。
	Notes string
	// URL 查看或下载的地址（可空）。指向发布页面，给人看；程序下载用 Assets。
	URL string
	// Published 发布时间；零值 = 发布源没给。
	Published time.Time
	// Assets 各平台的产物（UPDATE-U2 起）。空 = 这份清单只报版本，不提供一键更新。
	Assets []Asset
}

// Asset 一个平台的产物：从哪下、下下来对不对。
//
// SHA256 是**必需**字段：没有可校的哈希的产物不进一键更新——自动替换一个验不了的文件，
// 比不替换更糟。
//
// 名字里带着三件事：哪个角色、哪个平台、什么形状。发布侧的规则只有一条（见
// docs/releases/README.md）：
//
//	Aquarius[-<role>]-v<ver>-<os>-<arch>[.zip|.exe]
//
// `role` 空 = 全量端；`server` / `ui` / `runtime` 与构建期角色同名。一份构建只接受
// **自己那个角色**的产物：服务器换成带界面的包，在无图形环境里根本起不来。
type Asset struct {
	// Name 附件原名（含后缀）。角色、平台与形状都从它读，签名与 URL 都靠它对应。
	Name string
	// Role 产物角色；空 = 全量端。
	Role string
	// OS / Arch 目标平台（`GOOS` / `GOARCH` 的取值）。
	OS   string
	Arch string
	// URL 下载地址。
	URL string
	// SHA256 十六进制小写摘要；空 = 这份产物不可用于一键更新。
	SHA256 string
	// Size 字节数；0 = 清单没给（下载时仍按内置上限截断）。
	Size int64
}

// ReleaseSource 最新版本的来源。
//
// 超时与响应大小上限是实现自己的事：调用方要么拿到一条记录，要么拿到一个能读懂的错误。
// 网络不通不是需要包装成特殊错误的情形——调用方只把它当「这次没查到」。
type ReleaseSource interface {
	Latest(ctx context.Context) (Release, error)
}
