// Package uiweb Web 界面端：内嵌单页工作台与静态资源。
//
// 只负责页面与资源本身；HTTP/SSE 连接、鉴权、订阅广播、确认仲裁与快照投影
// 由连接层适配器 httplink 提供，装配根把 Handler 注入它的 Options。
package uiweb

import (
	_ "embed"
	"net/http"
)

// pageHTML 工作台页面（随二进制分发）：三栏工作台与消息树。
//
//go:embed page.html
var pageHTML []byte

// echartsJS 消息树用的 ECharts 运行时（Apache-2.0，5.6.0）。随二进制分发，
// 页面不依赖外网 CDN；Handler 在 /assets/echarts.min.js 提供它。
//
//go:embed assets/echarts.min.js
var echartsJS []byte

// Handler 返回 Web 界面端的静态资源处理器：GET / 返回内嵌工作台页面，
// GET /assets/echarts.min.js 返回 ECharts 运行时；其余路径 404。
func Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(pageHTML)
	})
	mux.HandleFunc("GET /assets/echarts.min.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "public, max-age=86400")
		_, _ = w.Write(echartsJS)
	})
	return mux
}
