package i18n

// enReplayTexts 会话重放：与 zh_replay.go 同 key（D275）。
var enReplayTexts = map[string]string{
	"cmd.replay.usage": `Usage:
  aquarius replay <conversation-id|prefix> [--run] [--live] [--into <dir>] [--restore]
  aquarius replay <id> --run --repro     faithful replay: original args and paths, all tools
  aquarius replay --last [--run]
  aquarius replay <id> --ledger          print the file ledger only
  aquarius replay --help

Without --run it prints the plan and the file ledger only; not a byte touches the disk.
--live is safe replay (writes mapped under --into, file tools only); --repro really writes
the original paths and runs commands, requires files to match the pre-change state, is off
by default, and records failures as warnings.`,

	"cmd.replay.flag.help":    "print this usage",
	"cmd.replay.flag.last":    "use the most recently updated conversation",
	"cmd.replay.flag.run":     "actually replay (default: plan only)",
	"cmd.replay.flag.live":    "safe live executor: writes mapped under --into, file tools only",
	"cmd.replay.flag.repro":   "faithful replay: original args and paths, all tools (incl. commands), failures are warnings; off by default",
	"cmd.replay.flag.into":    "write the artifacts under this directory, keeping the original layout",
	"cmd.replay.flag.restore": "write the simulated files back to their original paths (writes only)",
	"cmd.replay.flag.deleted": "also write files that were deleted in the simulation",
	"cmd.replay.flag.delete":  "also replay deletes (off by default)",
	"cmd.replay.flag.tools":   "replay only these tools (comma separated)",
	"cmd.replay.flag.since":   "start of the time window (2006-01-02 15:04[:05])",
	"cmd.replay.flag.until":   "end of the time window (same format)",
	"cmd.replay.flag.json":    "emit JSON for the plan and the results",
	"cmd.replay.flag.ledger":  "print the file ledger only, without the plan",
	"cmd.replay.flag.timeout": "per-call timeout (Go duration, default 60s)",

	"cmd.replay.err.no_session":          "no conversation given: pass an id (or a prefix), or use --last",
	"cmd.replay.err.not_found":           "no conversation matches {id}",
	"cmd.replay.err.ambiguous":           "prefix {prefix} matches {n} conversations; use a longer prefix: {ids}",
	"cmd.replay.err.bad_time":            "{value} is not a valid time (want 2006-01-02 15:04[:05])",
	"cmd.replay.err.unknown_tool":        "unknown tool in the filter: {name}",
	"cmd.replay.err.load":                "cannot read the conversation: {err}",
	"cmd.replay.err.live_no_exec":        "the live executor is not assembled in this build",
	"cmd.replay.err.mutex_restore_into":  "--restore and --into are mutually exclusive: one writes back, the other writes elsewhere",
	"cmd.replay.err.mutex_live_restore":  "--live and --restore together would write twice; pick one",
	"cmd.replay.err.mutex_repro_live":    "--repro and --live are exclusive: the former replays all tools on original paths, the latter maps under --into",
	"cmd.replay.err.mutex_repro_restore": "--repro and --restore are exclusive: faithful replay already wrote the original paths",
	"cmd.replay.err.mutex_repro_into":    "--repro runs on original paths and does not accept --into; use --live to write under a directory",
	"cmd.replay.err.no_tools":            "this build has no builtin tools",
	"cmd.replay.err.tool_missing":        "no tool named {name}",
	"cmd.replay.ambig_item":              "{id} ({title})",
	"cmd.replay.ambig_sep":               ", ",

	"cmd.replay.head":              "Conversation {title}  {id}\n{runs}  {ops} tool calls",
	"cmd.replay.head_skips":        ", {n} skipped ({reasons})",
	"cmd.replay.head_span":         "History spans {from} → {to}",
	"cmd.replay.plan_head":         "Plan ({n} calls)",
	"cmd.replay.ledger_head":       "File ledger ({n} files)",
	"cmd.replay.ledger.col_path":   "Path",
	"cmd.replay.ledger.col_counts": "write · edit · delete",
	"cmd.replay.ledger.col_state":  "Final state",
	"cmd.replay.ledger.counts":     "{w}w · {e}e · {d}d",
	"cmd.replay.ledger.restorable": "{size}  restorable",
	"cmd.replay.ledger.deleted":    "deleted  {size}  recoverable",
	"cmd.replay.ledger.no_base":    "no baseline  edits only",
	"cmd.replay.ledger.none":       "This conversation never wrote, edited or deleted a file.",
	"cmd.replay.out_of_ledger":     "{n} calls outside the ledger: {names} (they may have touched files, but the history has no full content)",
	"cmd.replay.skip_part":         "{reason} {n}",
	"cmd.replay.skip_sep":          ", ",

	"cmd.replay.reason.filter":    "outside the tool filter",
	"cmd.replay.reason.window":    "outside the time window",
	"cmd.replay.reason.no_result": "no result recorded",

	"cmd.replay.run_head":      "Replay ({mode}, {n} calls)",
	"cmd.replay.mode_shadow":   "shadow simulation, no disk I/O",
	"cmd.replay.mode_live":     "safe live execution (writes mapped under --into)",
	"cmd.replay.mode_repro":    "faithful replay (original args and paths, all tools; failures are warnings)",
	"cmd.replay.repro_warning": "Warning: faithful replay runs every tool call on the original paths, including writes and commands. Make sure these files match the state before the AI changed them; otherwise edits may fail to find their text. Failures and tool errors are recorded as WARN and replay continues; they do not count as failures.",
	"cmd.replay.done":          "Done: {ok} ok, {failed} failed, {skipped} skipped, {warn} warnings in {took}",
	"cmd.replay.plan_only":     "That was the plan; add --run to walk it for real.",
	"cmd.replay.dump_head":     "Wrote {n} files",
	"cmd.replay.dump_row":      "{to}  {size}{replaced}",
	"cmd.replay.dump_replaced": " (overwrote an existing file)",
	"cmd.replay.dump_none":     "Wrote nothing: the shadow tree has no restorable content.",
	"cmd.replay.nothing":       "No calls to replay in that range (try dropping --tools or widening the window).",
}
