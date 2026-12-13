package port

import "github.com/Tonyjh07/Aquarius/internal/domain/conversation"

// DraftStore 输入草稿的落盘面（DRAFT/D397）：一个会话一份，值就是输入框里的原文。
//
// 为什么不是会话树的一部分：草稿是**还没发出去**的东西，没有角色、没有父节点、不该占
// 树上的位置，也不该进上下文装配。把它塞进树里，会让「一半的消息」成为合法状态——
// 不变量、恢复、并发都要多出一条分支，而它只要一份小文件就够。
//
// 三个方法的语义边界：
//   - Load 只给「还没有草稿」与「有草稿」两种结果：文件不存在不算错，返回空串；
//   - Save 传空串等价于 Clear（不留空文件）；
//   - Clear 删掉该会话的草稿；本来就没有也算成功。
//
// 实现方须线程安全：界面在自己的事件循环 goroutine 里调，退出路径上也在同一处调。
type DraftStore interface {
	Load(id conversation.ID) (string, error)
	Save(id conversation.ID, text string) error
	Clear(id conversation.ID) error
}
