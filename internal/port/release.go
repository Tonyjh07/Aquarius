package port

// release.go 版本清单的来源（UPDATE）：关于页与启动检查读同一份「最新版本」事实。
//
// 端口只有一条方法——取最新一条。比较版本、缓存多久、要不要查，都属于消费方，不进端口：
// 换一个发布源（镜像、企业内网）只换实现，判据不动。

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
type Asset struct {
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
