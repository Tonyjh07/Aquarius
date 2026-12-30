package port

// taskdraft.go 主动任务（`.aqt`）编辑器的结构契约：结构化草稿与读取视图。
//
// 草稿是界面表单反序列化后的值；渲染成文本、文本解析回草稿都在 app/task 里完成
// （render.go），两边共用一份字段知识，界面只搬运字段。
//
// 空串 / 零值 = 该键不写，沿用解析缺省；布尔与指针用来区分「显式写 0/false」与
// 「不写」。

// TaskTriggerDraft 任务编辑器里一条触发器的草稿。Kind 取 schedule / cron / signal，
// 只有对应类型的那一格（及 signal 的 source_prefix、定时类的 jitter）有意义。
type TaskTriggerDraft struct {
	Kind         string
	Schedule     string
	Cron         string
	Signal       string
	SourcePrefix string
	Jitter       string
}

// TaskDraft 任务编辑器的结构化草稿（表单模式读写）。
type TaskDraft struct {
	Name        string
	Description string
	Enabled     bool
	TZ          string
	Window      string
	Triggers    []TaskTriggerDraft

	Action string
	Script string
	Gate   string
	Body   string

	SessionMode  string
	SessionTitle string

	Perm  string
	Model string

	Overlap string
	Missed  string

	Timeout         string
	MaxPerHour      int
	MaxPerDay       int
	BudgetPerRunUSD float64
	BudgetPerDayUSD float64
	// MaxFailures 指针：nil = 不写（缺省 3）；非 nil 的 0 = 显式不自动停。
	MaxFailures *int
	Until       string

	NotifyWhen string
	QuietHours string

	// ExtensionsRaw 原文件 extensions 段原文（含 extensions: 行及其子行）；表单保存原样附回。
	ExtensionsRaw string
}

// TaskEditView 任务编辑器读取 / 文本解析的结果。
type TaskEditView struct {
	ID     string
	Exists bool // 磁盘上已有该任务文件（新建时为 false）
	// Valid 文本能解析成草稿（结构合法）；模型已声明、script/gate 可解析等环境检查
	// 只在保存时做。
	Valid bool
	// Error 读取失败或解析错误文本（带 文件:行:列）；Valid 为真时为空。
	Error         string
	Text          string // 原文
	Draft         TaskDraft
	ExtensionsRaw string
}
