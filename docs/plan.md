# Aquarius 未来规划（docs/plan.md）
<!-- docs-sync: 2026-12-05 @ 6bc6eb1 -->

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

## 决策编号治理（GOV，与版本线并行）

> 来源：`temp/决策编号治理方案.md`（2026-12-02 圆桌收口稿，放在 temp 不入库）。诊断是
> 「编号从决策地址变成了记账凭证」：361 个号里混着调参与单次修复，一个功能被拆成
> decide / feat / done 三笔，引用密度被当成依据强度。处置原则一条：**只把可判定的事做成
> 规则**——理由质量不进守卫，只进抽检。估时按 AI 实做口径（S ≈ 20 分钟、M ≈ 1 小时），
> 与文首人日档不同。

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

## 模型引用密钥库（下一版候选）

> 来源：用户 2026-12-04 提的功能请求，2026-12-05 按代码实况复审后重写。目标：模型只在命令
> 参数里写引用，真值由宿主在进程启动前一刻注入，不进上下文、不落盘。改动跨密钥库磁盘格式、
> 工具面、权限判定与设置窗，够格发号（磁盘格式 + 权限语义）；实施第一笔先把规格落
> [contracts.md](contracts.md)、[storage.md](storage.md)、[configuration.md](configuration.md)
> 与 decisions，再动码。
>
> 复审推翻了初稿的两处判断：替换点从「工具实现里」下移到「进程启动前」（`JobSpec` 与
> `WatchSpec` 会被台账、日志头、`job_list`、启动对账反复带出，工具层替换等于把明文铺满盘）；
> `secret_put` 从「永远确认」改为「走正常矩阵，`full-access` 免确认」（理由见下）。

**定稿设计**

- **引用语法**：`@@secret:NAME@@`，`NAME` 沿用密钥库现有键名规则，与 config 的 `secret:NAME`
  共用名字空间。选 `@@` 是为了不撞：`sh` 与 `cmd` 都把 `@@` 当普通字符（避开了 `${VAR}` 与
  `%VAR%`），config 那条没有 `@@` 包裹（装配期与执行期分开），模型写命令、URL、模板时极少
  自然产出这个序列。首尾双分隔符让残留检测与精确替换都有明确边界。**非法引用当普通文本**：
  名字不合规、未闭合的序列一律不替换也不报错（否则模型写 `grep "@@secret:" .` 会误伤自己）。
- **可用位**：存在库条目里，不进 config。`secretbin` 从 `map[string]string` 扩成「值 + 模型
  是否可用」的整表加密结构，磁盘版本 1 → 2，键名和值仍在密文内。读到 v1 时全部按「模型
  不可用」迁移、**不主动写回**（避免启动就改文件），下次写入自然成 v2。一代 `.bak` 与解不开
  时回落环境变量的口径不变。设置窗密钥库页加「模型可用」勾选与「来源」列。
- **模型侧读面不复用 `port.Secrets`**：那条是「库 → 环境变量 → 插件」三级回落，回落等于
  绕过可用位（用户把 key 放在环境变量里、库里没有，模型照样取到）。新增独立端口：

  ```go
  type ModelSecrets interface {
      GetForModel(ctx context.Context, name string) (string, error)
      UsableNames(ctx context.Context) ([]string, error) // secret_list 唯一数据源
      PutByModel(ctx context.Context, name, value string) (SecretEntryView, error)
      ForgetByModel(ctx context.Context, name string) error
  }
  ```

  `GetForModel` 对「不存在」与「存在但未开放」报**同一句**错，否则模型能枚举库里的名字。
- **替换点下移到进程层**（本次最关键的结构改动）：`JobSpec` / `WatchSpec` 全程只存占位符，
  替换发生在 `exec.Command` 之前一刻、作用于副本；spec 本体不动。真值只存在于子进程的
  argv / env，生命周期到进程退出为止。三条通道共用同一个解析与转义函数：

  | 通道 | 替换点 | spec 留存 | 转义 |
  |---|---|---|---|
  | `term_exec` | `termExec.Execute`（`jobs.Run` 不写台账/日志） | 否 | 需要（shell 行） |
  | `job_start` | `jobproc.Start` / `Run` | 是 | 不需要（argv 数组） |
  | `watch_start` | `probe.Probe`（`kind=command`） | 是 | 需要（shell 行） |

  由此以下六处天然只见占位符：`jobs/<id>.log` 头行、`ledger.json`、`job_list` 回填、
  `/jobs`、启动对账注入、`watch_list` 与观察器命中报告。`run_code` 脚本内调用 `term_exec`
  传出的 `command` 走同一条路；模型写进脚本文件的引用随文件写入磁盘、宿主看不到，原样留下——
  这是宿主的能力边界，不是额外规则。
- **转义与硬约束**（按平台两套，违反即整条拒绝并点名，不报值）：

  - POSIX（`sh -c`）：替换成 `'value'`，值内 `'` 换成 `'\''`。裸上下文、双引号内、命令位置
    都成立；唯一失效处是引用写在**单引号内**（替换后引号错配）→ 拒绝，提示改用双引号。
  - Windows（`cmd /c`）：实测没有任何转义能把任意值内联进命令行（`%%` 只在批处理里表示字面
    `%`；命令行上 `%PATH%` 会展开；`set` 在命令行模式下先展开再赋值）。所以走**环境变量
    通道**：引用换成 `%AQ_n%`，值放进 `cmd.Env`。环境变量展开后的值**不再二次展开**，但值
    里的 `&` 只在引号内安全 → 引用必须出现在**双引号内**，否则拒绝。
  - 全平台：值含 NUL、换行，或 Windows 下含 `"` → 拒绝。
  - 转义必做，否则值里的 `;`、`&`、`$()` 会变成命令注入。任一引用取不到即报因点名、整条
    命令不执行，不做半截替换。替换后做一次残留检测（正确实现下不该有残留）。
- **`env` 参数（跨平台零约束路径）**：`term_exec` / `job_start` 加可选 `env` 对象，值复用
  config 的 `secret:NAME` 语义：

  ```json
  {"command": "curl -H \"Authorization: Bearer $KEY\" https://api...",
   "env": {"KEY": "secret:OPENAI_API_KEY"}}
  ```

  值只进 `cmd.Env`，**不进命令行、不进进程列表**（`ps aux` / `wmic process get commandline`
  都看不见）。文档把 `env` 形态写成首选，`@@` 内联作为便捷路径。
- **权限**：策略表加虚拟键 `secret`（无同名真工具）。两级职责分开写清：

  - **主闸 = 可用位**（按名、默认关）——回答「能不能用」；
  - **副闸 = 权限位**（`full-access` 默认 allow、其余默认 ask，可被策略表覆盖）——回答
    「这次要不要问」。`perm` 加 `func (l Level) SecretRef() Decision`。

  两位**合取**：都 allow 才免确认，否则一次确认（一个请求，不拆成命令与密钥两次）；无引用
  时只看执行位，行为逐字节不变。确认面由工具实现 `Describe`：引用显示成 `secret:X`，末尾附
  「将注入 N 个密钥：X、Y」，不显示真值。**「以后都允许」在含引用时只写 `secret`**（不放宽
  命令位——命令内容每次不同，放宽等于放行任意命令）；`ConfirmRequest` 加 `PersistTool`
  （空 = 用 `Tool`），`persistAllow` 读 `PersistTool`。确认去重指纹不用改：指纹吃原始
  `Args`（占位符形态），
  不同密钥天然不同指纹。
- **硬名单优先于等级（保留）**：`decideAt` 末步对 `secrets.bin`、`config.json`、系统目录的
  自动放行仍降回询问。`full-access` 也不例外。理由是代价不对称：模型正常干活不会碰这几个
  路径，一旦碰了就是任意字节覆盖（密钥全丢、配置写坏起不来），而结构化入口的破坏面被前缀与
  格式限住。这条要写进文档，免得日后被当成「full-access 不彻底」的漏洞。
- **模型注册密钥**：新增 `secret_put` / `secret_forget`（`Risk=Confirm`，**走正常矩阵**，
  `full-access` 下免确认）。三条防线都与「确认」无关，任何等级都生效：

  1. **命名空间**：只能写 `m/` 前缀。模型永远不能覆盖 `AQUARIUS_*` 这类用户条目；同名覆盖
     也禁止（已存在即拒，不静默改值）。这是能力边界，与等级无关，落代码常量。
  2. **参数脱敏**：`value` 会作为 `PartTool.Args` 落进会话树、并随下一轮发回服务端。新增
     可选能力 `port.Redactor`（`Redact(call) json.RawMessage`），`turnbuffer.addToolPart`
     写入前调用；`secret_put` 把 `value` 换成 `***`，回填说明「已存入，已从对话记录抹去」。
     脱敏只作用于输入参数，**输出仍不脱敏**。
  3. **审计与可见**：每次 `secret_put` / `secret_forget` 落一条 `kind=secret` 审计行（名字 +
     来源，不含值）；设置窗对 `m/*` 标出「模型创建」，并提供「清除全部模型创建」按钮
     （用户操作，带二次确认）。

  模型自建的条目默认**可用**（否则注册没有意义），所以确认面必须写明「模型此后可引用该条目」。
  `m/*` 上限 32 条。

  为什么不设「永远确认」：`full-access` 的语义就是「用户接受无需确认带来的后果，换取不被
  打断」。模型在这个等级下本来就能写 `~/.bashrc`、计划任务、任意脚本——那些都是持久化通道，
  `secret_put` 没有增加新能力，只是把同一件事放进**有前缀、有校验、有审计、设置窗看得见、
  能一键删**的位置。禁掉结构化入口只会把行为挤向更隐蔽的路径。
- **工具面与边界**：`secret_list`（Safe）只回可用位为开的名字，不回值；与插件侧
  `SecretProvider` 无列举接口不冲突（那是插件供给面，这是宿主给模型的授权读写面）。按用户
  批准，**不做输出脱敏，也不把明文换回引用名**——命令输出里的明文原样回填。这是能力边界，
  写进文档免得日后被当成 bug「修掉」。

**排期（L ≈ 9 小时，8 笔）**

- **SEC-1 · 库扩位、格式迁移与模型读面**（M ≈ 1.5 小时）：发号 + 补规格文档 + `secretbin`
  结构扩位、版本 1→2、v1 迁移；`ModelSecrets` 实现（`GetForModel` / `UsableNames`）；
  `secretsadmin` 与 UI 快照加字段，密钥库页加「模型可用」勾选与「来源」列。测试覆盖往返、
  覆盖、删除、v1 迁移后全部不可用、损坏文件、解不开回落、`GetForModel` 不回落环境变量。
- **SEC-2 · 引用解析纯函数**（M ≈ 1 小时）：新包 `domain/secretref`——扫描、名字校验、两套
  转义、平台约束检测（单引号内 / 未加双引号 / 值含 `"`、换行、NUL）、替换后残留检测。单一
  真源，三条通道共用。测试覆盖边界、未闭合、同名多处、非法引用当普通文本。
- **SEC-3 · `term_exec` 接入与 `env` 参数**（M ≈ 1 小时）：替换 + `Describe`；`env` 对象
  解析（复用 `secret:` 语义）。测试用假 `ModelSecrets` + 真 `jobproc`，断言 argv 里是转义后
  的真值、日志无名。
- **SEC-4 · `job_start`**（M ≈ 1 小时）：替换下移到 `jobproc.Start` / `Run`，`env` 参数；
  确认摘要。测试断言 `jobs/<id>.log` 头行、`ledger.json`、`job_list`、`/jobs`、启动对账
  正文五处都是占位符。
- **SEC-5 · `watch_start`**（S ≈ 40 分钟）：替换下移到 `probe.Probe`（仅 `kind=command`）。
  测试断言 `watch_list` 与命中报告里是占位符、轮换密钥后下次取样用新值。
- **SEC-6 · 权限合取**（S ≈ 40 分钟）：策略表加 `secret` 虚拟键、`perm.SecretRef`、工具经
  可选能力申报引用名、`toolrun` 合取、`PersistTool`。四象限测试：两档允许组合 × 有无引用，
  断言确认次数（无引用零次、双允许零次、其余恰好一次）与拒绝回填。
- **SEC-7 · 模型注册密钥**（M ≈ 2 小时）：`secret_put` / `secret_forget` / `secret_list`
  三个工具；`port.Redactor` + `turnbuffer` 脱敏；`kind=secret` 审计行；设置窗「来源」列与
  「清除全部模型创建」。测试覆盖前缀拒绝、同名拒绝、会话树里 `value` 是 `***`、
  `full-access` 下零确认、`strict` 下恰好一次、`m/*` 上限。
- **SEC-8 · 用户面文档与收口**（S ≈ 30 分钟）：补 [guide.md](guide.md) /
  [configuration.md](configuration.md) / [usage.md](usage.md)，roadmap 记一行。

**验收**：v1 库迁移后原有键全部不可用；`GetForModel` 不回落环境变量（用只存在于环境变量的
名字测）；模型侧只见名字，真值不进会话树、附件、日志（用户批准的输出 echo 除外）；POSIX 下
值含空格、单引号、分号、`$()` 不破坏语义，引用在单引号内即拒；Windows 下引用不在双引号内即
拒、值含 `"` 即拒、值含 `%PATH%` 原样输出不展开；`job_start` 五处留存载体全是占位符；
`watch_start` 的 `watch_list` 与命中报告是占位符；引用取不到整条拒绝且报因不带值；
非 `full-access` × 有引用恰好一次确认，`full-access` × 双位允许零确认；`secret_put` 非 `m/`
前缀拒、同名拒、`full-access` 下零确认、`strict` 下一次确认、会话树里 `value` 是 `***`、
审计行存在；硬名单路径在 `full-access` 下仍询问。全量门禁与 `-race` 绿。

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

## 工具目录与按需检索（下一版候选）

> 来源：用户 2026-12-05 提的「工具慢慢变多了，用 Tool Search 把不常用工具折叠起来」。看过三家
> 做法后重写了方向：Anthropic 的 `defer_loading` + `tool_reference` 是**服务端**能力，本仓对接
> 任意 OpenAI 兼容端点用不上；Claude Code 走宿主侧两轮激活（名字清单进 system、schema 不进）；
> opencode 现行的做法绕开了这个问题——**工具全在 Code Mode 沙箱里，provider 只看到 `execute`
> 一个声明**，目录是沙箱内文本，靠 `search()` 查（`packages/codemode/src/codemode/tool-runtime.ts`）。
>
> 本仓已经有 `tools.mode=ptc` 与 `run_code`，`tools.describe(name)` 就是 opencode 那个 `search`
> 的雏形——差在只能精确匹配、且 `stubs()` 把全部工具逐行列出（等于 opencode 的「预算无限」档）。
> 所以第一优先是把 PTC 的目录做成可扩展的，native 模式的 deferred 折叠排在其后。
>
> 量级实测（2026-12-05，`Deps{}` 下 29 个内置工具）：全部声明 **17,831 字节 ≈ 4.4k tokens**；
> 现有 `stubs()` 全量清单 **≈ 3.4k 字节**。只折叠内置工具省一半，收益薄；真正会爆的是 MCP
> （Anthropic 官方口径：5 个 server 58 个工具 ≈ 55k tokens）。这条决定默认策略以 MCP 为主。

**定稿设计**

- **目录形态照抄 opencode 的三段式**：命名空间行 + 预算内的工具行 + 「是否完整」判定。

  ```
  - opencode (12 tools) // session and workspace control
  - mcp.github (35 tools, none shown)
  - mcp.slack (11 tools, 3 shown)
    - tools.mcp.slack.list_channels(): Promise<...> // List channels
  ```

  命名空间行恒出（一行几十字节，换「模型知道有这个域」）；工具行受预算约束，按命名空间
  轮流放、超预算跳过换下一个（`catalog.ts:103` 的循环）。`complete()` 为真时描述里说「目录
  完整，别猜名字」，为假时说「目录没列全，调之前先 search」——这两句写进 `run_code`
  的描述，不另发消息。
- **`tools.search` 取代 `tools.describe`**（保留 `describe` 作精确查询，二者共用索引）：

  ```
  tools.search(query?, namespace?, limit=10, offset=0)
  → {"items": [{"path", "description", "signature"}], "remaining": n, "next": {"offset": m} | None}
  ```

  `path` 是可直接粘进脚本的调用表达式（`tools.mcp.slack.list_channels`）。分页游标
  `remaining`/`next` 比「截断到 10 条」好：模型知道还有多少，也知道下一步怎么要。
- **打分用字段加权 BM25，常数照抄并注明出处**（`tool-runtime.ts:213`，参数是为小模型写的，
  对 DeepSeek 这类端点同样成立）：

  | 项 | 值 |
  |---|---|
  | k1 / b | 1.2 / 0.75 |
  | name / namespace / description | 3 / 2 / 1 |
  | namespaceDescription / parameters | 0.4 / 0.3 |
  | brevityBoost | `score × (1 + 0.5 / 名字词数)` |
  | prefixWeight | 4 字母以上查询词也匹配更长词前缀，权重 0.3 |

  分词三步：驼峰切开 → 非字母数字切开 → **只处理复数词尾**（`settings`→`setting`，
  `statuses`→`status`）。驼峰词整体再进一次（`CronJob` → cron, job, cronjob）。查询词在每个
  工具上**只按最高分计一次**，避免长描述重复命中刷分。不做 embedding：目录规模在百级，
  语义检索的收益抵不上一个向量依赖。
- **精确匹配优先于打分**：查询串整串命中某个 path 或调用表达式时直接返回单条
  （`exactLookup`，`tool-runtime.ts:436`）。模型写全名时不该被 BM25 排到别的工具后面。
- **pinned 工具不受预算约束**：`read` / `write` / `edit` / `term_exec` / `job_wait` /
  `file_grep` 这类每轮都可能用的，恒列在目录里（opencode 的 `isPinned`，`tool.ts:1047`）。
  名单进配置 `tools.ptc.pinned`，缺省用上面这组。**搜索类工具本身不 pin 也不折叠**
  （`file_search`/`file_grep` 在 opencode 里干脆 `codemode: false` 留在直调面）——让模型
  先搜「搜索工具」再搜东西是两层浪费。
- **预算默认值**：`tools.ptc.catalog_tokens`，缺省 **1000**（opencode 默认 0，只列命名空间）。
  这个数是实测定的，不是估的：内置工具 33 个全列约 3.7k 字节 ≈ 918 tokens（含命名空间行与
  每个工具首句描述）。给 800 会在纯内置场景就截断到 28/33——省不下什么，却让模型每次都要
  先 search；取 1000 是「内置全列、MCP 一多才开始折叠」的分界。
  写 0 = 只列命名空间行 + pinned，学 opencode 的激进档。
- **native 模式的折叠是另一条路，排在其后**：`tools.defer` 配 `map[string]bool` 加通配符
  （`"mcp:*": true` 一行折叠全部 MCP），默认折叠 `mcp:*`；`tool_search` 工具复用同一套打分；
  目录走尾部 system 段 `labelDeferred`（不进缓存前缀，且要像 `clock`/`mode` 一样排除在 D318
  前缀稳定性口径外）；激活集合按会话存在 Runner 内存（**不能**照抄 opencode 的 wrapper——
  本仓 `Runner` 是全局单例，多会话共用一张 `byName`，挂实例上会串会话）；激活后工具**追加到
  列表末尾**（插回注册序会让后面所有工具索引位移、缓存前缀全废）；无折叠工具时零变化：
  不注册 `tool_search`、不注入尾部段，请求体与现状逐字节相同，要有测试钉住。
- **不做的事**：不做 stub 化（描述换 `[deferred]`、参数剥空）。本仓 `Execute` 按名查表、
  `Args` 原样下传，硬调会真的跑起来；而 `Specs` 本来就是装配期一个函数，改过滤和改 stub
  成本相当，收益却少一半。

**排期（L ≈ 4.5 小时，5 笔；TSC-1..3 是 PTC 线，TSC-4..5 是 native 线）**

- **TSC-1 · 检索纯函数**（M ≈ 1 小时）：新包 `internal/domain/toolsearch`——分词、词干、
  字段加权 BM25、前缀扩展、brevity、精确匹配、分页。纯函数、零依赖（domain 层不 import
  适配器），目录输入是 `[]tool.Spec`。测试覆盖驼峰/复数/前缀、idf 极端值（某词命中全部工具
  时 idf 趋 0 不除零）、空查询按 path 排序、`limit`/`offset` 边界、同名多词去重计分。
- **TSC-2 · `tools.search` 接入**（M ≈ 1 小时）：`starlarkrun` 的 `tools` 结构加 `search`，
  与 `describe` 共用索引；返回 dict 形状与 Go 侧同源。测试用假 `AllSpecs` 断言分页、精确
  命中、`namespace` 过滤、空结果回 `remaining=0` 而不是报错。
- **TSC-3 · 预算化目录与 pinned**（M ≈ 1 小时）：`stubs()` 换成三段式目录生成；
  `tools.ptc.catalog_tokens`（缺省 1000，区间 `[0, 8000]`）与 `tools.ptc.pinned`（缺省名单）；
  `complete()` 判定与两句描述文案。测试断言预算 0 时只剩命名空间行、超预算按命名空间轮流
  跳过、pinned 恒在、目录文本里不出现未 pin 且超预算的工具签名。
- **TSC-4 · native 模式折叠**（M ≈ 1 小时）：`tools.defer`（`map[string]bool` + 通配符，
  缺省 `mcp:*`）、`tool_search` 工具（复用 TSC-1）、`labelDeferred` 尾部段、按会话的激活集合、
  激活后追加末尾、未激活直调的专门报错：回「`job_start` 在折叠目录里，先调 tool_search
  用 `select:job_start` 加载」，不复用 `unknown tool`。测试覆盖
  无折叠时零变化（`Specs` 与现状逐字节同）、跨会话不串、激活后顺序在末尾、disabled 优先于
  defer、`context.manage=none` 时 `context_compact` 也从目录摘掉。
- **TSC-5 · 可见面与文档**（S ≈ 30 分钟）：`/context` 增一行「工具目录 ≈N tokens（pinned X、
  列出 Y/Z）」；`/code` 视图带上目录快照；补 [configuration.md](configuration.md) 的
  `tools.ptc.catalog_tokens` / `pinned` / `tools.defer`、[contracts.md](contracts.md) §4.3
  的 `tools.search` 契约、[usage.md](usage.md) 的一句指路。

**验收**：`tools.search("github issue")` 能命中 `mcp:github:list_issues` 且排在
`mcp:github:create_issue` 之前（名称权重）；`search("term")` 命中 `term_exec`（前缀扩展）；
`search("tools.mcp.slack.list_channels")` 精确返回单条；`limit=3&offset=3` 的
`remaining`/`next` 自洽；目录在预算内 pinned 全列、其余按命名空间轮流；预算 0
时只剩命名空间行且描述提示「先 search」；native 模式下无 `tools.defer` 时请求体与现状逐字节
相同；有 `mcp:*` 折叠时未激活直调回「先 search」而非 `unknown tool`；激活集合不跨会话；
全量门禁与 `-race` 绿。

**顺序**：TSC-1..3 先做（约 3 小时，自成一体，先解锁 MCP 规模）；TSC-4..5 与密钥库线无依赖，
可穿插。相对密钥库排在前面，理由是改动面小且不动磁盘格式与权限语义——密钥库要改
`secretbin` 格式、加权限合取，风险与门禁成本都高，不宜与工具面改动同批。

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

- **Anthropic 侧没有开前缀缓存**：`anthropicRequest.System` 是一串不带 `cache_control` 的文本块，
  而 Messages API 必须显式标注断点（含「自动缓存」也要顶层标一个），不标就是零缓存、每轮全价
  重算。DeepSeek / OpenAI 是自动开的，只有这一家吃亏。修法很轻：在「最后一块稳定内容」（历史尾
  部、不含时间戳与档位这类每轮变的东西）打一个断点，再留一个给最后一条消息。长 turn 能省到
  输入成本的十分之一，顺带把首 token 延迟压下来。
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

- **可选 · 健康检查与懒加载**（S）：新规范去掉协议级 session 之后这条比原计划简单。先量一次
  启动耗时，再决定做不做。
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
