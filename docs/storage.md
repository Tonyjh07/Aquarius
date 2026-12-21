# 数据布局与备份
<!-- docs-sync: 2026-12-21 @ f0a4b43 -->

> 本文与 `storejson` 的实际写入磁盘行为一致；**磁盘形状以本文为准**。
> 原则：**本地优先、用户数据主权**——全部明文，卸载 = 删二进制 + 删目录，
> 任何文件都可用编辑器直接查看修改。配置字段的逐项语义见 [configuration.md](configuration.md)，
> 本文只管「磁盘上长什么样」。

## 目录布局

```
~/.aquarius/                     # -data 可整体改指
├── config.json                  # 当前 profile 指针：{"profile": "<name>"}
├── README.md                    # 数据目录说明（程序生成，中英同文件；手改会被下次启动覆盖）
└── profiles/<name>/             # profile 整目录隔离（会话/记忆/附件/密钥/技能都在里面）
    ├── config.json              # 主配置（写回 = 随机临时文件 + 原子换入、0600；字段见 configuration.md）
    ├── sandbox/                 # Agent 特权目录（写这里免确认，启动自动创建）
    ├── memories.md              # 全局记忆（markdown 单文件；/memory 直开）
    ├── conversations/           # 会话树，一会话一 JSON
    │   ├── <id>.json            # 当前代
    │   ├── <id>.json.bak        # 第 1 代备份（`backup.keep` 默认 3 代，更旧的是 .bak.1、.bak.2…）
    │   ├── <id>.json.*.tmp      # 写入中的临时文件（随机名，正常结束不存在）
    │   ├── <id>.memory.md       # 该会话的会话记忆（随会话就近存放）
    │   └── quota-YYYY-MM-DD.json # 每日花费预算台账（按自然日、币种分桶；跨日切新文件，旧文件保留）
    ├── trash/                   # 会话回收站（/rmconv 删除的会话整份移进来；同名文件集 + 主文件 mtime 记删除时间）
    │   ├── <id>.json            # 与 conversations/ 同形（含备份与 .tmp）
    │   └── <id>.memory.md       # 会话记忆随会话一起移入
    ├── jobs/<任务号>.log        # 后台任务日志（命令头 + 输出 + 退出标记行；任务表只在内存）
    ├── logs/                    # 运行日志（按天切、超量轮转；与审计日志分开）
    ├── audit.log                # 审计日志（JSONL：每次模型调用/工具调用一行）
    ├── audit.log.1              # 上一代审计日志（超过 4 MB 轮转一代）
    ├── signals/                 # 信号总线（BUS）的全局流水与 dead letter（不进会话上下文）
    │   ├── YYYY-MM-DD.jsonl     # 按日流水（append-only，一行一条：时间/话题/来源/目标会话/命中数/投递数/observe/截断/摘要）；保留 30 天、单日上限 50000 行
    │   └── deadletter.jsonl     # 投递失败记录（append-only：时间/话题/来源/会话/错误/摘要；不缓存、不重放）
    ├── attachments/<sha256>     # 内容寻址附件（同内容去重；启动清扫 + 设置窗可人工清）
    ├── exports/                 # 会话导出的缺省落点
    ├── import-sources/          # 导入去重台账（按来源记已导入过哪些会话）
    ├── gui_pos.json             # 主窗位置记忆
    ├── ui_identity.json         # 桌面界面端身份（client_id / name / platform；远程态重连沿用）
    ├── input_history.jsonl      # 输入历史（一行一条已提交的输入；GUI 与 TUI 共用，最近 50 条）
    ├── drafts/<会话 id>.txt      # 输入框草稿（一会话一份；停手才落、发送即删、不进会话树）
    ├── secrets.bin              # 本机密钥库（密文；另留一代 secrets.bin.bak）
    ├── secrets.key              # 密钥库的加密密钥（仅非 Windows 平台；0600）
    ├── skills/                  # 技能目录（放这儿即被认出，启动自动创建）
    ├── skill-cache/             # 技能安装的检出缓存（上游更新 = pull + 重新同步副本）
    ├── skill-installs.json      # 技能安装台账（装了哪些、从哪儿装的、相对子目录与时间；原子写）
    ├── characters/              # 角色卡（只读导入；一个角色一个目录）
    │   └── <slug>/
    │       ├── card.json        # 原卡 JSON 逐字节（导入后不再改写）
    │       ├── meta.json        # 显示名 / slug / 来源 / spec / 导入时间 / 警告 / 头像文件名
    │       ├── avatar.png       # 卡内嵌头像（没有则无此文件）
    │       └── source.charx     # 仅 .charx 来源：原压缩包整份留档
    ├── plugins/<name>/          # 插件目录，两种东西共用一级：MCP server 只放 plugin.json；
    │                            #   动态插件是 plugin.json + 平铺的 .go 源码（清单带 entry 段才按动态插件装载）
    ├── plugin-data/<插件>/      # 编译期插件的持久数据（插件自己的库，删声明不影响）
    └── plugin-tmp/<插件>/       # 编译期插件的临时目录（每次新建实例前清空）
```

- **profile 切换**：`--profile <name>` 进程级覆盖，或设置窗切换（原子写根指针）——均重启生效。
  切换 = 换整目录，会话 / 记忆 / 附件 / 密钥互相隔离。
- **根目录的 `README.md` 由程序生成**：中英同文件，说明这个目录里每个条目是什么、谁写的、
  能不能删。启动时按版本重写；首行去掉生成标记（或自己整个替换掉）就不再覆盖——想长期留笔记，
  另建文件更省事。这份 README 的正文在 `assets/data-readme/`，与本文的目录树有测试对着核。
- **旧单文件 config**（目录化之前的布局）启动即显式报 `ErrLegacyConfig` 并给手工迁移步骤，
  **不做自动迁移**。
- `conversations/` 是唯一会被 `List` 扫描的目录：只认 `.json` 后缀，`.bak` / `.tmp` 不参与列表，
  `quota-YYYY-MM-DD.json`（每日花费预算台账）也跳过——它与会话同目录但不属于会话树。
- **回收站 `trash/`**：`/rmconv` 把会话整份文件集改名移进来（主文件 + 各代 `.bak` +
  `.tmp` + 会话记忆），文件名不变；删除时间就是主文件的改动时间（移动不改 mtime）。
  `/trash` 可列、可还原（还原 = 反向改名回 `conversations/`）、可清空；主文件改动时间超过
  30 天的条目在启动时整份清掉。`trash/` 里没有第二种要维护的形状，不建 meta 记录文件。
- `sandbox/` 与 `skills/` 每次启动都建（用户不必自己找路径）；其余按需创建——没有后台任务时
  就可能没有 `jobs/`，没装插件就没有 `plugin-data/` 与 `plugin-tmp/`。
- **`config.json` 不留备份代**：写回只走临时文件原子换入，要留底自己复制（会话文件才有 `.bak` 代）。
- **外部代理转交的痕迹只有一份台账**：`<profile>/jobs/delegates.json` 记「哪件活、谁去做的、
  何时开始、停在哪一步」（与 `jobs/ledger.json` 同目录、同一套规则：起手记一条、终态只标状态、
  报告落到会话才删）。外部代理的过程不进会话树，也不单独写入磁盘——只有最终报告与一行摘要留在会话里。
  将来接会话复用时才会多一个 `<profile>/delegate/` 放句柄——这一版还没有。
- **会话 JSON 没有独立版本号**：合法与否由加载期的整树校验把关（唯一实根、引用合法、无环、
  Head 在树）。破坏性格式切换（虚拟 Root、工具调用改为内嵌分片）都走「旧文件拒绝加载并点名 ID」，
  不做自动迁移——见下文「早期格式数据处置」。
- **为什么这些都在 profile 内**：位置记忆 `gui_pos.json` 与附件库 `attachments/` 都不放数据根——
  整目录隔离要求同一个 profile 的数据彼此自洽；附件回收按 profile 目录清扫，放全局会跨 profile
  误清与悬挂引用。

## 会话 JSON 结构

一树一文件，明文缩进。核心形态（节选，实际含完整节点）：

```json
{
  "id": "01JX...AAA",
  "title": "讲个笑话",
  "nodes": {
    "01JX...AAA": { "id": "01JX...AAA", "parent": "", "role": "root",
                     "usage": { "input_tokens": 0, "output_tokens": 0, "cost_usd": 0 },
                     "created_at": "2026-09-24T10:00:00Z" },
    "01JX...BBB": { "id": "01JX...BBB", "parent": "01JX...AAA", "role": "system",
                     "content": [{ "kind": "text", "text": "你是 Aquarius…" }] },
    "01JX...CCC": { "id": "01JX...CCC", "parent": "01JX...BBB", "role": "user",
                     "content": [
                       { "kind": "text", "text": "这张图里有啥" },
                       { "kind": "image", "ref": { "hash": "3f9c…", "mime": "image/png",
                                                   "name": "shot.png", "size": 118374 } }
                     ] },
    "01JX...DDD": { "id": "01JX...DDD", "parent": "01JX...CCC", "role": "assistant",
                     "content": [
                       { "kind": "thinking", "text": "先看图。", "signature": "anthropic:…" },
                       { "kind": "tool", "tool": {
                           "call_id": "call_1", "name": "file_read",
                           "args": { "path": "C:\\…\\shot.png" },
                           "result": { "call_id": "call_1", "ok": true, "output": "…" } } },
                       { "kind": "text", "text": "图里是一只猫。" }
                     ],
                     "outcome": "done", "model": "gpt-4o-mini",
                     "usage": { "input_tokens": 12, "output_tokens": 34, "cost_usd": 0 } }
  },
  "children": { "": ["01JX...AAA"], "01JX...AAA": ["01JX...BBB"], "…": ["…"] },
  "head": "01JX...DDD",
  "character": "yuki",          // 角色卡 slug（键缺失/空 = 普通会话）
  "tail": "Stay in character.", // 历史之后追加的 system 文本（键缺失/空 = 无）
  "tags": ["工作"],             // 标签（键缺失/空 = 无；/tag 维护）
  "pinned": true,               // 置顶（键缺失 = 不置顶；/pin 切换）
  "revised_from": { "01JX...DDD": "01JX...CC1" },
  "participants": [             // 碰过该会话的设备（键缺失 = 空列表）
    { "device_id": "d1", "name": "笔电", "first_seen": "…", "last_seen": "…" }
  ],
  "created_at": "…", "updated_at": "…"
}
```

要点：

- **`role` 五种**：
  - `root`：唯一根，`id` = 会话 ID、空内容、`parent` 为空；`children` 里键 `""` 只挂 root。
  - `system`：会话首节点 = 人格（persona）；水位处的 = `/compact` 摘要（都会切断其上历史）。
  - `user` / `assistant`：普通发言；`assistant` 可携带思考分片与工具分片。
  - `inject`：注入节点（`/inject`、工具与轮询器写入的上下文），不是用户发言。
    比 `system` 多三个字段：`source`（来源，如 `user` / `job:<id>` / `tool:<name>` /
    `poller:<id>` / `plugin:<name>`）、`trigger`（写入会话时是否真的起了一轮响应）、
    `trust`（`""` = 外部内容，装配时套围栏；`host` = 宿主事实）。三者只用于展示、
    审计与装配，不进模型上下文。
- **`content` 分片 `kind`**：`text`（正文）、`thinking`（思考，可带 `signature` 供原样回传）、
  `tool`（调用与结果同片）、`image` / `audio` / `doc`（带 `ref` 指向附件库；
  `audio` 另带 `transcript` 转写文本）、`inject`（轮内注入分片，只出现在 `assistant` 节点的
  `content` 里，形状为 `{"kind":"inject","inject":{"source":"…","trust":"host","parts":[…]}}`；
  内层 `parts` 只收 `text` / `image` / `audio` / `doc`，可出现在开头、有多枚或穿插在其它分片之间，
  节点至少还要有一个非注入产出；旧会话没有该分片，免迁移）。
- **`outcome`**：`done` / `cancelled` / `error`（提交时一次定死）。
- **`head`**：游标（初始 = Root）；**`revised_from`**：修订版本链（新 → 旧）。
- **`character` / `tail`**：会话级元数据，**不是节点**——`character` 是这张会话用了哪张角色卡
  （删卡后只是查不到，键仍保留），`tail` 是每轮追加在历史之后的 system 文本。两者都不进水位、
  不受压缩与分支影响；键缺失即空。
- **`tags` / `pinned`**：也是会话级元数据（标签与置顶，`/tag` / `/pin` 维护），不进水位、
  不受压缩与分支影响；键缺失即零值，旧会话文件照常读。改动不改 `updated_at`。
- **`participants`**：会话参与者（设备 ID、名字快照、首次与末次出现时间），不是节点，不进水位、
  不受压缩与分支影响；输入、停止、确认、新建、重命名与删除都会更新它。键缺失按空列表读取，
  旧会话文件照常读，不升格式版本。
- 节点创建后内容只读；一切变化 = 新增节点 / 增删边 / 移动 head。改「用户消息」永远产生
  新节点，旧节点留在文件里（这就是分叉能切回去的原因）。
- 写入是**整树重写**：临时文件（`<id>.json.<随机>.tmp`）写满 → 现有文件挪成 `.bak` → 临时文件原子换入。
  临时名每次随机，同会话的保存串行执行。主循环存当前会话与异地注入写回目标会话，两者可能同时发生，
  同名临时文件会让两次写互相截断。

## 密钥库 `secrets.bin`（v2）

- 外壳明文只有 `version` / `cipher` / `payload`；键名、值与「模型可用」位全在密文内。
- 密文内形状：`名字 → {value, model}`。`model` 缺省为 false——升级到 v2 不会顺手扩大授权。
- **v1 兼容**：读到 v1（`名字→值`）时全部按「模型不可用」；只在内存转换、不主动写回，
  下一次写入自然落成 v2。v1 与 v2 共用同一代 `.bak` 规则。
- `model` 只能由设置窗「模型可用」开关切换；覆盖同名条目只改值、保留原授权。
- DPAPI / AES-256-GCM 分级与「解不开回落环境变量」口径不变（见
  [configuration.md](configuration.md) 的密钥规则）。

## .bak 机制与恢复

`Save` 在覆盖前把现有文件轮成备份代（**默认保留 3 代**，`backup.keep` 可配）：第 1 代沿用历史名
`<id>.json.bak`，更旧的排成 `<id>.json.bak.1`、`.bak.2`…，最老的出局。写前先确认现文件能完整解析
才轮转——坏文件不该把更旧的可用备份挤掉。

- **主文件损坏/丢失时** `Load` 按**新到旧**逐代回退；
- **误删/误改主文件**手动恢复（把某一代拷回主文件名）：

```powershell
# PowerShell：把上一代恢复为当前代
Move-Item ~/.aquarius/profiles/<name>/conversations/<id>.json.bak `
          ~/.aquarius/profiles/<name>/conversations/<id>.json -Force
```

- `/rmconv`（删除整个会话）把整份文件集移进回收站 `trash/`：还原用 `/trash restore`，
  彻底清掉用 `/trash empty`——想不留痕迹先清空再删，或直接删 `trash/` 里的文件；
  `<id>.memory.md` **不动**，删完会话那份会话记忆还在，需要时手工删。
- `<id>.memory.md` 与会话 JSON 是两份独立文件：会话记忆只有 `/memory` 与 `memory_*`
  工具会写，删会话不联动。

## 早期格式数据处置

现在的格式要求每个会话都有真实根节点。更早的原型数据（无 root 节点、`head` 为空，
或工具调用还是独立的 `tool` 节点）加载会报：

```
storejson: 发现旧格式会话: <id>, <id>——请删除对应 .json 文件后重试
```

按报因点名逐个删除**两个文件**（只删 `.json` 会被 `.bak` 回退"复活"）：

```powershell
Remove-Item ~/.aquarius/profiles/<name>/conversations/<id>.json,
            ~/.aquarius/profiles/<name>/conversations/<id>.json.bak -ErrorAction SilentlyContinue
```

没有自动迁移（有意不提供）；旧数据如需保留，手动誊写内容到新会话。
单个坏文件不影响其余会话——`/list` 会跳过坏文件并继续。

## 备份与迁移

- **全量备份**：整个 `~/.aquarius/` 拷走即可（全明文、无数据库、无锁文件）；
  单 profile 备份 = 拷 `profiles/<name>/` + 根指针。
- **单会话迁移**：拷 `<id>.json` 到目标机 `conversations/`；`head` / `nodes` 自洽，
  加载时会跑不变量自检，坏树直接报因。
- **换机续聊**：连同 `config.json` 一起拷；密钥不在这——本机密钥库（`secrets.bin`）
  跟着 profile 走，换机后解不开（Windows 的密文绑当前用户），配环境变量同名密钥即可
  （见 [configuration.md](configuration.md) 的密钥规则）。
- **附件**：`attachments/` 按会话里的 `ref.hash` 引用；只拷会话 JSON 不拷附件库，
  图片/文档会变成"缺失引用"。整目录备份最省事。
- **附件占用与清理**：设置窗「存储」页报出附件库占了多少、其中多少没有任何会话引用、
  哪些会话占得多、最大的若干条各是什么。清理只删无引用的文件，写入不到一小时的不动
  （可能属于一条还没发出的消息）；不做自动清理。删掉的字节进不了回收站，要留就先备份。
- **输入草稿**：`drafts/` 一个会话一份 `<会话 id>.txt`，就是输入框里的原文。
  打字时不写，停手一版才落（原子替换，断电不留半截 UTF-8）；发送成功即删，把字删光也删。
  它不是会话数据：拷 `conversations/` 不会带走它，删了也只丢「还没发出去的那半句」。启动时
  清一遍——30 天没写过的、以及超过 200 份之后最旧的那些（会话删了草稿不会跟着删，只能靠
  这条兜住）。
- **会话树自检**：加载即校验（唯一实根、引用合法、无环、Head 在树），
  被手工改坏的文件会拒绝加载并报具体不变量。
- **角色卡**：`characters/` 整个目录拷走即带走全部角色；会话只记 `character` 这个 slug，
  所以只拷 `conversations/` 的话会话照常能打开（头像回默认、`tail` 仍在文件里）。
  卡目录里的 `card.json` 是导入时的原样字节，改这个文件等于自己造一张卡——没有校验，也不推荐。

## 删除整个数据目录

设置窗「常规」页「数据」区有「删除数据目录」入口。范围是**整个 `~/.aquarius/`**（`-data` 改指的
就是那个目录）：全部 profile 的会话、记忆、附件、角色卡、技能与密钥库一并删掉，不可恢复。

- **确认方式**：点「删除」后行内展开输入框，输入 `DELETE`（大写，语言无关）才执行——
  误触点不到，输错或留空都只是取消。
- **删除时机在应用退出前**：确认后应用按正常退出收尾（关日志、停插件、收任务），
  进程结束前最后一步删整个目录。运行中的日志文件等占着句柄删不掉的部分留在原处，
  其余照删；下次启动按缺省布局重建空目录。
- 想留底先备份：整个目录拷走即可（见上节「全量备份」）。

## 输入历史（`input_history.jsonl`）

一行一条已提交的输入（JSON 字符串），GUI 与 TUI 共用同一份，重启后 `↑` 还能翻到上次的句子。

- **为什么一行一个 JSON 字符串**：一句输入可以是多行（`Shift+Enter`），裸文本没法表达「这是一条」；
  裸文本里的换行也会让行数与条数对不上，压实时的计数跟着错。
- **追加写**：崩在半路也只丢最后一条，已有的句子不重写。文件行数超过 400 行时压实一次，只留最近
  50 条——读侧本来也只取这么多，更旧的行没有读者。
- **读时去相邻重复、只留最近 50 条**：去重放在读侧，写侧才保持廉价；上限与两份前端原有的内存历史
  一致。
- **坏行跳过、不可读写即退化为内存历史**：一条历史不值得让整份作废，更不值得挡住启动。
