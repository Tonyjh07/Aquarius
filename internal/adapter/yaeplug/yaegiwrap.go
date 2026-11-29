// yaegiwrap.go pluginapi 的 yaegi 接口包装表——由 `yaegi extract` 从 pluginapi/v1
// 生成（D357 / dynamic-plugin-design.md §3）。插件实例的供给面要以二元接口穿出解释
// 边界，yaegi 生成包装靠表里的 _X 类型（接口名带下划线前缀）；symbols.go 只取这些
// _X 条目，其余符号以 pluginapi.Exports() 为权威面。
//
// 本文件是生成物（上一行 DO NOT EDIT 约定照旧）：pluginapi 契约变更后整文件重生成，
// 不手改。生成办法：用临时 go 程序调 github.com/traefik/yaegi/extract 的
// Extractor{Dest: "yaeplug"}.Extract("github.com/Tonyjh07/Aquarius/pluginapi", ...)，
// 输出按本文件的形状适配（包名、Symbols 改名、去 Exports 自引用、表尾逗号）。
// 放在 adapter/yaeplug 而不进 pluginapi：冻结模块不背生成代码，包装类型随解释器
// 依赖走。

package yaeplug

import (
	"context"
	"github.com/Tonyjh07/Aquarius/pluginapi"
	"go/constant"
	"go/token"
	"io"
	"reflect"
)

var pluginAPIWrappers = map[string]map[string]reflect.Value{
	"github.com/Tonyjh07/Aquarius/pluginapi/pluginapi": {
		// function, constant and variable definitions
		"APIVersion":        reflect.ValueOf(constant.MakeFromLiteral("1", token.INT, 0)),
		"CapReasoning":      reflect.ValueOf(constant.MakeFromLiteral("\"reasoning\"", token.STRING, 0)),
		"CapTools":          reflect.ValueOf(constant.MakeFromLiteral("\"tools\"", token.STRING, 0)),
		"CapVision":         reflect.ValueOf(constant.MakeFromLiteral("\"vision\"", token.STRING, 0)),
		"FieldNumber":       reflect.ValueOf(pluginapi.FieldNumber),
		"FieldSelect":       reflect.ValueOf(pluginapi.FieldSelect),
		"FieldSwitch":       reflect.ValueOf(pluginapi.FieldSwitch),
		"FieldText":         reflect.ValueOf(pluginapi.FieldText),
		"FieldTextarea":     reflect.ValueOf(pluginapi.FieldTextarea),
		"FrontendGUI":       reflect.ValueOf(constant.MakeFromLiteral("\"gui\"", token.STRING, 0)),
		"FrontendREPL":      reflect.ValueOf(constant.MakeFromLiteral("\"repl\"", token.STRING, 0)),
		"FrontendTUI":       reflect.ValueOf(constant.MakeFromLiteral("\"tui\"", token.STRING, 0)),
		"LogDebug":          reflect.ValueOf(pluginapi.LogDebug),
		"LogError":          reflect.ValueOf(pluginapi.LogError),
		"LogInfo":           reflect.ValueOf(pluginapi.LogInfo),
		"LogWarn":           reflect.ValueOf(pluginapi.LogWarn),
		"MaxAttachments":    reflect.ValueOf(constant.MakeFromLiteral("8", token.INT, 0)),
		"MaxImageBytes":     reflect.ValueOf(constant.MakeFromLiteral("20971520", token.INT, 0)),
		"NodeButtons":       reflect.ValueOf(pluginapi.NodeButtons),
		"NodeForm":          reflect.ValueOf(pluginapi.NodeForm),
		"NodeKV":            reflect.ValueOf(pluginapi.NodeKV),
		"NodeList":          reflect.ValueOf(pluginapi.NodeList),
		"NodeMarkdown":      reflect.ValueOf(pluginapi.NodeMarkdown),
		"NodeTable":         reflect.ValueOf(pluginapi.NodeTable),
		"NodeText":          reflect.ValueOf(pluginapi.NodeText),
		"OpRead":            reflect.ValueOf(pluginapi.OpRead),
		"OpWrite":           reflect.ValueOf(pluginapi.OpWrite),
		"ParamChoice":       reflect.ValueOf(pluginapi.ParamChoice),
		"ParamFlag":         reflect.ValueOf(pluginapi.ParamFlag),
		"ParamText":         reflect.ValueOf(pluginapi.ParamText),
		"PartAudio":         reflect.ValueOf(pluginapi.PartAudio),
		"PartDoc":           reflect.ValueOf(pluginapi.PartDoc),
		"PartImage":         reflect.ValueOf(pluginapi.PartImage),
		"PartServer":        reflect.ValueOf(pluginapi.PartServer),
		"PartText":          reflect.ValueOf(pluginapi.PartText),
		"PartThinking":      reflect.ValueOf(pluginapi.PartThinking),
		"ProbeInconclusive": reflect.ValueOf(pluginapi.ProbeInconclusive),
		"ProbeSupported":    reflect.ValueOf(pluginapi.ProbeSupported),
		"ProbeUnsupported":  reflect.ValueOf(pluginapi.ProbeUnsupported),
		"PromptAssistant":   reflect.ValueOf(pluginapi.PromptAssistant),
		"PromptFile":        reflect.ValueOf(pluginapi.PromptFile),
		"PromptImage":       reflect.ValueOf(pluginapi.PromptImage),
		"PromptSystem":      reflect.ValueOf(pluginapi.PromptSystem),
		"PromptText":        reflect.ValueOf(pluginapi.PromptText),
		"PromptTool":        reflect.ValueOf(pluginapi.PromptTool),
		"PromptUser":        reflect.ValueOf(pluginapi.PromptUser),
		"RiskConfirm":       reflect.ValueOf(pluginapi.RiskConfirm),
		"RiskSafe":          reflect.ValueOf(pluginapi.RiskSafe),
		"SessionFrom":       reflect.ValueOf(pluginapi.SessionFrom),
		"SettingsInline":    reflect.ValueOf(pluginapi.SettingsInline),
		"SettingsPage":      reflect.ValueOf(pluginapi.SettingsPage),
		"ToolNameMaxLen":    reflect.ValueOf(constant.MakeFromLiteral("64", token.INT, 0)),
		"ValidToolName":     reflect.ValueOf(pluginapi.ValidToolName),
		"WithSession":       reflect.ValueOf(pluginapi.WithSession),

		// type definitions
		"Action":                  reflect.ValueOf((*pluginapi.Action)(nil)),
		"Attachment":              reflect.ValueOf((*pluginapi.Attachment)(nil)),
		"BlobRef":                 reflect.ValueOf((*pluginapi.BlobRef)(nil)),
		"BlobStore":               reflect.ValueOf((*pluginapi.BlobStore)(nil)),
		"CommandParam":            reflect.ValueOf((*pluginapi.CommandParam)(nil)),
		"CommandProvider":         reflect.ValueOf((*pluginapi.CommandProvider)(nil)),
		"CommandSpec":             reflect.ValueOf((*pluginapi.CommandSpec)(nil)),
		"ConfirmAnswer":           reflect.ValueOf((*pluginapi.ConfirmAnswer)(nil)),
		"ConfirmRequest":          reflect.ValueOf((*pluginapi.ConfirmRequest)(nil)),
		"Delta":                   reflect.ValueOf((*pluginapi.Delta)(nil)),
		"Describer":               reflect.ValueOf((*pluginapi.Describer)(nil)),
		"FaceSet":                 reflect.ValueOf((*pluginapi.FaceSet)(nil)),
		"Factory":                 reflect.ValueOf((*pluginapi.Factory)(nil)),
		"FieldKind":               reflect.ValueOf((*pluginapi.FieldKind)(nil)),
		"FormField":               reflect.ValueOf((*pluginapi.FormField)(nil)),
		"GenerateRequest":         reflect.ValueOf((*pluginapi.GenerateRequest)(nil)),
		"Host":                    reflect.ValueOf((*pluginapi.Host)(nil)),
		"ImageRef":                reflect.ValueOf((*pluginapi.ImageRef)(nil)),
		"IngestReport":            reflect.ValueOf((*pluginapi.IngestReport)(nil)),
		"Ingestor":                reflect.ValueOf((*pluginapi.Ingestor)(nil)),
		"Instance":                reflect.ValueOf((*pluginapi.Instance)(nil)),
		"LanguageModel":           reflect.ValueOf((*pluginapi.LanguageModel)(nil)),
		"LegacyGlobalMemory":      reflect.ValueOf((*pluginapi.LegacyGlobalMemory)(nil)),
		"LegacyMemoryHost":        reflect.ValueOf((*pluginapi.LegacyMemoryHost)(nil)),
		"LegacyMemorySnapshot":    reflect.ValueOf((*pluginapi.LegacyMemorySnapshot)(nil)),
		"LegacySessionMemory":     reflect.ValueOf((*pluginapi.LegacySessionMemory)(nil)),
		"LogLevel":                reflect.ValueOf((*pluginapi.LogLevel)(nil)),
		"Logger":                  reflect.ValueOf((*pluginapi.Logger)(nil)),
		"Manifest":                reflect.ValueOf((*pluginapi.Manifest)(nil)),
		"Memory":                  reflect.ValueOf((*pluginapi.Memory)(nil)),
		"MemoryContext":           reflect.ValueOf((*pluginapi.MemoryContext)(nil)),
		"MemoryRequest":           reflect.ValueOf((*pluginapi.MemoryRequest)(nil)),
		"ModelCaps":               reflect.ValueOf((*pluginapi.ModelCaps)(nil)),
		"ModelInfo":               reflect.ValueOf((*pluginapi.ModelInfo)(nil)),
		"Node":                    reflect.ValueOf((*pluginapi.Node)(nil)),
		"NodeKind":                reflect.ValueOf((*pluginapi.NodeKind)(nil)),
		"NoticePoster":            reflect.ValueOf((*pluginapi.NoticePoster)(nil)),
		"Op":                      reflect.ValueOf((*pluginapi.Op)(nil)),
		"OutputAdapter":           reflect.ValueOf((*pluginapi.OutputAdapter)(nil)),
		"OutputRequest":           reflect.ValueOf((*pluginapi.OutputRequest)(nil)),
		"ParamKind":               reflect.ValueOf((*pluginapi.ParamKind)(nil)),
		"Part":                    reflect.ValueOf((*pluginapi.Part)(nil)),
		"PartKind":                reflect.ValueOf((*pluginapi.PartKind)(nil)),
		"ProbeResult":             reflect.ValueOf((*pluginapi.ProbeResult)(nil)),
		"ProbeVerdict":            reflect.ValueOf((*pluginapi.ProbeVerdict)(nil)),
		"Prober":                  reflect.ValueOf((*pluginapi.Prober)(nil)),
		"PromptKind":              reflect.ValueOf((*pluginapi.PromptKind)(nil)),
		"PromptMessage":           reflect.ValueOf((*pluginapi.PromptMessage)(nil)),
		"PromptPart":              reflect.ValueOf((*pluginapi.PromptPart)(nil)),
		"PromptRole":              reflect.ValueOf((*pluginapi.PromptRole)(nil)),
		"RawInput":                reflect.ValueOf((*pluginapi.RawInput)(nil)),
		"Risk":                    reflect.ValueOf((*pluginapi.Risk)(nil)),
		"Sampling":                reflect.ValueOf((*pluginapi.Sampling)(nil)),
		"SecretProvider":          reflect.ValueOf((*pluginapi.SecretProvider)(nil)),
		"SecretResolver":          reflect.ValueOf((*pluginapi.SecretResolver)(nil)),
		"ServerBlock":             reflect.ValueOf((*pluginapi.ServerBlock)(nil)),
		"SettingsPatch":           reflect.ValueOf((*pluginapi.SettingsPatch)(nil)),
		"SettingsPlacement":       reflect.ValueOf((*pluginapi.SettingsPlacement)(nil)),
		"SettingsRow":             reflect.ValueOf((*pluginapi.SettingsRow)(nil)),
		"SettingsSection":         reflect.ValueOf((*pluginapi.SettingsSection)(nil)),
		"SettingsSectionProvider": reflect.ValueOf((*pluginapi.SettingsSectionProvider)(nil)),
		"SpeechRequest":           reflect.ValueOf((*pluginapi.SpeechRequest)(nil)),
		"SpeechSegment":           reflect.ValueOf((*pluginapi.SpeechSegment)(nil)),
		"SpeechSegmenter":         reflect.ValueOf((*pluginapi.SpeechSegmenter)(nil)),
		"Stream":                  reflect.ValueOf((*pluginapi.Stream)(nil)),
		"Synthesizer":             reflect.ValueOf((*pluginapi.Synthesizer)(nil)),
		"TableSpec":               reflect.ValueOf((*pluginapi.TableSpec)(nil)),
		"ThemeTokens":             reflect.ValueOf((*pluginapi.ThemeTokens)(nil)),
		"TokenBudget":             reflect.ValueOf((*pluginapi.TokenBudget)(nil)),
		"TokenCounter":            reflect.ValueOf((*pluginapi.TokenCounter)(nil)),
		"ToolCall":                reflect.ValueOf((*pluginapi.ToolCall)(nil)),
		"ToolCallDelta":           reflect.ValueOf((*pluginapi.ToolCallDelta)(nil)),
		"ToolProvider":            reflect.ValueOf((*pluginapi.ToolProvider)(nil)),
		"ToolResult":              reflect.ValueOf((*pluginapi.ToolResult)(nil)),
		"ToolSpec":                reflect.ValueOf((*pluginapi.ToolSpec)(nil)),
		"Transcriber":             reflect.ValueOf((*pluginapi.Transcriber)(nil)),
		"UIEnviron":               reflect.ValueOf((*pluginapi.UIEnviron)(nil)),
		"UIEnvironment":           reflect.ValueOf((*pluginapi.UIEnvironment)(nil)),
		"Usage":                   reflect.ValueOf((*pluginapi.Usage)(nil)),
		"ViewAction":              reflect.ValueOf((*pluginapi.ViewAction)(nil)),
		"ViewProvider":            reflect.ValueOf((*pluginapi.ViewProvider)(nil)),
		"ViewSpec":                reflect.ValueOf((*pluginapi.ViewSpec)(nil)),
		"WindowSpec":              reflect.ValueOf((*pluginapi.WindowSpec)(nil)),

		// interface wrapper definitions
		"_BlobStore":               reflect.ValueOf((*_github_com_Tonyjh07_Aquarius_pluginapi_BlobStore)(nil)),
		"_CommandProvider":         reflect.ValueOf((*_github_com_Tonyjh07_Aquarius_pluginapi_CommandProvider)(nil)),
		"_Describer":               reflect.ValueOf((*_github_com_Tonyjh07_Aquarius_pluginapi_Describer)(nil)),
		"_Factory":                 reflect.ValueOf((*_github_com_Tonyjh07_Aquarius_pluginapi_Factory)(nil)),
		"_Host":                    reflect.ValueOf((*_github_com_Tonyjh07_Aquarius_pluginapi_Host)(nil)),
		"_Ingestor":                reflect.ValueOf((*_github_com_Tonyjh07_Aquarius_pluginapi_Ingestor)(nil)),
		"_Instance":                reflect.ValueOf((*_github_com_Tonyjh07_Aquarius_pluginapi_Instance)(nil)),
		"_LanguageModel":           reflect.ValueOf((*_github_com_Tonyjh07_Aquarius_pluginapi_LanguageModel)(nil)),
		"_LegacyMemoryHost":        reflect.ValueOf((*_github_com_Tonyjh07_Aquarius_pluginapi_LegacyMemoryHost)(nil)),
		"_Logger":                  reflect.ValueOf((*_github_com_Tonyjh07_Aquarius_pluginapi_Logger)(nil)),
		"_Memory":                  reflect.ValueOf((*_github_com_Tonyjh07_Aquarius_pluginapi_Memory)(nil)),
		"_NoticePoster":            reflect.ValueOf((*_github_com_Tonyjh07_Aquarius_pluginapi_NoticePoster)(nil)),
		"_OutputAdapter":           reflect.ValueOf((*_github_com_Tonyjh07_Aquarius_pluginapi_OutputAdapter)(nil)),
		"_Prober":                  reflect.ValueOf((*_github_com_Tonyjh07_Aquarius_pluginapi_Prober)(nil)),
		"_SecretProvider":          reflect.ValueOf((*_github_com_Tonyjh07_Aquarius_pluginapi_SecretProvider)(nil)),
		"_SecretResolver":          reflect.ValueOf((*_github_com_Tonyjh07_Aquarius_pluginapi_SecretResolver)(nil)),
		"_SettingsSectionProvider": reflect.ValueOf((*_github_com_Tonyjh07_Aquarius_pluginapi_SettingsSectionProvider)(nil)),
		"_SpeechSegmenter":         reflect.ValueOf((*_github_com_Tonyjh07_Aquarius_pluginapi_SpeechSegmenter)(nil)),
		"_Stream":                  reflect.ValueOf((*_github_com_Tonyjh07_Aquarius_pluginapi_Stream)(nil)),
		"_Synthesizer":             reflect.ValueOf((*_github_com_Tonyjh07_Aquarius_pluginapi_Synthesizer)(nil)),
		"_TokenCounter":            reflect.ValueOf((*_github_com_Tonyjh07_Aquarius_pluginapi_TokenCounter)(nil)),
		"_ToolProvider":            reflect.ValueOf((*_github_com_Tonyjh07_Aquarius_pluginapi_ToolProvider)(nil)),
		"_Transcriber":             reflect.ValueOf((*_github_com_Tonyjh07_Aquarius_pluginapi_Transcriber)(nil)),
		"_UIEnviron":               reflect.ValueOf((*_github_com_Tonyjh07_Aquarius_pluginapi_UIEnviron)(nil)),
		"_ViewProvider":            reflect.ValueOf((*_github_com_Tonyjh07_Aquarius_pluginapi_ViewProvider)(nil)),
	},
}

// _github_com_Tonyjh07_Aquarius_pluginapi_BlobStore is an interface wrapper for BlobStore type
type _github_com_Tonyjh07_Aquarius_pluginapi_BlobStore struct {
	IValue interface{}
	WGet   func(ctx context.Context, ref pluginapi.BlobRef) (io.ReadCloser, error)
	WPut   func(ctx context.Context, r io.Reader, mime string, name string) (pluginapi.BlobRef, error)
	WStat  func(ctx context.Context, ref pluginapi.BlobRef) (bool, error)
}

func (W _github_com_Tonyjh07_Aquarius_pluginapi_BlobStore) Get(ctx context.Context, ref pluginapi.BlobRef) (io.ReadCloser, error) {
	return W.WGet(ctx, ref)
}
func (W _github_com_Tonyjh07_Aquarius_pluginapi_BlobStore) Put(ctx context.Context, r io.Reader, mime string, name string) (pluginapi.BlobRef, error) {
	return W.WPut(ctx, r, mime, name)
}
func (W _github_com_Tonyjh07_Aquarius_pluginapi_BlobStore) Stat(ctx context.Context, ref pluginapi.BlobRef) (bool, error) {
	return W.WStat(ctx, ref)
}

// _github_com_Tonyjh07_Aquarius_pluginapi_CommandProvider is an interface wrapper for CommandProvider type
type _github_com_Tonyjh07_Aquarius_pluginapi_CommandProvider struct {
	IValue    interface{}
	WCommands func() []pluginapi.CommandSpec
	WRun      func(ctx context.Context, name string, args []string) (string, error)
}

func (W _github_com_Tonyjh07_Aquarius_pluginapi_CommandProvider) Commands() []pluginapi.CommandSpec {
	return W.WCommands()
}
func (W _github_com_Tonyjh07_Aquarius_pluginapi_CommandProvider) Run(ctx context.Context, name string, args []string) (string, error) {
	return W.WRun(ctx, name, args)
}

// _github_com_Tonyjh07_Aquarius_pluginapi_Describer is an interface wrapper for Describer type
type _github_com_Tonyjh07_Aquarius_pluginapi_Describer struct {
	IValue    interface{}
	WDescribe func(call pluginapi.ToolCall) string
}

func (W _github_com_Tonyjh07_Aquarius_pluginapi_Describer) Describe(call pluginapi.ToolCall) string {
	return W.WDescribe(call)
}

// _github_com_Tonyjh07_Aquarius_pluginapi_Factory is an interface wrapper for Factory type
type _github_com_Tonyjh07_Aquarius_pluginapi_Factory struct {
	IValue    interface{}
	WCreate   func(h pluginapi.Host) (pluginapi.Instance, error)
	WManifest func() pluginapi.Manifest
}

func (W _github_com_Tonyjh07_Aquarius_pluginapi_Factory) Create(h pluginapi.Host) (pluginapi.Instance, error) {
	return W.WCreate(h)
}
func (W _github_com_Tonyjh07_Aquarius_pluginapi_Factory) Manifest() pluginapi.Manifest {
	return W.WManifest()
}

// _github_com_Tonyjh07_Aquarius_pluginapi_Host is an interface wrapper for Host type
type _github_com_Tonyjh07_Aquarius_pluginapi_Host struct {
	IValue   interface{}
	WBlobs   func() pluginapi.BlobStore
	WConfirm func(ctx context.Context, req pluginapi.ConfirmRequest) (pluginapi.ConfirmAnswer, error)
	WDataDir func() string
	WLocale  func() string
	WLogger  func() pluginapi.Logger
	WNotify  func(level string, text string)
	WSecrets func() pluginapi.SecretResolver
	WWorkDir func() string
}

func (W _github_com_Tonyjh07_Aquarius_pluginapi_Host) Blobs() pluginapi.BlobStore { return W.WBlobs() }
func (W _github_com_Tonyjh07_Aquarius_pluginapi_Host) Confirm(ctx context.Context, req pluginapi.ConfirmRequest) (pluginapi.ConfirmAnswer, error) {
	return W.WConfirm(ctx, req)
}
func (W _github_com_Tonyjh07_Aquarius_pluginapi_Host) DataDir() string          { return W.WDataDir() }
func (W _github_com_Tonyjh07_Aquarius_pluginapi_Host) Locale() string           { return W.WLocale() }
func (W _github_com_Tonyjh07_Aquarius_pluginapi_Host) Logger() pluginapi.Logger { return W.WLogger() }
func (W _github_com_Tonyjh07_Aquarius_pluginapi_Host) Notify(level string, text string) {
	W.WNotify(level, text)
}
func (W _github_com_Tonyjh07_Aquarius_pluginapi_Host) Secrets() pluginapi.SecretResolver {
	return W.WSecrets()
}
func (W _github_com_Tonyjh07_Aquarius_pluginapi_Host) WorkDir() string { return W.WWorkDir() }

// _github_com_Tonyjh07_Aquarius_pluginapi_Ingestor is an interface wrapper for Ingestor type
type _github_com_Tonyjh07_Aquarius_pluginapi_Ingestor struct {
	IValue   interface{}
	WAccepts func(raw pluginapi.RawInput) bool
	WIngest  func(ctx context.Context, raw pluginapi.RawInput) (pluginapi.IngestReport, error)
}

func (W _github_com_Tonyjh07_Aquarius_pluginapi_Ingestor) Accepts(raw pluginapi.RawInput) bool {
	return W.WAccepts(raw)
}
func (W _github_com_Tonyjh07_Aquarius_pluginapi_Ingestor) Ingest(ctx context.Context, raw pluginapi.RawInput) (pluginapi.IngestReport, error) {
	return W.WIngest(ctx, raw)
}

// _github_com_Tonyjh07_Aquarius_pluginapi_Instance is an interface wrapper for Instance type
type _github_com_Tonyjh07_Aquarius_pluginapi_Instance struct {
	IValue    interface{}
	WShutdown func(ctx context.Context) error
	WStart    func() error
}

func (W _github_com_Tonyjh07_Aquarius_pluginapi_Instance) Shutdown(ctx context.Context) error {
	return W.WShutdown(ctx)
}
func (W _github_com_Tonyjh07_Aquarius_pluginapi_Instance) Start() error { return W.WStart() }

// _github_com_Tonyjh07_Aquarius_pluginapi_LanguageModel is an interface wrapper for LanguageModel type
type _github_com_Tonyjh07_Aquarius_pluginapi_LanguageModel struct {
	IValue    interface{}
	WGenerate func(ctx context.Context, req pluginapi.GenerateRequest) (pluginapi.Stream, error)
	WModels   func(ctx context.Context) ([]pluginapi.ModelInfo, error)
}

func (W _github_com_Tonyjh07_Aquarius_pluginapi_LanguageModel) Generate(ctx context.Context, req pluginapi.GenerateRequest) (pluginapi.Stream, error) {
	return W.WGenerate(ctx, req)
}
func (W _github_com_Tonyjh07_Aquarius_pluginapi_LanguageModel) Models(ctx context.Context) ([]pluginapi.ModelInfo, error) {
	return W.WModels(ctx)
}

// _github_com_Tonyjh07_Aquarius_pluginapi_LegacyMemoryHost is an interface wrapper for LegacyMemoryHost type
type _github_com_Tonyjh07_Aquarius_pluginapi_LegacyMemoryHost struct {
	IValue        interface{}
	WLegacyMemory func(ctx context.Context) (pluginapi.LegacyMemorySnapshot, error)
}

func (W _github_com_Tonyjh07_Aquarius_pluginapi_LegacyMemoryHost) LegacyMemory(ctx context.Context) (pluginapi.LegacyMemorySnapshot, error) {
	return W.WLegacyMemory(ctx)
}

// _github_com_Tonyjh07_Aquarius_pluginapi_Logger is an interface wrapper for Logger type
type _github_com_Tonyjh07_Aquarius_pluginapi_Logger struct {
	IValue interface{}
	WLog   func(level pluginapi.LogLevel, event string, act string, kv ...any)
}

func (W _github_com_Tonyjh07_Aquarius_pluginapi_Logger) Log(level pluginapi.LogLevel, event string, act string, kv ...any) {
	W.WLog(level, event, act, kv...)
}

// _github_com_Tonyjh07_Aquarius_pluginapi_Memory is an interface wrapper for Memory type
type _github_com_Tonyjh07_Aquarius_pluginapi_Memory struct {
	IValue  interface{}
	WRecall func(ctx context.Context, req pluginapi.MemoryRequest) (pluginapi.MemoryContext, error)
}

func (W _github_com_Tonyjh07_Aquarius_pluginapi_Memory) Recall(ctx context.Context, req pluginapi.MemoryRequest) (pluginapi.MemoryContext, error) {
	return W.WRecall(ctx, req)
}

// _github_com_Tonyjh07_Aquarius_pluginapi_NoticePoster is an interface wrapper for NoticePoster type
type _github_com_Tonyjh07_Aquarius_pluginapi_NoticePoster struct {
	IValue      interface{}
	WPostNotice func(level string, text string)
}

func (W _github_com_Tonyjh07_Aquarius_pluginapi_NoticePoster) PostNotice(level string, text string) {
	W.WPostNotice(level, text)
}

// _github_com_Tonyjh07_Aquarius_pluginapi_OutputAdapter is an interface wrapper for OutputAdapter type
type _github_com_Tonyjh07_Aquarius_pluginapi_OutputAdapter struct {
	IValue   interface{}
	WDeliver func(ctx context.Context, req pluginapi.OutputRequest) error
	WName    func() string
}

func (W _github_com_Tonyjh07_Aquarius_pluginapi_OutputAdapter) Deliver(ctx context.Context, req pluginapi.OutputRequest) error {
	return W.WDeliver(ctx, req)
}
func (W _github_com_Tonyjh07_Aquarius_pluginapi_OutputAdapter) Name() string { return W.WName() }

// _github_com_Tonyjh07_Aquarius_pluginapi_Prober is an interface wrapper for Prober type
type _github_com_Tonyjh07_Aquarius_pluginapi_Prober struct {
	IValue interface{}
	WProbe func(ctx context.Context, model string, capability string) (pluginapi.ProbeResult, error)
}

func (W _github_com_Tonyjh07_Aquarius_pluginapi_Prober) Probe(ctx context.Context, model string, capability string) (pluginapi.ProbeResult, error) {
	return W.WProbe(ctx, model, capability)
}

// _github_com_Tonyjh07_Aquarius_pluginapi_SecretProvider is an interface wrapper for SecretProvider type
type _github_com_Tonyjh07_Aquarius_pluginapi_SecretProvider struct {
	IValue interface{}
	WGet   func(ctx context.Context, name string) (string, error)
}

func (W _github_com_Tonyjh07_Aquarius_pluginapi_SecretProvider) Get(ctx context.Context, name string) (string, error) {
	return W.WGet(ctx, name)
}

// _github_com_Tonyjh07_Aquarius_pluginapi_SecretResolver is an interface wrapper for SecretResolver type
type _github_com_Tonyjh07_Aquarius_pluginapi_SecretResolver struct {
	IValue   interface{}
	WResolve func(ctx context.Context, name string) (string, error)
}

func (W _github_com_Tonyjh07_Aquarius_pluginapi_SecretResolver) Resolve(ctx context.Context, name string) (string, error) {
	return W.WResolve(ctx, name)
}

// _github_com_Tonyjh07_Aquarius_pluginapi_SettingsSectionProvider is an interface wrapper for SettingsSectionProvider type
type _github_com_Tonyjh07_Aquarius_pluginapi_SettingsSectionProvider struct {
	IValue         interface{}
	WApplySettings func(ctx context.Context, patch pluginapi.SettingsPatch) error
	WSections      func() []pluginapi.SettingsSection
}

func (W _github_com_Tonyjh07_Aquarius_pluginapi_SettingsSectionProvider) ApplySettings(ctx context.Context, patch pluginapi.SettingsPatch) error {
	return W.WApplySettings(ctx, patch)
}
func (W _github_com_Tonyjh07_Aquarius_pluginapi_SettingsSectionProvider) Sections() []pluginapi.SettingsSection {
	return W.WSections()
}

// _github_com_Tonyjh07_Aquarius_pluginapi_SpeechSegmenter is an interface wrapper for SpeechSegmenter type
type _github_com_Tonyjh07_Aquarius_pluginapi_SpeechSegmenter struct {
	IValue interface{}
	WFeed  func(frame []byte) ([]pluginapi.SpeechSegment, error)
	WFlush func() ([]pluginapi.SpeechSegment, error)
}

func (W _github_com_Tonyjh07_Aquarius_pluginapi_SpeechSegmenter) Feed(frame []byte) ([]pluginapi.SpeechSegment, error) {
	return W.WFeed(frame)
}
func (W _github_com_Tonyjh07_Aquarius_pluginapi_SpeechSegmenter) Flush() ([]pluginapi.SpeechSegment, error) {
	return W.WFlush()
}

// _github_com_Tonyjh07_Aquarius_pluginapi_Stream is an interface wrapper for Stream type
type _github_com_Tonyjh07_Aquarius_pluginapi_Stream struct {
	IValue interface{}
	WClose func() error
	WRecv  func() (pluginapi.Delta, error)
}

func (W _github_com_Tonyjh07_Aquarius_pluginapi_Stream) Close() error { return W.WClose() }
func (W _github_com_Tonyjh07_Aquarius_pluginapi_Stream) Recv() (pluginapi.Delta, error) {
	return W.WRecv()
}

// _github_com_Tonyjh07_Aquarius_pluginapi_Synthesizer is an interface wrapper for Synthesizer type
type _github_com_Tonyjh07_Aquarius_pluginapi_Synthesizer struct {
	IValue      interface{}
	WSynthesize func(ctx context.Context, req pluginapi.SpeechRequest) (pluginapi.BlobRef, error)
}

func (W _github_com_Tonyjh07_Aquarius_pluginapi_Synthesizer) Synthesize(ctx context.Context, req pluginapi.SpeechRequest) (pluginapi.BlobRef, error) {
	return W.WSynthesize(ctx, req)
}

// _github_com_Tonyjh07_Aquarius_pluginapi_TokenCounter is an interface wrapper for TokenCounter type
type _github_com_Tonyjh07_Aquarius_pluginapi_TokenCounter struct {
	IValue       interface{}
	WCountTokens func(ctx context.Context, text string) (int, error)
}

func (W _github_com_Tonyjh07_Aquarius_pluginapi_TokenCounter) CountTokens(ctx context.Context, text string) (int, error) {
	return W.WCountTokens(ctx, text)
}

// _github_com_Tonyjh07_Aquarius_pluginapi_ToolProvider is an interface wrapper for ToolProvider type
type _github_com_Tonyjh07_Aquarius_pluginapi_ToolProvider struct {
	IValue   interface{}
	WExecute func(ctx context.Context, call pluginapi.ToolCall) (pluginapi.ToolResult, error)
	WTools   func(ctx context.Context) []pluginapi.ToolSpec
}

func (W _github_com_Tonyjh07_Aquarius_pluginapi_ToolProvider) Execute(ctx context.Context, call pluginapi.ToolCall) (pluginapi.ToolResult, error) {
	return W.WExecute(ctx, call)
}
func (W _github_com_Tonyjh07_Aquarius_pluginapi_ToolProvider) Tools(ctx context.Context) []pluginapi.ToolSpec {
	return W.WTools(ctx)
}

// _github_com_Tonyjh07_Aquarius_pluginapi_Transcriber is an interface wrapper for Transcriber type
type _github_com_Tonyjh07_Aquarius_pluginapi_Transcriber struct {
	IValue      interface{}
	WTranscribe func(ctx context.Context, audio pluginapi.BlobRef, lang string) (string, error)
}

func (W _github_com_Tonyjh07_Aquarius_pluginapi_Transcriber) Transcribe(ctx context.Context, audio pluginapi.BlobRef, lang string) (string, error) {
	return W.WTranscribe(ctx, audio, lang)
}

// _github_com_Tonyjh07_Aquarius_pluginapi_UIEnviron is an interface wrapper for UIEnviron type
type _github_com_Tonyjh07_Aquarius_pluginapi_UIEnviron struct {
	IValue   interface{}
	WEnviron func() pluginapi.UIEnvironment
}

func (W _github_com_Tonyjh07_Aquarius_pluginapi_UIEnviron) Environ() pluginapi.UIEnvironment {
	return W.WEnviron()
}

// _github_com_Tonyjh07_Aquarius_pluginapi_ViewProvider is an interface wrapper for ViewProvider type
type _github_com_Tonyjh07_Aquarius_pluginapi_ViewProvider struct {
	IValue    interface{}
	WOnAction func(ctx context.Context, act pluginapi.ViewAction) (pluginapi.Node, error)
	WRender   func(ctx context.Context, viewID string) (pluginapi.Node, error)
	WViews    func() []pluginapi.ViewSpec
}

func (W _github_com_Tonyjh07_Aquarius_pluginapi_ViewProvider) OnAction(ctx context.Context, act pluginapi.ViewAction) (pluginapi.Node, error) {
	return W.WOnAction(ctx, act)
}
func (W _github_com_Tonyjh07_Aquarius_pluginapi_ViewProvider) Render(ctx context.Context, viewID string) (pluginapi.Node, error) {
	return W.WRender(ctx, viewID)
}
func (W _github_com_Tonyjh07_Aquarius_pluginapi_ViewProvider) Views() []pluginapi.ViewSpec {
	return W.WViews()
}
