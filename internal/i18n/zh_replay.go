package i18n

// zhReplayTexts 会话重放（`aquarius replay`）：从历史还原工具操作、推演产物、必要时真执行。
//
// 这份输出的读者是开发者和排障中的用户，但仍是用户面文案——中英两份必须同 key
// （D275）。日志那一侧（logging 包）不在这里，那边只写 ASCII。
var zhReplayTexts = map[string]string{
	"cmd.replay.usage": `用法：
  aquarius replay <会话ID|前缀> [--run] [--live] [--into <目录>] [--restore]
  aquarius replay <ID> --run --repro     真复现：原参数、原路径重放全部工具（含命令）
  aquarius replay --last [--run]
  aquarius replay <ID> --ledger          只看产物账本
  aquarius replay --help

不带 --run 只出计划与产物账本，磁盘一个字节都不动。
--live 是安全复现（写类映射到 --into，只跑文件工具）；--repro 会真写原路径并执行
命令，需保证文件与 AI 改动前一致，默认关闭，失败记警告。`,

	"cmd.replay.flag.help":    "打印用法",
	"cmd.replay.flag.last":    "取最近更新的会话",
	"cmd.replay.flag.run":     "真的重放（缺省只出计划）",
	"cmd.replay.flag.live":    "走安全真执行面：写类映射到 --into，只放行文件工具",
	"cmd.replay.flag.repro":   "真复现：按原参数在原路径上重放全部工具（含命令），失败记警告；默认关",
	"cmd.replay.flag.into":    "把产物写到这个目录下（保留原目录层级）",
	"cmd.replay.flag.restore": "把推演出的文件写回原路径（只写不删）",
	"cmd.replay.flag.deleted": "连推演里已删除的文件一起写出",
	"cmd.replay.flag.delete":  "真执行时也执行删除（缺省不做）",
	"cmd.replay.flag.tools":   "只重放这些工具（逗号分隔）",
	"cmd.replay.flag.since":   "起始时间（2006-01-02 15:04[:05]）",
	"cmd.replay.flag.until":   "截止时间（同上）",
	"cmd.replay.flag.json":    "输出 JSON（计划与结果一次给全）",
	"cmd.replay.flag.ledger":  "只看产物账本，不打计划",
	"cmd.replay.flag.timeout": "单条调用超时（Go duration，缺省 60s）",

	"cmd.replay.err.no_session":          "没有指定会话：给一个会话 ID（或前缀），或用 --last",
	"cmd.replay.err.not_found":           "找不到会话 {id}",
	"cmd.replay.err.ambiguous":           "前缀 {prefix} 匹配到 {n} 个会话，请给更长的一段：{ids}",
	"cmd.replay.err.bad_time":            "{value} 不是合法时间（要 2006-01-02 15:04[:05]）",
	"cmd.replay.err.unknown_tool":        "白名单里有不认识的工具名：{name}",
	"cmd.replay.err.load":                "读取会话失败：{err}",
	"cmd.replay.err.live_no_exec":        "真执行面没有装配（本构建不提供）",
	"cmd.replay.err.mutex_restore_into":  "--restore 与 --into 只能选一个：前者写回原路径，后者写到目录下",
	"cmd.replay.err.mutex_live_restore":  "--live 与 --restore 不能同时用：真执行已经写过一遍，再恢复一次只会覆盖它",
	"cmd.replay.err.mutex_repro_live":    "--repro 与 --live 只能选一个：前者按原路径重放全部工具，后者映射到 --into 只跑文件工具",
	"cmd.replay.err.mutex_repro_restore": "--repro 与 --restore 不能同时用：真复现已经写过原路径，再恢复一次只会覆盖它",
	"cmd.replay.err.mutex_repro_into":    "--repro 按原路径执行，不接受 --into；要写到目录请用 --live",
	"cmd.replay.err.no_tools":            "本构建没有可用的内置工具",
	"cmd.replay.err.tool_missing":        "没有名为 {name} 的工具",
	"cmd.replay.ambig_item":              "{id}（{title}）",
	"cmd.replay.ambig_sep":               "、",

	"cmd.replay.head":              "会话 {title}  {id}\n{runs}  工具调用 {ops} 条",
	"cmd.replay.head_skips":        "，跳过 {n} 条（{reasons}）",
	"cmd.replay.head_span":         "历史时间 {from} → {to}",
	"cmd.replay.plan_head":         "计划（{n} 条）",
	"cmd.replay.ledger_head":       "产物账本（{n} 个文件）",
	"cmd.replay.ledger.col_path":   "路径",
	"cmd.replay.ledger.col_counts": "写 · 改 · 删",
	"cmd.replay.ledger.col_state":  "终态",
	"cmd.replay.ledger.counts":     "写 {w} · 改 {e} · 删 {d}",
	"cmd.replay.ledger.restorable": "{size}  可复原",
	"cmd.replay.ledger.deleted":    "已删除  {size}  可恢复",
	"cmd.replay.ledger.no_base":    "无基线  只能看编辑记录",
	"cmd.replay.ledger.none":       "这个会话没有写过、改过或删过任何文件。",
	"cmd.replay.out_of_ledger":     "账外动作 {n} 条：{names}（它们可能动了文件，但历史里没有完整内容）",
	"cmd.replay.skip_part":         "{reason} {n}",
	"cmd.replay.skip_sep":          "、",

	"cmd.replay.reason.filter":    "不在白名单",
	"cmd.replay.reason.window":    "不在时间窗",
	"cmd.replay.reason.no_result": "当时没有结果",

	"cmd.replay.run_head":      "重放（{mode}，{n} 条）",
	"cmd.replay.mode_shadow":   "影子推演，不碰磁盘",
	"cmd.replay.mode_live":     "安全真执行（写类映射到 --into）",
	"cmd.replay.mode_repro":    "真复现（原参数、原路径、全部工具；失败记警告）",
	"cmd.replay.repro_warning": "警告：真复现会按原路径执行全部工具调用（含写文件与命令）。请确保这些文件与 AI 改动前完全一致，否则编辑可能因找不到原文而失败；失败与执行报错会记为 WARN 并继续，不计入失败数。",
	"cmd.replay.done":          "完成：成功 {ok}、失败 {failed}、跳过 {skipped}、警告 {warn}，用时 {took}",
	"cmd.replay.plan_only":     "以上只是计划；加 --run 才会真的走一遍。",
	"cmd.replay.dump_head":     "写出 {n} 个文件",
	"cmd.replay.dump_row":      "{to}  {size}{replaced}",
	"cmd.replay.dump_replaced": "（覆盖了同名文件）",
	"cmd.replay.dump_none":     "没有写出任何文件：影子树里没有可复原的内容。",
	"cmd.replay.nothing":       "这个范围内没有可重放的调用（试试去掉 --tools / 放宽时间窗）。",
}
