package i18n

// enCmdConfigTexts 与 zhCmdConfigTexts 同 key 同顺序（同构测试盯着）。
var enCmdConfigTexts = map[string]string{

	// config.go
	"cmd.config.skills.dir_not_abs": `skills.dirs[{i}]="{dir}" is not an absolute path` +
		` (skill directories must be absolute)`,
	"cmd.config.endpoint.from_missing": `Referenced service "{from}" is not in model.providers` +
		` (add it on the Model Services page, or fill in the endpoint and key directly)`,
	"cmd.config.endpoint.missing": `Endpoint not configured` +
		` (set base_url, or reference an entry in model.providers)`,
	// files (D315 server-side file parsing)
	"cmd.config.files.bad_purpose": `unknown files.purpose value: {value} (text_recognition / rich_layout_recognition / empty to disable)`,
	"cmd.config.files.bad_ttl":     `files.ttl_seconds out of range: {value} (0 = keep forever; otherwise 3600-2592000)`,
	"cmd.config.secret.name_missing": `The secret: reference in api_key has no environment ` +
		`variable name (currently "{ref}"); use plain text instead`,

	// config_io.go
	"cmd.config.err.legacy_config":   `Legacy config detected`,
	"cmd.config.err.read":            `Reading {path}`,
	"cmd.config.err.parse":           `Parsing config {path}`,
	"cmd.config.err.parse_short":     `Parsing {path}`,
	"cmd.config.err.encode":          `Encoding config`,
	"cmd.config.err.placeholder_max": `ui.input_placeholder is limited to {max} characters`,
	"cmd.config.err_lore_scan_depth": `characters.lore.scan_depth accepts 0-100 (0 means the default of 4)`,
	"cmd.config.err_lore_budget":     `characters.lore.budget_ratio accepts 0-1 (0 means the default of 0.15)`,
	"cmd.config.err.write":           `Writing {path}`,

	"cmd.config.err.legacy_flat": `The model section in {path} uses the legacy flat ` +
		`single-provider fields (base_url/api_key/tokenizer/provider found).` + "\n" +
		`Providers must be a list (model.providers):` + "\n",
	"cmd.config.err.legacy_flat_tail": `Please rewrite by hand (no automatic migration); ` +
		`the flat fields are retired. See docs/configuration.md.`,

	"cmd.config.err.legacy_shape": `model.providers[{index}] in {path} uses the old shape ` +
		`(api_key as a single value / models as a string array / vision on the provider).` + "\n" +
		`Providers and models were redesigned: the provider says how to connect, ` +
		`the model says what it can do.` + "\n",
	"cmd.config.err.legacy_shape_notes": `Migration: api_key → keys[] (several keys form a pool); ` +
		`models strings → objects (write capabilities into caps, ` + "\n" +
		`omitted caps fall back to the protocol defaults); vision on the provider moves into ` +
		`the matching model's caps; fallback strings →` + "\n" +
		`provider/model pairs (omit model = that provider's models[0]).` + "\n",
	"cmd.config.err.legacy_shape_tail": `Please rewrite by hand (no automatic migration); ` +
		`see docs/configuration.md for the fields.`,

	"cmd.config.err.legacy_fallback": `model.fallback in {path} is still an array of provider ` +
		`names.` + "\n" +
		`The fallback chain now names a model per entry: ` +
		`"fallback": [ { "provider": "mimo", "model": "mimo-v2.6-flash" } ]` + "\n" +
		`(omit model = that provider's models[0]). Please rewrite by hand ` +
		`(no automatic migration); see docs/configuration.md.`,

	"cmd.config.err.legacy_keys": `{path} contains the legacy key "{key}".` + "\n" +
		`Profiles are now directory-based: the root config.json holds only the current ` +
		`profile pointer ({"profile":"<name>"}),` + "\n" +
		`and the main config lives in profiles/<name>/config.json. Please migrate by hand ` +
		`(no automatic migration), e.g. to the {profile} profile:` + "\n" +
		`  1. Move {path} to {target}` + "\n" +
		`  2. Create the root {path} with: {pointer}` + "\n" +
		`If that profile already exists, pick another name or merge by hand; ` +
		`see docs/configuration.md for the fields.`,

	"cmd.config.err.pointer_no_key":     `{path} has no profile key (pointer format: {"profile":"<name>"})`,
	"cmd.config.err.pointer_not_string": `The profile key in {path} must be a non-empty string`,

	// config_model.go
	"cmd.config.sep.list":          `, `,
	"cmd.config.sep.item":          `; `,
	"cmd.config.caps.tools":        `tool calling`,
	"cmd.config.caps.tools_short":  `tools`,
	"cmd.config.caps.reasoning":    `reasoning`,
	"cmd.config.caps.vision":       `image input`,
	"cmd.config.caps.vision_short": `images`,
	"cmd.config.narrow.chain": `The fallback chain is narrower than model {model}; ` +
		`the whole chain is treated as not supporting {lost}`,
	"cmd.config.narrow.weak_item": `{provider}/{model} lacks {missing}`,
	"cmd.config.narrow.weak":      ` ({items})`,
	"cmd.config.narrow.tail":      `; check the caps of each model in model.fallback`,

	"cmd.config.err.sampling_temperature": `{where}: sampling.temperature = {value} is out of ` +
		`range (this protocol accepts 0..{max})`,
	"cmd.config.err.sampling_top_p": `{where}: sampling.top_p = {value} is out of range ` +
		`(accepts 0..{max})`,
	"cmd.config.err.sampling_max_tokens": `{where}: sampling.max_tokens cannot be negative ({n}); ` +
		`leave it empty for no limit`,
	"cmd.config.err.sampling_stop": `{where}: sampling.stop contains an empty string ` +
		`(a stop string cannot be empty)`,

	// config_model.go：model 段结构校验
	"cmd.config.err.provider_name_empty": `model.providers[{i}].name cannot be empty`,
	"cmd.config.err.provider_name_dup":   `model.providers[{i}].name "{name}" is duplicated`,
	"cmd.config.err.provider_kind": `model.providers[{i}] ({provider}) has unknown kind "{kind}"` +
		` (choose from: {a} / {b} / {c})`,
	"cmd.config.err.provider_base_url_empty": `model.providers[{i}] ({provider}): base_url cannot be empty`,
	"cmd.config.err.provider_family": `model.providers[{i}] ({provider}): unknown family "{family}"; ` +
		`use {list}, or drop the key to infer it from the base_url host`,
	"cmd.config.err.server_cap_unknown": `model.providers[{i}] ({provider}): {field} contains an ` +
		`unknown server capability "{cap}"; use {list}`,
	"cmd.config.err.provider_models_empty": `model.providers[{i}] ({provider}): models cannot be ` +
		`empty (the first one is the default request model)`,
	"cmd.config.err.model_name_empty": `model.providers[{i}] ({provider}): models[{j}].name cannot be empty`,
	"cmd.config.err.model_name_dup":   `model.providers[{i}] ({provider}): model "{name}" is duplicated`,
	"cmd.config.err.context_window_neg": `model.providers[{i}] ({provider}): model "{name}" has a ` +
		`negative context_window ({n}); leave it empty to omit it`,
	"cmd.config.err.cost_neg": `model.providers[{i}] ({provider}): model "{name}" has a ` +
		`negative cost_in / cost_out / cost_cache_*`,
	"cmd.config.err.cost_currency": `model.providers[{i}] ({provider}): model "{name}" has a ` +
		`currency "{cur}" that is not a three-letter code (e.g. USD / CNY)`,
	"cmd.config.err.budget_currency": `budget.currency "{cur}" is not a three-letter currency code (e.g. USD / CNY)`,
	"cmd.config.err.budget_negative": `budget.daily / budget.session_daily cannot be negative`,
	"cmd.config.err.budget_soft":     `budget.soft_ratio must be between 0 and 1 (0 < r <= 1; 1 means stop only at the hard limit): {ratio}`,
	// signals (BUS/AUTO): explicit subscriptions, mode and quota/budget shape
	"cmd.config.err.signal_mode":           `signals.agent.mode must be observe or auto, got "{value}"`,
	"cmd.config.err.signal_topic":          `signals.agent.topics contains an unknown topic "{value}" (proactive topics such as job.done / job.failed / watch.match / delegate.done; interactive ones cannot be subscribed)`,
	"cmd.config.err.signal_quota_missing":  `signals.agent.quota.{key} must be set explicitly (0 means a deliberate no-limit; proactive work costs money so the caps must be stated)`,
	"cmd.config.err.signal_quota_negative": `signals.agent.quota.per_hour / per_day_unanswered cannot be negative`,
	"cmd.config.err.signal_budget":         `signals.budget_global_per_day_usd / signals.agent.budget.per_day_usd cannot be negative`,
	"cmd.config.err.no_model_enabled": `model.providers[{i}] ({provider}): no model is enabled; ` +
		`enable at least one (enabled: false only keeps the entry, it is not selectable)`,
	"cmd.config.err.primary_missing":      `model.primary "{name}" is not in model.providers`,
	"cmd.config.err.fallback_no_provider": `Every model.fallback entry needs a provider`,
	"cmd.config.err.fallback_missing":     `model.fallback "{provider}" is not in model.providers`,
	"cmd.config.err.fallback_primary": `model.fallback must not contain the active ` +
		`{provider}/{model} (that is the primary itself)`,
	"cmd.config.err.fallback_dup": `model.fallback has a duplicate entry "{key}"`,
	"cmd.config.key_label":        `key #{n}`,

	// config_delegate.go
	"cmd.config.err.delegate_timeout_neg": `delegate.timeout_sec cannot be negative ` +
		`(0 = unlimited): {n}`,
	"cmd.config.err.delegate_timeout_max": `delegate.timeout_sec exceeds the limit ` +
		`(<= {max} seconds): {n}`,
	"cmd.config.err.delegate_negative": `delegate.max_concurrent / max_total cannot be negative`,
	"cmd.config.err.delegate_outside_read": `delegate.outside_read_max must be at least {min} ` +
		`(-1 = unlimited, 0 = never ask, deny instead): {n}`,
	"cmd.config.err.delegate_terminal_ask": `delegate.terminal_ask_max must be at least {min} ` +
		`(-1 = unlimited, 0 = never ask, deny instead): {n}`,
	"cmd.config.err.delegate_name_missing":    `delegate.agents[{i}]: missing name`,
	"cmd.config.err.delegate_name_dup":        `delegate.agents[{i}]: name "{name}" is duplicated`,
	"cmd.config.err.delegate_command_missing": `delegate.agents[{i}] ({name}): missing command`,
	"cmd.config.err.delegate_workdir": `delegate.agents[{i}] ({name}): workdir must be an ` +
		`absolute path: "{workdir}"`,
	"cmd.config.err.delegate_default_disabled": `delegate.agents[{i}] ({name}): the default agent ` +
		`cannot also be enabled=false`,
	"cmd.config.err.delegate_default_multi": `delegate.agents has more than one default ` +
		`({n} entries): only one is allowed`,

	"cmd.config.err.delegate_option_empty": `delegate.agents[{i}] ({name}): options has an ` +
		`empty key or an empty value (the key is the agent's option name, the value one of ` +
		`the entries it lists)`,

	// config_audio.go
	"cmd.config.err.clock_mode":            `clock.mode value not recognized: {value} (off / live / tree)`,
	"cmd.config.err.mode":                  `prompts.mode value not recognized: {value} (a / b / c)`,
	"cmd.config.err.mode_form":             `prompts.mode_form value not recognized: {value} (resident / inline / off)`,
	"cmd.config.err.preset_name":           `prompts.presets names must not start with @: {name} (@ is reserved for built-in modules)`,
	"cmd.config.err.tools_mode":            `tools.mode value not recognized: {value} (native / ptc)`,
	"cmd.config.err.tools_defer_empty":     `tools.defer contains an empty tool name (an empty string is not a rule)`,
	"cmd.config.err.context_part":          `context.disabled has an unknown name: {value} (note / date_note / branch_note / unattended / signals / plugin_prompt)`,
	"cmd.config.err.inbound_part":          `plugin "{name}" has an unknown channel in inbound_muted: {value} (input / prompt / inject / signal)`,
	"cmd.config.err.memory_source":         `memory.source value not recognized: {value} (off / builtin / plugin:<name>)`,
	"cmd.config.err.context_mode":          `context.manage.mode value not recognized: {value} (none / truncate / compact)`,
	"cmd.config.err.context_strategy":      `context.manage.truncate.strategy value not recognized: {value} (oldest / tool_first)`,
	"cmd.config.err.context_ratio":         `context.manage.{key} value {value} is out of range (must be above 0 and below 1)`,
	"cmd.config.err.context_turns":         `context.manage.truncate.keep_recent_turns cannot be negative: {value}`,
	"cmd.config.err.context_threshold_dup": `Write either context.manage.compact.threshold or limits.compact_threshold, not both`,
	"cmd.config.err.context_prompt_file":   `Cannot read context.manage.compact.prompt_file: {path} ({err})`,
	"cmd.config.err.ptc_limits":            `tools.ptc.{key} value {value} out of range (allowed [{lo}, {hi}])`,
	"cmd.config.err.ptc_pinned_empty":      `tools.ptc.pinned contains an empty name (an empty string is not a tool name)`,
	"cmd.config.err.input_language":        `input.language="{lang}" supports only auto | zh | en`,
	"cmd.config.err.audio_kind":            `{name}.kind="{kind}" is not recognized (supported: {kinds})`,
	"cmd.config.err.vad_threshold":         `audio.vad.threshold must be between {min} and {max} (currently {v})`,
	"cmd.config.err.vad_min_silence":       `audio.vad.min_silence_ms must be between 0 and {max} (currently {v})`,
	"cmd.config.err.vad_min_speech":        `audio.vad.min_speech_ms must be between 0 and {max} (currently {v})`,
	"cmd.config.err.audio_endpoint": `{name} uses the {kind} mode, so an endpoint is required ` +
		`(base_url or a referenced service)`,
	"cmd.config.err.audio_model_path": `{name}.model_path cannot be empty ` +
		`(local recognition needs a ggml model file)`,
	"cmd.config.err.audio_model": `{name}.model cannot be empty ` +
		`(a configured service needs the audio model name)`,
	"cmd.config.err.tts_voice":          `{name}.voice="{voice}" is not supported by this backend ({voices} only; silently falling back would make the configured and heard voices drift apart)`,
	"cmd.config.err.audio_unknown":      `Unknown audio channel "{which}"`,
	"cmd.config.err.audio_unconfigured": `No speech service configured`,

	// config_web.go
	"cmd.config.err.web_search_kind": `web.search.providers[{i}].kind="{kind}" is not recognized ` +
		`(search side supports {a} / {b})`,
	"cmd.config.err.web_fetch_kind": `web.fetch.providers[{i}].kind="{kind}" is not recognized ` +
		`(fetch side supports {a} / {b})`,
	"cmd.config.err.web_search_count": `web.search.count={n} is out of range ({min}-{max}; 0 = default 8)`,
	"cmd.config.err.web_fetch_chars": `web.fetch.max_chars={n} is out of range ({min}-{max}; ` +
		`0 = default 16000)`,
	"cmd.config.err.web_from_missing": `from="{from}" is not in model.providers ` +
		`(set base_url for a standalone setup, or reference an existing entry)`,

	// config_decide.go (D290): decision model thresholds and switches
	"cmd.config.err.decide_mode": `decide.mode="{mode}" is not recognized ` +
		`(supports {a} / {b} / {c})`,
	"cmd.config.err.decide_range": `{field}={v} is out of range ({min}-{max}; ` +
		`0 or omitted means the default)`,
	"cmd.config.err.decide_order": `decide.allow.human_below={allow} is above ` +
		`decide.deny.human_above={deny}: allow is checked first, so the deny tier would ` +
		`never fire`,

	// main.go: flag help
	"cmd.boot.flag.data": `Data directory (default ~/.aquarius)`,
	"cmd.boot.flag.profile": `Choose a profile (overrides the root config.json pointer for ` +
		`this run; the profile must exist)`,
	"cmd.boot.flag.model":    `Override model.name`,
	"cmd.boot.flag.base_url": `Override model.base_url`,
	"cmd.boot.flag.log_level": `Run log level (debug | info | warn | error; ` +
		`defaults to ui.log_level)`,
	"cmd.boot.flag.log_format": `Run log format (text | json; this run only)`,
	"cmd.boot.flag.mode": `Run mode (full | server | ui | runtime; default full; ` +
		`only the full build accepts this key)`,
	"cmd.boot.flag.listen": `Server listen address (default 127.0.0.1:8765; ` +
		`loopback-only needs no token)`,
	"cmd.boot.flag.token": `Access token (required for non-loopback server ` +
		`listening; also used when a UI client connects; may also come from the ` +
		`AQUARIUS_TOKEN environment variable)`,
	"cmd.boot.flag.allow_no_token": `Explicitly allow non-loopback listening without a token ` +
		`(a configured -token is still enforced)`,
	"cmd.boot.flag.connect": `Remote server URL for the UI client ` +
		`(e.g. http://192.168.1.10:8765; omit to reuse the saved connection or open the connect window)`,
	"cmd.boot.flag.name":    `UI client device name shown in the server's online list and participants`,
	"cmd.boot.flag.version": `Print the version and exit`,
	"cmd.boot.flag.doctor": `Run the health check and exit (no UI, writes nothing; ` +
		`exit code 1 when an item fails)`,

	// main.go: role flag errors (fixed-role builds do not register -mode)
	"cmd.boot.err.mode_fixed":       `"-mode" is only available in the full build; this artifact is fixed to the {artifact} role (got {arg})`,
	"cmd.boot.err.mode_unknown":     `unknown run mode: {mode} (expected full, server, ui or runtime)`,
	"cmd.boot.err.connect_required": `not connected to a server (fill in the server address in the connect window, or pass -connect; a saved connection is reused next time)`,
	"cmd.boot.err.runtime_connect":  `the runtime role needs -connect with the server URL (for example -connect http://192.168.1.10:8765); a non-loopback server also needs the server token`,
	"cmd.boot.err.runtime_jobs":     `the runtime could not initialize its job manager`,
	"cmd.boot.err.runtime_identity": `the runtime could not initialize its identity`,
	"cmd.boot.err.runtime_exit":     `the runtime exited`,
	"cmd.boot.err.ui_needs_gui":     `the ui role needs a build with the GUI (this artifact is nogui and cannot open a window)`,

	// main.go / bootstrap_profile.go
	"cmd.boot.banner": `Aquarius — type /help for commands, /quit to exit; ` +
		`Ctrl+C cancels the current generation`,
	"cmd.boot.interrupted_delegates": `{n} delegation(s) were interrupted at last exit ` +
		`(recorded in their sessions)`,
	"cmd.boot.steer_retry": `Interrupted this step; retrying with the steering message`,

	"cmd.boot.err.home_dir":        `Cannot determine the home directory`,
	"cmd.boot.err.mkdir_data":      `Creating data directory {path}`,
	"cmd.boot.err.mkdir_profile":   `Creating profile directory {path}`,
	"cmd.boot.err.mkdir_sandbox":   `Creating privileged directory {path}`,
	"cmd.boot.err.mkdir_skills":    `Creating skill directory {path}`,
	"cmd.boot.err.secret_store":    `Setting up the local secret store`,
	"cmd.boot.err.write_config":    `Failed to generate the config`,
	"cmd.boot.err.read_new_config": `Reading the freshly generated config {path}`,
	"cmd.boot.err.read_config":     `Failed to read the config`,
	"cmd.boot.err.ui_kind":         `ui.kind="{kind}" supports only repl | tui | gui`,

	// profiles.go / config_io.go
	"cmd.profile.err.empty":           `The profile name cannot be empty`,
	"cmd.profile.err.whitespace":      `The profile name cannot start or end with whitespace: "{name}"`,
	"cmd.profile.err.invalid":         `Invalid profile name: "{name}"`,
	"cmd.profile.err.charset":         `The profile name cannot contain / \ : and must be at most 64 characters: "{name}"`,
	"cmd.profile.err.control":         `The profile name cannot contain control characters: "{name}"`,
	"cmd.profile.err.exists":          `Profile "{name}" already exists`,
	"cmd.profile.err.mkdir":           `Creating profile directory`,
	"cmd.profile.err.read_current":    `Reading the current profile config`,
	"cmd.profile.err.already_current": `Already running on profile "{name}"`,
	"cmd.profile.err.not_exist":       `Profile "{name}" does not exist (create a new one or copy the current one first)`,
	"cmd.profile.err.write_pointer":   `Writing the profile pointer {path}`,
	"cmd.profile.err.read_pointer":    `Reading the profile pointer {path}`,
	"cmd.profile.err.not_found":       `--profile {name} does not exist (available under profiles/: {available})`,

	// assemble_ports.go / assemble_ui.go / small files
	"cmd.asm.err.no_provider":       `No model provider is configured yet. Add one under Settings → Model (name, endpoint, key, model) and the chat will work`,
	"cmd.asm.err.no_key":            `Provider "{provider}" has no usable key`,
	"cmd.asm.err.fallback_missing":  `model.fallback references provider "{provider}", which does not exist`,
	"cmd.asm.key.rotated":           `Key {from} was rate limited or ran out of quota; using {to} this round`,
	"cmd.asm.key.exhausted":         `All keys of {provider} are cooling down; earliest recovery at {time}`,
	"cmd.asm.name.asr":              `Speech recognition`,
	"cmd.asm.name.tts":              `Speech synthesis`,
	"cmd.asm.err.skill_installer":   `Skill installer`,
	"cmd.asm.err.characters_dir":    `Character card directory`,
	"cmd.asm.err.no_job_table":      `The task table is not ready yet`,
	"cmd.asm.err.no_delegate_table": `The delegation table is not ready yet`,
	"cmd.asm.notice.truncate": `Hard-limit truncation: context over budget, ` +
		`dropped the {n} oldest messages`,
	"cmd.asm.notice.fallback": `Model service {from} had a network error; ` +
		`fell back to {to} for this round`,

	"cmd.asm.err.voice_input_unwired": `Voice input is not wired up`,
	"cmd.asm.err.voice_preview_unconfigured": `Speech synthesis is not configured: ` +
		`pick a service and model on the Voice page (takes effect after restart)`,
	"cmd.asm.err.voice_player_unwired": `Voice playback is not wired up`,
	"cmd.asm.err.read_synth_audio":     `Reading the synthesized audio`,

	"cmd.asm.err.mkdir_memory":       `Creating memory directory`,
	"cmd.asm.err.create_memory_file": `Creating memory file {path}`,
	"cmd.asm.err.run_editor":         `Running editor {editor}`,

	"cmd.asm.err.list_sessions": `Listing sessions`,
	"cmd.asm.err.load_session":  `Loading session {id}`,

	"cmd.asm.mcp.param_name": `Arguments`,
	"cmd.asm.mcp.param_desc": `Arguments for this prompt, in the order the server declares`,

	"cmd.asm.err.output_deliver": `Output adapter {name}`,

	"cmd.asm.err.write_back_config": `Write back config`,
	"cmd.asm.err.env_unset":         `Environment variable {name} is not set (the config's api_key refers to it)`,
}
