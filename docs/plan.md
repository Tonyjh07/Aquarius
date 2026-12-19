# Aquarius 未来规划（docs/plan.md）
<!-- docs-sync: 2026-12-19 @ 2bc819b -->

> 定位：**只写还没做、将要做的事**——范围、顺序、节奏、验收。**做过的、怎么演进的，一律不写**
> （那是 [roadmap.md](roadmap.md) 的档案与 [decisions.md](decisions.md) 的决策记录）。逐条决策看
> [decisions.md](decisions.md)；内核规格看 [contracts.md](contracts.md)，冲突以后两者为准。
>
> 规则只有一条——**没写进这里的未来工作，不进代码；做完的，从这里删掉。**
>
> **这份文件会被反复重排，所以别的文档不要引用本文的节号**（节号一挪，引用就错位）。要指代
> 这里的事，就写条目的名字；正文的章节顺序只服务本文自己的可读性，随时可改。
> 长期有效的工程准则与边界不属于待办，所以不在本文：见 [development.md](development.md)
> 的「工程准则与边界」。

**顺序即章节顺序，上面的先做。** 三段：

| 段 | 里面是什么 | 什么时候动 |
|---|---|---|
| 2.0 | 一条线八版，下一版 1.7；每版除形态外必带一件当前形态可用的 | **现在**（1.6 已于 2026-12-15 发版） |
| 并行 | 决策编号治理，只动 docs 与 ci，不抢版本线的文件 | 随时插入 |
| 等触发 | 都卡在一件外部的事上：许可证、一次测量、一个产品取舍 | 条件到了再排 |

- 规模记号按 **AI 实做速度**估（2026-11-05 口径）：**S** ≈ 20 分钟，**M** ≈ 1 小时，**L** ≈ 几小时；
  均含测试与文档。旧条目里按人日写的档不再折算，看到时以这里为准。
- 版本记号：一个版本 = 一组完整的、可验证的收口；不把半截工作留成版本边界。
- 批次记号：批次用大写代号（`SRV3b`、`MA1`、`CONNFIX` 等），跨文档引用写代号，不要用节号。
- 2.0 的整体设计（信号总线、目标、主动性、插件面、多 agent、拆分、沙盒、连接器、控制台）不在
  本文：见 [aquarius-next-stage.md](aquarius-next-stage.md)。那份是规划与实现参考、不是权威，
  实现时发现问题可以直接改，改完把结论写回 [contracts.md](contracts.md) 或决策记录。

---

## 2.0：本地 7×24 自托管（1.5 起至冻结，一条线）

> 目标形态：一个长期跑在本机的 agent 组——多会话并存、起轮权离开界面、状态跨重启、能远程用。
> 设计与风险全在 [aquarius-next-stage.md](aquarius-next-stage.md)（1–12 节是形状）。**本文记排期**
> ——由哪几批组成、每批做什么、怎么验收、现在走到哪。批次与验收冲突时以本文为准；设计与
> contracts 冲突时以 contracts 为准。

**这条线交付整个设计，不留尾巴**：外壳在前，机制在后。顺序不是偏好，是依赖——总线要事件带上
会话寻址（MA2），自主轮要起轮权离开界面（SRV2、SRV3），沙盒要运行端（SRV4b），连接器要插件面
（PLGFACE）。所以外壳不先立住，机制每做一样都要回头改一次。

**八个版本，一条线**。版本按主题收口，不按条目均分——一版里放得下就一起做，拆开只会多一轮回归。
每版两列价值：一列是形态（跟进的用户才用得上），一列是**当前形态就能用上的功能**：

| 版本 | 形态与机制 | 当前形态就能用上 | 状态 |
|---|---|---|---|
| 1.5 | MA1 + MA2、CFGSC | 四件可见项：rewind 提示（D396）、附件清理（BLOBGC）、输入草稿（D397）、会话级设置（D398） | 已发布 2026-12-14 |
| 1.6 | SRV2、SRV3a（含 SRV1b、SRV4a） | UPDATE（U1、U2）；RELPACK 发布格式与发版工具；CU 骨架（S0） | 已发布 2026-12-15 |
| 1.7 | MA3c | CU S1（Windows 读，收编旧桌面工具）；模型面文案整理 | 进行中 |
| 1.8 | SRV4b、SRV5、SRV6 | BACKUP 备份增量与加密；EXPORT 导出文件输出器；NOTIFY 通知改进程气泡 | 未开始 |
| 1.9 | PERM、BUDGET、BUS、AUTO、CONNFIX | THEME 多颜色主题预设 | 未开始 |
| 1.10 | GOAL、MA4、MA5 | MEM 记忆第二提供者；TTSW 语音流式合成 | 未开始 |
| 1.11 | SANDBOX、CONN、PLGFACE | JOB 后台任务持久化；ACP 会话内复用子代理 | 未开始 |
| 2.0 | MA6 端到端验收与文档、插件契约 v1 定版 | CU 第三批（治理与技能文本） | 未开始 |

**四条排期规则**（每批开工时都看得见）：装配根只改一次；协议与它的第一个消费者同版；每版留
一件用户看得见的；**这一件必须是当前形态就能用上的**。最后一条是硬的，也是最容易被忽略的——
形态价值（浏览器、多端、远程、自起轮）只对跟进了新形态的人成立；只在本机用当前形态的人，
如果一版里只有形态，他会认为这批更新与自己无关。

**逐批清单·外壳**（批次边界已定，内部不预先拆条；开工前在该行下面补细目，做完即删。
MA1、MA2、SRV3b、MA3a、MA3b 与 MA3c 已做完、已从下表删去，结论见 D399 / D400 / D405 与 [roadmap.md](roadmap.md)）：

| 批次 | 做什么 | 验收 |
|---|---|---|
| SRV4b（1.8） | 运行端绑定、换绑注记、断线报因不漂移、确认广播挂起 | 单端轮次的工具面与今天逐字相同；换绑后下一轮有注记且 system 前缀未变；环境断线报因且不漂移；没有在线界面端时确认一直挂着；重启后那一轮以明确错误结束 |
| SRV5（1.8） | 六步切片验收与四篇文档 | 设计 9.16 的六步一次走通 |
| SRV6（1.8） | Linux 与 macOS 纯运行端；Android 壳四件事加移动布局 | 两个平台纯运行端可用；壳四件事与移动布局可用 |
| PLGFACE（1.11） | 插件面按宿主取交集：`Provides` 与 `Requires` 求交，未知面按「不认识就不给」处理。与 CONN 同版——CONN 要往面里加「工具发现」，改的是同一处；**面词表的定版在 2.0**（冻结清单第 6 项） | 两个宿主暴露不同面时插件只拿到交集；未知面不静默通过；1.11 收口后 2.0 只定版不加面 |

拆批只有三处，理由都是「没有消费者就别先写协议」：SRV1 分两半，1a 事件寻址随 MA2（1.5）、
1b 线格式随 SRV3a（1.6）；SRV3 分两半，只有一个浏览器时「平权入队、命令通道、重连快照」全用
不上；SRV4 分两半，4a 确认走线并入 3a，4b 运行端绑定排到 1.8。

**逐批清单·机制**：

| 批次 | 做什么 | 验收 |
|---|---|---|
| PERM（1.9） | 权限档与 `perm.max` 天花板：收紧强制降档并留痕，放宽不自动放宽 | 部署级上限生效，越档的会话被降档且审计有记录；改上限后已在跑的会话按更紧一档；插件拿不到越过本档的工具 |
| BUDGET（1.9） | 用量分项与阈值：`/usage` 分项、超额前提早停 | 一轮的输入输出分项可查；逼近阈值时先停并落一条可见记录，不撞死在硬上限上；重启后不清零 |
| BUS（1.9） | 信号总线：订阅制投递、落树、进上下文，加进程级流水与 `signal_history` | 订阅者收到信号并进下一轮上下文；未订阅者 Inbox、树、上下文三处都没有；订阅清单进 system、事件内容不进；流水可按时间查回 |
| AUTO（1.9） | 主动性：定时器与信号驱动的自起轮，起轮受档位与预算约束 | 到点自己起一轮并落树；档位或预算不许时不起轮且记因；没有在线界面端也能跑完；判成 `ask` 的调用挂起等人，不替人裁决 |
| CONNFIX（1.9） | MCP 四条实测缺陷：工具表翻页取全、注解比声明严、业务调用失败判活并重连、读 `StructuredContent` | 页大小 2、共 5 个工具时 5 个都在；声明 safe 但 `destructiveHint=true` 的工具投影为危险；对端消失后靠业务失败判活并重连；只给结构化输出的调用有正文 |
| GOAL（1.10） | 常驻目标：状态机、三处落点、跨重启 | 一个目标跨多轮推进，重启后状态还在；达成、放弃、超期三条出口各写一条树节点；模型看不到别人的目标 |
| MA4（1.10） | 协作层：跨 agent 注入、`peer_send`，走总线与插件面通道 | 一个会话能把结论投给另一个并让对方进上下文；未订阅者收不到；环路与深度上限生效 |
| MA5（1.10） | 委托与结果回传：请求-响应配对、超时、取消、深度上限、权限口径。**契约级，先写 contracts 再动码** | 父派活、子做完回传、父继续；超时与取消各有明确终态；子拿不到父的档位以上；并发槽留一个给人 |
| SANDBOX（1.11） | 运行环境沙盒：容器隔离、挂载按映射表、离线可启 | 工具在容器里跑，宿主路径不泄漏；同路径挂载按 `{host,target,mode}` 换算（S1 实测：Windows 不能同路径）；无网络时能起；非 full-access 档才开写 |
| CONN（1.11） | 连接器：MCP 工具面按需发现（协议层优先、宿主兜底），422 时整份去掉 defer 重发 | 装第三个 server 后工具面不撑爆，折叠的工具能被搜索到并调用；422 回落且请求形状不变 |

**逐批清单·随版附带**（每版一件当前形态就能用上的；这些不依赖新形态，独立可发）：

| 批次 | 做什么 | 验收 |
|---|---|---|
| NOTIFY（1.8） | 通知改自家进程气泡：弃外部命令，复用托盘基建在进程内发，顺带升级系统 toast | 后台完成时出气泡、点击回到该会话；全程无子进程；关掉通知后不出；发送失败不打断主流程 |
| BACKUP（1.8） | 备份增量与加密：归档只写变更块，口令加密。定时不在本批（等 SCHED 拍板） | 增量归档显著小于全量；无口令解不开、有口令能完整恢复；旧归档仍可读 |
| EXPORT（1.8） | 导出文件输出器：每条回答镜像到一个文件（`OutputAdapter` 形态） | 开启后每条回答追加到指定文件；工具内部数据不进；关闭即停；写失败不影响主流程 |
| THEME（1.9） | 多颜色主题预设：在现有令牌系统上加 3–4 套纯数据预设（浅深各一版）。**不做会话背景**——窗口是自绘异形圆角，背景图会露出裁切边缘，每处自绘都要单独处理，收益不抵 | 切预设即时生效、重启记得住；每套都覆盖全部令牌；不留任何一格未定义颜色 |
| TTSW（1.10） | 语音流式合成：`Synthesizer` 端口交出音频流，边收边放 | 长回答第一句先响；中断即停；失败回落整段合成 |
| MEM（1.10） | 记忆第二提供者 `layered`：四层 + `src` 追溯 + 提案写入 + 按需召回（设计 14.2） | `memory.source=layered` 可写可召回；`src` 指回原消息；`superseded` 不进常驻；切回 `doc` 一行配置、两套数据不混 |
| JOB（1.11） | 后台任务持久化：任务表落本地，跨重启可见可续 | 重启后未完成任务仍在并能继续；删会话连带清理；不引入 cgo |
| ACP（1.11） | 会话内复用子代理：`session/resume` + 句柄落 `<profile>/delegate/`，端口复用位已留 | 同一个子代理在同一会话里能续聊；句柄重启后还在；外部会话不进本仓树 |

### 主件：内置 Computer Use（CU，L）

桌面操作现在只能靠外挂 MCP。这类工具最需要的东西恰好都在进程内：窗口列表、截屏、权限档、
审计、会话与执行槽。用户 2026-12-14 拍板内置，不做外挂；2026-12-15 拍板**骨架提前到 1.6**；
同日再拍板 **1.6 只做 S0**，Windows 读与坐标输入进 1.7，macOS 因手上没有机器**只做预留**；
2026-12-16 再改：**1.7 的 CU 只做 S1**，坐标输入 S3 挪到 2.0。2026-12-18 拍板：S1 收编旧的
`window_list` / `screen_capture` 进 `computer_read`（含整桌面截图，整工具 `Safe`，取代 D178 的
「截屏逐次确认」），同时**不向模型披露权限档**（档位只决定要不要弹确认，不是能力边界），
无人值守另给一条尾部说明；默认人格改两段式兼顾任务与日常/RP。细目见下。

**原排 2.0 的两个理由，现在怎么算**：① 工具面词表在 PLGFACE（1.11）之后才稳定——第一批只用
今天的 `Spec.Risk` 两档（`computer_read`=Safe、`computer_act`=Confirm），不新增权限语义，
PLGFACE 定版时把这两个工具登记成内核工具即可；② `perm.max` 的语义在 PERM（1.9）才立住——
第一批的判定形状就是「静态风险档 + 现有矩阵」，等 PERM 落地再谈分档细化，那时改的是判定表
不是工具面。**已知返工点**：S4 的治理（间隙闸、held inputs）要等 PERM 的判定形状，因此不进
第一批。

**两个工具，不是一个。** `computer_read`（Safe：列窗口、读元素树、截图）与 `computer_act`
（Confirm：invoke、setValue、点击、键入、按键、滚动）。拆开是因为 `Spec.Risk` 是静态的，
读和写不能同档；也正因为按工具拆，第一版不需要「按调用申报风险」这种新能力，更不需要应用
粒度授权——授权粒度就是工具本身。

**分三层，把平台差异登记成数据。** 工具层（`computer_read` / `computer_act`）只认平台无关的
词表；中间是 `port.Computer`；底层一个 OS 一份实现（`windows` 走 UIA + Win32，`darwin` 走
AX + CGEvent，其余给桩）。差异不做「抹平」，做申报：握手时实现报能力，工具层按能力裁剪字段与
错误提示。

端口与它的判据（能力四态、错误码、id 时效、串行槽的位置）已随 S0 定稿并写进
[contracts.md](contracts.md) §5.24，这里不重复。`Input`（坐标输入）与 `HeldInputs`/`ReleaseHeld`
（账本）随 S3、S4 加进同一个端口。

**桌面串行槽**：进程内只有一个权威槽。两个会话同时要操作时排队，不并发点鼠标；读与写也走同一
条队列，避免读到的快照在写的间隙里过期。S0 已落（`internal/adapter/computerqueue`，排队可被 ctx 取消）。

**能力握手**——同一份工具对两台机器问出不同的可用面：

| 字段 | Windows | macOS | 别的平台 |
|---|---|---|---|
| `accessibility` 权限 | 恒 true（无此概念） | TCC 辅助功能，未授权只剩截图 | false |
| `screenRecording` 权限 | 恒 true | TCC 屏幕录制 | false |
| 路由 `accessibility` | UIA pattern | AX action | false |
| 路由 `window` | `PostMessage` | 需 SkyLight 私有符号，缺失即降级 | false |
| 路由 `system` | `SendInput` | `CGEventPost` | false |
| 键盘作用域 | app / window | app（AX 焦点） | 空 |
| `desktopAvailable` | `WTSQuerySessionInformation` | 会话字典 + 屏幕锁定 | unavailable |

**归一到平台无关的六件事**：

- **树投影成行文本**：UIA 与 AX 各写一份遍历，出口是同一份「缩进行 + 元素 id + role/name/value/
  actions」。模型只读这份文本；元素 id 是实现发的不透明串，只在那一份快照里有效，换窗口即作废。
  旧 id 不回退成坐标点击，直接报错让模型重读——id 复用是这类系统最常见的误操作来源。
- **坐标归一**：模型只给两种坐标，截图像素与窗口内千分比（0–999）。实现只报 `nativeBounds` 与
  `scale`，换算放在 Go 侧：macOS Retina 是 2 倍点像素、两套 API 的 Y 轴还相反，Windows 有 DPI
  缩放，这些都在这一层吃掉。窗口尺寸变了才作废坐标，移动不作废。
- **路由枚举**：`accessibility` → `window` → `system`，干扰梯度就是按这个顺序选，能走 pattern
  就不发事件，能窗口内投递就不动系统指针。这是「能不能」之外的「该不该」，写进工具描述。
- **held-input 账本与输入间隙放 Go 侧**：一次 down 必有一次 up，会话结束按逆序释放。实现只提供
  原始动作与「用户最近一次物理输入」时间戳（Windows `GetLastInputInfo`，macOS `CGEventSource`
  空闲时间）。S4 的治理因此只有一份实现，不按平台写两遍。
- **错误码统一**：`STALE_SNAPSHOT` / `WINDOW_CHANGED` / `INPUT_BUSY` / `PERMISSION_DENIED` /
  `DESKTOP_UNAVAILABLE` / `TARGET_UNRESPONSIVE`。HRESULT、`AXError` 只进日志。
- **动作后采样前台变化**（`foregroundChanged`，Windows `GetForegroundWindow`、macOS 活动应用），
  模型据此判断有没有抢走焦点。

**Windows 实现要点**：COM 套间是 per-thread 的，goroutine 会迁移，因此一条专用线程
（`LockOSThread` + `CoInitializeEx` MTA）、一条请求队列、一个 deadline，不就地直调。客户端超时压到
`ConnectionTimeout=500ms` / `TransactionTimeout=2000ms`（后者默认 20 秒），外面再套看门狗，到点
报「目标没响应」。管理员窗口受 UIPI 阻挡，报 `PERMISSION_DENIED`。

**macOS 实现要点**：AX 是 C API，必须 cgo；树按进程读，属性要批量取（`AXUIElementCopyAttributeValues`
一次一个属性会慢一个数量级）。`setValue` 走 `AXValue` 或 setter action，`invoke` 走 `AXPress`。
`AXIsProcessTrusted()` 与 `CGPreflightScreenCaptureAccess()` 分别决定读树与截图能不能用，未授权时
给一个「打开设置对应面板」的动作。后台窗口内输入靠 SkyLight 私有符号（`SLEventPostToPid`、
`CGEventSetWindowLocation`），用 `dlopen` 动态取，取不到就降级成「AX action 或系统输入」，并在能力
里如实报 false。

**实现策略**：Windows 纯 Go，手写最小 COM vtable（不引 `go-ole`、不改 `go.mod`）。macOS 没有纯 Go 路径，
`//go:build darwin && cgo` 链 `ApplicationServices` / `CoreGraphics` / `AppKit`；代价是 macOS 上
`CGO_ENABLED=0` 静态构建不再可能——9.10 的 server 产物在 macOS 上带 cgo 编，仍是单文件、只依赖系统
框架。私有符号只作增强，不作前提。别的平台与 `-tags nogui` 给桩，两个工具不注册。

**不操作自己**：目标进程就是本进程时一律拒绝。同进程 provider 会做直连调用，两边在同一个 UI 线程
上互等——这一类既不该做也不该给机会。两个平台各自怎么判断（Windows 比 PID，macOS 比
`NSRunningApplication` 的进程）在后面统一成一条前置检查。

**五块交付**：S0 已交付（2026-12-15，见 [releases/v1.6.0.md](releases/v1.6.0.md)），S1 排 1.7，S3 与 S4 排
2.0（用户 2026-12-16 拍板：1.7 的 CU 只做 S1），S2 只做预留（手上没有 mac 机器）。它们各自
可验收，不是预先拆好的任务单。

| 期 | 排期 | 内容 | 验收 |
|---|---|---|---|
| S1 | 1.7 | Windows 读：UIA 绑窗口读树、快照、元素 id；`invoke` 与 `setValue`；收编 `window_list` / `screen_capture` 进 `computer_read`（`Safe`，含整桌面截图） | 读 1300 节点窗口 ≤1.5s、第二次读不重建会话；后台按下按钮而指针不动；旧元素 id 被拒；目标进程是本进程时拒绝；`view=screenshot` 省略 `window` 抓前台、`window="screen"` 抓整桌面、指定 id 抓窗口；模型面不含权限档与确认承诺 |
| S2 | 预留 | macOS 读：AX 读树与快照、`invoke`/`setValue`；两项 TCC 权限与引导、未授权时的报因 | 一旦有 mac 机器：读 1300 节点窗口 ≤2s（cgo 与批量取值都要实测）；未授权时报 `PERMISSION_DENIED` 并给打开设置的动作；本进程拒绝 |
| S3 | 2.0 | 坐标输入：点击、键入、按键、滚动、拖拽；截图像素与千分比映射；路由梯度（AX → 窗口消息 → 系统输入） | 后台往记事本（Windows）打字不抢焦点；映射后的落点与看到的像素一致 |
| S4 | 2.0 | 治理：输入间隙闸、held inputs 跨调用释放、窗口活动提醒、`computer-use` 技能文本 | 用户正在打字时不插进去；按住 Ctrl 有提醒、取消后无残留按键；被拒后模型不原地重试 |

**S1 细目**（2026-12-19 重排，做完即删）

前置实测已完成（见下文两条实测）；模型面文案整理的前三项（不披露权限档、无人值守尾部说明、
默认人格两段式）已在 `85ddb7da` 交付。以下是剩余工作。

**一、Windows UIA 读与动作**

1. **COM 绑定**：按现有纯 Go 风格手写最小 vtable，不引 `go-ole`、不改 `go.mod`。只封装 S1 用到的
   接口与类型：`IUIAutomation`、`IUIAutomationElement`、`IUIAutomationTreeWalker`、
   `IUIAutomationCacheRequest`、`IUIAutomationElementArray`、`IUIAutomationInvokePattern`、
   `IUIAutomationValuePattern`，以及 GUID、BSTR、VARIANT、SAFEARRAY 的最小读写。ControlType 名称、
   Pattern/Property id 与 HRESULT 映射集中在 `computerwin` 内部。
2. **工作线程与超时**：`computerwin.New()` 持有按需启动的 UIA 工作线程。线程执行 `LockOSThread` 与
   `CoInitializeEx(MTA)`，只创建一次 `IUIAutomation`，并设置 `ConnectionTimeout=500ms`、
   `TransactionTimeout=2000ms`。所有 COM 操作进入同一条请求队列，调用方带 ctx 截止时间；看门狗
   到点返回 `ErrComputerUnresponsive`，不阻塞串行槽。第二次 `Snapshot` 复用同一线程与 COM 对象，
   不重新初始化。
3. **能力与前置检查**：Windows 的 `Accessibility` 与 `ScreenRecording` 都报 true；`Routes` 只报
   S1 实际可用的 `accessibility`，`KeyboardScope` 留空到 S3。六个操作入口先查 `DesktopState`，
   按结果返回 `ErrComputerNoDesktop` / `ErrComputerLocked` / `ErrComputerUnavailable`。目标进程
   PID 等于本进程时，`Snapshot` 与 `Act` 报 `ErrComputerSelf`，不进入 UIA。
4. **应用与窗口**：`Apps` / `Windows` 复用 `screencap.Windows` 的 GDI / DWM 清单并补最小化标记；
   `Apps` 按 PID 归并并带窗口数；`Windows(app)` 在 app id 为空时返回全部，否则按 app id 过滤。
   实现发放不透明 id：app id 对应 PID，窗口 id 对应 HWND；每次使用校验窗口仍存在且 PID 未变，
   失效时报 `ErrComputerWindowChanged`。`"screen"` 是截图保留目标，窗口 id 不得与它相同。
5. **Snapshot**：
   - 目标窗口取 `req.Window`；空串取前台窗口，找不到报 `no foreground window`。用
     `ElementFromHandle` 绑窗口根节点，走控制视图（`ControlViewWalker`），用一份
     `IUIAutomationCacheRequest` 缓存 Name、ControlType、Value、IsEnabled、BoundingRectangle
     与 Invoke / Value pattern，减少跨进程往返。
   - 节点上限取 `req.MaxNodes`，0 用默认 1500；字符上限取 `req.MaxChars`，0 用默认 24000。
     到限时截断并置 `Truncated=true`，只丢整行，不切半行。无名称、无值、无动作的纯容器不输出行，
     子节点继续遍历，缩进按最近的有效父节点计算。
   - 文本每行 `- [eN] role "name" value="..." actions=invoke,setValue`，每层两个空格缩进；
     名称与值压掉换行与控制字符、转义引号并限制长度。只给支持对应 pattern 的元素列 action。
   - 快照 id 形如 `sN`，元素 id 形如 `eN`，只在最新一份快照有效；生成新快照时释放上一份的
     COM 引用，旧 id 一律 `ErrComputerStaleSnapshot`。窗口消失、PID 变化或 UIA 元素失效报
     `ErrComputerWindowChanged`。
6. **Act**：只支持 `invoke` 与 `setValue`，参数校验仍在工具层。先验快照 id 与元素 id，再验窗口
   仍存在且 PID 未变。`invoke` 调 `InvokePattern.Invoke()`，`setValue` 调
   `ValuePattern.SetValue()`；全程不移动指针、不抢焦点。元素不支持所需 pattern 时返回具体错误
   文本，不用 `ErrComputerUnsupported` 表示平台缺失。动作前后各取一次 `GetForegroundWindow`，
   变化时 `ForegroundChanged=true`。访问拒绝映射 `ErrComputerPermission`，COM 超时映射
   `ErrComputerUnresponsive`。
7. **截图**：`Screenshot` 由窗口 id 找到 HWND 后调 `screencap.Window`，窗口失效报
   `ErrComputerWindowChanged`；`Screen` 调 `screencap.Screen`。最小化窗口沿用现有 DWM 缩略图路径。
   截图坐标与像素映射留到 S3。

**二、收编旧桌面工具与端口清理**（与实现同批落）

- 模型面只留 `computer_read`（`Safe`）与 `computer_act`（`Confirm`）；`view` 仍为 `apps`、`windows`、
  `tree`、`screenshot`。`view=windows` 已含旧 `window_list` 全部信息（id、app、标题、矩形、前台、
  最小化），句柄不再跨工具传递。
- `view=screenshot` 的 `window`：省略抓**前台窗口**；`"screen"` 抓整个虚拟桌面（全显示器）；
  其他值为 `view=windows` 给出的窗口 id。`"screen"` 是保留字，解析时先判保留字。前台窗口从
  `Windows(ctx, "")` 里找 `Foreground` 那条，找不到报
  `no foreground window; pass a window id or "screen"`，不静默抓空。
- 截图沿用 `maxCaptureEdge=1600` 缩放、PNG 进附件库随结果内联、长边缩小后回填原尺寸；结果文本一行：
  `captured <what> (<w>x<h>, ...); the image itself is provided with this result.` 整桌面的
  `<what>` 写 `the whole desktop`，省略 `window` 写 `the foreground window`，指定 id 写
  `window <id>`。附件名区分 `screen.png` / `window.png`。
- 风险档：整个 `computer_read`（含整桌面截图）为 `Safe`，`computer_act` 仍 `Confirm`。这是对
  D178「截屏逐次确认」的取代：实施时记一条新决策，同步 contracts §5.24、§5.11 与 decisions。
  隐私边界改为「`computer.enabled` 显式开启 + 默认只抓前台窗口 + 整桌面须显式 `window="screen"`」。
- 描述重写（一段一行）：读操作不改任何东西、各 `view` 一句、`screenshot` 目标与缩放、元素 id 时效、
  最小干扰原则；不写任何确认或权限档措辞。`computer_read` 的描述与 schema 按能力裁剪：
  `Accessibility=false` 不列 `tree`，`ScreenRecording=false` 不提 `screenshot`；报因前缀统一为
  `computer_read:`。
- 端口与装配：
  1. `port.Computer` 补整桌面截图 `Screen(ctx) (Image, error)`；`computerqueue` 同步转发 `Screen`，
     `computerstub` 返回 `ErrComputerUnsupported`。`computerwin` 复用
     `internal/adapter/screencap` 的 GDI / DWM 抓法实现 `Screenshot` 与 `Screen`；`screencap`
     保留为 Windows 私有截屏原语目录，窗口结构补 `Minimized` 字段并去掉 `port.Capture` 依赖，
     在 `internal/arch/gates_test.go` 的 `sharedPeers` 登记为 `computerwin` 共用层。
  2. 收编后让 `port.Capture` 退场：删 `boot.captureAdapter()`（`capture_gui.go` / `capture_nogui.go`）、
     `toolbuiltin.Deps.Capture`、`cmd/modelsurface/stubs.go` 的 `docCapture`；`port/capture.go` 的
     `Capture` / `WindowInfo` / `ErrCaptureUnsupported` 一并清掉，`Rect` 与 `Image` 迁入
     `port/computer.go` 后删除该文件。
  3. `ComputerCapabilities` 删 `Usable()`，改为 `Readable()`（`Desktop == ok` 且 `Accessibility` 或
     `ScreenRecording`）与 `Actable()`（`Desktop == ok && Accessibility`）两个判据：
     - `computer_read`：`computer.enabled` 且 `Readable()`；未授辅助功能仍能截图。
     - `computer_act`：`computer.enabled` 且 `Actable()`。
     - `!vision` 与 `blobs == nil` 不挡注册（清单稳定，执行期报因）。
  4. `computer.go` 合并与删除：`screenshot()` 扩成三种目标（前台、`"screen"`、id），复用 `fitPNG` /
     `blobs.Put` / `Images`；删 `screen.go` 的 `windowList`、`screenCapture`、`parseHandle`，共享辅助
     （`fitPNG`、`cleanWindowTitle`、`maxCaptureEdge` 等）迁入 `computer.go`；`toolbuiltin.go` 删
     `envTools`、`envNames`、`Deps.Capture`；`screen_test.go` 有效用例并入 `computer_test.go`。
  5. 连带：`uigui/settings_page_tools.go:155` 从 `net` 分组删两个旧名（`computer_read` /
     `computer_act` 按 `computerNames` 入清单）；`internal/common/i18n/{en,zh}_adapter_gate.go`
     删 `tool.label.window_list`、`tool.label.screen_capture`；`starlarkrun.go:164` 示例、
     `domain/toolsearch/toolsearch.go:33`、`toolbuiltin/file.go:240` 的注释与示例，以及
     `app/prompt_test.go`、`uigui/imgthumb_test.go` 与 `boot/blobadmin_test.go` 的假工具名改为
     `computer_read`；`docs/overview.md:147` 目录说明同步。
  6. 用户文档：`docs/usage.md:189-190` 两行并入 `computer_read` 一行（`window="screen"`、默认前台、
     仅 Windows、无视觉报因）；`docs/configuration.md` 的 computer 段写「总闸管读写和截图、默认仍关、
     开启后才可用」，并写升级影响（旧 GUI 构建截图默认可用，收编后需开 `computer.enabled`）。

**三、模型面硬折行与披露同步**

1. **硬折行校验**：模型面文本一段一行，源码内用引号相邻分支拼接，只在列表项、小节与结果字段处放
   `\n`。`cmd/modelsurface -check` 增加句中硬折行检查：上一行不以句末标点、冒号、分号、右括号收尾，
   下一行以小写字母开头时报错；`main_test.go` 补正反例；现有条目全部整改通过。
2. **披露同步**：`annotations.zh.yaml` 删 `tool_spec.window_list.description`、
   `tool_spec.screen_capture.description`，更新 `computer_read` / `computer_act` 与新增固定文案的译文
   并 `-ack` 刷指纹；重跑 `cmd/modelsurface` 生成 `texts.md`（工具数 37 → 35），
   `docs/model-surface.md` 的条数口径同步。

**四、测试与验收**

- Windows 集成测试（`DesktopState()!=ok` 的会话跳过）：helper 子进程建顶层窗口与控件，覆盖：
  - 1300 节点窗口的读取与文本投影 ≤1.5s（测试调高 `MaxNodes` / `MaxChars` 容纳全部节点）；
  - 连续两次 `Snapshot` 复用同一 UIA 线程与 COM 对象，内部计数或线程号断言不重建会话；
  - 后台 `invoke` 触发按钮处理器，同时 `GetCursorPos` 与 `GetForegroundWindow` 不变；
  - `setValue` 修改编辑框文本；旧快照或旧元素 id 返回 `ErrComputerStaleSnapshot`；
  - 目标窗口属于本进程返回 `ErrComputerSelf`；窗口关闭或替换后返回 `ErrComputerWindowChanged`；
  - 通过注入阻塞路径验证超时返回 `ErrComputerUnresponsive`。
- 单元测试：Snapshot 文本投影（缩进、转义、跳过容器、节点与字符截断不切行）、id 生命周期、
  COM 错误映射、worker 队列 ctx 取消、未支持 pattern 的报因。
- `computer_read`：`view=windows` 字段齐全且带 id；`screenshot` 无 `window` 抓前台、`"screen"` 抓
  整桌面、指定 id 抓窗口；`"screen"` 不与 id 混淆；附件名与结果文本；缩放与回填；`!vision`、
  `blobs == nil`、没有前台窗口的报因；`tree` 快照仍要求 id 来自 `view=windows`。
- 注册：`computer.enabled` 关时不注册任何桌面工具；仅 `Accessibility=false && ScreenRecording=true`
  时只注册 `computer_read`（无 `computer_act`）；`nogui` 不注册。
- 清理断言：`AllNames` 不含 `window_list` / `screen_capture` 且顺序稳定；`toolsearch`、管理页分组、
  i18n key 测试同步；`modelsurface` 测试更新工具集与硬折行校验。
- 门禁：`gofmt -l`、`go vet ./...`、`go test ./...`、`go test -race ./...`（至少 `computerwin` /
  `computerqueue` / `toolbuiltin`）、`go run ./cmd/modelsurface -check`、`docsync -check`、
  `go run ./cmd/linuxgate`（端口接口变更后非 Windows 构建仍须通过）。

**五、分笔顺序**（按 AI 实做口径约 M–L）

1. `cmd/modelsurface` 硬折行检查与现有条目整改（S，独立提交）。
2. 读工具收编与截屏落位：端口 `Screen`、`computerqueue` / `computerstub`、`screencap` 原语化与
   `sharedPeers` 登记、`computerwin` 的 `Apps` / `Windows` / `Screenshot` / `Screen`、能力判据拆分、
   `computer_read` 三目标截图与注册门、删除旧工具与 `port.Capture`、UI / i18n / 连带清理、
   取代 D178 的决策与 contracts / usage / configuration / model surface 同步（M）。此笔 Windows
   的 `Accessibility` 仍报 false，`computer_read` 先提供 `apps` / `windows` / `screenshot`，
   `computer_act` 不注册。
3. UIA 读与动作：COM vtable、工作线程、`Snapshot`、`Act`、`Accessibility=true`、集成与性能测试、
   `computer_read` 描述补 `tree`、模型面与文档同步（L）。
4. 收口：全量门禁、`plan.md` 删除 S1 细目、更新 `roadmap.md` 与 v1.7 发布说明（随发布）。

**S2 为什么只做预留**：macOS 那条腿比 Windows 大——要自己写 cgo 绑定、属性批量取值与树遍历，
还多一层权限形态问题。而这一切都要在真机上实测（见下面的实测第 2 条），手上没有机器就写不出
能验收的东西。S0 的桩已经把平台差异收在能力握手一处，等有机器时按同一份端口补实现即可；
在那之前 macOS 上两个工具不注册，工具描述也不必写「本机暂不支持」——它们根本不出现。

**第一批开工前必须先落两条实测结论**：

1. **无交互桌面的会话里能不能用。** server 角色常跑在服务或断开的 RDP/SSH 会话中；结论进
   `desktopAvailable` 三态（ok / no-desktop / locked）。**探测已随 S0 落地**（
   `internal/adapter/computerwin` 的 `DesktopState`），2026-12-19 实测如下：
   - 本机交互桌面报 `ok`（session 1）；VM 上的活跃 RDP 会话也报 `ok`（session 3）。
   - 同一 RDP 会话用 `tsdiscon` 断开后，探针进程继续采样，输出变为 `no-desktop`
     （`this session is disconnected`）。
   - SYSTEM 计划任务与 SSH 进程在 session 0 均报 `no-desktop`
     （`this process runs outside an interactive session`）。
   判据定为：session 0 直接拒绝；WTS 连接状态不是 active 时拒绝；active 时打开输入桌面并读名称
   （`Default` 为 `ok`，`Winlogon` 为 `locked`）。不能拿进程会话号与控制台会话号比较，
   活跃 RDP 会话会被误判为没有桌面；`TestClassifyDesktop` 锁定各分支。
2. **macOS 的 TCC 授权落在谁身上。** TCC 按「负责进程」授权：从终端起的裸二进制，权限记在终端
   头上，换个终端或重编一次就再问一遍。要实测三种形态——终端里直跑、`.app` 包装、launchd 常驻——
   哪种能稳定拿到并保住辅助功能与屏幕录制。这条决定 macOS 的交付形态（可能要多一个 `.app` 壳，
   与「单文件」有张力），必须在 S2 动工前落。**S2 已因没有机器转为预留，这条随之等有机器时再做。**

**依赖**：UIA 是 COM，本仓没有现成 COM 绑定（`screencap` 走的是 Win32 + GDI）。S1 按现有风格
手写最小 vtable，不引 `go-ole`、不改 `go.mod`；这一步占 S1 的大头。AX 侧没有这条选择：
`ApplicationServices` 只有 C API。

**模型侧还有一条不属于权限档的东西**：干扰梯度。能后台 `invoke` 就别抢焦点，能还原窗口就别调
系统输入，最后才动鼠标键盘，并且要求从最小干扰开始。梯度就是上面那条路由枚举的使用顺序；写进
工具描述与 `computer-use` 技能，不新增权限规则——权限回答「能不能」，梯度回答「该不该」。

**不新增冻结项**：两个工具都属冻结清单第 4 项的「内核工具」；配置只多一个默认关闭的开关；
第一版没有应用粒度授权，因此没有新的磁盘格式。

**明确不做**：应用粒度授权（第一版整体按工具授权）；`cua_run_code` 那类常驻代码入口（本仓有
`starlarkrun`，要不要把 `computer` 暴露进去等 S1 实测后再定）；sidecar 子进程（参照的 harness 用
独立原生 helper + JSON 协议，本仓交付形态是单文件，两个平台都做进程内，macOS 用 cgo 而不是拉一个
helper 出去）；把私有符号当必需依赖（缺失就降级，能力里如实报 false）；`Windows.Graphics.Capture`
同款捕获——spike 实测现有三条路覆盖 8 类窗口含最小化，而 WGC 反而抓不到最小化窗口；提权
（不在能力范围内）。

**已知限制**（随功能一起写进用户文档）：

- Windows：不提权就操作不了管理员权限的窗口；跨进程操作受完整性级别约束；`ValuePattern` /
  `SelectionPattern` 尚未实测，只验过 `Invoke`。
- macOS：未授予辅助功能时只能截图、不能读树、不能发 action；屏幕录制未授权时不能截图；私有
  符号缺失时窗口内后台输入降级成系统输入（会抢焦点）；macOS 上产物不能 `CGO_ENABLED=0`。
- 两台机器共同的：没有交互桌面（服务会话、锁屏）时只有 `DESKTOP_UNAVAILABLE`，不尝试唤醒。

### 排期已知后果

**两条已知后果**：「巡检别的机器」依赖 SRV4b（1.8）——主动性排在 1.9，赶得上，但再往前挪就不
成立，文档也不能在那之前承诺多机巡检；CFGSC 是 MA1 的输入，不是它的后续。

### 2.0 冻结清单（十一项）

此后同 `pluginapi` 口径：只增不改。前七项是外壳与线格式，后四项随机制落地才有东西可冻——
这也是机制必须在冻结前交付的理由。

1. 线格式 v1：事件种类、快照形状、端点。事件结构的 `json` tag 已补齐，字段名即协议名，
   改名等于改协议。
2. 构建产物与角色：`aquarius`（带 GUI，`-mode` 四态）、`aquarius-server` / `aquarius-runtime`
   （不带 GUI，角色构建期固定）、`aquarius-ui`（带 GUI，固定界面端）；文件名即角色。
3. 设备配对与令牌。
4. 内核工具与环境工具两类。
5. 审计的 `actor`、`client`、`turn` 三个字段。
6. 插件契约 v1：面词表、`Provides` 与 `Requires`、交集规则、未知面处理。实现由 1.11 的
   PLGFACE 立住，本版只把面词表定版——定版之后不再长面。
7. 配置三层与 `settings` 块：部署、会话、客户端的划分，会话 JSON 顶层字段名与继承规则。
8. 信号：种类词表、订阅清单的形状、`signal_history` 的边界。
9. 权限：档位词表与 `perm.max` 的语义（收紧强制、放宽不自动）。
10. 目标：状态机与三处落点。
11. 环境：`mounts` 的 `{host,target,mode}` 项与 `mode` 档。

**升到 v2 的触发条件只有三条**：改 `Host` 方法集、改已有面或字段语义、改 `APIVersion` 断言方式。
其余一律在 v1 追加。

### 2.0 之后

没有条目。设计第 13 章的两项预留：记忆第二提供者已排 1.10（MEM）；服务端 PTC 原以 PTCS 排进
1.6，2026-12-15 拍板跳过（前提是 provider 支持，本机只有 OpenAI 兼容端点），回到「等触发再排」
的「服务端 PTC（原 PTC-3）」。两者都不依赖任何 2.0 形态——先前「等沙盒」「等机制」的判断是错的，
记在 14.1、14.2 的勘误里。

两者都只增不改：MEM 多一个 `memory.source` 档位，服务端 PTC 若重排则多一个执行位置
（`tools.ptc.executor`），都属冻结清单允许的追加；真要改已有语义，说明冻结项选错了，改冻结项
而不是绕过它。

---

## 与版本线并行：决策编号治理（GOV）

> 来源：`temp/决策编号治理方案.md`（2026-12-02 圆桌收口稿，放在 temp 不入库）。诊断是
> 「编号从决策地址变成了记账凭证」：361 个号里混着调参与单次修复，一个功能被拆成
> decide / feat / done 三笔，引用密度被当成依据强度。处置原则一条：**只把可判定的事做成
> 规则**——理由质量不进守卫，只进抽检。

- **GOV-2 · 派生闭包与不对称门禁**（M）：`decisions_index_test.go` 从索引状态列派生取代闭包
  ——环、全取代多父失败、`部分→D325@§15.3` 的范围校验（`§` 必须是 contracts 的真标题）。
  只在失败信息与 `-print` 输出，**不落 `docs/*.md`**（落盘就是第二权威）。`cmd/ci` 加一条
  不对称门禁：变更路径命中分流表却没发号 → 失败；多发号不拦。误报人工豁免，回头改类型表，
  不裁决个案。
- **GOV-3 · 指针、理由与抽检**（M）：三类指针只在出现时校验（`Dn` → 索引 → 锚；
  `§x.y` → contracts 真标题；反引号路径 / `TestXxx` → 磁盘或 `go test -list`），不强制每行
  齐全；给取代链起点、全仓高频、状态非「生效」的三类号补一句触发理由（写「为什么现在改」，
  不套背景/备选/代价三段模板）；top20 引用人工抽检索引行，只改对不上的。
- **GOV-4 · 盲测收口**（—，要 12 个人，不与代码同批）：按方案 §5.2 的门槛（中位定位耗时
  ≤ 对照 70%、错锚与误用各降 ≥30%）决定要不要扩大。不达标就停在 GOV-2..3，**不加守卫**。
- 顺序与边界：GOV-1（规则收口与断链）已完成——它管的是之后每一笔怎么记；GOV-2/3 可以
  接着做（都只动 docs 与 ci 任务，不再与版本线抢文件）。L1 断链里
  D55、D58、D65、D141 四个号压缩后没有正文段（正文只在归档，锚由长标题派生、改标题就漂），
  不补链接——造一个会漂的地址比留纯文本更糟，等 GOV-3 补派生指针时一并处理。
  不做的事：全量补 361 条理由、把 745 KB 归档搬回正文、删被取代条目、「理由必须有背景」这类
  会产出模板空话的守卫。**旧条目原文一个字不动**——不重编号、不重排索引、不改摘要。

---

## 等触发再排（backlog）

> 登记不等于承诺。这一节的共同点是**都卡在一件外部的事上**：一个许可证、一次测量、一个产品
> 取舍，或者只是想清楚要什么。条件到了就挑走，做完即删；没到就留在本节，不再重复讨论。
> 顺序按「离能动手有多近」排，不按价值排。

### 定时任务与提醒（SCHED，L，动手前拍板）

来源：本仓有 jobproc 与后台任务，没有调度器。原先挂在 1.5 顺延，1.5 发版时一并移到这里。个人助手的常见用法——「每天 9 点汇总昨天的
日志」「两小时后提醒我」——目前只能靠人记得。

**先拍板语义**：到点是「发一条提醒」还是「自动跑一轮提示词」？验收完全不同：前者只需要
通知与一条消息，后者要走完整生成链路、结果落进会话树，还牵出「会话还在不在、跑在哪个会话」。
建议第一版只做提醒，自动执行留到有真实用例再排。

做法（按提醒版）：任务表存本地（时间、文案、重复规则、启停），调度器随主进程起；到点走既有
通知面；设置页可增删改；错过的时间点在启动时补发一次并标注「错过了」。

验收：设一个两分钟后的提醒，到点弹出；重启后任务仍在；重复规则按天生效；错过补发只发一次。

明确不做：cron 表达式、跨设备同步、自动执行提示词（待拍板）。

### 生态兼容与轻度角色扮演

> 定位：个人 AI 助手 = 日常工作 + 轻度编码 + 轻度 RP + 兼容现有 AI 生态。
> 内核（会话树 / 压缩 / 记忆 / 工具 / MCP / 技能）已强于对照面，差距全在边缘。
> 动手前先按「先文档后代码」写成 [contracts.md](contracts.md) 对应节 + 决策编号。
>
> 下表的编号是原本的优先序，已完成项与已移入版本线的项不再重复（角色卡只读导入随 v0.3.0 交付，
> 见 [releases/v0.3.0.md](releases/v0.3.0.md)；世界书按关键词激活见 D294；会话搜索的界面面与
> `cache_control` 断点随 `v1.4.0` 交付，MCP server 管理界面随 `v1.2.0` 交付），跳过即可。

#### 未排期

空。主题预设已排 1.9（THEME）。会话背景明确不做——自绘异形圆角窗口下
背景图会露裁切边缘，成本与收益不抵。

### 测试并行的剩余部分

> v0.5.0 已把全量 `-race` 从 341.7 秒压到约 103 秒。

**还能压什么**：其余小包，以及 `internal/boot` 里剩下 98 个保持串行的顶层测试。

**先决条件**（都是产品代码改造，本版不做）：把语言槽从进程级收进实例、把 Windows 的
`consoleDetached` 改成原子量或移出 `run()`、把三个注入钩子改成实例字段。

原先记着「前两条是多实例装配（MA1）的副产物」，2026-12-14 核实**不成立**：MA1 做的是会话
实例，而语言槽（`i18n.current` 那个包级原子）与 `consoleDetached`（包级 `var`）都还是进程级的，
没被顺带带走。三条照旧是开工先决条件，别指望下一批顺手解决。

**判据**：全量 `-race` 2026-12-14 实测 **217 秒**（`go test -race ./...`，一次测量、全绿）。
103 秒那版记的瓶颈（`uigui` 62–64 秒与 `internal/boot` 58–59 秒互抢 CPU）因此不能再用；
重开这一条时先做一次包级分解，再决定压哪里，而不是加 `t.Parallel()`。

### 语音前处理与说话人

> VAD 已随 `v0.8.0` 交付（D295）：采集口改成推帧、`vadsilero` 逐帧判定并切段，
> 唤醒词与声纹的连续输入前置就此具备。本节只剩这两项，**各自还压着一条路径待拍板**。

#### 唤醒词：待定，暂不排版本

**卡在两处，都不在代码**：许可证干净的那条缺运行时，现成模型那条许可证不允许分发。

1. **openWakeWord** 代码 Apache-2.0，但**预训练模型是 CC BY-NC-SA 4.0**（非商业 + 传染），
   不能随二进制分发，也不能靠用户「下载即用」绕过这条限制。
2. **microWakeWord**（OHF-Voice）代码与 `esphome/micro-wake-word-models` 都是 Apache-2.0，
   模型层面干净，但 microWakeWord 要 TFLite Micro 的 INT8 运行时；Go 侧只找到 cgo 的 `mattn/go-tflite`，
   没有纯 Go 的 INT8 TFLite 解释器。为唤醒词开 cgo 会破坏「无 cgo、单二进制」的交付规则。

**三条未解路径**（要先拍板走哪条，拍完再进本文排期）：

- **自训 Apache-2.0 模型**：用开放语料训 microWakeWord 形状的 INT8 模型，许可证可自行选定；
  代价是要补一个纯 Go 的 INT8 推理内核（只覆盖该模型用到的算子），属于「为一项功能写一个引擎」。
- **外置 openWakeWord 服务**：不进程内跑，唤醒词交给用户自己起的服务，内核只做 HTTP 客户端。
  与下文声纹同一形状，代价是「单二进制开箱可用」降级为「要另起一个服务」。
- **C++ 编成 WASM 再翻成 Go**（2026-12-01 补）：仓库里已有先例——whisper.cpp 就是这么进来的
  （`internal/adapter/asrwhisper`，wasm2go 转出 Go 源码，无 cgo、无 wasm 运行时）。microWakeWord
  要的 TFLite Micro 可走同一条，不必自写推理内核。**代价要先量**：转换后的源码体积，以及逐帧
  推理能不能跟上音频帧率——这一条没量过，不能算通。

不进入任何版本的边界，也不列验收——**先定路径**。

#### 声纹识别：外置服务 + 协议位，M

**模型选型**：3D-Speaker 的 CAM++（`speech_campplus_sv_zh_en_16k-common_advanced`，代码
Apache-2.0），80 维 fbank 输入、192 维 embedding，ONNX 体积 fp32 27MB / fp16 14MB / int8 8.2MB，
中文场景可用。WeSpeaker 代码同为 Apache-2.0，但 resnet34-voxceleb 等**权重**是 CC-BY-4.0，
若走 WeSpeaker 必须逐模型核对许可证。

**为什么不进程内跑**：三个纯 Go ONNX 引擎都不够格当生产依赖——`Kazuhito00/onnx-purego-interpreter`
自述比 ONNX Runtime 慢 5–30 倍且「不作为 ORT 替代」，`AdvancedClimateSystems/gonnx` 只到 opset 13
且 2024 年后未发版，`oramasearch/onnx-go` 走 Gorgonia、自述实验性；`shota3506/onnxruntime-purego`
虽免 cgo 但通过 purego 调原生共享库，仍需分发 `.so`/`.dll`。所以**结论是外置服务 + HTTP 适配器**，
不在进程里塞引擎。

**形状**：照既有语音端口的做法办——调用方（`app`）定义一个小端口（如「音频 → 说话人标签」），
配置面按**协议位**新增一个 kind（如 `audio.speaker.kind`，`campplus` / `http` 两档），适配器把 WAV
发给服务、换回 embedding 或「是否本人」的判定。配置取值仍沿用 `base_url` / `api_key` 显式字段优先、
缺的才借 `model.providers` 的既有顺序（D222）；分派仍是白名单 + 越界即报错（D223）。
**先补 [contracts.md](contracts.md) §5.6 与决策记录再动码。**

**用途**（决定验收怎么写，需产品上先定）：说话人分离（多段转写标注是谁）与「只认我的声音」的
入口门。**验收**取决于选哪个：分离版看同一段两人对话能否标对；门禁版看非本人声音是否被拒且
误拒率可接受。

#### 与本仓工程准则的关系

- 不得引入工作区/文件索引之类的抽象，也不得让唤醒词或声纹进模型上下文——判定结果只作为
  「这段音频是谁 / 从哪开始」的元信息，附在附件或转写上。
- 唤醒词若最终选外置服务，`README` 的用户面措辞要写「需要额外跑一个服务」，不写内部编号。

### DeepSeek 全家桶：未排的四项

> 2026-11-18 按官方「构建 Chatbot」文档逐项对着本仓看过一遍。已排进 `v0.9.0` 的是端点能力声
> 明、用量分项、会话标题、阅读链接与文件输入（前四项已交付）；本节只留没排的，以及为什么
> 没排。

**服务端联网搜索与深度思考搜索**（L，未排期）
声明 `deepseek_web_search` 后，搜索与开页在模型推理内部完成，只有正文进上下文，回答带
`citations` 可展示来源；开思考时一轮最多约 20 次工具调用，这是本地工具循环给不了的体验。

不排的理由是服务端搜索跟树模型正面冲突三条：① 搜索要求把 `server_tool_use`、结果块与
`signature` 逐轮**原样回传**，而树可修订、可克隆、可压缩——压缩一次 `signature` 就没了（官
方说这不会让请求失败，只让读过的网页从上下文消失）；② 用过服务端搜索的回复**不能续写**
（400，得重发上次请求），而本仓有续写与修订；③ 声明搜索之后 `tool_choice` 不能强制，也不
能与其他服务端工具共存。

重启条件：先量一次「不接搜索多花了多少 token」，有数再评估（端点能力声明与用量分项都已就位，
发不发、省多少这两层不再挡路）。接之前还要处理两条语义差：开了这些能力，`temperature` / `top_p` /
`stop` 被服务端忽略（逐模型采样覆盖会静默失效，要能提示）；`max_tokens` 限的是**每一步推理**
而不是整轮，与 `TokenBudget.MaxOutputTokens` 的整轮语义对不上。

**内容安全 `safety_check`**（M，条件性）
`{"level": "high"}` 审输入与输出，输出被拒以 `stop_reason: refusal` 结束，输入命中直接返回
400。自用助手不需要；**对外提供服务时才是合规必需**，那时再排。接的话要处理三条：拒答后已经
流式下发的文本撤不回来（界面要能清掉已显示的回答，换成自己的拒答文案）；审核消耗计进输出，
并在 `usage` 里单列 `safety_tokens`；输入被拒仍按缓存命中价计费。

**TTS 的 WebSocket 流式合成**（已排 1.10，TTSW）
前置是 `Synthesizer` 端口：现在返回一个 `BlobRef`，流式下要能交出音频流；`outputtts` 的播放
流程也要一起换——现在是落临时文件后异步播（D179），流式下要边收边放。验收见逐批清单。

**三协议兼容回归**（S，未排期）
DeepSeek 现在同时提供 Messages（`/anthropic/v1/messages`）、Responses 与 Chat Completions
三套。可以把 DeepSeek 当第二家真后端跑 anthropic 协议的集成用例——不用 Anthropic 的 key
也能验证「Anthropic 适配器对非 Anthropic 厂商够不够兼容」。这是测试资产，不是功能，所以不
占版本位。

### 服务端 PTC（原 PTC-3）

> 2026-12-13 并入 [aquarius-next-stage.md](aquarius-next-stage.md) 的「未覆盖与预留」一节，
> 那里记了它与 2.0 沙盒的前提关系。进程内 PTC（PTC-1、PTC-2）的决策是 D319 / D320，已交付；
> 规格在 [contracts.md](contracts.md) §4.3。
>
> 2026-12-15 曾以 PTCS 排进 1.6，同日拍板**跳过**：前提是 provider 支持服务端工具，本机只有
> OpenAI 兼容端点，做出来没有可验证的路径。结论回本节等触发。

### 暂缓清单

> 每条的判据写在自己那行：要么一个触发条件，要么一个要先量的数。没有判据的，说明还没想清。

- **可选 · 健康检查与懒加载**（S）：新规范去掉协议级 session 之后这条比原计划简单。先量一次
  启动耗时，再决定做不做。
- **插件仓库安装入口**：宿主内置「输入仓库链接安装插件」（动态插件的获取方式从手动放
  目录升级为内置安装面；连带版本与更新检查）。启用插件即信任的口径不变（D357）。
- **yaegi v2 迁移评估**（等上游撤掉 experimental 标注，非「发版」）：Tier-3 的入口形态至今没有对外承诺——
  `pluginapi/v1.0.0` 只冻结 Tier-1 契约，`FaceSet` 在其后新增（[plugin-design.md](design/plugin-design.md)
  §1）。因此可以整条线换掉，不必维护 v0/v2 双轨或写兼容层；省的是兼容与用户迁移成本，
  改造的工作量不变。
  **判据已变（2026-12-01 复核）**：v2.0.0 与 v2.0.1 已于 11-27 发版，但 README 仍写着
  「Status: experimental. The API is not stable yet」，Traefik 3.8 也只把它做成 opt-in
  （默认仍是 v0）。所以「等发版」这条已经过了，现在的门是**上游撤掉 experimental 标注，
  或 Traefik 把 v2 设为默认**。另有新增硬约束：v2.0.0 只接受用 Go 1.26 / 1.27 构建的宿主，
  其他版本编译期直接失败（本仓 1.27.5，暂时无碍，但升 Go 时要一起看）。
  实测 v2.0.1 的这些环节都通：`New(*Host) (FaceSet, error)` 原样可用、`FaceSet` 能转回 Go
  原类型、`Commands()`/`Run`、同 module 子包、插件 panic 收成 `error`；
  `yaegiwrap.go` 的 wrapper 形态与 v2 的 `Package.Wrappers` 一致，可直接复用；
  `aqmigrate` 的「合成单文件」可废弃（v2 按 Go 包做类型检查，跨文件与子包原生支持）。
  三条硬成本让现在不值得切：① 体积——release 构建（`-s -w -trimpath`）从 51.5 MiB 涨到
  约 67 MiB（带 AOT 副本）或约 57 MiB（只 `vm`、不带 AOT）。AOT 副本不是性能优化：
  `encoding/json`、`fmt`、`text/template`、`yaml`、`validator` 这类用反射的库，只有走副本
  才看得见插件定义的类型与方法，不带副本时装载期检查会拒绝或调用返回错误（v2 README
  「Execution modes」）——那 9.4 MiB 买的是正确性。标准库本身不受影响：它是 native 调用，
  类型数据由 `stdtypes` 提供。D361 的 30 包子集裁剪也因此失效：`stdtypes` 要完整导出数据，
  少一个包，插件 import 这个包就是类型错误。② 上游明称 experimental，API 还会动；
  ③ AOT 副本要求同 patch 版本，与「跟 Go 漏洞补丁升级」的节奏冲突（升 patch 要重跑
  `scripts/aotgen.sh`）。
  另有 4 个库（`uuid`、`x/net/html`、`x/text` 三条 path、`x/crypto/ssh`）不在 v2 的 AOT
  清单里，只能自己跑 `aotgen` 补副本、改用 native 注册，或放开让插件 vendor 源码走解释
  模式——三条路都要重新定「插件能不能自带依赖」这条口径（v0 的答案是「不能」）。这项可以
  不阻塞迁移：现有唯一真实插件 `aq-memory-plugin` 零第三方依赖，8 个库至今没有真实使用者。
  v2 还把插件分发形态改成完整 Go module，依赖必须 vendor：装载器只认「module 自己的目录」与
  「`vendor/`」两处，`replace` 不参与定位源码，包目录也不许跑出 module。于是每个插件多一份
  `pluginapi` 源码（16 个非测试文件，68 KB）；第三方库按包粒度整包拷入，只 import
  `x/text/encoding/simplifiedchinese` 就会带进近 1 MB。磁盘代价可忽略，麻烦在版本不一致的后果：
  v2 只对 AOT 副本校验「module 版本 + 源码哈希」，native 表不校验，而跨边界转换按 struct
  字段**位置**做。实测三种错配——插件少字段：成功，新字段零值；插件多字段：
  `reflect: Field index out of range`；同位置改字段名：**静默错位**（插件填 `Title`，宿主
  读到 `Name`）。所以装载前的检查要判「形状兼容」（宿主形状是插件形状的同前缀超集，共有
  字段名与位置逐一一致），不是判「版本相等」——这样宿主末尾加字段时不必重跑每个插件的
  `go mod vendor`；破坏性变更（改名、换序、删字段、改类型）一律开新类型名。这个负担为 v2
  独有：v0 下插件 `import pluginapi` 拿的是宿主符号表里的符号，目录里没有副本，不会出现版本不一致。
- **Tier-3 可用依赖的边界**（v2 实测，给作者指南定口径）：体积按依赖树**整包**拷——空插件带
  `pluginapi` 68 KB / 16 文件；`protobuf/proto` + `protojson` 623 KB / 88 文件；
  `prometheus/client_golang` 10.4 MB / 589 文件 / 10 个模块；`k8s.io/client-go` 14.9 MB /
  909 文件 / 26 个模块（八成以上是传递依赖）。`vendor/` 必须入库，插件仓库 clone 下来就是十几兆。
  装载：空插件 87 ms、堆增 16 MiB；protobuf 插件 464 ms、堆增 29 MiB（约每 KB 源码 0.6 ms）；
  十个插件全装多等 3–5 秒，默认上限（64 MiB 源码 / 5 万文件 / 5000 包）不算瓶颈。执行：紧循环
  累加 300 万次，解释 38 ms 对 native 3.1 ms，12.4 倍（有 AOT 副本的库约 1/4.9）。重库多数
  **装不上**：`unsafe` 要 `UseUnsafe`，`syscall`/`expvar`/`os/exec` 要 `Unrestricted` 与
  `RealProcess`（D357 的「装即信任」已覆盖），真正的墙是汇编——`x/sys/windows` 的
  `syscall_loadlibrary` 没有 Go 函数体，`StubAssembly` 只过装载、过不了 preflight，于是
  k8s / prometheus / docker / gopsutil 在 Windows 上都不能用。IPC：标准库 `net`（UDS、TCP、
  `net/rpc` + `jsonrpc`）通；插件用 `os.OpenFile("\\.\pipe\<name>")` 连命名管道也通（`os` 是
  标准库，走 native 的 `CreateFile`）；建管道要 `CreateNamedPipe`，标准库没暴露，得宿主
  `RegisterNativePackage` + `Options.Modes` 钉 `ModeNative`、插件 vendor 一份声明（实测通）；
  gRPC（13.2 MB）与 `go-winio`（1.7 MB）都撞汇编墙。口径：Tier-3 适合「自写的逻辑 + 小依赖 +
  标准库 IPC」，需要重型 SDK 或依赖里带汇编的走 Tier-1。
- ~~MCP sampling（server 借用宿主模型）~~：规范 2026-07-28 已弃用 sampling，改由 MRTR
  （`input_required` 结果 + 带答案重试原请求）承担，给 12 个月移除窗口。原条目作废——要接的是
  MRTR，届时按新契约单列，不再按 sampling 实现。
- **厂商私有思考块回传**：GPT-OSS/vLLM 系回传键名 `reasoning`（D42 现发 `reasoning_content`，
  vLLM 兼容两者）——接入此类提供商时由适配器做键名映射
- 非 GBK 的遗留代码页（CP437/latin-1 等）终端输出识别（D41 内容探测只有 UTF-8/GBK 两档，会误判成乱码中文）
- `file_read` 等文件文本入口的遗留编码解码（与 D41 同算法，终端之外的文本入口）
- MCP 插件主动健康检查与按需懒加载（当前：启动即连接 + 被动 `Wait` 感知，[contracts.md](contracts.md) §6.4 #4）。
  MCP 管理界面随 v1.2.0 交付后，这条不再是「可选优化」：`Wait` 判不出 HTTP 插件的死活，连接器批先按「已知未修项」改判活，
  再谈主动检查
- **备份的定时化**：增量与归档加密已排 1.8（BACKUP）；定时要等 SCHED 的语义拍板（「到点发
  提醒」还是「自动跑一轮」），密钥库那条仍是另一件事
- **GUI 后续（M5/D43 之外，[gui-design.md](design/gui-design.md) 预留）**：悬浮球本体转常规窗口形态（D43 只预留设计
  不实现；功能窗用独立常规窗已入正册 D60）、多颜色主题预设（M5 只做品牌色
  `#00AEEF` + 深/浅两版）；转写气泡内嵌图片缩略图仍留在此处
- **语音输入与播报（D27 移入）**：TUI 侧拖拽/粘贴/语音按钮（M4 TUI 为 MVP 不含，D33）、
  本地 ASR 引擎与其他协议。（TTS 流式已排 1.10，导出文件输出器已排 1.8。）
- **M2 审查遗留（P3，2026-09 评审；P2 的 trim 工具 schema 估算已修）**：
  - regexp2 `MatchTimeout` 与计数路径的 ctx 检查（模型可控输入的回溯爆炸防护）
  - Agent/Runner 共享可变状态的并发模型显式化（多路任务并存时共享实例的契约：`Confirmer`
    无任务标识、注入队列满时的重试、watcher 表；LLM 适配器 `NoteUnsupported` → config 写回
    那条 D34 竞争已由包级 `cfgWriteMu` 收口）
  - `think` 参数非空校验；压缩摘要流的 UI 标注（"正在生成摘要"以区别于回答流）；
    `/usage` "上轮实测"文案改"最近实测"
- 跨分支"摘抄"共享子树（DAG 化）
- 图片 OCR/描述自动降级、音频直输模型（等模型能力普及）
- 长期记忆巩固（记忆 = 文档，无独立记忆系统；**上下文压缩摘要已入正册** [contracts.md](contracts.md) §4.1/§7.1，与记忆无关）
- Web UI、移动端输入方式（GUI 桌面前端已入正册 [gui-design.md](design/gui-design.md) / D43/M5）：
  这两项已归入 [aquarius-next-stage.md](aquarius-next-stage.md) 的服务器/客户端拆分一节——
  界面与内核拆进程是先决条件。
- 向量检索记忆后端（作为 MemoryStore 插件）
- **生态兼容与轻度角色扮演**（2026-10-22 对照调查记录）：按「个人 AI 助手 = 日常工作 + 轻度编码 +
  轻度 RP + 兼容现有生态」的定位，与成熟角色扮演前端（角色卡 / 世界书 / 预设）的差距**全在边缘**，
  内核（会话树 / 压缩 / 记忆 / 工具 / MCP / 技能）已强于对照面。**只登记、未排期**，条目、做法要点与
  优先级见本文的「生态兼容与轻度角色扮演」清单（角色卡只读导入与会话导出**已完成**
  `v0.3.0-D` / `v0.3.0-A`，见 [contracts.md](contracts.md) §5.17/§5.16；**卡的常驻世界书条目已随 D247 进正册**，
  检索式激活已随 D294 交付）。
- **外部代理转交（ACP）的后续**（2026-10-27 调研记录，主线见 [contracts.md](contracts.md) §5.18/D244）：v1 只做
  全新会话、不写入磁盘、不转发 Aquarius 的 MCP server。① 会话内复用子代理**已排 1.11（ACP）**
  （`session/resume` + `<profile>/delegate/` 句柄写入磁盘，端口复用位已留）；仍未排期的是
  ② 子代理转录按需写入磁盘供事后翻（不进上下文）。设置窗配置与 `fs` / `terminal` 申报已随 v0.6.0 发布；**转接的并行**不单列——这项随后台化一起进主线（D261）。
  **明确不做**：内置代理预设、按 registry 自动安装与升级、ACP v2。
- **决策策略的两个阈值**（`auto` / `review`）：影子模式跑够样本后定，本文不预设。独立评测显示
  二值概率不能按 0.5 直接切（同一份数据上按训练集调阈值后 micro-F1 从 0.50 到 0.75），且零样本
  迁移到「工具调用审批」这类负载未被证明——有实测把正常工具输出判成注入、且错得最自信。
  **重启条件**：真机以 `decide.mode: "shadow"` 跑出一批样本再标定。
- **三条伪版本依赖**（2026-11-14 复核：都换不掉，等上游发 tag）：`go.mod` 里还剩三条直接依赖
  不是 tag——`lipgloss`、`ledongthuc/pdf`、`go-silerovad`。
  - `lipgloss`：上游最新 tag 是 `v1.1.0`，当前的 `v1.1.1-0.20250404…` 由 `glamour v1.0.0` 的
    `go.mod` 强制；换成 tag 会把 glamour 连带降到 `v0.9.1`，等于拿一个 tag 换另一个 tag 的降级。
  - `ledongthuc/pdf`：上游从无 tag。带 tag 的同 API 分支 `dslipak/pdf` 停在 `v0.0.2`（早年快照），
    换过去要回退近年修复；仍在维护的 `pdfcpu` 接口不同，得重写提取器。
  - `go-silerovad`（D295）：上游从无 tag，只能钉提交（`v0.0.0-20261009220311-dc87378735b7`）。
    升级要逐次读 diff——这个库承载语音分段的推理与权重，`Detector`/`Stream`/`Segmenter` 的行为变化
    会直接改分段结果，不能靠「跑一下还能编过」验收。
  - **判据**：见到任一条发 tag（或有安全通告）当天换上，并各跑一次绑定测试：lipgloss → TUI 观感，
    pdf → 文档转文本的 PDF 路径（选型见 D105），
    silerovad → 分段回归（静音零段、单段、三段与停顿阈值）。

## 仍需人工拍板与已知未修项

### 待拍板（技术顺序已由本文定，只剩产品取舍）

- **唤醒词走哪条路**：两条都通不了现在这条道——开放模型的预训练权重不许随二进制分发，
  许可证干净的模型又缺纯 Go 的 INT8 运行时。要么自训模型并配套写一个极小的推理内核，
  要么做成外置服务（「开箱即用」降级为「另起一个服务」）。→ **唤醒词动手前拍板**，
  两条路径见上文「语音前处理与说话人」。
- **声纹识别的用途**：说话人分离（多段转写标注谁说的）与入口门（只认我的声音）是两种验收，
  先定要哪个再写代码。
- **破坏性窗口是否仍然开放**：应用已公开发布，用户可能已有 `~/.aquarius/` 数据。
  本文所有任务按「不破坏既有数据」设计；后续若必须改存储格式，先补迁移器并在本文标注。

### 已知未修项（留档，等条件成熟再排）

> 前四条（MCP 的四条实测缺陷）已转为在排：1.9 的 CONNFIX。这里保留实测记录，不再当「等条件」。

- **MCP 工具的注解在投影时丢掉，档位反了**（实测）：wire 上 `readOnlyHint` / `destructiveHint` /
  `openWorldHint` 都在，且缺省值恰好是 fail-closed 要的那一档；`mcpgate` 取 `Risk` 时只看声明，
  于是一个在声明 safe 的 server 上标了 `destructiveHint=true` 的工具仍显示 `Safe`。连接器批之前必须
  按「注解比声明严」取一次，否则「装即信任」这句话在工具面上不成立。
- **`Wait` 对 HTTP 插件不构成掉线检测**（实测）：对端消失后 `Wait` 不返回（旧协议加 `KeepAlive`
  才靠 DELETE 失败返回，而新协议走 discover 分支直接 `return`，永远起不了 keepalive）。`Host.watch`
  的崩溃重启对 HTTP 插件现在等于没接。连接器批之前要改成「业务调用失败判活 + 重连退避」。
- **MCP 工具表只取第一页**（实测）：`Tools()` 不看 `NextCursor`，页大小 2、共 5 个工具时只见 2 个。
  第三方 server 的页大小各不相同，连接器批之前必须翻页。
- **结构化输出未读**（实测）：只给 `StructuredContent` 的调用，`contentParts` 返回空正文，
  模型看到的工具结果是一句话都没有。
- ~~**Anthropic 侧没有开前缀缓存**~~（已修：D393 / D394，随 1.4 发布）：原先
  `anthropicRequest.System` 是一串不带 `cache_control` 的文本块，而 Messages API 必须显式标注
  断点，不标就是零缓存、每轮全价重算。现在打两个断点（首段 system 末尾 + 对话尾最后一条可标
  块），并由能力位 `prompt_cache` 与 400 降级管着；时间感知那条戳同时改成临时 user 消息，免得
  它每轮把系统段改一次、把对话尾那个断点连带废掉。
- **字体字距缺陷**（D156）：`T` 之后相邻字母被吃掉一个字距，根因在上游 Gio 的矢量字形路径计算，
  v0.10.3 与 main 均未修；本地绕不过（摘 `kern` 表无效、关系统字体才有效但会丢粗体）。
  等上游修，或评估自绘度量方案。
- **欢迎窗第 1 页 200% 字号下语言选择要滚一下**（2026-11-04 离屏走查，用户拍板保持现状）：大字号档
  已压过 logo 与间距、页面可滚，但首屏只放得下 logo + 名字 + 标语；要「第一眼就能切语言」得再省掉
  logo 与标语，那是品牌取舍，不随 0.5.0 改。
- **通知改走自家进程气泡**：已排 1.8（NOTIFY）。弃外部命令方案、复用托盘基建在进程内发，
  要消息泵 + WinRT 组件，与界面批次同版。
- **不引用 `@mode` 的人格用不了工作档位**（待设计）：启用判据是人格快照里带 `@mode` 展开的判据，
  没引用它的会话一律不启用档位（`/mode` 回未启用、界面隐藏）。要让这类人格也能切档，得另设计
  注入方式——三档判据若不进人格前缀，就只能每轮随请求发，要么停在尾部（判据每轮重算、失去
  前缀缓存收益），要么只在切换时改写前缀（放弃瞬时开关）。等有实际需求再拍板。

---
