package httplink

import _ "embed"

// pageHTML 服务端自带的界面（随二进制分发）。第一版是手写的一页，够完成
// 「开会话、发话、看流式、答确认」；设计系统与组件库留给后续版本。
//
//go:embed page.html
var pageHTML []byte

// Page 首页内容（装配根把它传进 Options；页面本身不读文件）。
func Page() []byte { return pageHTML }
