package i18n

// enTreeTexts 会话树与改父：与 zh_tree.go 同 key、同顺序、同占位符名。
//
// 续行的缩进（`; …`）随原文保留：调用方只做字符串相加，标点与空格都在词条里。
var enTreeTexts = map[string]string{

	// 用法
	"usage.switch":    "Usage: /switch <id prefix> (/list shows the available conversations; a unique prefix is enough)",
	"usage.title":     "Usage: /title [--id <id prefix>] [<text>] (--id retitles another conversation; /list shows them)",
	"usage.rmconv":    "Usage: /rmconv <id prefix> [<id prefix>…] (deletes whole conversations into the trash after a confirmation; /list shows the available ones)",
	"usage.fork":      "Usage: /fork <node id> [title] (takes the node and its whole subtree into a new conversation; ids read as in /branch, a unique prefix is enough)",
	"usage.trash":     "Usage: /trash (list the trash) | /trash restore <id prefix> [<id prefix>…] (restore to the original ids) | /trash empty (empty it, after a confirmation)",
	"usage.goto":      "Usage: /goto <id> (/branch shows the ids; a unique prefix is enough)",
	"usage.branch":    "Usage: /branch [id] (the current Head by default)",
	"usage.rm":        "Usage: /rm <id> (cuts the node and its whole subtree off, after a confirmation)",
	"usage.tree_edit": "Usage: /tree-edit (enter) | --exit (the switch on screen: if anything changed it asks save/discard first) | --done (save and exit) | --cancel (discard and exit)",
	"usage.reparent":  "Usage: /reparent <id> <new parent> (both accept a unique prefix; ids read as in /branch) | /reparent --undo",
	"usage.tag":       "Usage: /tag <conversation> [name...] (tags it; several allowed) | --rm <name> (removes a tag, repeatable) | /tag <conversation> (shows the current tags)",
	"usage.pin":       "Usage: /pin <conversation> (pin / unpin, as a toggle)",
	"usage.clock":     "Usage: /clock (show the current mode) | /clock off|live|tree (session-scoped switch, not persisted)",
	"usage.mode":      "Usage: /mode (show the current tier) | /mode a|b|c (switch; saved with this session)",
	"usage.list":      "Usage: /list (list conversations) | /list --tag <name> (list only those carrying all the tags, repeatable)",
	"usage.search":    "Usage: /search <query> (search titles and message text, case-insensitive) | /search <pattern> --regex (regular expression) | --tag <name> (repeatable; only search tagged conversations)",

	// /search: texts for cross-conversation search (D322)
	"tree.search.no_match":  "(no conversation matches)",
	"tree.search.truncated": "(more than 100 hits; showing the first 100)",
	"tree.search.failed":    "({n} conversations failed to load and were skipped)",

	// /new、/list、/switch
	"tree.new.done":      "Created conversation {id}",
	"tree.list.empty":    "(no conversations yet; /new starts one)",
	"tree.list.no_match": "(no conversation carries all of these tags)",
	"tree.list.count":    "{n} msgs",
	"tree.switch.done":   "Switched to conversation {id}",
	"err.save_tag":       "saving the tag change failed: {err}",
	"err.save_pin":       "saving the pin change failed: {err}",
	"err.save_mode":      "saving the work mode failed: {err}",

	// /tag、/pin receipts: say what tagging and pinning did (D313)
	"tree.tag.show":    "{id} tags: {tags}",
	"tree.tag.none":    "{id} has no tags yet",
	"tree.tag.done":    "Tags updated: conversation {id} ({tags})",
	"tree.tag.cleared": "Tags cleared: conversation {id}",
	"tree.pin.on":      "Pinned: conversation {id} (sorts first in /list, marked ▲)",
	"tree.pin.off":     "Unpinned: conversation {id}",

	// /title
	"tree.title.show":      "{id} title: {title}",
	"tree.title.set":       "Title changed to: {title}",
	"tree.title.set_other": "Conversation {id} retitled to: {title}",

	// /rmconv (deletion moves the conversation into the trash, D311)
	"tree.rmconv.prompt":                "Delete conversation {id} ({title})? The whole conversation (its memory file included) moves into the trash, can be restored from there at any time, and is swept 30 days later at startup",
	"tree.rmconv.prompt_many":           "Delete {n} conversations? Each moves into the trash whole (memory file included), can be restored from there at any time, and is swept 30 days later at startup:",
	"tree.rmconv.prompt_item":           "- {id} ({title})",
	"tree.rmconv.prompt_permanent":      "Delete conversation {id} ({title})? The trash is not wired for this store, so deletion cannot be undone",
	"tree.rmconv.prompt_many_permanent": "Delete {n} conversations? The trash is not wired for this store, so deletion cannot be undone:",
	"tree.rmconv.no_confirmer":          "no confirmer configured (SessionDeps.Confirmer); /rmconv needs a confirmation",
	"tree.rmconv.canceled":              "Cancelled deleting conversation {id}",
	"tree.rmconv.canceled_many":         "Cancelled deleting {n} conversations",
	"tree.rmconv.deleted":               "Moved into the trash: conversation {id} ({title})",
	"tree.rmconv.deleted_many":          "Moved {n} conversations into the trash: {titles}",
	"tree.rmconv.deleted_current":       "Moved the current conversation {id} ({title}) into the trash; switched to {next}",
	"tree.rmconv.deleted_current_many":  "Moved {n} conversations (the current one included) into the trash: {titles}; switched to {next}",

	// /trash (list / restore / empty)
	"tree.trash.unavailable":       "the trash is not wired for this store; /trash is unavailable and deletion stays permanent",
	"tree.trash.empty":             "the trash is empty",
	"tree.trash.header":            "trash, {n} entries (swept 30 days after deletion):",
	"tree.trash.item":              "{id}  {title}  {n} msgs  deleted {when}",
	"tree.trash.ambiguous":         "\"{raw}\" matches several trash entries; give a longer prefix",
	"tree.trash.not_found":         "no trash entry matches \"{raw}\"",
	"tree.trash.restored":          "Restored conversation {id} ({title})",
	"tree.trash.restored_many":     "Restored {n} conversations: {ids}",
	"tree.trash.purge_prompt":      "Purge conversation {id} ({title}) for good? It cannot be restored afterwards",
	"tree.trash.purge_prompt_many": "Purge {n} trash entries for good? They cannot be restored afterwards:",
	"tree.trash.purge_prompt_item": "- {id} ({title})",
	"tree.trash.purge_canceled":    "Cancelled purging",
	"tree.trash.purged":            "Purged conversation {id} ({title})",
	"tree.trash.purged_many":       "Purged {n} conversations: {ids}",
	"tree.trash.no_confirmer":      "no confirmer configured (SessionDeps.Confirmer); /trash empty and delete need a confirmation",
	"tree.trash.empty_confirm":     "Empty the trash? {n} conversations will be deleted for good, and this cannot be undone",
	"tree.trash.canceled":          "Cancelled emptying the trash",
	"tree.trash.emptied":           "Emptied the trash ({n} conversations)",

	// /fork
	"tree.fork.root": "the conversation root cannot be forked — to take the whole conversation use /export, to copy inside the tree use /edit --copy",
	"tree.fork.done": "Forked conversation {id} ({title}): the whole subtree from node {from}, Head on the fork node; the source conversation is untouched",

	// 标题清单（批量删除回执用）
	"tree.titles.sep":  ", ",
	"tree.titles.more": "{names} and {n} in total",

	// /goto、/branch
	"tree.goto.done":             "Head → {id}",
	"tree.branch.current":        "Current: {line}",
	"tree.branch.siblings":       "Sibling forks",
	"tree.branch.top":            "Top-level messages",
	"tree.branch.none":           "{label}: none",
	"tree.branch.siblings_count": "{label} ({n}, excluding itself):",
	"tree.branch.children_none":  "Children: none",
	"tree.branch.children_count": "Children ({n}):",
	"tree.branch.head":           "← Head",
	"tree.branch.revised":        "(revised from {id})",

	// /rm
	"tree.rm.no_confirmer":    "no confirmer configured (SessionDeps.Confirmer); /rm needs a confirmation",
	"tree.rm.root":            "the conversation root is the conversation itself and cannot be deleted",
	"tree.rm.prompt":          "Delete {id} and its subtree (at least {n} nodes)? This cannot be undone",
	"tree.rm.prompt_editions": "; {n} newer versions will also lose their revision link (the map stops marking where they were revised from)",
	"tree.rm.canceled":        "Cancelled deleting {id}",
	"tree.rm.done":            "Deleted the subtree of {id} ({n} nodes; Head → {head})",
	"tree.rm.done_editions":   "; {n} newer versions lost their revision link",

	// 节点预览
	"tree.node.tool_call":     "(calling {names})",
	"tree.node.error":         "Error: {text}",
	"tree.node.empty":         "(empty)",
	"tree.attachment.unnamed": "(unnamed attachment)",

	// /tree-edit
	"tree.edit.not_active":      "not in tree edit mode (enter with /tree-edit)",
	"tree.edit.not_active_exit": "not in tree edit mode (nothing to exit)",
	"tree.edit.status_idle":     "Tree edit mode: nothing changed yet (drag a node to rewire it; /tree-edit --done saves and exits, --cancel discards)",
	"tree.edit.status_edits":    "Tree edit mode: {n} changes (saved together on exit; /tree-edit --cancel discards them all)",
	"tree.edit.entered":         "Entered tree edit mode: rewiring only touches memory until you leave (/tree-edit --done saves, --cancel discards)",
	"tree.edit.shrink_prompt":   "The {edits} changes in tree edit mode shrink the nodes entering the context from {before} to {after} (the old history is no longer sent to the model). Save and exit anyway?",
	"tree.edit.save_canceled":   "Save cancelled: the {n} changes are still here; keep editing or discard them with /tree-edit --cancel",
	"tree.edit.saved":           "Saved and left tree edit mode: {n} rewirings",
	"tree.edit.saved_context":   "; context {before} → {after}",
	"tree.edit.aborted_clean":   "Left tree edit mode (nothing changed)",
	"tree.edit.aborted":         "Discarded {n} rewirings; the tree is back to how it looked on entry",
	"tree.edit.aborted_saved":   " (a save happened during the session, so the file was rolled back too)",
	"tree.edit.confirm_save":    "{n} unsaved changes in tree edit mode; save and exit?",
	"tree.edit.confirm_discard": "Discard these {n} changes and leave tree edit mode?",
	"tree.edit.canceled":        "Cancelled: still in tree edit mode ({n} unsaved changes)",

	// /reparent
	"reparent.done":          "Reparented: {n} nodes now hang under {parent} (/reparent --undo reverses it)",
	"reparent.done_pad":      "; the new parent is an inserted summary node, so it becomes a regular node and its version group changes",
	"reparent.in_edit":       " (tree edit mode: saved together on exit)",
	"reparent.kind.move":     "reparent",
	"reparent.kind.transfer": "transfer",
	"reparent.undone":        "Reversed the latest {what}: {n} nodes hang under {anchor} again",

	// 错误链短语
	"err.new_conversation":            "create conversation",
	"err.save_current_conversation":   "save the current conversation",
	"err.save_title":                  "save the title",
	"err.confirm_delete_conversation": "confirm deleting the conversation",
	"err.delete_conversation":         "delete the conversation",
	"err.list_trash":                  "list the trash",
	"err.restore_conversation":        "restore the conversation",
	"err.confirm_empty_trash":         "confirm emptying the trash",
	"err.empty_trash":                 "empty the trash",
	"err.confirm_purge_trash":         "confirm purging the trash entry",
	"err.purge_conversation":          "purge the trashed conversation",
	"err.save_fork":                   "save the forked conversation",
	"err.fork_structure":              "forked subtree structure",
	"err.save_successor":              "save the successor conversation",
	"err.move_head":                   "move Head",
	"err.confirm_delete":              "confirm the deletion",
	"err.delete":                      "delete",
	"err.rm_persist_rollback":         "save failed, the deletion was rolled back (the tree is unchanged)",
	"err.rm_persist_stuck":            "save failed and could not be rolled back; the deletion lives in memory only (the next successful save writes it to disk, continue with care)",
	"err.restore_tree_edit":           "roll back the tree edit",
	"err.save_after_restore":          "save after the rollback",
	"err.confirm":                     "confirm",
	"err.reparent":                    "reparent",
	"err.reparent_persist_rollback":   "save failed, the reparent was rolled back",
	"err.reparent_persist_stuck":      "save failed and could not be rolled back; the reparent lives in memory only",
	"err.reparent_undo":               "reverse the reparent",
	"err.undo_persist_rollback":       "save failed, the reversal was rolled back",
	"err.undo_persist_stuck":          "save failed and could not be rolled back; the reversal lives in memory only",
}
