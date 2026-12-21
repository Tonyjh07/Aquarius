package i18n

// zhCmdTexts 命令面文案母版：/help 的行、补全浮层的一段、参数说明，以及 /mcp 家族那行。
//
// key 形如 cmd.<主名>.desc / .usage / .p<n>.name / .p<n>.desc / .p<n>.valuename，
// n 是 Params 数组下标（1 起）。命令名、取值（on/off、read-only 这类）、纯语法占位
// （<id>、N）不进表——命令名、取值与语法占位都属于命令语法，不是文案。
//
// 共享参数（开关类、权限等级）用 cmd.shared.*：一组只写一遍，改一处两个命令同时生效。
var zhCmdTexts = map[string]string{

	// 共享参数声明
	"cmd.shared.onoff.p1.name": "开关",
	"cmd.shared.onoff.p1.desc": "不带参数 = 切换当前状态",
	"cmd.shared.level.p1.name": "等级",
	"cmd.shared.level.p1.desc": "文件类看路径、工具类看风险档，两列互不叠加；不带参数 = 查看当前",

	// /new
	"cmd.new.desc":    "新建会话",
	"cmd.new.usage":   "[标题]",
	"cmd.new.p1.name": "标题",
	"cmd.new.p1.desc": "会话标题；省略则用首条消息自动起名",

	// /list
	"cmd.list.desc":           "列出会话",
	"cmd.list.usage":          "[--tag <名>...]",
	"cmd.list.p1.name":        "--tag",
	"cmd.list.p1.valuename":   "<名>",
	"cmd.list.p1.desc":        "只列同时带这些标签的会话（可重复，取交集）",
	"cmd.search.desc":         "跨会话搜索标题与正文",
	"cmd.search.usage":        "<关键词> [--regex] [--tag <名>...]",
	"cmd.search.p1.name":      "--tag",
	"cmd.search.p1.valuename": "<名>",
	"cmd.search.p1.desc":      "只搜同时带这些标签的会话（可重复，取交集）",
	"cmd.search.p2.name":      "--regex",
	"cmd.search.p2.desc":      "把关键词当正则（不分大小写）",

	// /tag
	"cmd.tag.desc":         "给会话打标签 / 删标签（--rm 删；无参显示现有标签）",
	"cmd.tag.usage":        "<会话> [名...] [--rm <名>...]",
	"cmd.tag.p1.name":      "<会话>",
	"cmd.tag.p1.desc":      "目标会话 id（支持唯一前缀）",
	"cmd.tag.p2.name":      "名",
	"cmd.tag.p2.desc":      "要加的标签（可多个；重复打同一标签无副作用）",
	"cmd.tag.p3.name":      "--rm",
	"cmd.tag.p3.valuename": "<名>",
	"cmd.tag.p3.desc":      "要删的标签（可重复）",

	// /pin
	"cmd.pin.desc":    "置顶 / 取消置顶（切换）",
	"cmd.pin.usage":   "<会话>",
	"cmd.pin.p1.name": "<会话>",
	"cmd.pin.p1.desc": "目标会话 id（支持唯一前缀）",

	// /switch
	"cmd.switch.desc":    "切换到既有会话（清屏并回放历史）",
	"cmd.switch.usage":   "<id 前缀>",
	"cmd.switch.p1.name": "<id 前缀>",
	"cmd.switch.p1.desc": "会话 id 的唯一前缀（/list 里能看到）",

	// /title
	"cmd.title.desc":         "查看/改写会话标题（--id 可改非当前会话）",
	"cmd.title.usage":        "[--id <id 前缀>] [文本]",
	"cmd.title.p1.name":      "--id",
	"cmd.title.p1.valuename": "<id 前缀>",
	"cmd.title.p1.desc":      "改哪个会话；省略 = 当前会话",
	"cmd.title.p2.name":      "文本",
	"cmd.title.p2.desc":      "新标题；省略 = 只查看",

	// /goto
	"cmd.goto.desc":    "Head 移到任意节点（分支导航；id 支持唯一前缀）",
	"cmd.goto.usage":   "<id>",
	"cmd.goto.p1.name": "<id>",
	"cmd.goto.p1.desc": "目标节点 id（支持唯一前缀）",

	// /edit
	"cmd.edit.desc": "修改消息：缺省开新分支（等同重新回答）；--keep 把后续历史转到新分支；" +
		"--copy 深拷贝后续历史；--part N 只改第 N 个正文分片、其余原样保留；" +
		"--attach 追加附件、--drop N 删除第 N 个附件（0 起）、--drop-all 删除全部附件，" +
		"带附件操作时文本可省（只对用户消息）",
	"cmd.edit.usage":        "<id> [--keep|--copy] [--part N] [--attach <路径>]... [--drop N]... [--drop-all] [<文本>]",
	"cmd.edit.p1.name":      "<id>",
	"cmd.edit.p1.desc":      "要改的消息 id（支持唯一前缀）",
	"cmd.edit.p2.name":      "--keep",
	"cmd.edit.p2.desc":      "把后续历史转到新分支（人格只能这么改）",
	"cmd.edit.p3.name":      "--copy",
	"cmd.edit.p3.desc":      "把后续历史深拷贝成独立副本",
	"cmd.edit.p4.name":      "--part",
	"cmd.edit.p4.valuename": "N",
	"cmd.edit.p4.desc":      "只改第 N 个正文分片（0 起），其余原样保留",
	"cmd.edit.p5.name":      "--attach",
	"cmd.edit.p5.valuename": "<路径>",
	"cmd.edit.p5.desc":      "追加一个附件；可给多次",
	"cmd.edit.p6.name":      "--drop",
	"cmd.edit.p6.valuename": "N",
	"cmd.edit.p6.desc":      "删除第 N 个附件（0 起）；可给多次",
	"cmd.edit.p7.name":      "--drop-all",
	"cmd.edit.p7.desc":      "删掉全部附件",
	"cmd.edit.p8.name":      "文本",
	"cmd.edit.p8.desc":      "新正文；带附件操作时可省略 = 只改附件",

	// /regen
	"cmd.regen.desc":    "重新生成：已有回答则在其上游分叉重发；无回答则直接生成",
	"cmd.regen.usage":   "<id>",
	"cmd.regen.p1.name": "<id>",
	"cmd.regen.p1.desc": "用户或助手消息 id；取这条消息的上游用户消息重发",

	// /redraw
	"cmd.redraw.desc":    "让模型重画某条消息里的第 N 张图（语法合法但画错时也能用）",
	"cmd.redraw.usage":   "<id> <N>",
	"cmd.redraw.p1.name": "<id>",
	"cmd.redraw.p1.desc": "含图的那条助手消息 id（支持唯一前缀）",
	"cmd.redraw.p2.name": "<N>",
	"cmd.redraw.p2.desc": "该消息里第几张 mermaid 图（1 起，按出现顺序）",

	// /respond
	"cmd.respond.desc":    "从所选节点继续生成一条响应：把该节点水位以上的上下文发给模型；已有子节点时开新分支",
	"cmd.respond.usage":   "<id>",
	"cmd.respond.p1.name": "<id>",
	"cmd.respond.p1.desc": "任意非根节点 id（人格/系统/工具节点也行，根不行）",

	// /inject
	"cmd.inject.desc":         "手动注入一条上下文（入树为注入节点）：默认起一轮响应，--no-trigger 只塞进上下文；--source 标注来源",
	"cmd.inject.usage":        "[--source <名>] [--no-trigger] <文本>",
	"cmd.inject.p1.name":      "--source",
	"cmd.inject.p1.valuename": "<名>",
	"cmd.inject.p1.desc":      "标注来源（显示在节点上）",
	"cmd.inject.p2.name":      "--no-trigger",
	"cmd.inject.p2.desc":      "只塞进上下文，不起一轮响应",
	"cmd.inject.p3.name":      "文本",
	"cmd.inject.p3.desc":      "要注入的上下文文本",

	// /branch
	"cmd.branch.desc":    "展示同级分叉与下级（Root 显示顶层消息；缺省当前 Head）",
	"cmd.branch.usage":   "[id]",
	"cmd.branch.p1.name": "id",
	"cmd.branch.p1.desc": "看哪一处的分叉；省略 = 当前 Head",

	// /tree-edit
	"cmd.tree_edit.desc":    "树编辑模式：改挂只改内存、退出时统一保存；--done 保存退出，--cancel 放弃全部改动",
	"cmd.tree_edit.usage":   "[--done|--cancel]",
	"cmd.tree_edit.p1.name": "--done",
	"cmd.tree_edit.p1.desc": "保存并退出（有改动才比对上下文条数）",
	"cmd.tree_edit.p2.name": "--cancel",
	"cmd.tree_edit.p2.desc": "放弃改动并退出（树回到进入时的样子）",

	// /reparent
	"cmd.reparent.desc":    "改父：整棵子树挂到新父下、成为末子；--undo 反做最近一次搬运（新父不能是 Root、不能是自己或后代）",
	"cmd.reparent.usage":   "<id> <新父> | --undo",
	"cmd.reparent.p1.name": "<id>",
	"cmd.reparent.p1.desc": "要挪的节点 id（连同整棵子树）",
	"cmd.reparent.p2.name": "<新父>",
	"cmd.reparent.p2.desc": "挂到哪个节点下；不能是 Root、自己或自己的后代",
	"cmd.reparent.p3.name": "--undo",
	"cmd.reparent.p3.desc": "反做最近一次搬运（转移或改父），不留新记录",

	// /rm
	"cmd.rm.desc":    "删除节点及整棵子树（二次确认）",
	"cmd.rm.usage":   "<id>",
	"cmd.rm.p1.name": "<id>",
	"cmd.rm.p1.desc": "要删的节点 id（连同整棵子树）",

	// /rmconv
	"cmd.rmconv.desc":    "删除整个会话（移进回收站；删当前会话会自动切换到另一个）",
	"cmd.rmconv.usage":   "<id 前缀> [<id 前缀>…]",
	"cmd.rmconv.p1.name": "<id 前缀>",
	"cmd.rmconv.p1.desc": "要删的会话 id 唯一前缀；可给多个，一次确认全部删除",

	// /fork
	"cmd.fork.desc":    "把某节点及其整棵子树摘成一份新会话（Head 落在分叉节点，原会话不动）",
	"cmd.fork.usage":   "<节点 id> [标题]",
	"cmd.fork.p1.name": "<节点 id>",
	"cmd.fork.p1.desc": "要分叉的节点 id 唯一前缀（/branch 查看；会话根不可摘）",
	"cmd.fork.p2.name": "[标题]",
	"cmd.fork.p2.desc": "新会话的标题；不给就沿用原会话标题",

	// /trash
	"cmd.trash.desc":    "会话回收站：无参列出；restore 还原回原 ID；delete 彻底删除；empty 清空（后两者二次确认）",
	"cmd.trash.usage":   "[restore <id 前缀>… | delete <id 前缀>… | empty]",
	"cmd.trash.p1.name": "<动作>",
	"cmd.trash.p1.desc": "restore 还原（后跟会话 id，可多个）；delete 彻底删除（二次确认，删除后不可恢复）；empty 清空整个回收站（二次确认）；缺省只列出",
	"cmd.trash.p2.name": "<id 前缀>",
	"cmd.trash.p2.desc": "要还原或彻底删除的会话 id 唯一前缀；可给多个（restore / delete 用）",

	// /compact
	"cmd.compact.desc": "触发上下文压缩（把较早的往来压成一条摘要）",

	// /summary
	"cmd.summary.desc":    "在节点之前插入摘要（成为新的水位）：带文本 = 手写；不带 = 让当前模型总结该节点之上的历史",
	"cmd.summary.usage":   "<id> [文本]",
	"cmd.summary.p1.name": "<id>",
	"cmd.summary.p1.desc": "摘要插在这个节点之前",
	"cmd.summary.p2.name": "文本",
	"cmd.summary.p2.desc": "手写摘要；省略 = 让模型总结该节点之上的历史",

	// /mic
	"cmd.mic.desc":    "录一段语音，转成文字后作为输入发送（缺省 60 秒，最长 4 分钟）",
	"cmd.mic.usage":   "[秒数]",
	"cmd.mic.p1.name": "秒数",
	"cmd.mic.p1.desc": "录音时长；缺省 60，上限由厂商音频体积决定",

	// /bind
	"cmd.bind.desc":    "查看或切换本会话绑定的运行环境（服务器角色）",
	"cmd.bind.usage":   "[<环境 ID|名称>|none]",
	"cmd.bind.p1.name": "环境",
	"cmd.bind.p1.desc": "环境 ID 或名称；none 表示明确空绑定；不带参数列出已知环境",
	"cmd.bind.none":    "未绑定",
	"cmd.bind.online":  "在线",
	"cmd.bind.offline": "离线",
	"cmd.bind.current": "当前环境：{env}",
	"cmd.bind.empty":   "当前没有已注册的运行环境。",
	"cmd.bind.cleared": "已清空本会话的环境绑定。",
	"cmd.bind.ok":      "已绑定环境：{env}",

	// /permission
	"cmd.permission.desc":  "查看/切换权限等级（always-ask/read-only/strict/permissive/full-access）",
	"cmd.permission.usage": "[等级]",

	// /unattended
	"cmd.unattended.desc":  "无人值守：越界操作当场拒绝并说明、不再等人确认（权限等级不变；无参 = 切换）",
	"cmd.unattended.usage": "[on|off]",

	// /settings（CFGSC）
	"cmd.settings.desc":  "查看或改本会话的设置：模型、推理参数、权限档、上下文预算（只影响这一个会话）",
	"cmd.settings.usage": "[reset <字段|all> | budget <tokens|default> | compact <百分比|default>]",
	"cmd.preset.desc":    "查看或切换本会话的提示词预设（预设定义在配置的 prompts.presets 里）",
	"cmd.preset.usage":   "[<预设名>|global]",
	"cmd.preset.p1.name": "预设",
	"cmd.preset.p1.desc": "预设名；global 回到跟随全局；不带参数列出可用预设与当前绑定",

	// /memory
	"cmd.memory.desc":    "用系统编辑器打开记忆文件（缺省为全局 memories.md）",
	"cmd.memory.usage":   "[会话 ID]",
	"cmd.memory.p1.name": "会话 ID",
	"cmd.memory.p1.desc": "开会话记忆；省略 = 全局 memories.md",

	// /usage
	"cmd.usage.desc": "查看 token 用量（上下文占用 / 最近实测 / 会话累计）",
	"cmd.lore.desc":  "查看本轮世界书激活了哪些条目（只读，不写进会话）",

	// /context
	"cmd.context.desc":    "查看装配好、即将发给模型的上下文（分块用量 / 单条全文 / 整份写入导出目录）",
	"cmd.context.usage":   "[last | full [last] | 编号]",
	"cmd.context.p1.name": "编号",
	"cmd.context.p1.desc": "省略 = 概览；last = 上一轮实发；full = 整份写入导出目录",

	// /raw
	"cmd.raw.desc":    "查看模型 API 的原始返回（元信息 / 单帧原文 / 整份写入导出目录）",
	"cmd.raw.usage":   "[-次数 | full [-次数] | 帧号]",
	"cmd.raw.p1.name": "帧号",
	"cmd.raw.p1.desc": "省略 = 最近一次的概览；-2 = 倒数第二次；full = 整份写入导出目录",

	// /cost
	"cmd.cost.desc":    "查看用量与花费（当前会话 / 按模型 / 按天）",
	"cmd.cost.usage":   "[session | model | day]",
	"cmd.cost.p1.name": "视角",
	"cmd.cost.p1.desc": "省略 = 当前会话；model = 按模型（跨会话）；day = 按天（跨会话）",

	// /audit
	"cmd.audit.desc":    "查看审计日志（最近几次模型与工具调用）",
	"cmd.audit.usage":   "[-n 行数] [--tool 工具名]",
	"cmd.audit.p1.name": "行数",
	"cmd.audit.p1.desc": "显示最后几行，缺省 20",
	"cmd.audit.p2.name": "工具名",
	"cmd.audit.p2.desc": "只看该工具的记录",

	// /diag
	"cmd.diag.desc": "把这一次请求的上下文、审计行与原始返回打成一份诊断包（写入导出目录）",

	// /doctor：配置、密钥库、会话文件、MCP 状态、目录占用与磁盘余量的七项体检（§7.14/D306）
	"cmd.doctor.desc":            "体检：配置、密钥库、会话文件、MCP 状态、目录占用与磁盘余量（只读，不发请求）",
	"cmd.doctor.config_ok":       "解析正常：{providers} 个 provider、{models} 个模型",
	"cmd.doctor.config_bad":      "解析失败：{err}",
	"cmd.doctor.config_fix":      "按报错里的位置改 {path}；改完重启 Aquarius 才生效",
	"cmd.doctor.secrets_ok":      "解开了：{n} 条密钥（{path}）",
	"cmd.doctor.secrets_bad":     "解不开：{err}",
	"cmd.doctor.secrets_unwired": "本次构建没有接入密钥库",
	"cmd.doctor.secrets_unreadable_fix": "库文件在、钥匙不对：换过机器或账户时把原机的 secrets.key 带回来，" +
		"或者在设置窗「密钥」页重填（旧文件会留一代 .bak）",
	"cmd.doctor.secrets_fix":        "看一下 {path} 的读权限与所在磁盘",
	"cmd.doctor.secrets_no_profile": "profile 目录还没有文件，没有密钥库",
	"cmd.doctor.sessions_ok":        "共 {n} 个会话文件，全部可读",
	"cmd.doctor.sessions_broken":    "共 {total} 个会话文件，{n} 个读不出来：{name}（{err}）",
	"cmd.doctor.sessions_more":      "；另有 {n} 个",
	"cmd.doctor.sessions_fix":       "坏文件挪到别处备份；只剩 .bak 的把后缀去掉就恢复。它们本来也不在 /list 里，其余会话不受影响",
	"cmd.doctor.sessions_unwired":   "本次构建没有接入会话存储",
	"cmd.doctor.sessions_list_bad":  "列不出会话目录：{err}",
	"cmd.doctor.sessions_list_fix":  "看一下 conversations 目录还在不在、有没有读权限",
	"cmd.doctor.mcp_ok":             "已连接 {ready} 个，停用 {disabled} 个",
	"cmd.doctor.mcp_none":           "没有声明 MCP server",
	"cmd.doctor.mcp_failed":         "{name} 用不了：{err}（已连接 {ready}，停用 {disabled}）",
	"cmd.doctor.mcp_more":           "；另有 {n} 个有问题",
	"cmd.doctor.mcp_fix":            "看 /plugin list 里的报错；改好声明后 /plugin enable <名字> 重连",
	"cmd.doctor.mcp_pending":        "{name} 正在连接或重启（已连接 {ready}，停用 {disabled}）",
	"cmd.doctor.mcp_pending_fix":    "等几秒再查一次；一直停在这里就看 /plugin list",
	"cmd.doctor.mcp_unwired":        "本次构建没有接入插件宿主",
	"cmd.doctor.mcp_cli_none":       "没有声明 MCP server",
	"cmd.doctor.mcp_cli_ok":         "{n} 个声明都合法（命令行体检不连接 server）",
	"cmd.doctor.mcp_cli_bad":        "{n} 个声明里 {bad} 个不合法：{err}",
	"cmd.doctor.mcp_cli_more":       "；另有 {n} 个",
	"cmd.doctor.mcp_cli_no_config":  "配置读不出来，声明无从校验（见「配置解析」一项）",
	"cmd.doctor.dir_ok":             "{files} 个文件，{size}",
	"cmd.doctor.dir_big":            "{files} 个文件，{size}（超过 {limit}）",
	"cmd.doctor.dir_capped":         "；只数到 {n} 个文件",
	"cmd.doctor.dir_bad":            "读不了 {dir}：{err}",
	"cmd.doctor.dir_fix":            "看一下 {dir} 的读权限；旧文件自己挑着删，体检不代删",
	"cmd.doctor.disk_ok":            "可用 {free}，共 {total}",
	"cmd.doctor.disk_unknown":       "取不到余量：{err}",
	"cmd.doctor.disk_err":           "取不到 {path} 所在卷的余量",
	"cmd.doctor.disk_fix":           "清一点 {dir} 所在盘的空间——写满时会话保存会失败",

	// /signal（BUS）
	"cmd.signal.desc":              "信号：本会话订阅的话题与最近的信号流水/死信记录",
	"cmd.signal.usage":             "[limit]",
	"cmd.signal.p1.name":           "limit",
	"cmd.signal.p1.desc":           "最多展示多少条最近流水（缺省 20，上限 200）",
	"cmd.signal.err.not_connected": "信号总线未接入（本构建未启用信号）",
	"cmd.signal.err.limit":         "limit 必须是 1 到 200 的整数",
	"cmd.signal.err.history":       "读取信号流水失败",

	// /watch
	"cmd.watch.desc":    "观察器：模型的声明式定时观察（看命令/文件/网页命中什么），查看或叫停",
	"cmd.watch.usage":   "[list|stop <id>]",
	"cmd.watch.p1.name": "子命令",
	"cmd.watch.p1.desc": "省略 = list",
	"cmd.watch.p2.name": "<id>",
	"cmd.watch.p2.desc": "stop 时指定观察器 id",

	// /jobs
	"cmd.jobs.desc":    "任务管理（查看、日志、终止）",
	"cmd.jobs.usage":   "[list|logs <id> [行数]|kill <id>]",
	"cmd.jobs.p1.name": "子命令",
	"cmd.jobs.p1.desc": "省略 = list",
	"cmd.jobs.p2.name": "<id>",
	"cmd.jobs.p2.desc": "logs / kill 时的任务 id",
	"cmd.jobs.p3.name": "行数",
	"cmd.jobs.p3.desc": "logs 时取末尾几行",

	// /delegate
	"cmd.delegate.desc":    "外部代理转交：查看配置里的代理与可用性、终止一次还没跑完的转交（派活由模型经 delegate 工具发起）",
	"cmd.delegate.usage":   "[list|kill <id>]",
	"cmd.delegate.p1.name": "子命令",
	"cmd.delegate.p1.desc": "省略 = list",
	"cmd.delegate.p2.name": "<id>",
	"cmd.delegate.p2.desc": "kill 时的转交 id",

	// /skill
	"cmd.skill.desc":    "技能：列出已安装技能 / 把某个技能的指令载入上下文（不触发回答）/ 安装、卸载或更新",
	"cmd.skill.usage":   "[list|<名字>|install <路径或链接>|remove <名字>|update [名字|all]]",
	"cmd.skill.p1.name": "子命令",
	"cmd.skill.p1.desc": "省略 = list；也可直接写技能名",
	"cmd.skill.p2.name": "<名字>",
	"cmd.skill.p2.desc": "技能名（载入 / 卸载 / 更新）",
	"cmd.skill.p3.name": "<路径或链接>",
	"cmd.skill.p3.desc": "install 的来源：单文件、文件夹、压缩包或链接",

	// /export
	"cmd.export.desc": "导出会话（缺省只导当前会话；aqx 无损可原样导回；chatgpt 带全部旁支；" +
		"openai/sillytavern 只导当前那条链；--all 整库、--ids 只导列出的几个，两者都要 aqx）",
	"cmd.export.usage":        "[--format <名字>] [--path <文件>] [--all | --ids <id>[,<id>…]]",
	"cmd.export.p1.name":      "--format",
	"cmd.export.p1.valuename": "<名字>",
	"cmd.export.p1.desc":      "导出格式；缺省 aqx",
	"cmd.export.p2.name":      "--path",
	"cmd.export.p2.valuename": "<文件>",
	"cmd.export.p2.desc":      "落点；省略 = 导出目录里按标题起名",
	"cmd.export.p3.name":      "--all",
	"cmd.export.p3.desc":      "把整库写进一份 aqx 备份（与 --ids 互斥）",
	"cmd.export.p4.name":      "--ids",
	"cmd.export.p4.valuename": "<id>[,<id>…]",
	"cmd.export.p4.desc":      "只导出这些会话（支持唯一前缀；逗号分隔或给多次）",

	// /import
	"cmd.import.desc":         "导入外部会话（按扩展名与文件头认格式；落成新会话，不覆盖既有会话；一份 aqx 可只取其中几个）",
	"cmd.import.usage":        "[--pick <序号>]… <文件>",
	"cmd.import.p1.name":      "--pick",
	"cmd.import.p1.valuename": "<序号>",
	"cmd.import.p1.desc":      "只导入清单里的第几项（1 起；逗号分隔或给多次；省略 = 全部）",
	"cmd.import.p2.name":      "<文件>",
	"cmd.import.p2.desc":      "要导入的文件；路径有空格时用引号括起来",

	// /character
	"cmd.character.desc":    "角色卡：列出 / 查看 / 导入 / 用卡开新会话 / 删除（只读导入）",
	"cmd.character.usage":   "[list|show <slug>|import <路径>|start <slug> [序号]|remove <slug>]",
	"cmd.character.p1.name": "子命令",
	"cmd.character.p1.desc": "省略 = list",
	"cmd.character.p2.name": "<slug>",
	"cmd.character.p2.desc": "角色目录名（show / start / remove；list 里能看到）",
	"cmd.character.p3.name": "<路径>",
	"cmd.character.p3.desc": "import 的卡文件：PNG / JSON / .charx",
	"cmd.character.p4.name": "序号",
	"cmd.character.p4.desc": "start 用第几条开场白；省略或 1 = 首条",

	// /quit
	"cmd.quit.desc": "退出",

	// /plugin
	"cmd.plugin.desc":    "插件管理（列表、启用、停用、日志、面板）",
	"cmd.plugin.usage":   "[list|enable <name>|disable <name>|logs [name]|view <name> [id]|reload]",
	"cmd.plugin.p1.name": "子命令",
	"cmd.plugin.p1.desc": "省略 = list",
	"cmd.plugin.p2.name": "<name>",
	"cmd.plugin.p2.desc": "插件名（enable / disable / logs / view）",

	// /model
	"cmd.model.desc":    "查看可用模型 / 切换并写回配置 / 实测能力（probe）",
	"cmd.model.usage":   "[name] | probe [name]",
	"cmd.model.p1.name": "name",
	"cmd.model.p1.desc": "模型名（可带 provider 前缀）；直接写 = 切换到这个模型",
	"cmd.model.p2.name": "<name>",
	"cmd.model.p2.desc": "probe 要试哪个模型；省略 = 当前模型",

	// /think
	"cmd.think.desc":  "原生思考总开关（写回配置；off 优先于 /effort）",
	"cmd.think.usage": "[on|off]",

	// /code
	"cmd.code.desc": "查看最近一次 run_code 脚本（只读）",

	// /effort
	"cmd.effort.desc":    "推理档位 minimal|low|medium|high|off（写回配置）",
	"cmd.effort.usage":   "[档位]",
	"cmd.effort.p1.name": "档位",
	"cmd.effort.p1.desc": "off = 清除档位；是否真发由 /think 决定",
	"cmd.clock.desc":     "时间感知档位 off|live|tree（会话内切换，不写配置）",
	"cmd.clock.usage":    "[档位]",
	"cmd.clock.p1.name":  "档位",
	"cmd.clock.p1.desc":  "off = 不注入；live = 请求末尾一条时间戳；tree = 再给历史用户消息补各自时刻",
	"cmd.mode.desc":      "工作档位 a|b|c（随会话保存；新会话用设置里的默认档）",
	"cmd.mode.usage":     "[档位]",
	"cmd.mode.p1.name":   "档位",
	"cmd.mode.p1.desc":   "a = 只做：只做字面点明的那件事，字面模糊时先问一句澄清；b = 做完：先判断你真正想要什么再完成它（默认档）；c = 全做：先完成要求，再补值得做的加分项并分开报。三者权限一致",

	// /help
	"cmd.help.desc": "列出全部命令（静态清单 + 已注册的动态命令）",

	// /help 动态段前的家族说明
	"cmd.mcp.family": "/mcp:<server>:<prompt>  MCP prompts 动态命令（随插件启停注册，见 /plugin）",
}
