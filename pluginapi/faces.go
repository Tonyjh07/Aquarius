// faces.go FaceSet：Tier-3 动态插件的供给面集合（D357 / dynamic-plugin-design.md §5）。
//
// Tier-3 的入口函数返回它而不是裸 Instance。为什么需要这一层：宿主用 yaegi 进程内解释
// 装载插件源码，解释出的值只能在**静态赋值点**生成二元接口的包装——运行期 type
// assertion 与编译侧 reflect 都看不到解释类型的方法集。实例若只以 v1.Instance 穿过
// 解释边界，宿主就再也认不出它还实现了 ToolProvider 等其它面；让作者在返回处逐面赋值
// （`fs.Tool = i`），包装恰好在每个面上生成一次，宿主按字段直接取用。
//
// 本文件属于 v1 的新增面：字段只增不改（新字段加在末尾并注释零值语义），零值 = 该面
// 未提供，与 Manifest.Provides 的空值语义一致。编译期插件（Tier-1）不经过解释边界，
// 不受此文件影响。
package pluginapi

// FaceSet 动态插件入口函数的返回值：实例本体 + 各供给面。作者在自己的具体实例上做
// 字段赋值，实现了哪个面就赋哪个，没实现的保持 nil（宿主按 Manifest.Provides 校验
// 一致性：声明了面但字段为 nil、或赋了未声明的面，都拒载并报因）。
type FaceSet struct {
	// Instance 必填：插件实例本体，承载 Start/Shutdown 生命周期。nil = 拒载。
	Instance Instance
	// Tool 工具面。
	Tool ToolProvider
	// LLM 模型面（llm 链中一环）。
	LLM LanguageModel
	// Memory 记忆面（独占：同一时刻至多一个插件启用，D337）。
	Memory Memory
	// Ingest 摄取面（内置优先）。
	Ingest Ingestor
	// Output 输出面（扇出）。
	Output OutputAdapter
	// Transcribe 语音转写面（启用即接管，第一个赢）。
	Transcribe Transcriber
	// Synthesize 语音合成面（启用即接管，第一个赢）。
	Synthesize Synthesizer
	// Secrets 密钥兜底面（独占，第一个赢，D356）。
	Secrets SecretProvider
	// Command 命令面。
	Command CommandProvider
	// View 面板面。
	View ViewProvider
	// Settings 设置节面。
	Settings SettingsSectionProvider
	// Input 提示词输入改写面（PLGIN）。
	Input InputTransformer
	// Prompt 提示词贡献面（PLGIN）。
	Prompt PromptContributor
}
