package uiapi

// 异机备份（BACKUP）管理面：设置窗「备份」页的目标编辑、状态、快照与恢复向导。

// BackupScheduleView 调度配置的展示/编辑形状（与共享调度包的配置字段一致）。
type BackupScheduleView struct {
	Preset string `json:"preset,omitempty"`
	Every  string `json:"every,omitempty"`
	Day    int    `json:"day,omitempty"`
	At     string `json:"at,omitempty"`
	Cron   string `json:"cron,omitempty"`
	TZ     string `json:"tz,omitempty"`
	Jitter string `json:"jitter,omitempty"`
}

// BackupOptionsView 目标适配器连接选项的展示/编辑形状。
type BackupOptionsView struct {
	// local
	Dir string `json:"dir,omitempty"`
	// webdav
	URL       string `json:"url,omitempty"`
	AllowHTTP bool   `json:"allow_http,omitempty"`
	Username  string `json:"username,omitempty"`
	Password  string `json:"password,omitempty"` // 只写 secret:<名>
	Prefix    string `json:"prefix,omitempty"`
}

// BackupTargetInput 保存一个备份目标时提交的值。
type BackupTargetInput struct {
	// OriginalName 编辑既有目标时的原名（新建留空；改名时与 Name 不同）。
	OriginalName string
	Name         string
	Kind         string
	Enabled      bool
	Items        []string
	Schedule     *BackupScheduleView
	Keep         int
	// Passphrase 为空 = 明文仓库（界面必须醒目标注「未加密」）；非空只接受 secret:<名>。
	Passphrase string
	Options    BackupOptionsView
}

// BackupSkippedView 跳过会话摘要。
type BackupSkippedView struct {
	Conversation string
	Reason       string
}

// BackupTargetStatusView 目标运行状态（装配根从备份服务快照转换）。
type BackupTargetStatusView struct {
	Encryption         string // aes-256-gcm / none / uninitialized / unknown
	LastAttemptAt      string // RFC3339；空 = 从未
	LastSuccessAt      string
	LastSnapshot       string
	LastStatus         string // ok / partial / failed
	LastError          string
	LastUploadedChunks int
	LastUploadedBytes  int64
	LastSkipped        []BackupSkippedView
	NextDueAt          string
	Running            bool
	Progress           string
	// ScheduleText / EncryptionText 已本地化的展示文案（空 = 不显示）。
	ScheduleText   string
	EncryptionText string
	StatusText     string
}

// BackupTargetView 设置窗备份页的一个目标。
type BackupTargetView struct {
	Name       string
	Kind       string
	Enabled    bool
	Items      []string
	Schedule   *BackupScheduleView
	Keep       int
	Passphrase string
	Options    BackupOptionsView
	Active     bool // 启动期服务是否已加载该目标（未加载的改动重启后生效）
	Status     BackupTargetStatusView
}

// BackupConversationView 会话选择面板的一项。
type BackupConversationView struct {
	ID    string
	Title string
}

// BackupSnapshotView 目标仓库中的一个快照。
type BackupSnapshotView struct {
	ID            string
	CreatedAt     string
	AppVersion    string
	Profile       string
	Conversations int
	Files         int
	Bytes         int64
	Size          int64
}

// BackupRestoreInput 恢复向导的连接信息。Passphrase 可为 secret:<名> 或向导里直接
// 输入的口令原文（只用于本次恢复，不写配置、不进日志）。
type BackupRestoreInput struct {
	Kind       string
	Options    BackupOptionsView
	Passphrase string
}

// BackupRestoreProbeResult 连接仓库后的探测结果。
type BackupRestoreProbeResult struct {
	NeedsPassphrase bool
	Encryption      string // aes-256-gcm / none / uninitialized
	Snapshots       []BackupSnapshotView
}

// BackupRestoreRequest 启动一次恢复到新 profile。
type BackupRestoreRequest struct {
	Input      BackupRestoreInput
	SnapshotID string
	Into       string
}

// BackupRestoreReceiptView 恢复完成回执。
type BackupRestoreReceiptView struct {
	SnapshotID    string
	SnapshotTime  string
	Encryption    string
	Conversations int
	Files         int
	Bytes         int64
	NewProfile    string
	SecretRefs    []string
}

// BackupRestoreState 恢复向导的进度/结果（只读快照，内存态）。
type BackupRestoreState struct {
	Running bool
	Stage   string // "": 空闲；download / verify / finished / failed
	Done    int
	Total   int
	Error   string
	Receipt *BackupRestoreReceiptView
}

// BackupSnapshot 备份页的一次原子快照。
type BackupSnapshot struct {
	Targets       []BackupTargetView
	Conversations []BackupConversationView
	Restore       BackupRestoreState
}

// BackupManager 备份页管理面（装配根实现；线程安全）。
type BackupManager interface {
	Snapshot() BackupSnapshot
	// SaveTarget 严格校验并写回 config.json 的 backup.targets.<name>（保留未知字段）。
	SaveTarget(in BackupTargetInput) error
	// DeleteTarget 删除配置中的目标。
	DeleteTarget(name string) error
	// CheckTarget 测试连接与写权限（仅启动期已加载的目标）。
	CheckTarget(name string) error
	// RunTarget 立即触发一次备份（仅启动期已加载的目标）。
	RunTarget(name string) error
	// Snapshots 列出目标仓库中的快照（仅启动期已加载的目标）。
	Snapshots(name string) ([]BackupSnapshotView, error)
	// ProbeRestore 连接恢复源仓库：读 repo.json 判断是否需要口令，并列出快照。
	ProbeRestore(in BackupRestoreInput) (BackupRestoreProbeResult, error)
	// StartRestore 异步恢复到新 profile；进度经 RestoreState 读取。
	StartRestore(req BackupRestoreRequest) error
	// RestoreState 轻量读取恢复进度（不读盘、不探测仓库）。
	RestoreState() BackupRestoreState
	// RefreshStatus 访问远端刷新各目标的加密模式与状态缓存（供「刷新」显式触发）。
	RefreshStatus() error
	// ResetRestore 清除恢复进度与回执（运行中拒绝）。
	ResetRestore() error
}
