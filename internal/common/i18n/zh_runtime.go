package i18n

// zhRuntimeTexts 会话生命周期、插件、/watch 与 /delegate 的监视提示：回执与报错。
//
// 这里收的是「跑起来之后才说话」的那批文案：装配缺依赖时的启动报错、命令回执、以及
// 观察器/转交观察者送不出去报告时的那行运行日志（装配根接到 stderr，用户看得到）。
// 进模型上下文的报告正文（jobReportFmt 那一类）不在这里：那是给模型看的事实陈述，
// 与界面语言无关。
var zhRuntimeTexts = map[string]string{

	// 会话装配：缺依赖时启动即失败，这一行是用户看到的全部
	"session.deps.store_missing": "store 依赖为空",
	"session.deps.agent_missing": "agent 依赖为空",
	"session.deps.idgen_missing": "IDGen 依赖为空",
	"session.deps.clock_missing": "Clock 依赖为空",

	// 会话生命周期：错误链短语（`session: <短语>: <原因>`）
	"session.err.init":             "初始化会话",
	"session.err.persona":          "写入 persona 首节点",
	"session.err.append":           "追加消息",
	"session.err.restore":          "恢复会话 {id}",
	"session.err.ingest":           "摄取输入",
	"session.err.bind_unavailable": "没有可用的运行环境子系统",
	"session.err.bind_unknown":     "找不到这个运行环境",
	"session.err.bind_offline":     "这个运行环境当前离线",
	"session.err.bind_usage":       "用法：/bind [<环境 ID|名称>|none]",
	"session.err.bind_ambiguous":   "有多个同名运行环境，请改用环境 ID",
	"session.save.note":            "（且保存失败: {save}）",
	"session.ingest.empty":         "摄取未产出内容",
	"files.note.upload_failed":     "文件「{name}」交给服务端解析失败（{err}），已用本地提取",
	"files.note.read_failed":       "文件「{name}」读不出原文（{err}），已用本地提取",
	"session.ingest.no_input":      "文本输入为空",
	"clock.show":                   "时间感知档位: {mode}（/clock off|live|tree 切换，不写配置）",
	"code.header":                  "最近一次 run_code 脚本（{at}）：",
	"code.catalog":                 "当时的工具目录快照：",
	"code.empty":                   "这个会话还没跑过 run_code 脚本。",
	"clock.switched":               "时间感知已切到 {mode}（会话内生效，重启回到配置档位）",
	"mode.disabled":                "本会话未启用工作档位",
	"mode.show":                    "工作档位: {tier} {label}（/mode a|b|c 切换，随本会话保存）｜A 只做：只做字面点明的那件事，模糊时先问｜B 做完：先判断你真正想要什么再完成（默认档）｜C 全做：完成要求后再补值得做的加分项",
	"mode.switched":                "工作档位已切到 {tier} {label}（已记入本会话，重启或切回后仍是这一档）",
	"mode.tier.a":                  "只做",
	"mode.tier.b":                  "做完",
	"mode.tier.c":                  "全做",
	// chip 只放一个字：档名是两字的动词，取首字就能读出范围（只 < 完 < 全）。
	"mode.err.no_session": "还没有会话，先发一条消息或 /new",

	// 多模态输入：认不出输入类型时说明当前支持面
	"session.ingest.no_ingestor": "没有可用的摄取器处理 {kind} 输入（当前支持文件与剪贴板；语音输入尚未启用）",

	// 命令面
	"session.unknown_command":    "未知命令 /{name}（/help 查看可用命令）",
	"session.flag_missing_value": "{flag} 缺参数",

	// 待发清单（D272）：切走会话时不静默丢东西
	"session.pending.dropped": "（{n} 条待发消息未随会话带走）",

	// /plugin
	"plugin.unwired":          "未配置插件宿主（SessionDeps.Plugins），/plugin 不可用",
	"plugin.usage.list":       "用法: /plugin list",
	"plugin.usage.enable":     "用法: /plugin enable <name>",
	"plugin.usage.disable":    "用法: /plugin disable <name>",
	"plugin.usage.logs":       "用法: /plugin logs [name]",
	"plugin.usage.view":       "用法: /plugin view <插件> [<面板ID>]",
	"plugin.usage":            "用法: /plugin [list|enable <name>|disable <name>|logs [name]|view <插件> [<面板ID>]|reload]",
	"plugin.view.empty":       "插件「{name}」没有可打开的面板",
	"plugin.view.ambiguous":   "插件「{name}」有多个面板，请指定一个：",
	"plugin.view.opened":      "已打开面板「{title}」。",
	"tui.view.empty":          "插件「{plugin}」的面板是空的",
	"tui.view.readonly":       "（行式界面里面板只读；操作请用命令）",
	"plugin.disabled":         "已停用 {name}",
	"plugin.disabled_cascade": "已停用 {name}，并一并停用了依赖它的插件：{names}",
	"plugin.enabled":          "已启用 {name}",
	"plugin.enabled_status":   "已启用 {name} → {status}",
	"plugin.enabled_note":     "（{error}）",
	"plugin.dynamic_head":     "\n动态命令（MCP prompts）:\n  /",
	"plugin.list.empty":       "没有已声明的插件（config mcpServers 或 ~/.aquarius/plugins/*/plugin.json）",
	"plugin.list.head":        "插件（{n} 个）:",
	"plugin.list.caps":        " 能力:{caps}",
	"plugin.list.provides":    " 供给:{list}",
	"plugin.list.calls":       " 调用{calls}",
	"plugin.list.errors":      ", 失败{errors}",
	"plugin.list.restarts":    " 重启{restarts}",
	"plugin.list.last_error":  " 错误:{error}",
	"plugin.list.version":     " @{version}",
	"plugin.list.depends":     " 依赖:{list}",
	"plugin.list.dependents":  " 被依赖:{list}",
	"plugin.list.waiting":     " 等待依赖:{reason}",
	"plugin.dep.hard":         "{name}（硬）",
	"plugin.dep.hard_min":     "{name} ≥ {version}（硬）",
	"plugin.dep.soft":         "{name}（软）",
	"plugin.dep.soft_min":     "{name} ≥ {version}（软）",
	"plugin.cap.granted":      "(已授权)",
	"plugin.cap.ungranted":    "(未授权)",

	// /watch：清单与判据
	"watch.unwired":           "未配置观察器（SessionDeps.Watches），/watch 不可用",
	"watch.usage":             "用法: /watch [list|stop <id>]",
	"watch.usage.stop":        "用法: /watch stop <id>",
	"watch.err_list":          "列出观察器",
	"watch.err_stop":          "停止观察",
	"watch.list.empty":        "（暂无观察器；模型可用 watch_start 声明一条）",
	"watch.list.item":         "    {criterion}  每 {interval} 一次，已查 {checks} 次，{ends} 结束",
	"watch.see_ids":           "（/watch 查看可用 ID）",
	"watch.stopped":           "已停止观察 {id}",
	"watch.criterion.changed": "判据：输出有变化",
	"watch.criterion.match":   "判据：输出匹配 /{pattern}/",

	// 任务收尾观察者（D189）：报告与日志送不出去时的运行日志

	// 观察器（D190）：报告送不出去时的运行日志

	// /delegate
	"delegate.usage":             "用法: /delegate [list|kill <id>]",
	"delegate.usage.kill":        "用法: /delegate kill <id>",
	"delegate.unwired":           "未配置外部代理（SessionDeps.Delegate），/delegate 不可用",
	"delegate.err_list":          "列出外部代理",
	"delegate.err_kill":          "终止转交",
	"delegate.state.available":   "可用",
	"delegate.state.unavailable": "不可用",
	"delegate.name.titled":       "（{title}）",
	"delegate.name.versioned":    "（{title} {version}）",
	"delegate.killed":            "已终止转交 {id}",
	"delegate.empty_hint": "未配置任何外部代理。在 config.json 的 delegate.agents 里写一条（command + 可选 args/env/workdir），" +
		"并确认该命令在 PATH 上；没配代理时，模型拿不到 delegate 工具。",

	// 转交收尾观察者（D261）：销账与注入失败

	// 新会话的默认标题（首条消息后会被摘要改写）
	"session.default_title":     "新会话",
	"plugin.usage.reload":       "用法: /plugin reload（无参数）",
	"plugin.reload.unsupported": "当前宿主没有接线动态插件的重载面，/plugin reload 不可用",
	"plugin.reload.done":        "已重扫插件目录：新装载 {added} 个、重载 {swapped} 个、恢复启用 {restored} 个",
	"plugin.reload.done_stub":   "已重扫插件目录",
}
