package i18n

// enBootTexts 启动与首跑：与 zh_boot.go 同 key、同顺序、同占位符名。
var enBootTexts = map[string]string{
	"boot.config_written": "Wrote config: {path}\nprofile: {profile} (pointer: {pointer})\n",
	"boot.first_run.hint": "Edit model.providers (base_url / models / api_key), set the key environment variable, then run again.\n" +
		"  api_key is best written as secret:<ENV_NAME> (for example secret:DEEPSEEK_API_KEY); a literal key works too, but startup warns about it.\n",

	// top-level panic reporting (D299)
	"cmd.crash.saved":        "The program crashed; the report was written to: {path}",
	"cmd.crash.write_failed": "The program crashed and the report could not be written: {error}",
	"cmd.crash.notice":       "The last run crashed; report: {path} (give it a look before sending it out - it may contain conversation text)",

	// update notice (UPDATE): a newer version was found at startup
	"ui.notice.update_available": "Version {version} is available; see Settings > About.",

	// remote UI client (SRV3b): connection status, session receipts, confirm ownership
	"remote.connecting":          "Connecting to {url}...",
	"remote.connected":           "Connected to {url}",
	"remote.disconnected":        "Disconnected from the server; reconnecting in {sec}s...",
	"remote.no_session":          "No session is available",
	"remote.session_deleted":     "Session deleted",
	"remote.session_created":     "Session created: {title}",
	"remote.session_renamed":     "Session renamed: {title}",
	"remote.switched":            "Switched to session {id}",
	"remote.confirm_other":       "The confirmation was handled by {by}",
	"remote.confirm_other_allow": "The confirmation was allowed by {by}",
	"remote.confirm_other_deny":  "The confirmation was denied by {by}",
	"remote.confirm_stopped":     "The confirmation was cancelled with the stopped turn",
	"remote.confirm_gone":        "The confirmation was handled by another client",
	"remote.err_attach":          "The remote UI client cannot send attachments or images yet",
	"remote.err_request":         "Request failed: {err}",
	"remote.default_name":        "Desktop",
	// Connection address for the UI client (shared by -connect, the connect window and the About page)
	"remote.connect.err_empty":   "Enter the server address",
	"remote.connect.err_invalid": "Invalid server address: {url} (for example http://192.168.1.10:8765)",
	// Connection failure reasons shown on the About page
	"remote.state.auth_failed": "Authentication failed: the access token is missing or wrong",
	"remote.state.unreachable": "Cannot reach the server",
	"remote.state.http_failed": "The server returned an error (HTTP {status})",
}
