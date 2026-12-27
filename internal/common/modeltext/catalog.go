// Package modeltext 集中模型面英文文案（进入模型上下文的内置文本）的唯一登记处。
//
// 文案一律英文（D36）：这里不放中文，也不承担界面与日志的本地化（那是 i18n）。
// 每条文案登记进 Catalog，披露清单由它生成；运行时调用方直接引用本包的常量或
// 构造函数，不经过查表，格式串留在 fmt 调用处，go vet 的 printf 检查照常覆盖。
package modeltext

// Category 是披露清单里的分组类别。
type Category string

// 模型面文案的类别（披露清单按此分组）。
const (
	CategoryPersona  Category = "persona"
	CategoryNote     Category = "note"
	CategoryFence    Category = "fence"
	CategoryPrompt   Category = "prompt"
	CategoryContext  Category = "context"
	CategoryCompact  Category = "compact"
	CategoryTool     Category = "tool"
	CategoryJob      Category = "job"
	CategoryDelegate Category = "delegate"
	CategoryDiagram  Category = "diagram"
	CategoryMemory   Category = "memory"
	CategorySkill    Category = "skill"
	CategoryWatch    Category = "watch"
	CategorySignal   Category = "signal"
)

// Entry 一条模型面文案的登记项：Key 是稳定标识，Text 是原文或格式串。
type Entry struct {
	Key      string
	Category Category
	Text     string
	// Format 为 true 表示 Text 带 fmt 占位符，运行时由构造函数填入值。
	Format bool
}

// Catalog 返回全部已登记的模型面文案（副本，按展示顺序）。
func Catalog() []Entry {
	return append([]Entry(nil), catalog...)
}

// catalog 按类别分组登记；新增文案必须同时在实现处与这里各留一条。
var catalog = []Entry{
	// persona
	{Key: "persona.default", Category: CategoryPersona, Text: DefaultSystem},
	{Key: "char.identity", Category: CategoryPersona, Text: charIdentityFmt, Format: true},
	{Key: "char.label.description", Category: CategoryPersona, Text: CharLabelDescription},
	{Key: "char.label.personality", Category: CategoryPersona, Text: CharLabelPersonality},
	{Key: "char.label.scenario", Category: CategoryPersona, Text: CharLabelScenario},
	{Key: "char.book.section", Category: CategoryPersona, Text: charBookSectionFmt, Format: true},
	{Key: "prompt.env.heading", Category: CategoryPrompt, Text: EnvHeading},
	{Key: "prompt.host.heading", Category: CategoryPrompt, Text: HostHeading},
	{Key: "prompt.mode.preamble", Category: CategoryPrompt, Text: ModePreamble},
	{Key: "prompt.mode.tier.a", Category: CategoryPrompt, Text: modeStrictText},
	{Key: "prompt.mode.tier.b", Category: CategoryPrompt, Text: modeStandardText},
	{Key: "prompt.mode.tier.c", Category: CategoryPrompt, Text: modeProactiveText},
	{Key: "prompt.mode.name.literal", Category: CategoryPrompt, Text: ModeNameLiteral},
	{Key: "prompt.mode.name.intent", Category: CategoryPrompt, Text: ModeNameIntent},
	{Key: "prompt.mode.name.extra", Category: CategoryPrompt, Text: ModeNameExtra},
	{Key: "prompt.mode.stamp.resident", Category: CategoryPrompt, Text: modeStampResidentFmt, Format: true},
	{Key: "prompt.mode.stamp.inline", Category: CategoryPrompt, Text: modeStampInlineFmt, Format: true},

	// env lines
	{Key: "prompt.env.platform", Category: CategoryPrompt, Text: envPlatformFmt, Format: true},
	{Key: "prompt.env.terminal", Category: CategoryPrompt, Text: envTerminalFmt, Format: true},
	{Key: "prompt.env.sandbox", Category: CategoryPrompt, Text: envSandboxFmt, Format: true},
	{Key: "prompt.env.timeout", Category: CategoryPrompt, Text: envTimeoutFmt, Format: true},
	{Key: "prompt.env.date", Category: CategoryPrompt, Text: envDateFmt, Format: true},

	// host lines
	{Key: "prompt.host.surface", Category: CategoryPrompt, Text: hostSurfaceFmt, Format: true},
	{Key: "prompt.host.render", Category: CategoryPrompt, Text: hostRenderFmt, Format: true},
	{Key: "prompt.host.storage", Category: CategoryPrompt, Text: hostStorageFmt, Format: true},
	{Key: "prompt.host.help.commands", Category: CategoryPrompt, Text: hostHelpCommands},
	{Key: "prompt.host.help.skills", Category: CategoryPrompt, Text: hostHelpSkills},
	{Key: "prompt.host.help.both", Category: CategoryPrompt, Text: hostHelpBoth},
	{Key: "prompt.host.help.folded", Category: CategoryPrompt, Text: hostHelpFolded},

	// notes and fences
	{Key: "note.date_change", Category: CategoryNote, Text: dateChangeNoteFmt, Format: true},
	{Key: "note.branch", Category: CategoryNote, Text: BranchNote},
	{Key: "note.summary_prefix", Category: CategoryNote, Text: SummaryPrefix},
	{Key: "note.untrusted_data", Category: CategoryNote, Text: UntrustedDataNote},
	{Key: "note.unattended_session", Category: CategoryNote, Text: UnattendedSessionNote},
	{Key: "note.config_changed", Category: CategoryNote, Text: ConfigChangedNote},
	{Key: "note.budget_stop", Category: CategoryNote, Text: budgetStopNoteFmt, Format: true},
	{Key: "note.run_budget_stop", Category: CategoryNote, Text: runBudgetStopNoteFmt, Format: true},
	{Key: "signal.subscriptions", Category: CategorySignal, Text: signalSubscriptionsNoteFmt, Format: true},
	{Key: "signal.history_hint", Category: CategorySignal, Text: signalHistoryHint},
	{Key: "fence.open", Category: CategoryFence, Text: injectFenceOpenFmt, Format: true},
	{Key: "fence.close", Category: CategoryFence, Text: InjectFenceClose},
	{Key: "fence.note", Category: CategoryFence, Text: InjectFenceNote},
	{Key: "fence.close_escaped", Category: CategoryFence, Text: injectFenceCloseEscaped},

	// context notes
	{Key: "context.tool_clipped", Category: CategoryContext, Text: ToolClippedNote},
	{Key: "context.truncate_note", Category: CategoryContext, Text: truncateNoteFmt, Format: true},
	{Key: "context.clock.current", Category: CategoryContext, Text: clockCurrentFmt, Format: true},
	{Key: "context.clock.turn_elapsed", Category: CategoryContext, Text: clockTurnElapsedFmt, Format: true},
	{Key: "context.clock.last_batch", Category: CategoryContext, Text: clockLastBatchFmt, Format: true},
	{Key: "context.clock.user_suffix", Category: CategoryContext, Text: userClockSuffixFmt, Format: true},

	// compact
	{Key: "compact.template", Category: CategoryCompact, Text: CompactSummaryTemplate},
	{Key: "compact.rules", Category: CategoryCompact, Text: compactSummaryRules},
	{Key: "compact.intro.new", Category: CategoryCompact, Text: compactIntroNew},
	{Key: "compact.intro.update", Category: CategoryCompact, Text: compactIntroUpdate},
	{Key: "compact.intro.update.newer", Category: CategoryCompact, Text: compactUpdateNewer},
	{Key: "compact.intro.update.incorporate", Category: CategoryCompact, Text: compactUpdateIncorporate},
	{Key: "compact.intro.update.return", Category: CategoryCompact, Text: compactUpdateReturn},
	{Key: "compact.shared.only_dialogue", Category: CategoryCompact, Text: compactSharedOnlyDialogue},
	{Key: "compact.shared.no_continue", Category: CategoryCompact, Text: compactSharedNoContinue},
	{Key: "compact.shared.return_only", Category: CategoryCompact, Text: compactSharedReturnOnly},
	{Key: "compact.retry_reminder", Category: CategoryCompact, Text: CompactRetryReminder},
	{Key: "compact.nudge", Category: CategoryCompact, Text: CompactNudge},

	// tool result generic
	{Key: "tool.result.empty", Category: CategoryTool, Text: ToolNoOutput},
	{Key: "tool.result.empty_entries", Category: CategoryTool, Text: ToolEmptyEntries},
	{Key: "tool.result.empty_matches", Category: CategoryTool, Text: ToolEmptyMatches},
	{Key: "tool.result.failed_prefix", Category: CategoryTool, Text: ToolFailedPrefix},
	{Key: "tool.result.failed_no_reason", Category: CategoryTool, Text: ToolFailedNoReason},
	{Key: "tool.image.omitted", Category: CategoryTool, Text: imageOmittedFmt, Format: true},
	{Key: "tool.image.unsupported", Category: CategoryTool, Text: imageUnsupportedFmt, Format: true},
	{Key: "tool.image.note", Category: CategoryTool, Text: toolImageNoteFmt, Format: true},
	{Key: "tool.job.output_trimmed", Category: CategoryTool, Text: trimHeadTailNoteFmt, Format: true},
	{Key: "tool.refusal.unattended", Category: CategoryTool, Text: UnattendedRefusalReason},
	{Key: "tool.refusal.risk_check", Category: CategoryTool, Text: RiskCheckRefusalReason},
	{Key: "tool.refusal.user_denied", Category: CategoryTool, Text: userDeniedFmt, Format: true},
	{Key: "tool.refusal.auto", Category: CategoryTool, Text: refusedFmt, Format: true},
	{Key: "tool.ask.dismissed", Category: CategoryTool, Text: AskDismissed},
	{Key: "tool.ask.away", Category: CategoryTool, Text: AskAway},
	{Key: "tool.ask.unanswered", Category: CategoryTool, Text: AskUnanswered},
	{Key: "tool.ask.answer", Category: CategoryTool, Text: askAnswerFmt, Format: true},

	// memory and skills
	{Key: "memory.heading", Category: CategoryMemory, Text: MemoryHeading},
	{Key: "skill.inject.note", Category: CategorySkill, Text: skillInjectNoteFmt, Format: true},
	{Key: "skill.inject.dir", Category: CategorySkill, Text: skillInjectDirFmt, Format: true},
	{Key: "skill.inject.builtin", Category: CategorySkill, Text: skillInjectBuiltinFmt, Format: true},
	{Key: "skill.inject.builtin_tail", Category: CategorySkill, Text: SkillInjectBuiltinTail},

	// job report and receipts
	{Key: "job.report", Category: CategoryJob, Text: jobReportFmt, Format: true},
	{Key: "job.log_empty", Category: CategoryJob, Text: JobLogEmpty},
	{Key: "job.log_note", Category: CategoryJob, Text: JobLogNote},
	{Key: "job.status.running", Category: CategoryJob, Text: jobStatusRunningFmt, Format: true},
	{Key: "job.status.terminal", Category: CategoryJob, Text: jobStatusTerminalFmt, Format: true},
	{Key: "job.list.detail", Category: CategoryJob, Text: jobListDetailFmt, Format: true},
	{Key: "job.receipt.after_wait", Category: CategoryJob, Text: jobAfterWaitFmt, Format: true},
	{Key: "job.receipt.detached", Category: CategoryJob, Text: JobDetachedDetail},
	{Key: "job.receipt.started", Category: CategoryJob, Text: jobStartedFmt, Format: true},
	{Key: "job.receipt.exit_marker", Category: CategoryJob, Text: jobExitMarkerFmt, Format: true},
	{Key: "job.receipt.log_unavailable", Category: CategoryJob, Text: jobLogUnavailableFmt, Format: true},
	{Key: "job.receipt.log_empty", Category: CategoryJob, Text: JobReceiptLogEmpty},
	{Key: "job.receipt.log_note", Category: CategoryJob, Text: JobReceiptLogNote},
	{Key: "job.err.exit_code", Category: CategoryJob, Text: jobExitCodeFmt, Format: true},
	{Key: "job.err.task_ended", Category: CategoryJob, Text: jobTaskEndedFmt, Format: true},

	// diagram repair and redraw
	{Key: "diagram.failure.heading", Category: CategoryDiagram, Text: DiagramFailureHeading},
	{Key: "diagram.failure.blocks", Category: CategoryDiagram, Text: " (%d blocks)", Format: true},
	{Key: "diagram.bad_block.line", Category: CategoryDiagram, Text: "- block %d, starts at line %d", Format: true},
	{Key: "diagram.bad_block.kind", Category: CategoryDiagram, Text: " (%s)", Format: true},
	{Key: "diagram.bad_block.error", Category: CategoryDiagram, Text: ": %v\n", Format: true},
	{Key: "diagram.repair.tail", Category: CategoryDiagram, Text: DiagramRepairTail},
	{Key: "diagram.redraw.heading", Category: CategoryDiagram, Text: ManualRedrawHeading},
	{Key: "diagram.redraw.tail", Category: CategoryDiagram, Text: ManualRedrawTail},

	// delegation reports
	{Key: "delegate.failed", Category: CategoryDelegate, Text: "Delegation %s to %s failed: %s", Format: true},
	{Key: "delegate.partial", Category: CategoryDelegate, Text: "\n\nIt had produced this much before failing (partial, tool calls=%d):\n\n", Format: true},
	{Key: "delegate.notes.heading", Category: CategoryDelegate, Text: DelegationNotesHeading},
	{Key: "delegate.note.item", Category: CategoryDelegate, Text: "- %s\n", Format: true},
	{Key: "delegate.reconcile.heading", Category: CategoryDelegate, Text: DelegateReconcileHeading},
	{Key: "delegate.reconcile.delegation", Category: CategoryDelegate, Text: "Delegation: %s (agent %s)\n", Format: true},
	{Key: "delegate.reconcile.workdir", Category: CategoryDelegate, Text: "Work dir: %s\n", Format: true},
	{Key: "delegate.reconcile.started", Category: CategoryDelegate, Text: "Started: %s", Format: true},
	{Key: "delegate.reconcile.ran_ago", Category: CategoryDelegate, Text: " (%.0fs before this startup)", Format: true},
	{Key: "delegate.reconcile.state_alive", Category: CategoryDelegate, Text: DelegateReconcileStateAlive},
	{Key: "delegate.reconcile.state_stopped", Category: CategoryDelegate, Text: DelegateReconcileStateStopped},
	{Key: "delegate.reconcile.state_finished", Category: CategoryDelegate, Text: "State: it finished (stop=%s) but the report never reached this session.\n", Format: true},
	{Key: "delegate.reconcile.reported", Category: CategoryDelegate, Text: "It reported: %s\n", Format: true},
	{Key: "delegate.reconcile.task_heading", Category: CategoryDelegate, Text: DelegateReconcileTaskHeading},
	{Key: "delegate.reconcile.footer", Category: CategoryDelegate, Text: DelegateReconcileFooter},

	// job reconcile (unfinished tasks)
	{Key: "job.reconcile.heading", Category: CategoryJob, Text: JobReconcileHeading},
	{Key: "job.reconcile.task", Category: CategoryJob, Text: "Task: %s\n", Format: true},
	{Key: "job.reconcile.command", Category: CategoryJob, Text: "Command: %s\n", Format: true},
	{Key: "job.reconcile.started", Category: CategoryJob, Text: "Started: %s", Format: true},
	{Key: "job.reconcile.ran_ago", Category: CategoryJob, Text: " (%.0fs before this startup)", Format: true},
	{Key: "job.reconcile.state_alive", Category: CategoryJob, Text: "State: it may still be running as PID %d — nothing supervises it any more.\n", Format: true},
	{Key: "job.reconcile.state_finished", Category: CategoryJob, Text: "State: it finished (%s, exit code %d) but the completion report never reached this session.\n", Format: true},
	{Key: "job.reconcile.state_exited", Category: CategoryJob, Text: JobReconcileStateExited},
	{Key: "job.reconcile.log_path", Category: CategoryJob, Text: "Log: %s\n", Format: true},
	{Key: "job.reconcile.deadline", Category: CategoryJob, Text: "Deadline: it was due to stop by %s.\n", Format: true},
	{Key: "job.reconcile.log_empty", Category: CategoryJob, Text: JobReconcileLogEmpty},
	{Key: "job.reconcile.last_log", Category: CategoryJob, Text: JobReconcileLastLog},

	// context_compact tool
	{Key: "tool.context_compact.description", Category: CategoryTool, Text: ContextCompactDescription},
	{Key: "tool.context_compact.no_runtime", Category: CategoryTool, Text: ContextCompactNoRuntime},
	{Key: "tool.context_compact.no_context", Category: CategoryTool, Text: ContextCompactNoContext},
	{Key: "tool.context_compact.nothing", Category: CategoryTool, Text: ContextCompactNothing},
	{Key: "tool.context_compact.done", Category: CategoryTool, Text: "compacted %d history messages into 1 summary (in=%d out=%d tokens)", Format: true},

	// watch reports
	{Key: "watch.matched", Category: CategoryWatch, Text: watchMatchedFmt, Format: true},
	{Key: "watch.match.changed", Category: CategoryWatch, Text: WatchMatchChanged},
	{Key: "watch.match.criterion", Category: CategoryWatch, Text: watchCriterionFmt, Format: true},
	{Key: "watch.match.status", Category: CategoryWatch, Text: watchProbeStatusFmt, Format: true},
	{Key: "watch.ended", Category: CategoryWatch, Text: watchEndedFmt, Format: true},
	{Key: "watch.ended.tail", Category: CategoryWatch, Text: WatchEndedTail},
	{Key: "watch.probe.failed", Category: CategoryWatch, Text: watchProbeFailedFmt, Format: true},
	{Key: "watch.probe.recovered", Category: CategoryWatch, Text: watchProbeRecoveredFmt, Format: true},
	{Key: "watch.output.empty", Category: CategoryWatch, Text: WatchOutputEmpty},
	{Key: "watch.output.note", Category: CategoryWatch, Text: WatchOutputNote},
	{Key: "watch.output.truncated", Category: CategoryWatch, Text: watchTruncatedFmt, Format: true},
}
