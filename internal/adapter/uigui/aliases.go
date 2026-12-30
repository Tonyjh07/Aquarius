package uigui

// 契约类型已挪到 internal/port/uiapi：这里保留同名别名，渲染代码与测试不用改名字。

import "github.com/Tonyjh07/Aquarius/internal/port/uiapi"

type BuiltinModuleView = uiapi.BuiltinModuleView
type BuiltinToolState = uiapi.BuiltinToolState
type CharacterState = uiapi.CharacterState
type CharactersSnapshot = uiapi.CharactersSnapshot
type ConnectOutcome = uiapi.ConnectOutcome
type ConnectRequest = uiapi.ConnectRequest
type ConnectionAdmin = uiapi.ConnectionAdmin
type ConnectionSnapshot = uiapi.ConnectionSnapshot
type DataDirAdmin = uiapi.DataDirAdmin
type DelegateAdmin = uiapi.DelegateAdmin
type DelegateLimitsPatch = uiapi.DelegateLimitsPatch
type DelegateAgentState = uiapi.DelegateAgentState
type DelegatePanel = uiapi.DelegatePanel
type DelegateProbe = uiapi.DelegateProbe
type DelegateSnapshot = uiapi.DelegateSnapshot
type DirRule = uiapi.DirRule
type EffortSwitcher = uiapi.EffortSwitcher
type FallbackLink = uiapi.FallbackLink
type JobsPanel = uiapi.JobsPanel
type LevelSwitcher = uiapi.LevelSwitcher
type MCPAdmin = uiapi.MCPAdmin
type MemoryOptions = uiapi.MemoryOptions
type ModeSwitcher = uiapi.ModeSwitcher
type PluginAdmin = uiapi.PluginAdmin
type PluginState = uiapi.PluginState

// PluginDependency 插件依赖项的界面投影。
type PluginDependency = uiapi.PluginDependency
type PluginToolState = uiapi.PluginToolState
type ProbeOutcome = uiapi.ProbeOutcome
type BackupConversationView = uiapi.BackupConversationView
type BackupManager = uiapi.BackupManager
type BackupOptionsView = uiapi.BackupOptionsView
type BackupRestoreInput = uiapi.BackupRestoreInput
type BackupRestoreProbeResult = uiapi.BackupRestoreProbeResult
type BackupRestoreReceiptView = uiapi.BackupRestoreReceiptView
type BackupRestoreRequest = uiapi.BackupRestoreRequest
type BackupRestoreState = uiapi.BackupRestoreState
type BackupScheduleView = uiapi.BackupScheduleView
type BackupSkippedView = uiapi.BackupSkippedView
type BackupSnapshot = uiapi.BackupSnapshot
type BackupSnapshotView = uiapi.BackupSnapshotView
type BackupTargetInput = uiapi.BackupTargetInput
type BackupTargetStatusView = uiapi.BackupTargetStatusView
type BackupTargetView = uiapi.BackupTargetView
type PresetDeleteResult = uiapi.PresetDeleteResult
type PresetView = uiapi.PresetView
type PresetsAdmin = uiapi.PresetsAdmin
type PresetsSnapshot = uiapi.PresetsSnapshot
type ProfilesManager = uiapi.ProfilesManager
type ProfilesSnapshot = uiapi.ProfilesSnapshot
type PromptModuleView = uiapi.PromptModuleView
type ProviderChoice = uiapi.ProviderChoice
type ProviderKeyPatch = uiapi.ProviderKeyPatch
type ProviderKeySnapshot = uiapi.ProviderKeySnapshot
type ProviderManager = uiapi.ProviderManager
type ProviderModelPatch = uiapi.ProviderModelPatch
type ProviderModelSnapshot = uiapi.ProviderModelSnapshot
type ProviderPatch = uiapi.ProviderPatch
type ProviderSnapshot = uiapi.ProviderSnapshot
type SecretEntry = uiapi.SecretEntry
type SecretsAdmin = uiapi.SecretsAdmin
type SecretsImportResult = uiapi.SecretsImportResult
type SecretsSnapshot = uiapi.SecretsSnapshot
type ServerDraft = uiapi.ServerDraft
type ServerProbe = uiapi.ServerProbe
type SessionSettingsAdmin = uiapi.SessionSettingsAdmin
type SessionSettingsPatch = uiapi.SessionSettingsPatch
type SessionSettingsView = uiapi.SessionSettingsView
type SettingsPatch = uiapi.SettingsPatch
type SettingsSnapshot = uiapi.SettingsSnapshot
type SetupRequest = uiapi.SetupRequest
type SkillDir = uiapi.SkillDir
type SkillState = uiapi.SkillState
type SkillsAdmin = uiapi.SkillsAdmin
type SkillsSnapshot = uiapi.SkillsSnapshot
type Status = uiapi.Status
type TaskAdmin = uiapi.TaskAdmin
type TaskAdminSnapshot = uiapi.TaskAdminSnapshot
type TaskDraft = uiapi.TaskDraft
type TaskEditView = uiapi.TaskEditView
type TaskEntryView = uiapi.TaskEntryView
type TaskTriggerDraft = uiapi.TaskTriggerDraft
type TaskTriggerView = uiapi.TaskTriggerView
type SignalAdmin = uiapi.SignalAdmin
type SignalAdminSnapshot = uiapi.SignalAdminSnapshot
type SignalRecordView = uiapi.SignalRecordView
type SignalDeadLetterView = uiapi.SignalDeadLetterView
type ToolsAdmin = uiapi.ToolsAdmin
type ToolsSnapshot = uiapi.ToolsSnapshot
type UpdateManager = uiapi.UpdateManager
type UpdateState = uiapi.UpdateState
type InstallState = uiapi.InstallState
type WebProviderPatch = uiapi.WebProviderPatch
type WebProviderView = uiapi.WebProviderView
type WelcomeManager = uiapi.WelcomeManager
type WelcomePatch = uiapi.WelcomePatch
type WelcomeSnapshot = uiapi.WelcomeSnapshot
type PromptTemplatePatch = uiapi.PromptTemplatePatch
type SetupOutcome = uiapi.SetupOutcome

const (
	SetupCancelled = uiapi.SetupCancelled
	SetupDone      = uiapi.SetupDone
)
