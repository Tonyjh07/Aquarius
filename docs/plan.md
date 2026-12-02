# Aquarius 未来规划（docs/plan.md）
<!-- docs-sync: 2026-12-02 @ e11fe37 -->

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

- 规模记号：**S** = 半天~1 天，**M** = 2~4 天，**L** = 1 周+（含测试与文档）。
- 版本记号：一个版本 = 一组完整的、可验证的收口；不把半截工作留成版本边界。
- 批次记号：`P<n>-<m>` 是执行批次里的条目号，跨文档引用写批次号（如 `P2-4`），不要用节号。

---

## v1.2.0：MCP 收口与正文渲染（排期中）

> 1.1.0 之后的第一版。MCP 这边剩下的一项是工具返回的图片只能变成一行占位；另加两项正文渲染
> ——模型写的 `$$…$$` 和围栏标 mermaid 的代码块现在都原样落在气泡里，前者是源码，后者是等宽卡片。
> 渲染做出来模型还得知道它存在，所以同版补一层宿主自述（常驻块 + `host_help` + 内置技能）。
> 都补在现有管道上，不新开架构。MCP-3 的核对只读不改码，可以随时插进去。两项渲染共用
> 一套「排版结果 → alpha 掩码 → `paint.ImageOp`」的栅格化，别写成两份。

- **MCP-2 · 富内容回传**（M）：`contentText` 现在把 `ImageContent` 降级成
  `[image content omitted: <mime>]`（`internal/adapter/mcpgate/tools.go`）。图片改走附件库：
  管道已经通了——`toolbuiltin` 的 `file` / `screen` 都按 `tool.ImageRef` 返回图片，装配层
  再投影成 tool 应答之后的一条 user 消息；缺的只是把 base64 落进 `AttachmentStore` 再填
  `Images`。同时把 `EmbeddedResource` 展开为文本、`ResourceLink` 可读一次。
  **先定规则再动码**：图片落哪个库、超限如何截、正文里还要不要留占位行。
- **MCP-3 · 协议口径核实**（S）：现行规范是 2026-07-28——无状态核心、去掉 `initialize` 与
  协议级 session、新增 `server/discover`、服务端发起的请求改由 MRTR（`input_required`）
  承担。go-sdk 从 v1.7 起支持，本仓 v1.8.0 已在协商，内核自己不声明版本。要核的是代码与
  会话口径里还剩多少「旧规范假设」（「启动即连接 + 会话生命周期」这一类），核完在
  contracts 的 MCP 节写明「协议版本由 SDK 协商」。顺带把 SDK 升到 v1.9.0（数值精度与
  重定向硬化）。
- **MATH-1 · 正文公式渲染**（**已完成** 2026-12-02）：助手正文的 `$$…$$` 与行内 `$…$` 原先
  都原样显示成源码（markdown 只出结构块、行内剥标记，D65）。分两批：
  - **1a 块级**：**已落地**（D362）。解析层多一个 `mdMath` 块（独占一段的 `$$…$$`），渲染层
    画成一条复合行。排版用 `github.com/luo-studio/go-tex`（KaTeX 的 Go 移植，伪版本固定到提交），
    取它的 display list（字形码位 + 位置 + 横线 + 路径）自己光栅成 alpha 掩码——`golang.org/x/image`
    的 `sfnt` 取轮廓、`vector` 光栅，已在依赖里——再按主题色贴 `paint.ImageOp`。缓存键是「公式源
    + 每 em 像素数 + 可用宽 + 主题色」四元组。光栅层单独落在 `internal/adapter/textmask`，
    MERMAID-1 共用。**实测二进制只 +1.7 MiB**（54.24 → 56.03 MiB，`-s -w`）：只 import
    parser/layout/fonts，PNG 与 PDF 两条出口带的 canvas/fpdf 根本不进依赖图。
  - **1b 行内**（**已落地 2026-12-02**，`internal/adapter/uigui/paratext.go`）：段落块原先是一条
    `material.Label`，公式图没有插入点。
    改成抄浏览器**行内格式化上下文**的做法：段落 = **item 列表**（文本 run | 公式 atom），由「行盒
    组装器」顺序消费，每行产出 glyph 流 + 原子 + Region。浏览器不认识 TeX，公式在那一层只是
    「报宽度、报基线上下沿、内部不可断」的原子盒（MathJax 3 的行内输出就是一个带
    `vertical-align: -0.566ex` 的 `inline-block`）。
    - **断行规则不自己写**：`gioui.org/x/styledtext` 的 `Layout` 正是这个循环的现成实现——逐 span
      按 `Max.X - lineDims.X` 调 `LayoutString(MaxLines:1)`、收割 `FlagLineBreak`、`ti.runes` 定消费量、
      `ti.bounds.Dx()` 当宽、`ti.baseline` 当 ascent、放不下且有内容就换行。**照结构写，不引依赖**：
      它无文本选择、无对象。断行仍是 go-text 的 UAX #14，中文禁则与现在逐字节一致。
    - **原子模型**：公式 atom 自带 `width / ascent / descent`，宽度直接加进 `lineDims.X`——不经过
      Shaper，所以没有「占位符宽度对不上」的误差，也不会被行内折断。排版用
      `layout.Options{Style: mathstyle.Text}`（行内样式：上下限在右侧、字号小一档），不是把 display
      结果缩小；行高 = `max(ascent) + max(descent)`，基线对齐（不用垂直居中）。
    - **选择要自己接管**：`widget.Selectable` 把排版焊在自己内部，没有注入点。改由组装器产出
      `widget.Region`（行矩形 + rune 数）——`rowSel` 的高亮与键序管理不动，只把命中从 Selectable
      换成自己的 Region 二分（点击定位 / 拖选 / 双击选词 / 复制）。
    - **分两步落地**：① 只接文本 run，要求与现有 `material.Label` 输出**逐像素一致**（现有行高
      golden 直接当闸），选择交互用既有测试卡住；② 再接公式 atom。第一步先清掉「换掉 Selectable」
      的风险面，第二步才碰公式。
      - **落地时改成一步**（用户 2026-12-02 拍板「选全换，先不回归」）：不做逐像素等价那道闸，
        一次把正文/标题/引用/列表/表格单元格全部换成自绘。实现形状：`paraFlow` 逐行整形（剩余宽 →
        `LayoutString` → 收割 `FlagLineBreak`）、逐 rune 盒与视觉行带就地落盘，`rowSel.noteOwn`
        接管几何，`widget.Selectable` 只剩文本键那条旧路径。行距用「排两行 `x` 读基线差」实测
        （shaper 的行距是字面高 ×1.2，两个量都没直接暴露在 glyph 上）。
      - **第一步的附带项已落地**（2026-12-02）：块级公式先成了**原子行选键**（`selKeyGeom.atom`：
        几何一枚矩形、caret 只有两端、复制为整段 `$$…$$`），`paint`/`caretIn`/`selText`/`blockText`
        各自加一条原子分支。这样「选择来源从 Selectable 挪走」在动手前就有第二个实现验证接口，
        自绘组装器接上去时是第三个实现，而不是推翻重来。
    - **识别规则**（沿用 pandoc / markdown-it-texmath）：`$` 后紧跟空白不算；前一字符是数字不算
      （`价格 $5`）；`\$` 是字面美元；不跨段落配对；一段里两组 `$$` 走 1a 的排除规则不动。识别失败
      或排版失败**回落到原文**——就在行内显示 `$…$`，不换成代码卡片（行内换卡片会把句子打断）。
    - **验收**（1b）：段中 `$…$` 出图、且 `$` 与公式不再被折行锯开；`价格 $5 元` 原样；公式宽度超过
      剩余宽时整体落到下一行而不是被拆；跨公式选择与复制正确（复制出来是 `\sqrt{d_k}` 原文，不是
      空或占位符）；深浅主题跟随；与 1a 的块级公式同屏不互相挤。落地后同步 `@host.render`（「行内
      `$…$` 仍按源码」那句要删掉）。
  - 边界：解析失败或未知宏按代码块原样显示（库返回 `ParseError`，实测不 panic，栅格化仍要
    recover 兜底）；流式草稿不解析（D33），定稿才渲染；宽度超气泡等比缩到 0.6 为止，再超就裁；
    CLI 出口保持源码。
  - 选型代价（2026-12-01 实测）：只新增一个模块（`go-tex` 与间接的 `dlclark/regexp2`），带 19 套
    KaTeX 字体（553 KB）与度量表，空程序 2.49 MB → 7.64 MB，**约 +5 MB**——那是**带 PNG 出口**
    的链接结果；只取排版结果时实测 +1.7 MiB（见上）。解析加布局 63 µs/式，缓存后不构成开销。
    否决的两条：`codeberg.org/go-latex/latex`（mtex 不处理 `ast.Sub`/`ast.Sup`，
    上下标直接 panic，`\text` 也没有 handler）；`tdewolff/canvas`（star-tex 不认 `\text`，带进
    20 个模块，二进制 17.7 MB）。
  - **验收**：贴一段含 `\frac`、`\sqrt`、上下标、`\begin{aligned}` 的回复，气泡里出公式；未知宏
    显示原文且不崩；浅/深主题颜色跟随；125% 缩放下不发虚；`go test ./...` 与 `-race` 全绿；
    二进制增量记进 roadmap，选型理由补一条 decisions。
- **MERMAID-1 · mermaid 图渲染**（M；按 AI 实做口径 8–10 小时）：围栏标 mermaid 的代码块现在落进
  `mdCode` 的等宽卡片（`markdown.go` 的 `FencedCodeBlock` 只看语言标签），图只能自己脑补。
  - **布局**：`github.com/luo-studio/go-mermaid`（与 MATH-1 的 `go-tex` 同一作者，伪版本固定），
    `ParseAndLayout` 出 display list——`Shape`（含 `diamond` 等种类与多边形路径）、`Edge`（折线 +
    两端箭头）、`Text`（已换行的行数组 + 锚点 + 对齐）、`Cluster`、`Marker`，全是几何坐标，不含
    字体引用。覆盖 flowchart / sequence / class / er / state 五类，够覆盖模型实际会写的图。
  - **度量必须换成宿主字体**：库的默认 Measurer 用内嵌 Inter 度量，中文标签按它排会溢出节点框
    （Inter 无 CJK）。传 `LayoutOptions.Measurer`，用与正文同一份**字体候选表**（平台已经提供
    `SystemFontCandidates()`，不要另建一套选字逻辑）经 `sfnt` 取宽高。字号统一由 `FontSize` 定
    一档（≈13dp），栅格化按同一字号缩放，两者必须同源。
  - **光栅**：与 MATH-1 共用 `internal/adapter/textmask`（sfnt 取轮廓 + `x/image/vector` 光栅成
    alpha 掩码，主题色后贴），新增的只有「怎么把 display list 的图元画进掩码」：矩形/圆/菱形走
    路径填充，边线走描边 + 箭头三角。`Text` 的行已经排好，逐行按锚点与对齐摆放即可，不再折行。
  - **接入**：解析层多一个 `mdDiagram` 块（围栏语言是 mermaid 且首关键字受支持），渲染层照
    `mdCode` 的画法画一张图（栅格后 `paint.ImageOp`），缓存键「图源 + 像素字号 + 主题色 + 宽度档」。
    实测解析加布局 54 µs/图，光栅是毫秒级，缓存后翻页无感。
  - 边界：**不支持的图类型**（mindmap / pie / gantt / journey / timeline / quadrant / sankey /
    xychart / block / packet / C4 等，库只认前五类，报的却都是同一句 `unrecognized diagram type`）
    回落代码块并加一行「该图类型暂不支持渲染」——**不能**当成语法错去触发 MERMAID-2 的重写；语法
    错同样回落代码块；空块不渲染；流式草稿不解析（D33），定稿才画；超宽等比缩到 0.6 为止，
    再超就裁；CLI / TUI 出口保持源码。
  - 选型代价（2026-12-01 实测）：只新增 `github.com/Luo-Studio/autog`（布局，`nulab/autog` 的
    分叉）一个模块，`x/image`、`x/text` 已在依赖里；空程序 2.49 MB → 5.61 MB，**约 +3.1 MB**
    （其中 1.2 MB 是库内嵌的三套 Inter，换宿主字体后能否不链接待实现时确认）。同作者、同样
    无 tag，升级不承诺。
  - **验收**：贴一段带中文标签的 flowchart、一段 sequenceDiagram、一段 classDiagram，气泡里出图；
    mindmap 显示「暂不支持」而不是空白；深浅主题下框线与文字颜色跟随；125% 缩放不发虚；
    与公式同屏不互相挤；`go test ./...` 与 `-race` 全绿；二进制增量记进 roadmap。
- **MERMAID-2 · 图错就回写一段**（S–M；2–3 小时）：语法错的图现在只是难看，用户得自己发现再
  说一句「重画」。改成自动回写。
  - **通道已经现成**：`port.Injection`（D150）+ `Trigger` 起一轮，`Trust: port.TrustHost` 让它在
    `projectInjection` 里投影成 `system` 而不是围栏里的 user——「图解析失败」是宿主事实，不是
    外部内容。新增来源前缀 `diagram`，并在 `port.InjectSourceLabel` 补一条「图重写」措辞。
  - **检测点**：`runTurn` 里 `agent.Run` 提交之后、`takeFirst` 之前，只扫本轮新提交的那条
    assistant 节点；围栏扫描自己写（不引 markdown 库），命中的块交给注入的 `DiagramLint`——
    **app 不 import mermaid**，端口背后是 `internal/adapter/diagram`，测试给假件。
  - **回写内容**：第几个块、首关键字、库给的行号与原因（实测报得出 `flowchart: line 2: empty node
    declaration` 这种，够模型改），加一句「只用 flowchart/sequence/class/er/state 重写这一段」。
  - **守门**（缺一条就会变成刷 token 的死循环）：同一处最多回写 2 次，第 2 次仍错就停手并在块上
    标「重写失败，仍可手动要求」；不支持的类型与空块不触发；只扫 assistant 节点，用户手写的图不动；
    配置项 `ui.diagram.repair`（`auto` | `off`，默认 `auto`）；停止键能中断这一轮。
  - **手动入口**：块角上一个「让 AI 重写」，走同一条注入（不受 2 次上限约束，但同样单次触发）。
  - **验收**：让模型写一个 `flowchart TB` 加孤零零的 `-->`，界面上能看到一条来源为「图重写」的
    注入节点、模型自动重写、图出得来；连续两次写错时停手且只多 2 条节点；`ui.diagram.repair=off`
    时一次都不触发；`-race` 下注入与轮末并发不丢节点。
- **HOST · 让模型知道自己手里有什么**（剩余约 9 小时）：渲染做出来但模型不知道，等于白做——
  它照样会写 `$$…$$` 之外的怪写法，也照样把长清单塞进气泡。分三层，判据一条：
  **内容会不会随这次构建或这份配置变——会变就生成，不变才写字。**
  - **HOST-1 · 常驻宿主块**：**已落地**为内置人格模块 `@host`（不每轮重算、随 persona 快照进树；
    自定义人格可引用单段或整组不引），见 [roadmap.md](roadmap.md) 的 v1.2.0-HOST1。剩下的只是
    `@host.render` 的正文——此刻是「只渲染 Markdown 结构块」，MATH-1 / MERMAID-1 落地后换成能力表。
  - **HOST-2 · `host_help` 工具**（4 小时，`internal/adapter/toolbuiltin/hosthelp.go`）：
    topic 页 `commands`（直接渲染 `port.CommandInfo`，与 `/help` 同源，不另抄一份）/
    `render`（渲染约定 + 受支持类型 + 正例反例）/ `storage`（目录树 + 哪些能删）/
    `export`（`port.ExchangeFormats()` 逐档说丢什么）/ `limits`（这个构建做不到什么：无工作区
    概念、Tier-3 插件实验性、Windows 上插件不能起管道服务）。无参给索引，单页封顶 4 KiB。
    `limits` 是重点：模型最爱承诺它做不到的事。
  - **HOST-3 · 内置技能**（4 小时）：把两篇 SKILL.md embed 进二进制（`aquarius-diagrams`、
    `aquarius-deliverables`），走同一套 `skillfs` 发现与 `skill` 工具载入。只讲**做法**，不写
    事实——事实只在上两层，否则同一件事出现两份说法，迟早对不上（技能里要写「受支持类型见
    `host_help render`」，不许抄清单）。名字被内置占用时拒绝用户安装同名技能；内置排清单最前
    且不参与预算裁剪，否则装十几个技能之后它们先被挤掉。
  - **HOST-4 · 用户可隐藏内置技能**（1 小时）：config `skills.disabled` 收名字，隐藏后
    `List` 与 `Load` 都过滤——模型看不见也载不到，效果等同没装；设置窗技能页给内置条目一个
    「隐藏 / 恢复」开关，`/skill list` 标 `[内置]` 与 `[已隐藏]`。**不做**「导出内置技能给用户
    改」：那会立刻产生一份与二进制内版本分叉的副本，改的人以为改的是内置的那份。
  - 依赖：HOST-2/3/4 相互可并行；`@host.render` 的正文要等 MERMAID-1 定下受支持类型表。它与渲染同版发，
    否则「做了渲染但模型不会用」这半截会跨版本挂着。
- **可选 · 健康检查与懒加载**（S）：新规范去掉协议级 session 之后这条比原计划简单。先量一次
  启动耗时，再决定做不做。
- **尾巴**（各 S，独立可回退）：非 GBK 代码页识别、厂商思考块键名映射（`reasoning` 与
  `reasoning_content` 双向）、`think` 参数非空校验、`lipgloss` 换 `v1.1.1` 正式 tag。

**不进这一版**：yaegi v2 迁移（上游 README 仍写 API 不稳定，见「暂缓事项」的判据）、插件
仓库安装入口（等于内置「下载并执行代码」，要单独走一轮信任面设计）、多 Agent（2.0）、
唤醒词与声纹（路径未定）。

## 多 Agent 协作装配根（2.0 方向，backlog，未排期）

> 2026-11-28 可行性调研的结论与任务拆分。目标：保持 `cmd/aquarius` 行为不变，新建装配根，
> 每个 Agent 独立消息树、独立 goroutine，经注入通道互相沟通。
>
> 调研结论（2026-11-28）：**领域内核已经支持，外壳有三层要动**。`app.Agent` 把会话树当参数
> 传（`Run(ctx, c)`），prompt/压缩/est 全部 per-Run 无状态；storejson / memoryfs / blobfs
> 按会话 ID 或内容哈希寻址，多树并存零改动；`Session.injectCh` 是现成的会话注入通道，
> Agent 间沟通可在它上面扩。要动的只有：装配根抽包、Session 的「单一活动会话」外壳、
> 输出扇出与 UI 的会话寻址。

条目编号 `MA<n>`，执行顺序即编号序。硬前置「装配根抽包」已完成（2026-11-29，
见上文 v1.1.0 主线），其余在它之后按序推进、批间可独立回退。

- **MA1 · 多实例装配外壳**（L）：per-agent 一份 (Agent, Session, presenter) 的装配与生命周期。
  - `Agent.setPending` 收进实例（agent.go 现注释「一个进程只有一个在跑的 Session」，
    pendingList 由注入点改为构造参数）；逐个核查装配根注入的 `struct{ w *wiring }`
    适配器（约 30 个），单会话假设的收进实例、无状态的可共享。
  - 每 agent 一个 profile 子目录当配置与数据单元（借现成 profile 机制，几乎不改 config
    schema）；session 树、记忆、附件、job 台账、audit.log 全部 per-profile 天然隔离。
  - Agent 生命周期：配置启停（改 config 重载）、单 agent 崩溃隔离（一个 agent 的 panic
    不拖垮其他实例）与手动停启。主控实例管进程收尾（现有 runPendingWipe 口径照搬）。
- **MA2 · 会话寻址的输出扇出**（M）：现在 `port.Presenter.Emit` 事件不带目标会话 ID，
  路由无从谈起。事件补会话寻址（路由键 = 会话 ID → agent 的映射）、每 agent 一份
  presenter、聚合层按 UI 焦点分发；摄取分派同步补寻址（session.go 现状：Raw 输入只能进
  当前活动会话，多 agent 下要按输入路由到目标 agent 的 Session）。**验收**：两个 agent
  同时生成，各自增量只流进各自视图，互不串流。
- **MA3 · GUI 重新设计**（L，先设计稿后实现）：不是在现有悬浮球上加切换器，而是按多 agent
  工作台重做信息架构。
  - **MA3a · 设计稿**（M）：写进 [gui-design.md](gui-design.md) 新章 + 够格的决策进
    decisions.md。要覆盖的题：主窗形态（现有悬浮球/功能窗双形态在多 agent 下怎么收——
    候选方向：常驻主窗列出全部 agent 与各自会话，悬浮球降级为快捷入口）、agent 总览
    （名字/模型/状态/最近活动，谁在跑一眼可见）、焦点切换（点 agent 切消息树，TreeView
    快照路由按焦点切）、跨 agent 消息流的呈现（谁给谁发了什么、委托状态）、后台任务的
    聚合呈现（现在 job 观察者跟焦点会话走）、设置窗的多 agent 配置页、与单 agent 模式
    的关系（一个 agent 时退回现有形态还是同一套壳）。
  - **MA3b · 实现**（L）：按设计稿施工。UI 只经 `uiFrontend` 接口 + 三个 atomic 反向端口
    （`w.sessPtr/w.agentPtr`）对接，core 端口不动；改动集中在 uigui 与装配接线（MA2 的
    聚合层给 UI 供料）。TUI/repl 形态按同一接口各自适配，工作量显著小于 GUI，可另列小笔。
- **MA4 · 协作层：跨 agent 注入**（M）：跨会话注入端口，基于现成的 `Session.injectCh`
  机制扩（注入队列满重试、目标 agent 停用时的报因口径照 pending 现有语义）。第一版只做
  互发消息：agent A 的会话里以工具或命令把一句话注入 agent B 的当前树。**动手前拍板**
  深度：只互发消息，还是带委托/等待结果的工具面（后者要把请求-响应配对、超时、结果回传
  写进契约，见 MA5）。
- **MA5 · 委托与结果回传**（M~L，待 MA4 拍板后立项）：A 委托任务给 B、A 等待或轮询结果、
  结果以附件或引导消息回传进 A 的树。涉及请求-响应配对、超时与取消、委托深度上限
  （防 A→B→A 环）、权限口径（B 用自己的工具面跑，还是继承 A 的授权）——这些是契约级
  问题，先写 contracts.md 对应节 + 决策再动码。
- **MA6 · 端到端验收与文档**（M）：pluginboot 式多 agent 回放测试（脚本 LLM + 收集器
  presenter，禁真实网络——两 agent 互发消息、委托回传、崩溃隔离、输出不串流的 golden
  用例）；全量 `-race`；storage.md 记多 agent 的磁盘形状、configuration.md 记配置面、
  usage.md 记用户怎么用；插件面的行为变化（若插件宿主归主控）补 plugin-guide.md。

**边界与已拍板口径**：插件宿主共享一套（一个 Host、一套插件面，归主控实例管）——否则
同一插件拉两份 MCP 进程，secrets/语音槽「第一个赢」类独占面互相打架；附件不跨 agent 共享
（GC 按本 store 引用清扫，共库会误删，第一版绕开）；数据目录共用 `~/.aquarius`；入口形态
推荐独立 `cmd/xxx`（不动现有回归面）；jobproc / audit / mic / TTS 每实例一套。

**动手前待拍板**：① MA4 的协作深度（只互发消息 vs 带委托工具面）；② 入口形态最终确认
（独立 cmd 还是 `-mode=multi`）；③ MA3a 设计稿里的主窗形态与「单 agent 时退回哪个形态」；
④ 命令面要不要跨 agent 寻址（第一版建议不做——每 agent 的命令只打自己的树，跨控走 MA4）。

## 测试并行的剩余部分（backlog，未排期）

> v0.5.0 已把全量 `-race` 从 341.7 秒压到约 103 秒；逐包数字、串行判据与压测结论见
> [roadmap.md](roadmap.md) 的 `v0.5.0-E` 行。

**还能压什么**：其余小包，以及 `internal/boot` 里剩下 98 个保持串行的顶层测试。

**先决条件**（都是产品代码改造，本版不做）：把语言槽从进程级收进实例、把 Windows 的
`consoleDetached` 改成原子量或移出 `run()`、把三个注入钩子改成实例字段。

**判据**：全量 `-race` 现停在约 103 秒，瓶颈是 `uigui` 的 62–64 秒与 `internal/boot` 的
58–59 秒互抢 CPU；再降要动这两包的负载本身，不是再加 `t.Parallel()`。重启这一条前先量
一次当下墙钟，别沿用 11-05 的数字。

---

## 生态兼容与轻度角色扮演（backlog，未排期）

> 定位：个人 AI 助手 = 日常工作 + 轻度编码 + 轻度 RP + 兼容现有 AI 生态。
> 内核（会话树 / 压缩 / 记忆 / 工具 / MCP / 技能）已强于对照面，差距全在边缘。
> 动手前先按「先文档后代码」写成 [contracts.md](contracts.md) 对应节 + 决策编号。
>
> 下表的编号是原本的优先序，已完成项不再重复（角色卡批次见 [roadmap.md](roadmap.md) 的
> `v0.3.0-D`，世界书按关键词激活见 D294），跳过即可。

### 未排期

4. **多套用户人设**（M）：命名人设表 + 会话绑定，保持「首节点快照」语义。
5. **`cache_control` 断点**（M）：只在对应适配器做，不动配置面。
6. **会话搜索的界面面**（M）：跨会话搜索已随 D322 交付（`/search` 逐树扫，命令行侧够用），
   剩的是 GUI 里的结果面——命中列表、跳转、按会话分组。扩会话列表端口的数据面，不改存储格式。
7. **MCP server 管理界面**（M）：设置窗「工具与 MCP」页可添加服务器（stdio 命令 / HTTP 地址 /
   环境变量 / 信任），现在只能手写配置。
8. **角色头像与会话背景**（M）：观感提升最大、成本最低；不做整套主题包（角色卡侧的头像
   读入与展示已随 `v0.3.0-D` 完成，这里只剩**会话背景**与主题化）。

---

## 语音前处理与说话人（backlog，未排期）

> VAD 已随 `v0.8.0` 交付（D295）：采集口改成推帧、`vadsilero` 逐帧判定并切段，
> 唤醒词与声纹的连续输入前置就此具备。本节只剩这两项，**各自还压着一条路径待拍板**。

### 唤醒词：待定，暂不排版本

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

### 声纹识别：外置服务 + 协议位，M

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

### 与本仓工程准则的关系

- 不得引入工作区/文件索引之类的抽象，也不得让唤醒词或声纹进模型上下文——判定结果只作为
  「这段音频是谁 / 从哪开始」的元信息，附在附件或转写上。
- 唤醒词若最终选外置服务，`README` 的用户面措辞要写「需要额外跑一个服务」，不写内部编号。

---

## 程序化工具调用（PTC-3，backlog，未排期）

> PTC-1 与 PTC-2 已随 `v0.9.0` 交付（`tools.mode: native | ptc`、`run_code`、脚本内确认去重
> 与限额可配）；决策记录在 [decisions.md](decisions.md) 的 D319 / D320，规格在
> [contracts.md](contracts.md) §4.3，调研结论、引擎实测与首跑通过率在 [roadmap.md](roadmap.md)。

- **PTC-3**（登记不做，等设计）：Anthropic 原生 `allowed_callers`。前置判据已满足（2026-12-01
  复核）——现行文档里每个 `tool_use` 都带 `caller`（直接调用是 `{"type":"direct"}`），
  `allowed_callers` 也已正式文档化。两者不是同一套东西：脚本在 Anthropic 的服务端
  容器里跑（要声明 `code_execution` 工具），本地这套是 Starlark 进程内解释。两套并存还是替换，
  先定这个，再谈接线。

---

## DeepSeek 全家桶：未排期的四项（backlog）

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

**TTS 的 WebSocket 流式合成**（M，未排期）
整段合成随 `v0.9.0` 的语音后端一起做；流式是第二步——`wss://api.deepseek.com/v1/tools/tts`
边发文字边收音频帧，于是长回答不必等全文合成完：第一句的音频就能先响。这一项与「暂缓事
项」里「语音后续」的 TTS 流式是同一条，动手时以本节为准。
前置是 `Synthesizer` 端口：现在返回一个 `BlobRef`，流式下要能交出音频流。`outputtts` 的播放
流程也要一起换——现在是落临时文件后异步播（D179），流式下要边收边放。

**三协议兼容回归**（S，未排期）
DeepSeek 现在同时提供 Messages（`/anthropic/v1/messages`）、Responses 与 Chat Completions
三套。可以把 DeepSeek 当第二家真后端跑 anthropic 协议的集成用例——不用 Anthropic 的 key
也能验证「Anthropic 适配器对非 Anthropic 厂商够不够兼容」。这是测试资产，不是功能，所以不
占版本位。

---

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

- **字体字距缺陷**（D156）：`T` 之后相邻字母被吃掉一个字距，根因在上游 Gio 的矢量字形路径计算，
  v0.10.3 与 main 均未修；本地绕不过（摘 `kern` 表无效、关系统字体才有效但会丢粗体）。
  等上游修，或评估自绘度量方案。
- **欢迎窗第 1 页 200% 字号下语言选择要滚一下**（2026-11-04 离屏走查，用户拍板保持现状）：大字号档
  已压过 logo 与间距、页面可滚，但首屏只放得下 logo + 名字 + 标语；要「第一眼就能切语言」得再省掉
  logo 与标语，那是品牌取舍，不随 0.5.0 改。
- **通知改走自家进程气泡**：弃 `powershell` 子进程方案，复用托盘基建在本进程发气泡，
  顺带升级为系统 toast。零子进程、无冷启，但要消息泵 + WinRT 组件，留在界面批次一并做。

---

## 暂缓事项（backlog，未排期）

> 登记但没排期的事：记下来是为了不再重复讨论，不是承诺。排期时从本节挑走，做完即删。

- **插件仓库安装入口**：宿主内置「输入仓库链接安装插件」（动态插件的获取方式从手动放
  目录升级为内置安装面；连带版本与更新检查）。启用插件即信任的口径不变（D357）。
- **yaegi v2 迁移评估**（等上游撤掉 experimental 标注，非「发版」）：Tier-3 的入口形态至今没有对外承诺——
  `pluginapi/v1.0.0` 只冻结 Tier-1 契约，`FaceSet` 在其后新增（[plugin-design.md](plugin-design.md)
  §1）。因此可以整条线换掉，不必维护 v0/v2 双轨或写兼容层；省的是兼容与用户迁移成本，
  改造的工作量不变。
  **判据已变（2026-12-01 复核）**：v2.0.0 与 v2.0.1 已于 11-27 发版，但 README 仍写着
  「Status: experimental. The API is not stable yet」，Traefik 3.8 也只把它做成 opt-in
  （默认仍是 v0）。所以「等发版」这条已经过了，现在的门是**上游撤掉 experimental 标注，
  或 Traefik 把 v2 设为默认**。另有新增硬约束：v2.0.0 只接受用 Go 1.26 / 1.27 构建的宿主，
  其他版本编译期直接失败（本仓 1.27.4，暂时无碍，但升 Go 时要一起看）。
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
- MCP 插件主动健康检查与按需懒加载（当前：启动即连接 + 被动 `Wait` 感知，[contracts.md](contracts.md) §6.4 #4）
- **MCP 富内容回传**：工具结果里的 `ImageContent` 落附件库并回填 `tool.Result.Images`、
  `EmbeddedResource` 的文本展开、`ResourceLink` 可读一次——当前一律降级为 `[image content omitted]` 之类的占位
  （规则落定后再编号）
- **语音后续**：TTS 流式合成（见上文「DeepSeek 全家桶」一节）；**导出文件输出器**（把每条回答
  镜像到文件，[contracts.md](contracts.md) §7.2 的 `OutputAdapter` 形态）——与 `/export` 的按次
  整树导出是两件事，后者见 [contracts.md](contracts.md) §5.16。（本地 ASR 已随 D223 交付：
  whisper.cpp 编成 WASM 再经 wasm2go 转成 Go，无 cgo，本条不再登记。）
- **备份的后续**：增量与差量备份、归档加密（密钥库那条是另一件事）、把备份做成定时任务
- **GUI 后续（M5/D43 之外，[gui-design.md](gui-design.md) 预留）**：悬浮球本体转常规窗口形态（D43 只预留设计
  不实现；功能窗用独立常规窗已入正册 D60）、多颜色主题预设（M5 只做品牌色
  `#00AEEF` + 深/浅两版）；转写气泡内嵌图片缩略图仍留在此处
- **语音输入与播报（D27 移入）**：TUI 侧拖拽/粘贴/语音按钮（M4 TUI 为 MVP 不含，D33）、
  导出文件输出器、本地 ASR 引擎与其他协议。
- **M2 审查遗留（P3，2026-09 评审；P2 的 trim 工具 schema 估算已修）**：
  - regexp2 `MatchTimeout` 与计数路径的 ctx 检查（模型可控输入的回溯爆炸防护）
  - Agent/Runner 共享可变状态的并发模型显式化（多路任务并存时共享实例的契约：`Confirmer`
    无任务标识、注入队列满时的重试、watcher 表；LLM 适配器 `NoteUnsupported` → config 写回
    那条 D34 竞争已由包级 `cfgWriteMu` 收口）
  - `think` 参数非空校验；压缩摘要流的 UI 标注（"正在生成摘要"以区别于回答流）；
    `/usage` "上轮实测"文案改"最近实测"
- 跨分支"摘抄"共享子树（DAG 化）
- Job 表持久化（SQLite）
- PDF/Office 等 Doc 提取器插件
- 图片 OCR/描述自动降级、音频直输模型（等模型能力普及）
- 长期记忆巩固（记忆 = 文档，无独立记忆系统；**上下文压缩摘要已入正册** [contracts.md](contracts.md) §4.1/§7.1，与记忆无关）
- Web UI、移动端输入方式（GUI 桌面前端已入正册 [gui-design.md](gui-design.md) / D43/M5）
- 向量检索记忆后端（作为 MemoryStore 插件）
- **生态兼容与轻度角色扮演**（2026-10-22 对照调查记录）：按「个人 AI 助手 = 日常工作 + 轻度编码 +
  轻度 RP + 兼容现有生态」的定位，与成熟角色扮演前端（角色卡 / 世界书 / 预设）的差距**全在边缘**，
  内核（会话树 / 压缩 / 记忆 / 工具 / MCP / 技能）已强于对照面。**只登记、未排期**，条目、做法要点与
  优先级见本文的「生态兼容与轻度角色扮演」清单（角色卡只读导入与会话导出**已完成**
  `v0.3.0-D` / `v0.3.0-A`，见 [contracts.md](contracts.md) §5.17/§5.16；**卡的常驻世界书条目已随 D247 进正册**，
  检索式激活已随 D294 交付）。
- **外部代理转交（ACP）的后续**（2026-10-27 调研记录，主线见 [contracts.md](contracts.md) §5.18/D244）：v1 只做
  全新会话、不写入磁盘、不转发 Aquarius 的 MCP server。登记但**未排期**的两件：① 会话内复用子代理
  （`session/resume` + `<profile>/delegate/` 句柄写入磁盘，端口复用位已留）；② 子代理转录按需写入磁盘
  供事后翻（不进上下文）。设置窗配置与 `fs` / `terminal` 申报已随 v0.6.0 发布
  （见 [roadmap.md](roadmap.md)）；**转接的并行**不单列——这项随后台化一起进主线（D261）。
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
    pdf → 文档转文本的 PDF 路径（选型见 [roadmap.md](roadmap.md) 的 Q17），
    silerovad → 分段回归（静音零段、单段、三段与停顿阈值）。
