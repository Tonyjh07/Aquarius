package i18n

// zhBootTexts 启动与首跑：配置回执、首次运行的编辑指引。
var zhBootTexts = map[string]string{
	"boot.config_written": "已生成配置: {path}\n当前 profile: {profile}（指针: {pointer}）\n",
	"boot.first_run.hint": "请编辑 model.providers（base_url / models / api_key），并设置密钥环境变量后重新运行。\n" +
		"  api_key 推荐引用格式 secret:<环境变量名>（例如 secret:DEEPSEEK_API_KEY）；也可直接填明文，但启动时会警告\n",

	// 顶层 panic 写崩溃报告（D299）
	"cmd.crash.saved":        "程序异常退出，崩溃报告已写入：{path}",
	"cmd.crash.write_failed": "程序异常退出，崩溃报告写入失败：{error}",
	"cmd.crash.notice":       "上次运行异常退出，崩溃报告：{path}（发出去前先看一眼，里面可能有对话内容）",

	// 版本提示（UPDATE）：启动时查到新版本，指路到关于页
	"ui.notice.update_available": "有新版本 {version}；在「设置 › 关于」里查看。",

	// 远程界面端（SRV3b）：连接状态、会话操作回执与确认归属提示
	"remote.connecting":          "正在连接 {url}…",
	"remote.connected":           "已连接 {url}",
	"remote.disconnected":        "与服务器的连接断开，{sec} 秒后重连…",
	"remote.no_session":          "当前没有可用的会话",
	"remote.session_deleted":     "会话已删除",
	"remote.session_created":     "已新建会话：{title}",
	"remote.session_renamed":     "已重命名会话：{title}",
	"remote.switched":            "已切换到会话 {id}",
	"remote.confirm_other":       "确认已由 {by} 处理",
	"remote.confirm_other_allow": "确认已由 {by} 允许",
	"remote.confirm_other_deny":  "确认已由 {by} 拒绝",
	"remote.confirm_stopped":     "确认已随本轮停止取消",
	"remote.confirm_gone":        "确认已被其他界面端处理",
	"remote.err_attach":          "远程界面端暂不支持直接发送附件或图片",
	"remote.err_request":         "请求失败：{err}",
	"remote.default_name":        "桌面端",
	// 界面端连接地址（-connect / 连接页 / 关于页共用同一份校验）
	"remote.connect.err_empty":   "请填写服务器地址",
	"remote.connect.err_invalid": "服务器地址格式不正确：{url}（示例：http://192.168.1.10:8765）",
	// 连接失败原因（关于页状态行）
	"remote.state.auth_failed": "鉴权失败：访问令牌缺失或不正确",
	"remote.state.unreachable": "无法连接服务器",
	"remote.state.http_failed": "服务器返回错误（HTTP {status}）",
}
