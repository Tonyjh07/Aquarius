# 文档地图与分工
<!-- docs-sync: 2026-12-23 @ 05c615d -->

> 一页说清每篇文档**写给谁、管什么、谁是权威**。改文档之前先在这里找该篇的位置——
> 位置不清的文档会同时变成手册、历史档案和待办清单，最后没人读完。
>
> 落位与纪律（一个事实一处权威、先文档后代码、改完跑 `docsync`）在
> [AGENTS.md 的「文档纪律」](../AGENTS.md#文档纪律)，这里只给地图、不重复规则。文风见下文
> 「[文风](#文风)」。

## 用户面

读者 = 使用 Aquarius 的人（不要求懂编程）。这组文档**不得出现** `D<n>` / `§<n>` / `M0–M4`
这类内部编号——要解释原因就写行为与后果。

| 文档 | 管什么 | 权威性 |
|---|---|---|
| [guide.md](guide.md) | 用户手册：怎么装、怎么开口、怎么改、怎么找回来、出问题怎么办 | 白话版，只讲做法与现象；确切字段与逐条语义看参考类文档 |
| [usage.md](usage.md) | 参考手册：命令与参数、内置工具、常见问题 | 命令面速查 |
| [configuration.md](configuration.md) | 配置参考：`config.json` 逐字段、覆盖顺序、密钥规则 | **配置字段与权限矩阵的唯一详表**；设计理由不在这里 |
| [storage.md](storage.md) | 数据布局与备份：目录树、会话文件、`.bak` 恢复 | **磁盘形状的唯一说明**；与代码冲突时改本文 |
| [stability.md](stability.md) | 稳定声明：数据兼容承诺、支持平台、不承诺项 | **对外承诺的唯一处**；发布说明「已知限制」引本篇 |
| [releases/](releases/) | 每版发布说明 | 只描述那一版的事实，不随后续版本修订 |

根目录 [README.md](../README.md) 同属用户面：功能清单 + 构建 + 文档索引，不承载设计与决策。

## 插件开发者面

读者 = 给 Aquarius 写插件的人。假定会写 Go，但不要求读过内核源码，也不关心内核里的做法。
同一条纪律：**不得出现** `D<n>` / `§<n>` / 里程碑这类内部编号。

| 文档 | 管什么 | 权威性 |
|---|---|---|
| [plugin-guide.md](plugin-guide.md) | 写一个进程内 Go 插件：形态选型、最小骨架、清单、九个供给面、Host、界面贡献、生命周期、版本纪律、打包与分发、转成动态形态（`aqmigrate`）、能力边界 | **插件作者面的事实唯一处**（接口语义、能依赖什么、要守什么约定）；内核怎么接、类型怎么转换不在这里 |

Tier-3（动态插件）的作者面收在 plugin-guide 的「同一个插件，换成动态形态」一节；装载、信任
边界与扫描规则这些实现细节在 [dynamic-plugin-design.md](design/dynamic-plugin-design.md)，那是给改代码
的人看的规格。

## 贡献者面

读者 = 改代码的人与 AI 编码代理。可以用内部编号，但**编号只能做索引或溯源、不能代替说明**——
去掉编号后这一段仍得是一句能读懂的话（句首当索引 `// D204：采样参数热生效，…`、句末当溯源
`// 权限判定：风险档与路径档各管一列（D22）` 都可以；`// D22 两列分工` 不行）。这条由
`internal/boot/comments_test.go` 守着：一段连续注释去掉编号后不足 12 个可见字符即判失败。

各类实现规格放进 `design/` 子目录，文件名保持原样。

| 文档 | 管什么 | 权威性 |
|---|---|---|
| [contracts.md](contracts.md) | **内核当前为真**的规格：领域模型、端口、插件宿主、应用层、权限与安全、取消与并发 | **内核事实的最终裁定**；与 decisions 同级 |
| [decisions.md](decisions.md) | 决策索引：每条决策一行结论与状态；规则头写编号、状态五值、记录模板与字数/行数预算 | 与 contracts 同级；**编号的唯一索引**在这里。**编号是历史地址、不是质量认证**；发号规则（默认不发号、按变更路径分流）见该文件头第 0–3 条 |
| [decisions-records.md](decisions-records.md) | 够格展开的决策记录：只写决策、为什么与用户明确的拍板/拍掉（见） | 展开记录；状态与编号见 [decisions.md](decisions.md) 索引。锚点 `#dn` 从这里查，不另立编号 |
| [roadmap.md](roadmap.md) | 进度档案：版本索引（一版一行）、每版一节细目（完成了什么、对应哪条决策）、附录的早期开发期里程碑 | 进度档案，只记过去；计划不在本文 |
| [plan.md](plan.md) | 还没做的事、顺序与节奏 | 未来工作的唯一处；**工作稿，随时重排，别的文档不按节号引用 plan.md**。阶段完成即从本文删除（[roadmap.md](roadmap.md) 留一行结论），本文只留没做的事。2.0 的批次、逐批验收与冻结范围在本文，2.0 的设计在 [aquarius-next-stage.md](aquarius-next-stage.md)。**批次与验收冲突时以本文为准** |
| [overview.md](overview.md) | 定位、统一语言、限界上下文、依赖方向、目录与端口矩阵 | **定位与术语的唯一处**；一页速览 |
| [model-surface.md](model-surface.md) | 进入模型上下文的内置英文文案：范围、旁表约定、生成与防漂移门禁 | 披露规则与维护流程的唯一处；逐条清单见 [model-surface/texts.md](model-surface/texts.md)（生成），译文与说明见 [model-surface/annotations.zh.yaml](model-surface/annotations.zh.yaml) |
| [development.md](development.md) | 门禁、测试手段、工程准则与边界、How-to | 开发流程的唯一处 |
| [design/relation-map-design.md](design/relation-map-design.md) | 会话树关系图的形态规格（通道分配、行为契约） | uigui 实现规格；可被测试断言的部分以本文为准 |
| [design/gui-design.md](design/gui-design.md) | GUI 壳内实现规格：悬浮球形态、输入栏与转写、主题令牌、多窗、缩放、气泡菜单、三态标示 | uigui 实现规格；`§15.x` 引用指本文 |
| [design/workbench-design.md](design/workbench-design.md) | 工作台形态规格：三态语义（Web 与 Gio 共用）与 Web 全量（桌面三栏、移动单栏、右栏面板、会话级设置、单会话退回） | Web 工作台形态的唯一规格；MA3b 的直接输入；Gio 三态标示见 gui-design.md §15.10 |
| [design/plugin-design.md](design/plugin-design.md) | Tier-1 插件的内核侧实现规格：v1 与内核类型的边界（防腐映射）、内核侧装配与记忆接管、界面事件在宿主侧的落地、构建期注入的机制、验收 | 内核侧的唯一规格；作者面在 [plugin-guide.md](plugin-guide.md) |
| [design/dynamic-plugin-design.md](design/dynamic-plugin-design.md) | Tier-3 动态插件实现规格：yaegi 装载、信任边界、发现与启停、能力边界 | 运行期装载插件的唯一规格（D357 取代 wasm 路线） |
| [aquarius-next-stage.md](aquarius-next-stage.md) | 2.0 的整体设计：信号总线、主动性、常驻目标、插件面、多 agent、预算感知、权限与安全、服务器/客户端拆分、运行环境与沙盒、连接器、控制台 | **规划与实现参考，不是权威**；2.0 完成后删除，结论沉进 contracts 与 decisions。排期不在本文，见 [plan.md](plan.md) |
| [AGENTS.md](../AGENTS.md) | 硬性规则、文档纪律、常用命令、提交要求、本机环境该记什么 | **规则的唯一处**（development.md 是汇编，冲突以本文为准） |
| [THIRD-PARTY-NOTICES.md](../THIRD-PARTY-NOTICES.md) | 第三方组件的版本与许可证 | 再分发合规依据 |

本机环境（编译器绝对路径、WSL 发行版与已装的包、镜像与 DNS）记在仓库根目录的
`AGENTS.local.md`，该文件被 `.gitignore` 排除、不进版本库。仓库只写「需要配什么、为什么」；
具体配成了什么样属于那台机器——否则换个人 clone 下来读到的全是别人的路径。AGENTS.md 的
「本机环境」一节列了那份文件该记哪几项。

## 文档角色与现时态

每篇文档按 [internal/boot/docs_test.go](../internal/boot/docs_test.go) 的清单归入一档；清单是真源，本节只说明角色与写法。

- **当前为真**（用户面、插件作者面、参考与规格、`design/*`）：一律现在时。写「支持 X、不接受 Y」，不写「新增 X」「本版只……」「后续版本会……」「旧形状不再兼容」「1.8 只实现……」。未来归 [plan.md](plan.md) 或 [aquarius-next-stage.md](aquarius-next-stage.md)，过去归 [roadmap.md](roadmap.md) 与 [releases/](releases/)，理由归 [decisions-records.md](decisions-records.md)。
- **流程说明**（[AGENTS.md](../AGENTS.md)、本文件、[development.md](development.md)）：可以提 [plan.md](plan.md) 与 [decisions.md](decisions.md) 作为流程和索引，同样不写版本态与沿革，不引用仓库外的临时材料。
- **未来**（[plan.md](plan.md)、[aquarius-next-stage.md](aquarius-next-stage.md)）：只写尚未落地的批次与设计。落地后规格进 [contracts.md](contracts.md) 或 [configuration.md](configuration.md)，设计从 `aquarius-next-stage.md` 删除，同批完成。
- **过去**（[roadmap.md](roadmap.md)、[releases/](releases/)、[archive/](archive/)）：只记已经发生的事，不随当前事实修订。
- 用户面（`guide`、`usage`、`configuration`、`storage`、`stability` 与根目录 `README.md`）和插件作者面（[plugin-guide.md](plugin-guide.md)）不出现决策编号、设计节号、形态分层叫法与开发阶段代号。作者面统一按「进程内编译期 Go 插件」「MCP server」「动态插件」称呼，不解释内部叫法。
- 仓库文档一律不引用不入库的临时目录（换机即失效），也不引用 [plan.md](plan.md) 的节号（工作稿随时重排）；当前为真文档不指向 [plan.md](plan.md)。引用只写稳定的文件名、标题或代码路径。
- 已知例外：`plan.md` 与 `contracts.md` 的历史节号对照（本文件「[节号对照](#节号对照)」）保留；`design/` 内的代码注释式决策编号与内部节号仍可用，但去掉编号后须是一句能读懂的话。

## 分工的边界

- **契约 vs 实现规格**：内核规格（领域模型、端口、应用层、权限与安全、并发）在
  [contracts.md](contracts.md)；单个适配器的形态规格（GUI 窗口与输入栏、关系图通道分配）各自成篇，
  与 contracts 同级但只管那一个适配器。
- **插件作者面 vs 插件内核侧**：插件怎么写、接口是什么语义、能依赖什么，在
  [plugin-guide.md](plugin-guide.md)；宿主怎么把插件接进来（防腐映射、装配顺序、构建期注入、
  验收）在 [plugin-design.md](design/plugin-design.md)。作者面不复述内核做法，内核侧不复述接口语义。
- **契约 vs 决策**：contracts 回答「现在什么是真的」，decisions 回答「为什么这么定、否决了什么」。
  contracts 不写演化史；decisions 不重复规格结论。
- **档案 vs 规划**：做过的进 roadmap，没做的进 plan，两者不混写。
- **规划参考 vs 权威**：[aquarius-next-stage.md](aquarius-next-stage.md) 汇总 2.0 的设计，
  供规划与实现时参考，**不是权威**：实现时发现问题可以直接改设计，改完把结论写进 contracts 或
  decisions。它与 contracts 冲突时以 contracts 为准，2.0 完成后删除。
- **手册 vs 参考**：guide 讲怎么做（场景、白话），usage / configuration 讲是什么（逐条、逐字段）。

## 节号对照

历史注释与文档里的裸 `§n` 按这张表解析（拆分前这些编号都指单一的总设计文档，2026-10-29 拆成下面各篇）。
代码注释沿用旧号，不改写；读者按表定位。

| 节号 | 现在在哪 |
|---|---|
| `§1`–`§3` | [overview.md](overview.md)（定位与设计原则、统一语言、限界上下文） |
| `§4`–`§7`、`§9`、`§10` | [contracts.md](contracts.md)（领域模型、端口、插件架构、应用层、权限与安全、取消与并发） |
| `§8` | [storage.md](storage.md)（磁盘形状）与 [configuration.md](configuration.md)（配置语义） |
| `§11` | [development.md](development.md)（测试策略与门禁） |
| `§12` | [roadmap.md](roadmap.md) 附录「早期开发期里程碑」（已停用） |
| `§15` | [gui-design.md](design/gui-design.md)（GUI 形态规格） |

D<n> 编号不在此表内，唯一索引见 [decisions.md](decisions.md)，展开记录见 [decisions-records.md](decisions-records.md)。

## 文风

中文按 STC（简明技术性中文）写：词表、句长与四个场景的细则由 STC 规则给出
（见 [AGENTS.md](../AGENTS.md) 末尾的 STC 段）。本仓只登记项目例外与术语，见
[stc/terms.aquarius.yaml](stc/terms.aquarius.yaml)；2026-11-05 那轮逐篇审阅的过程报告已归档
（[archive/review.md](archive/review.md)），当下的例外以词表为准。两条规则不随 STC 变：用户面与
插件开发者面的文档不出现决策编号与节号；文档分工与「一个事实一处权威」按本文的地图。

**存量分层**：STC 约束新写的和本次改动的文字；2026-11-04 引入之前的历史段落不追着改——
改到哪一段，顺手把那一段按 STC 重写（改到即改写），不单独发起纯风格清扫。

## 存档

`docs/archive/` 放**没人读但有用**的稿子：被后续决策取代、仍能解释「当时为什么这么选」的设计稿。
存档保持原样（含已经过时的结论），只在文件头标一行「已被谁取代」，**不随后续代码更新**；
外部文档也不再按名字引用存档内容。

存档页照旧带文档头标记：标记记的是「当时那份稿子是哪版代码的」，不表示内容被维护。

| 存档 | 原用途 | 被谁取代 |
|---|---|---|
| [archive/relation-map-physics-design.md](archive/relation-map-physics-design.md) | 关系图「全程物理动画」的力积分设计稿（边弹簧 + 阻尼 + 树锚的推导与实测） | 生产物理改采源算法（D128）；形态与现状见 [relation-map-design.md](design/relation-map-design.md) §5.4 |
| [archive/decisions-full.md](archive/decisions-full.md) | 压缩前的决策记录全文：实现细节、当时的推演与自问自答式的否决项 | 正文压缩后 [decisions.md](decisions.md) 只留一行结论与够格展开的决策；编号与结论仍以 decisions.md 为准 |
| [archive/plan-v0.5.0.md](archive/plan-v0.5.0.md) | v0.5.0 三条主线、STC 审阅、发版排期与测试并行的工作稿全文（含验收与风险） | 完成记录见 [roadmap.md](roadmap.md) 的 v0.5.0 节；[plan.md](plan.md) 清理后只留还没做的事 |
| [archive/review.md](archive/review.md) | v0.5.0 收尾批的文档 STC 逐篇审阅报告（改法、逐篇计数与保留清单） | 审阅已完成；当下的例外与术语以 [stc/terms.aquarius.yaml](stc/terms.aquarius.yaml) 为准 |
| [archive/relation-map-d127-record.md](archive/relation-map-d127-record.md) | 关系图 D127 横树改造的完成记录（改动面与推进序） | 改造已完成；形态与现状见 [relation-map-design.md](design/relation-map-design.md)，演进见 §5.4 与 decisions |

## 维护

- 新增文档前先问：读者是谁、新文档要管的事实有没有别处已经在管？有就先改那一处。
- 事实变了：改权威处，再按文件名搜一遍别处是否残留旧规则。
- 删一篇之前确认没有文档或代码注释按名字引用这篇文档；存档不删。
- **本机环境不进文档**：编译器路径、WSL 发行版、镜像与 DNS 这类随机器变的东西写
  `AGENTS.local.md`（不入库），仓库文档只写「需要配什么、为什么」。
- 改了 `docs/**/*.md` 或 `README.md` 之后跑 `go run ./cmd/docsync`（见 [development.md](development.md)）。
