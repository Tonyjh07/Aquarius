# 数据布局与备份
<!-- docs-sync: 2026-12-29 @ 1556807 -->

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
    ├── backups/state.json       # 异机备份服务状态（最近结果、跳过清单与下次计划；不存口令与内容）
    ├── tasks/                   # 主动任务（任务定义与程序维护的运行态、记录）
    │   ├── <id>.aqt             # 任务定义（YAML frontmatter + Markdown 正文；文件名即任务 id）
    │   ├── state.json           # 运行态（重用会话 ID、暂停原因、连续失败数、触发器位置、配额与日花费）；系统独占、原子写
    │   ├── runs/<id>/YYYY-MM-DD.jsonl # 运行记录（每次执行/跳过一行 JSON，按任务时区切日；保留 30 天）
    │   └── data/<id>/           # 任务私有数据目录（${task_dir}；起跑前自动创建，系统不清理）
    ├── scripts/                 # 任务脚本（.aqs；任务文件的 script / gate 按名到这里找）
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
    ├── ui_connect.json          # 界面端保存的连接参数（服务器地址与设备名；令牌不落盘）
    ├── runtime_identity.json    # 纯运行端环境身份（env_id / name / platform；重连沿用同一个环境 ID）
    ├── pending-confirms.json    # 待确认等待标记（{version, pending: {会话 ID: {session, head, at}}}；原子替换；重启恢复用）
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

## 服务器、界面端与运行端的磁盘边界

三种角色共用同一份目录布局，但只写各自该写的部分：

- **服务器**（`aquarius-server` / `-mode=server`）与全量端用同一套 profile 布局：会话、附件、记忆、
  审计、日志、`participants`、环境绑定（会话 JSON 的 `environment` / `env_chosen` 键，缺键 = 未决定）
  都在自己的 profile 里。服务器另外维护 `pending-confirms.json`（见下），并写入换绑等 `kind=bind` 审计。
- **远程界面端**（`aquarius-ui` / `-mode=ui`）本机只写界面偏好、身份与连接参数：`ui_identity.json`、
  `ui_connect.json`、`gui_pos.json`、主题/窗口配置与运行日志。**远程会话不落客户端**——界面端不写 `conversations/`、`attachments/`、
  `audit.log` 或 `pending-confirms.json`；服务器上的会话只有服务器那一份。界面端本机会话（如果这台
  机器同时有本地 profile）照旧留在本机，连接远程后不参与远程列表；两边的会话互不可见。
- **纯运行端**（`aquarius-runtime` / `-mode=runtime`）本机只写 `runtime_identity.json`、`jobs/`（远端
  任务日志）与 `logs/`；不读密钥库，没有 `conversations/` 与 `secrets.bin`。`runtime_identity.json` 的
  `env_id` 跨重启沿用，服务器据此把绑定认回同一台环境。
- **`pending-confirms.json`**：写盘就是整份覆盖（临时文件 + 替换，`0600`）。每次进入确认等待（工具、
  命令、插件、外部代理的确认与 `ask_user`）前，先在会话落盘并把 `{session, head}` 记进来；只有确认
  真正返回答案才清。进程若在等待里死掉，下次启动按标记读会话：Head 未前进则补一条固定错误的
  assistant 节点并记 `kind=confirm` 审计，Head 已前进只清标记——**不重放请求、不静默放行**。
  这个文件只记位置，不缓存待确认请求本身；不属于会话树，也不进异机备份。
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
- **插件密钥命名空间**：与内核密钥同存这份密文表，内部键为 `\x00plugin:<插件名>:<键名>`，与内核条目用控制字符前缀隔离；内核面向的列举与读取跳过它们，设置窗与模型工具看不到。每插件至多 64 条、单值 ≤16KiB；随 profile 持久，停用插件不自动清除。`secrets.bin` 不随异机备份，插件密钥同样不备份。
- DPAPI / AES-256-GCM 分级与「解不开回落环境变量」口径不变（见
  [configuration.md](configuration.md) 的密钥规则）。插件命名空间的读取不走环境变量回落，解不开即报错。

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

## 异机备份仓库格式

`backup.targets.<名字>` 指向一个**仓库**：`local` 用本机绝对目录，`webdav` 用远端目录（可带 `prefix`）。仓库里只有三种对象，键都相对于仓库根：

```
<仓库>/
├── repo.json                  # 仓库元数据（明文 JSON；格式 aquarius-backup，版本 1）
├── snapshots/<快照 ID>.aqb    # 一份快照清单（明文 JSON 或 AES-256-GCM 密文）
└── objects/<块 ID 前 2 位>/<块 ID>  # 内容寻址数据块（明文或 AES-256-GCM 密文）
```

- **快照 ID**：`YYYYMMDDTHHMMSSZ-<6 位随机十六进制>`（UTC 时间戳），按字典序倒排即最新在前。
- **`repo.json`**：字段 `format`（`aquarius-backup`）、`version`（1）、`profile`（创建时所属 profile）、`created_at`、`encryption`（`none` 或 `aes-256-gcm`）、`chunking`（`name: fastcdc` 与 `min`/`avg`/`max`，缺省 64 KiB / 256 KiB / 1 MiB）。加密仓库另有 `kdf`（Argon2id 参数 `name`/`salt`/`time`/`memory_kib`/`threads`/`key_len`）与 `wrapped_key`（被口令密钥包装的主密钥 `nonce`/`ciphertext`）。加密模式在建库时写死，之后不静默切换；明文仓库出现 `kdf`/`wrapped_key` 或加密仓库缺少它们都拒绝加载。仓库已有 `snapshots/` 或 `objects/` 但缺合法 `repo.json` 时拒绝初始化，避免覆盖别人的备份。
- **分块与去重**：文件按 FastCDC 流式切块（固定种子保证跨版本边界稳定）；明文块 ID 是全文件内容 SHA-256，加密仓库的块 ID 是主密钥派生 `idKey` 对明文做的 HMAC-SHA256。上传前先列出现有 `objects/`，已存在的块不重传；同一内容跨文件、跨快照共享。空文件在清单里记零块、哈希为 SHA-256 空串。
- **加密形态**：`aes-256-gcm` 下主密钥随机生成并用口令经 Argon2id 派生密钥包装；主密钥再经 HKDF 派生 `idKey`、`encKey`、`manifestKey`。块与清单都带 4 字节魔数（块 `AQBC`、清单 `AQBM`）+ 版本字节 + 12 字节随机 nonce + GCM 密文，AAD 绑定用途与对象 ID。`repo.json` 本身明文，暴露 profile 名、加密模式、KDF 参数、创建时间以及仓库里的快照与对象键名；文件内容、标题、会话正文、附件字节与清单都只在密文里。明文仓库则整份可直接读取。
- **快照清单**：`Manifest` JSON 字段为 `format`（`aquarius-backup-manifest`）、`version`（1）、`snapshot_id`、`created_at`（RFC 3339）、`app_version`、`selectors`、`conversations`（`id`/`title`/`nodes`/`has_memory`/`attachments`）、`files`（`path`/`size`/`sha256`/`chunks[{id,size}]`）。路径全部是 `/` 相对路径，文件与目录不得互占；文件大小必须等于块大小之和且与 `sha256` 对应；清单里的每个会话必须有 `conversations/<id>.json`，`has_memory` 与 `<id>.memory.md` 是否存在一致，列出的附件必须存在且不得出现未被任何会话引用的附件。会话与文件按字典序排序。
- **备份范围**：`conversations/<id>.json`、`<id>.memory.md`、被树中分片（含注入分片递归）引用的 `attachments/<sha256>`、以及选择器命中的 `config.json`、`memories.md`、`characters/`、`skills/`（含 `skill-installs.json`）、`plugins/`、`plugin-data/`、自动化（`tasks/` 只收 `.aqt` 与 `tasks/data/**`，不收 `tasks/state.json` 与 `tasks/runs/`；`scripts/*.aqs`）。不备份：`secrets.bin` / `secrets.key`、`sandbox/`、`logs/`、`audit.log*`、`signals/`、`jobs/`、`exports/`、`trash/`、`import-sources/`、`drafts/`、`input_history.jsonl`、`gui_pos.json`、`ui_identity.json`、`ui_connect.json`、`runtime_identity.json`、`pending-confirms.json`、`skill-cache/`、`plugin-tmp/`、`backups/`、任何 `.bak` / `.tmp`、`quota-*.json`。符号链接不跟随；任何选中内容为零文件时报错，不提交空快照。
- **保留与回收**：每次成功提交快照后，按目标 `keep`（缺省 7）从新到旧保留清单，超出保留数的旧清单直接删除 `snapshots/<id>.aqb`。随后扫描剩余清单收集所有被引用的块 ID，删除 `objects/` 下不在标记集、且修改时间早于 24 小时的块（留一天窗口避免误删刚上传还未进清单的块）。保留清理或 GC 失败不推翻已提交的快照，但把原因写进本次运行状态的 `warning`；GC 一旦在读某份清单或列目录时出错就整体中止、本次不删任何块。
- **状态文件 `<profile>/backups/state.json`**：`version` 为 1，`targets` 按目标名记录 `last_attempt_at`、`last_success_at`、`last_snapshot`、`last_status`（`ok` / `partial` / `failed`）、`last_error`（失败原因或告警文本）、`last_uploaded_chunks`、`last_uploaded_bytes`、`last_skipped`（`conversation` + `reason`：`missing` / `parse` / `attachment_missing` / `attachment_corrupt` / `attachment_read` / `memory_read`）、`next_due_at`。时间用 UTC RFC 3339。文件写临时文件再原子换入，不含口令、凭据或备份内容；损坏时启动按空状态继续并记一条 warn 日志。
- **恢复落点**：恢复只写新 profile。过程是先在 `<data>/profiles/.restore-<12 位随机十六进制>/` 逐块下载、解密并校验每个块与整文件大小/SHA-256，再原子改名成 `<data>/profiles/<新名>`；目标名已存在直接拒绝，任何一步失败都删掉暂存目录。`config.json` 里的 `secret:<名>` 引用会被收集成回执里的「需重新配置密钥」清单，但密钥值本身不在备份里，恢复后仍需在本机密钥库或环境变量重新提供。恢复前先确认仓库的加密模式并按需取口令，模式不符与口令错误都在写盘前拒绝。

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
- **异机备份**：配置 `backup.targets` 后由设置窗「备份」页或 `/backup` 做增量快照，仓库格式与范围见上节「异机备份仓库格式」；恢复只写新 profile，不覆盖当前 profile，也不恢复密钥库。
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
- **输入草稿**：`drafts/` 一个会话一份 `<会话 id>.txt`，就是输入框里的原文；不参与 `backup.targets` 异机备份。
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
