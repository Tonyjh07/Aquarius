package port

import (
	"time"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
)

// BranchInfo 一个节点的版本视图（D80/§7.5）：同一版本组的全部成员按**创建序**（含自身）
// 与自身下标。值语义、只读——UI 渲染分叉编号与左右切换只需这两个事实，拿不到树结构本体。
//
// 「版本组」不是「同父孩子」：插在某个节点之前的摘要会占掉该节点的结构父位，版本组按最近的非
// 衬垫祖先分组，衬垫本身不属于任何组（Branches 对衬垫返回 ok=false）。
type BranchInfo struct {
	// IDs 版本组全部成员，按创建时间升序（含 id 自身）；至少含自身一条。
	IDs []conversation.MessageID
	// Index 自身在 IDs 中的下标（0 起）。
	Index int
}

// EdgeKind 节点与其父之间**边**的种类（D120§2.3）：会话树只持久化 `RevisedFrom`（新→旧），
// Fresh/Carry/Clone 的 KeepMode 不写进密钥库，故版本链**只分两类**、不猜细分。
type EdgeKind string

const (
	// EdgeSeq 顺接：目标节点不在 `RevisedFrom` 的值集中（普通追加）。
	EdgeSeq EdgeKind = "seq"
	// EdgeRevise 版本链：`RevisedFrom[目标]` 命中（修订/转移/复制都经 Revise）。
	EdgeRevise EdgeKind = "revise"
)

// GraphNode 整树快照的一个节点（D120§6.1）：只给**树事实**——Level/Depth/坐标/配色等
// 布局派生量一律由 UI 侧计算，不进端口。
type GraphNode struct {
	ID      conversation.MessageID
	Parent  conversation.MessageID // 结构根为空串
	Role    conversation.Role      // root/user/assistant/system/inject（类别）
	Snippet string                 // 展示用短摘要（渲染文本首行片段；非推理规则）
	// Source/Trigger 注入节点的来源与触发记录（D150；仅 Role=inject 非零值），与
	// Role/Snippet 同族、出自同一快照：展示侧据此画来源行与「已触发/未触发」。
	Source  string
	Trigger bool
	// CreatedAt 节点创建时刻（D96 的 Clone 保留原值，故不保证与 ID 序一致）。
	CreatedAt time.Time
	// EdgeKind 与父边的种类；结构根无父边，为零值（""）。
	EdgeKind EdgeKind
	// SiblingIdx/SiblingCount 版本组中的序号与总数（版本 i/n 规则，与 BranchInfo 同源）；
	// 衬垫不属于任何版本组，两值都恒为 0。
	SiblingIdx   int
	SiblingCount int
}

// TreeGraph 会话树整树只读快照（D112②/D120⑦，S3 relation-map 数据面）。
// 与 Branches/Tail 同源、同一不可变快照发布；展示规则，不参与推理装配。
type TreeGraph struct {
	// Anchor 当前 Head 消息（锚点，D120§2.1）；节点不在图内时为空串。
	Anchor conversation.MessageID
	// Nodes 全部节点，按 (创建时间, ID) 升序——布局可复现（同 CreatedAt 用 ID 定序）。
	Nodes []GraphNode
	// Total 节点总数 = len(Nodes)（A7「共 N」；与「呈现 M」不同源，不得互相推算）。
	Total int
	// Revision 内容发布号：**内容有变才换号**，同一份内容重复发布不递增（≠ 发布次数）。
	// 消费方据此判定「读到的还是不是上次那份」，无需比对节点表——`Total`/`Anchor`/末节点
	// 这类廉价摘要不足以代表整颗树：改父不改数量也不改 Head，却把边换了。
	Revision uint64
}

// TreeView 会话树只读视图端口（D80/§7.5，前置 A）：UI 只读树事实用，**不给变更入口**
// （一切变更经内核命令，§6/§7.3）。
//
// 并发（§15.5）：实现在 app 侧以不可变快照 + 原子发布承载，UI 事件循环 goroutine
// 可无锁调用；实现方负责保证同一时刻的返回值是一个自洽快照。
type TreeView interface {
	// Branches 返回 id 的版本组视图；id 不在树中、或 id 本身是衬垫时 ok=false（返回零值）。
	Branches(id conversation.MessageID) (BranchInfo, bool)
	// Tail 返回 id 版本子树的对话末端（D94）：id 自身是叶子时即自身，否则取子树中
	// CreatedAt 最新的叶子——分支切换的落点（切版本应恢复该版本的对话全程，而非停在
	// 消息节点上——其回答不在 Head 路径上）；S3 树 UI 画叶子亦可复用。
	// id 不在树中时 ok=false。
	Tail(id conversation.MessageID) (conversation.MessageID, bool)
	// Graph 返回整树只读快照（D112②/D120⑦，S3 relation-map 数据面）；尚未发布时 ok=false。
	Graph() (TreeGraph, bool)
	// NodeText 返回 id 的正文全文（D132：气泡级动作的数据源）——`GraphNode.Snippet` 只有
	// 40 字摘要，拿摘要预填编辑框会在提交时把消息截断成摘要。规则 = 正文分片（PartText）
	// 依序拼接，跳过思考/工具/附件分片（与气泡块的正文规则同源）；id 不在树中（或尚未
	// 发布）时 ok=false——调用方据此退化为空文本（内核拒空修订文本，不会误改）。
	NodeText(id conversation.MessageID) (string, bool)
	// NodeAttachments 返回 id 的附件分片清单（D188：编辑态 chip 的数据源），按节点内
	// 附件分片（image/doc/audio）的出现序编号——序号即 `/edit --drop N` 的 N。仍只读、
	// 无变更入口：增删一律经 `/edit --attach/--drop`。
	NodeAttachments(id conversation.MessageID) []AttachmentView
	// NodeParts 返回 id 的全部内容分片，按 `Content` 原序（D378：历史窗分片页签的
	// 数据源）。比 NodeText 多出思考、工具调用/结果、附件与服务端块——只读，无编辑
	// 入口：编辑仍走整段正文（`/edit`），分片视图不提供保存路径。
	NodeParts(id conversation.MessageID) []PartView
	// TreeEditState 返回树编辑模式的状态（D258）：是否在模式内、已改几处（未保存）。
	// 只读——**进出的唯一入口是 `/tree-edit` 命令**（UI 不自己记状态，否则开关与内核
	// 「谁在模式里」会有两份说法）。每次打开会话窗都是关闭态：模式不写入磁盘。
	TreeEditState() (active bool, edits int)
}

// PartView 消息内单个内容分片的只读投影（D378，HIST-1 分片页签的数据面）：按节点
// `Content` 的**原序**逐片一条，展示侧据此还原「思考 → 正文 → 工具 → …」的真实结构。
// `NodeText` 只有 PartText 拼成的一段，思考与工具调用/结果在那里看不见。
//
// 只带展示事实：不携签名（D175）、FileID（D315）等装配内部字段——分片视图是回看，
// 不是编辑，也不需要据此重建请求。
type PartView struct {
	Kind conversation.PartKind
	// Text 正文 / 思考全文；audio 为转写文本（模型看到的那份）；doc 为提取文本。
	Text string
	// Tool 非 nil 当且仅当 Kind == conversation.PartTool。
	Tool *ToolPartView
	// Att 非 nil 当且仅当 Kind 是附件分片（image/doc/audio）。
	Att *AttachmentPartView
	// Server 非 nil 当且仅当 Kind == conversation.PartServer（D310）。
	Server *ServerPartView
	// Inject 非 nil 当且仅当 Kind == conversation.PartInject（INJECT）：轮内注入
	// 分片的只读投影，Source/Trust 给来源，Text 为可直接展示的载荷文本。
	Inject *InjectPartView
}

// InjectPartView 轮内注入分片的展示投影：只带来源与可读正文（含附件占位），
// 不暴露内外层结构，也不提供编辑入口。
type InjectPartView struct {
	Source string
	Trust  conversation.InjectTrust
	Text   string
}

// ToolPartView 工具分片的展示投影（D95：调用与结果同片）。Result 为空且 Done=false
// 表示未执行/被取消；Done 区分「跑完且无输出」与「没跑」。
type ToolPartView struct {
	Name   string
	Args   string // 原始 JSON 参数；展示侧折成一行预览
	Done   bool
	OK     bool
	Result string // 输出（OK）或错误全文（!OK）
	// Images 本次调用产出的图片（D169：截屏 / 读图类工具），按产生序。
	Images []ImageRefView
}

// ImageRefView 一张工具产出的图片的展示投影（D199/D169）：字节在附件库，按哈希取；
// 不含路径（内容寻址，路径是存储实现的事）。
type ImageRefView struct {
	Hash string
	MIME string
	Name string
	Size int64
}

// AttachmentPartView 附件分片的展示投影：序号沿用 `NodeAttachments` 的编号规则
// （节点内 image/doc/audio 的出现序），另给内容寻址的哈希——分片视图要按它取
// 缩略图。与 `AttachmentView` 分开是有意的：编辑态 chip 那一份不带哈希。
type AttachmentPartView struct {
	Index int
	// Kind 分片种类（image/doc/audio）：展示侧据此选一行说明与缩略图规则。
	Kind conversation.PartKind
	Hash string
	MIME string // 实际媒体类型（Ref.MIME；缺省回落到种类）
	Name string
	Size int64
}

// ServerPartView 服务端工具块（D310）的展示投影：只给看得懂的部分，Raw 原文留给
// 展开查看（原样回传靠它，展示侧不得改写）。
type ServerPartView struct {
	Tool  string
	Kind  string
	URL   string
	Title string
	Raw   string
}

// AttachmentView 一个附件分片的只读投影（D188）：序号 + 展示名 + 媒体类型 + 字节数。
// 不含路径与哈希——UI 只需要"这是哪个附件"，增删的规则是节点内的**序号**（按名删
// 在重名时无法消歧）。
type AttachmentView struct {
	// Index 节点内附件分片的 0 基出现序（`/edit --drop N` 的 N）。
	Index int
	Name  string
	MIME  string
	Size  int64
}

// SessionSummary 会话列表项（D120⑥，S3 左栏数据面）：UI 只读展示用。
type SessionSummary struct {
	ID        conversation.ID
	Title     string
	UpdatedAt time.Time
	// Messages 消息节点数（不含 Root，与 store 列表规则一致）。
	Messages int
	// Current 是否当前会话。
	Current bool
}

// SessionLister 会话列表只读端口（D120⑥，S3 左栏）：与 TreeView 同款**反向端口**
// （实现方 app、消费方 UI 适配器），**只读、无变更入口**——一切变更经内核命令。
//
// 并发（§15.5）：实现以不可变快照 + 原子发布承载，UI 事件循环 goroutine 可无锁调用
// （不得在此端口内做 store I/O——那会阻塞 UI 线程并破坏快照语义）。
type SessionLister interface {
	List() []SessionSummary
}
