package httplink

import _ "embed"

// pageHTML 服务端自带的界面（随二进制分发）：工作台三栏 + 消息树。
//
//go:embed page.html
var pageHTML []byte

// echartsJS 消息树用的 ECharts 运行时（Apache-2.0，5.6.0）。随二进制分发，
// 页面不依赖外网 CDN；ECharts() 交给同一适配器的静态资源处理器。
//
//go:embed assets/echarts.min.js
var echartsJS []byte

// Page 首页内容（装配根把它传进 Options；页面本身不读文件）。
func Page() []byte { return pageHTML }

// ECharts 消息树的渲染库源码。
func ECharts() []byte { return echartsJS }
