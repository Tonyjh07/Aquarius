# 写一个进程内 Go 插件
<!-- docs-sync: 2026-12-30 @ 77a9b85 -->

> 读者：要给 Aquarius 写插件的人。假定你会写 Go，不必读过这个项目的源码。
> 读完能拿到什么：一个能被宿主认出来的插件、一个带这个插件的可执行文件，以及一份
> 「哪些事能做、哪些事契约不管」的清单。
>
> 本文只讲你要写什么、宿主在什么时刻来调你。宿主内部怎么把插件接进来、类型之间怎么
> 转换、装配顺序怎么排，都不在这篇里——那些是改宿主的人要看的。

## 1. 先选形态

扩展 Aquarius 有三条路，选错会在半路撞墙：

| 形态 | 怎么装 | 能供给什么 | 什么时候选 |
|---|---|---|---|
| **进程内 Go 插件**（本文） | 编进宿主二进制 | 下文「清单」节的供给面词表 + 界面贡献（面板/设置页/窗口） | 要接模型、记忆、输入输出，要贡献面板与设置页，要长驻状态 |
| **MCP server** | 写进配置或插件目录，运行期连接 | 工具、记忆只读投影、命令 | 服务已经存在，或者想用别的语言写 |
| **动态插件** | 放进插件目录的 Go 源码，运行期解释装载 | 与本文同权（同一份 pluginapi/v1） | 要全量供给面、又不愿意让用户换二进制；形态实验性，见下文「同一个插件，换成动态形态」节 |

判断顺序建议：能用 MCP 就用 MCP（生态成熟、不用碰 Go、装完即用）；要全量供给面又要
免安装，看动态插件（[dynamic-plugin-design.md](design/dynamic-plugin-design.md)）；要随版本分发
或性能敏感，才写本文这种编译期插件。已经写了编译期插件、想换成免安装的形态，看
「同一个插件，换成动态形态」。

代价先讲明白：进程内 Go 插件**没有沙箱**，与宿主同一个进程、同一份权限。插件系统按「安装即
信任」定位为面向高级用户与开发者的自由扩展面。宿主不在功能面做安全裁决：能不能做某件事看契约
有没有对应通道，不看危不危险；契约外的网络、文件与子进程行为允许、不审计、不承诺（见
「信任模型与责任」）。换来的是能力上限最高。

## 2. 最小插件：五件东西

一个能跑起来的插件仓库长这样：

```
myplug/
  go.mod              插件模块
  pluginext.go        接入口：告诉宿主「我这个插件怎么造」（构建时被覆盖进宿主）
  mypack/plugin.go    清单 + 工厂 + 实例
  mypack/tools.go     供给面实现（本示例是工具面）
  mypack/..._test.go  你自己的测试
```

### 2.1 go.mod

```go
module github.com/you/myplug

go 1.27.5

require github.com/Tonyjh07/Aquarius/pluginapi v1.2.0
```

`pluginapi` 是唯一的依赖入口，零传递依赖（只用标准库）。这个包单独一个 go.mod，
版本号只随契约变化递增、与宿主版本无关（当前契约 `v1.2.0`）；破坏性变更会开
`pluginapi/v2` 与 v1 并存——你的插件继续编 v1 就行。

`go get github.com/Tonyjh07/Aquarius/pluginapi@v1.2.0` 就能取到；本地同时改宿主与契约时
才加 `replace github.com/Tonyjh07/Aquarius/pluginapi => ../Aquarius/pluginapi`。

### 2.2 接入口 `pluginext.go`

```go
//go:build tier1sample

package main

import (
	"github.com/Tonyjh07/Aquarius/pluginapi"
	"github.com/Tonyjh07/myplug/mypack"
)

func externalFactories() []pluginapi.Factory {
	return []pluginapi.Factory{mypack.New()}
}
```

三条硬性要求，缺一条构建就失败：

1. **`package main`**：这个文件会被覆盖进宿主的 `cmd/aquarius` 包里，那一包是 main。
2. **带构建约束**（上面是 `tier1sample`）：不带的话，你自己仓库里跑
   `go build ./...` 会报「package main 没有 func main」，测试也跑不动。
3. **函数名是 `externalFactories`**：宿主里留了一个同样签名的空实现，构建时被这份替换掉。

### 2.3 清单与实例

```go
package mypack

import (
	"context"

	"github.com/Tonyjh07/Aquarius/pluginapi"
)

func New() pluginapi.Factory { return factory{} }

type factory struct{}

func (factory) Manifest() pluginapi.Manifest {
	return pluginapi.Manifest{
		Name:     "myplug",
		API:      pluginapi.APIVersion,
		Provides: []string{"tool"},
	}
}

func (factory) Create(h pluginapi.Host) (pluginapi.Instance, error) {
	return &plugin{h: h}, nil
}

type plugin struct{ h pluginapi.Host }

func (p *plugin) Start() error { return nil }

func (p *plugin) Shutdown(ctx context.Context) error { return nil }

func (p *plugin) Tools(ctx context.Context) []pluginapi.ToolSpec {
	return []pluginapi.ToolSpec{{
		Name:        "echo",
		Description: "把输入原样回显",
		Schema:      []byte(`{"type":"object","properties":{"text":{"type":"string"}}}`),
		Risk:        pluginapi.RiskSafe,
	}}
}

func (p *plugin) Execute(ctx context.Context, call pluginapi.ToolCall) (pluginapi.ToolResult, error) {
	return pluginapi.ToolResult{OK: true, Output: string(call.Args)}, nil
}
```

供给面的方法**不挂在 `Instance` 上**：宿主按 `Manifest.Provides` 对实例做 type assertion
（声明 `llm` 就必须实现 `LanguageModel`）。一个插件可以同时供给多个面，`Instance` 只管生与死。

### 2.4 构建

在宿主仓库里跑：

```bash
go run ./cmd/aqbuild -plugin ../myplug
```

产物落在插件目录，名字是 `Aquarius-with-plugin.exe`。产物就是一个完整的宿主，只是多了你的插件。
插件默认禁用，在设置窗「插件」页或 `/plugin enable myplug` 里打开。

改完代码重新跑一次这条命令即可，宿主仓库不产生任何文件（`git status` 保持干净）。

## 3. 清单

`Manifest` 是编译进插件的自我声明，宿主启动时逐项校验：

| 字段 | 含义 |
|---|---|
| `Name` | 插件名，全局唯一。同时进工具名、命令名与私有目录名，所以不能带路径分隔符与 `.` / `..` |
| `API` | 编译时用的契约版本，填 `pluginapi.APIVersion`。宿主只认相等的值，不匹配即拒载 |
| `Capabilities` | 能力自述（如 `network`）。只作展示与审计归组，**不触发授权弹窗**（见「信任模型与责任」） |
| `Provides` | 供给面自述，宿主据此做「声明了就得实现」的自检 |
| `Version` | 插件版本，填语义化版本 `MAJOR.MINOR.PATCH`（三段非负整数，不接受前导零、额外段与 `v` 前缀）。空串合法，按 `0.0.0` 展示，不能满足任何非空的 `MinVersion` 约束 |
| `Depends` | 对其他插件的声明依赖 `[]pluginapi.Dependency`。`Name` 是目标插件名，`MinVersion` 是可选的版本下限（含），`Optional` 为真表示软依赖 |
| `Inbound` | 你要用的宿主入站扩展：`inject`（注入消息）、`signal`（发信号）。没声明的通道，`Host` 句柄不实现对应接口（断言落空） |
| `Locales` | 你自带的界面语种（`zh` / `en`）。空 = 不贡献设置页与面板 |

`Provides` 的词表：

```
llm  tool  command  memory  ingest  output
transcribe  synthesize  secrets  view  settings
input  prompt
```

写错一个词等于声明了宿主不认识的面，校验会拒载并报出是哪个词。

### 3.1 版本与依赖

`Manifest.Version` 与 `Manifest.Depends` 让插件声明版本和启动前提：

- 版本比较只看三段数字是否 `≥ MinVersion`。不做范围求解，不支持同一插件多版本并存。空版本不能满足任何非空 `MinVersion`，包括 `0.0.0`。动态插件的 `plugin.json` 用 `version` 与 `depends`（每项 `name` / `min_version` / `optional`）表达同样字段。
- 硬依赖（`Optional=false`）是启用前提。目标必须正在运行且版本达标，启用时宿主检查硬依赖图是否成环。硬依赖参与启停拓扑顺序、停用时的逆拓扑级联，以及之后按原意图恢复。依赖名规则与插件名相同，同一目标重复声明会被拒载。
- 软依赖（`Optional=true`）只用于管理面展示与可选联动。它不阻塞启用，不参与排序与环检测，也不随目标停用被级联停用。目标不在时由插件自己退让。
- 持久化的 `plugins.<name>.enabled` 是用户意图。停用被依赖插件时，宿主会一并停用正在运行的硬依赖方。依赖方「启用」的意图保留，重新启用被依赖插件后按拓扑序自动恢复它们。重启后意图为真但硬依赖未启用的插件显示「等待依赖」状态。这是正常状态，不是报错。用户主动启用缺少可用依赖的插件时，宿主直接拒绝并提示先启用谁，不写入启用意图。
- 依赖插件启用失败时，宿主不会停掉其他插件；未启动的依赖方停在「等待依赖」状态，待依赖满足后自动启动。运行期单次调用失败只影响该次调用，不改变启停状态。动态插件重载或卸载按停用加启用处理：活跃的硬依赖方被级联停用并显示阻塞原因，重新装载后按原意图恢复。
- 宿主不会为了满足依赖而自动安装或自动启用一个用户没有启用的插件，依赖也不会传递能力授权、确认或信任。

`Manifest()` 必须是不依赖实例状态的纯函数——校验发生在 `Create` 之前，那时还没有实例。

## 4. 供给面

供给面接口见下文「清单」节的 `Provides` 词表（llm / tool / command / memory / ingest / output /
transcribe / synthesize / secrets 九个经典面），界面贡献面见下文「面板」与「设置页」两节，按需要实现其中几个，`Provides` 里声明哪几个就实现哪几个。

### 4.1 总则

- 一个插件可以实现多个面，比如「记忆 + 工具 + 面板 + 命令」是记忆插件的常规组合。
- 声明与实现不符不会拖到第一次调用：`Create` 之后、`Start` 之前宿主会自检，
  不符即拒载，报因进 `/plugin`。
- 供给面方法随时可能被调用，也随时可能收到 `Shutdown`——都要认 ctx（见「生命周期」）。

### 4.2 模型（`llm` → `LanguageModel`）

```go
type LanguageModel interface {
	Generate(ctx context.Context, req GenerateRequest) (Stream, error)
	Models(ctx context.Context) ([]ModelInfo, error)
}

type Stream interface {
	Recv() (Delta, error) // 流结束返回 io.EOF 或包装了 io.EOF 的错误
	Close() error
}
```

请求已经由宿主装配好：消息、工具清单、采样参数、预算都在 `GenerateRequest` 里，
你只负责按协议发出去、把增量读回来。`Generate` 返回 err 时 stream 恒为 nil。

几处必须照做：

- **`Usage.InputTokens` 是总输入**，含缓存读写两段。成本折算归宿主，你只报 token。
- **透传字节原样保真**：`Delta.ReasoningSignature`、`Delta.Server.Raw`、
  `PromptMessage.ServerBlocks`、`PromptPart.Data`（已解析的图片字节，不是路径）
  都不许解码后重新编码——协议要求的是原文。
- **`ServerTools` 非空时 `Tools` 必须为空**：协议里服务端工具与本地工具不能同时声明。
- **`Sampling` 的浮点参数是指针**：nil = 不发送，0 是「要确定性输出」这个有意义的取值。
- `Delta.Usage` 只在流末尾出现一次，其余增量上为 nil。
- `Delta.Title` 是服务端生成的会话标题，整串一次到达；拿不到就留空，是正常回落。
- **错误分类**（可选）：在 `Generate` / `Models` / `Stream.Recv` 返回的错误链里放
  `*pluginapi.ModelError` 可让宿主按类别处理：

  ```go
  type ModelErrorKind string
  const (
      ModelErrorRateLimit       ModelErrorKind = "rate_limit"        // 429：按 RetryAfter 换密钥/退避
      ModelErrorTransient       ModelErrorKind = "transient"         // 5xx/断连：重试
      ModelErrorInvalidRequest  ModelErrorKind = "invalid_request"   // 400：不重试
      ModelErrorContextOverflow ModelErrorKind = "context_overflow"  // 上下文溢出：不重试
  )
  type ModelError struct {
      Kind       ModelErrorKind
      Message    string        // 给用户看的原文；空时用 Kind
      RetryAfter time.Duration // 仅 rate_limit：服务端建议的重试等待
  }
  ```

  `rate_limit` 进密钥池并退避重试，`transient` 只重试；`invalid_request` / `context_overflow`
  与未包 `ModelError` 的错误不重试。`Stream.Recv` 的 `io.EOF` 仍按正常结束返回。

可选扩展 `TokenCounter`（精确计数）与 `Prober`（能力探测）见「可选扩展」。

**启用后会发生什么**：你的模型进降级链、与其他模型共享同一套装饰器；模型清单里会出现
`Models()` 报的名字，用户 `/model` 切过去才开始用。内置模型链不动，多个模型插件可以共存。

### 4.3 工具（`tool` → `ToolProvider`）

```go
type ToolProvider interface {
	Tools(ctx context.Context) []ToolSpec
	Execute(ctx context.Context, call ToolCall) (ToolResult, error)
}
```

`Tools` **每一轮都会调用**，包括同一轮内工具循环的每一次。所以清单可以随你的状态变化
——「每个记忆点一个工具，调用即下钻」这类形态就靠这一点。也所以 `Tools` 必须便宜：
读自己的内存状态，别在这里做网络请求或全库扫描。

四条约束：

1. **名字文法 `[A-Za-z0-9_-]{1,64}`**，在当前会话可见集合内唯一。不合文法或同轮重名，
   整份清单被拒并报因（模型端点会 400，早点报好读）。中文标题要转成 ASCII 名，
   标题全文放进 `Description`——模型选工具读的是 name + description。
2. **同一轮内稳定**：模型这一轮看到的清单与本次 `Execute` 的查找要一致。
3. **不同会话可以同名**：名字按 ctx 里的会话解析，不需要全局唯一。你声明的裸名挂在
   你的插件命名空间下（`plugin:<你的插件名>:<名字>`，宿主拼接）：末段全集合唯一
   时模型就用裸名调用你；撞名时模型看到你的全名清洗形，工具照常可达——不再有「同名
   被内置吃掉就消失」的事。
4. **零工具不拒载**：声明了 `tool` 但这一轮一件都没有，是正常状态。

`ToolSpec.Schema` 是 JSON Schema 原文，透传不解读。`Risk` 只有 `safe` 与 `confirm`
两档；需要确认的动作走 `Host.Confirm`，**不要在 `Execute` 里自己问用户**——确认、超时、
结果裁剪都由宿主包在外面，你拿到的永远是已经裁决过的调用。

可选扩展 `Describer` 能把调用参数提炼成一句让用户看得懂的话，用于确认提示。

### 4.4 命令（`command` → `CommandProvider`）

```go
type CommandProvider interface {
	Commands() []CommandSpec
	Run(ctx context.Context, name string, args []string) (string, error)
}
```

- `CommandSpec.Names` 首名是主名，其余是别名；`Run` 收到的是其中之一，你按自己的表认。
- `Desc` 与 `Usage` 是用户面文本，别带内部编号。
- 命令进同一张命令表，`/help`、补全浮层、分派都读这张表。
- **撞名不丢，退全名**：命令按渐进短名分配——你的命令末段（如 `/mem`）与内置
  命令或 MCP 命令撞名时，那一级短名归优先级高的一方（host > mcp > plugin），你的命令
  以更高一级的别名继续可用（如 `/你的插件名:mem`），补全浮层里能看到你命令的全部有效
  形态，插件本身照常启用。
- 清单在实例生命周期内保持稳定；每次调用都重新取实例，不用缓存实例引用。

### 4.5 记忆（`memory` → `Memory`）

```go
type Memory interface {
	Recall(ctx context.Context, req MemoryRequest) (MemoryContext, error)
}
```

这是**完全替代**内置文档记忆，不是扩内置记忆。存哪（文件、SQLite、远端）、怎么组织
（文档、图层、向量、图）、怎么管理（工具、命令、面板）全归你，宿主一条都不假设。

五条后果：

1. **一个回答者**：可以同时启用多个 `provides: memory` 的插件，但同一时刻只有一个在回答，
   由用户选中（设置窗「记忆」页，`memory.source`）。非选中的插件其 `memory_*` 工具从模型面
   过滤掉，它带的其它工具照常可用。
2. **内置退出**：被选中期间 `memory_list` / `memory_read` / `memory_search` / `memory_write`
   四件工具与 `/memory` 命令退出，MCP resources 不再投影记忆，内置记忆转只读。
   记忆的读写面由你自己提供——这正是要用 `tool` / `command` / `view` 的原因。
3. **`Recall` 返回的是 markdown 原文**：宿主原样放进上下文，不解读、不重排、不加标题。
   返回空 `Text` 表示本轮不注入，是正常状态。
4. **预算**：`MemoryRequest.BudgetTokens` 是软预算，超了宿主硬截断，截断点由宿主挑。
   所以要按这个数自己裁，别指望截得好看。
5. **迁移**：可选接口 `LegacyMemoryHost` 给你内置记忆的一次性只读快照（全局一份 +
   每个会话各一份），只有 `provides: memory` 的插件拿得到。搬不搬、搬之前要不要
   `Confirm` 由你决定，宿主不自动搬。

会话身份不在 `MemoryRequest` 里，从 ctx 拿（见「会话身份」）。

### 4.6 摄取与输出（`ingest` / `output`）

```go
type Ingestor interface {
	Accepts(raw RawInput) bool
	Ingest(ctx context.Context, raw RawInput) (IngestReport, error)
}

type OutputAdapter interface {
	Name() string
	Deliver(ctx context.Context, req OutputRequest) error
}
```

- 摄取器是降级链：多个按顺序问，第一个 `Accepts` 为真的接单。`Accepts` 必须是纯函数，
  宿主拿 `Accepts` 做路由。`Ingest` 报错则继续问下一个。
- 输出去的是**每条已提交消息的副本**，多路各自独立，一个失败不影响别的。`Parts` 可能
  含思考分片，按需自己筛。

附件上限有常量：`MaxAttachments`（单条消息件数）、`MaxImageBytes`（单张字节数）。

**启用后会发生什么**：摄取器排在内置（文件 / 剪贴板 / 录音）**之后**——内置不认的输入
kind 才轮到你，已有的 kind 不会被你抢走。输出器进多路扇出：每条已提交消息的副本都会
`Deliver` 给你，失败只记日志、不影响别的输出路。

### 4.7 语音（`transcribe` / `synthesize`）

```go
type Transcriber interface {
	Transcribe(ctx context.Context, audio BlobRef, lang string) (string, error)
}

type Synthesizer interface {
	Synthesize(ctx context.Context, req SpeechRequest) (BlobRef, error)
}
```

音频字节始终走附件库，不传路径。`SpeechRequest` 的 `Voice` / `Design` / `Style` / `Tags`
都是配置项，不进模型上下文、不进会话树。

可选扩展 `SpeechSegmenter`：逐帧喂入、按说话切段。帧长固定（32ms 的 PCM16 单声道 16kHz），
不用自己再切帧。

**启用后会发生什么**：**接管**——启用后语音转写/播报走你的实现，内置选型（`audio.asr.kind`
/ `audio.tts.kind` 配出来的那个）被替换；停用后还原内置。同一时刻只生效一个同类插件：
第二个启用的不会接管（warn 一行，插件其余功能照常），先启用者赢。

### 4.8 密钥（`secrets` → `SecretProvider`）

```go
type SecretProvider interface {
	Get(ctx context.Context, name string) (string, error)
}
```

方向与 `Host.Secrets()` 相反：这里是宿主调你取密钥（keychain 类实现），那边是你请宿主
解析 `secret:<name>`。没有列举接口——能列出来的密钥清单本身就是泄密面。取不到要返回
错误，别用空串兼作失败（空串可能是合法值）。

**启用后会发生什么**：你是读链的**兜底档**——宿主先查本机密钥库、再查同名环境变量，
两处都没有的引用才会问你。已有引用不会被你覆盖；本机密钥库的内核条目仍不开放写入，
插件要保存自己的凭据（OAuth 令牌、API 会话等）用 Host 可选扩展 `SecretStore`，见 Host 一节的
「插件密钥存储」——它读写的是按插件身份隔离的独立命名空间，与这里的读链互不可见，也
没有环境变量或 `SecretProvider` 回落。

### 4.9 可选扩展

独立接口，宿主对实例或 `Host` 句柄做 type assertion 探测，命中才用。不需要就是你不用实现，
实现了也不用申报。

| 接口 | 探测对象 | 作用 |
|---|---|---|
| `TokenCounter` | 实例 | 精确计数，覆盖宿主的估算链 |
| `Prober` | 实例 | 自行实测模型是否具备某项能力，三态结论 |
| `Describer` | 实例 | 把调用参数提炼成一句确认提示；纯函数，没有 ctx |
| `SpeechSegmenter` | 实例 | 逐帧切段 |
| `NoticePoster` | `Host` | 把轻量提示放进消息流；未命中就退回 `Notify` |
| `ContextNoticePoster` | `Host` | 带会话 ctx 的轻量提示：有会话投该会话，无会话全局；来源标 `plugin:<name>` |
| `ViewRefresher` | `Host` | 请求宿主重绘已打开的本插件面板（指定视图 ID；多次请求合并到下一帧） |
| `LegacyMemoryHost` | `Host` | 内置记忆一次性只读快照 |
| `UIEnviron` | `Host` | 宿主界面长什么样（见「想自己开窗口」） |
| `SecretStore` | `Host` | 读写删本插件命名空间的私有凭据（见「插件密钥存储」） |
| `Injector` | `Host` | 向当前会话注入一条消息（需 `Manifest.Inbound` 含 `inject`） |
| `SignalEmitter` | `Host` | 往 `plugin.<你的名字>.*` 发一条信号（需 `Manifest.Inbound` 含 `signal`） |

### 4.10 入站：改写输入与贡献提示词（`input` / `prompt`）

两个面是宿主调你（`Provides` 里声明 `input` / `prompt`），把内容交回会话——方向与工具、
命令相反，所以按提供面自检实现：

```go
type InputTransformer interface { // Provides: "input"
	Transform(ctx context.Context, in InputDraft) (InputDraft, error)
}
type InputDraft struct {
	Text  string
	Parts []InputAttachment // Name / MIME / Size；不给字节
}

type PromptContributor interface { // Provides: "prompt"
	Sections(ctx context.Context) []PromptSection
	Notes(ctx context.Context, info PromptInfo) []PromptNote
}
type PromptSection struct{ Title, Text string }
type PromptNote struct {
	Text  string
	Trust Trust // "" / "external"（缺省）；"host"
}
type PromptInfo struct{ Request int; Tools bool; LastUser string }
```

- **`input`**：只对普通文本消息（命令、唤醒、多模态 Raw 不走）。链式按硬依赖拓扑序 + 启用序
  调用，上一步输出是下一步输入；整条链总预算 3 秒。你报错、超时或返回空文本 = 这一步按原文
  继续，**不能拦用户发送**。改写后的文本就是最终用户消息——落树与发给模型是同一份；成功时
  审计只记前后字节数，不记正文。
- **`prompt`**：`Sections` 是静态 system 段，并进首条 system 的 persona 之后、历史之前，不套
  围栏（你安装即信任）；单段 ≤4KiB、合计 ≤16KiB，**请保持内容稳定**——每轮变会顶掉缓存
  前缀。`Notes` 是每请求尾注，排在缓存断点之后作为临时 user 消息追加，不落树、不进摘要；
  缺省 `external` 套数据围栏，显式 `TrustHost` 不套；单条 ≤2KiB、合计 ≤8KiB。
  `PromptInfo` 只给第几次请求（1 起）、当轮是否带工具、最近一条用户输入。
- **开关**：用户可全局用 `context.disabled: ["plugin_prompt"]` 关掉 `prompt`，或按插件在配置
  `plugins.<你>.<inbound_muted>` 里静音具体通道（`input` / `prompt` / `inject` / `signal`）。
  关掉后宿主不调用你，请求体与关闭前相同；`/context` 会标出每段的插件来源与已关闭项。
- **来源与信任**：你没法伪造来源（宿主盖章为 `plugin:<你的名字>`）；内容的 `Trust` 你按条
  声明（缺省外部数据），`Trigger` 也可按条覆盖（缺省不触发）。不需要安全声明，没人替你裁决
  功能面。

### 入站扩展：注入与发信号

在 `Manifest.Inbound` 里声明 `inject` / `signal` 后，`Create` 收到的 `Host` 句柄可以断言成
对应接口；没声明的断言落空：

```go
type Injector interface {
	Inject(ctx context.Context, in Injection) error
}
type Injection struct {
	Text     string
	Delivery Delivery // "" 或 "queue"；"steer" 在下一请求边界插入
	Trust    Trust    // "" / "external"（缺省）；"host" 不套围栏
	Trigger  *bool    // nil = 插件来源默认 false；显式 true 可起轮
	Session  string
}
type SignalEmitter interface {
	Emit(ctx context.Context, sig Signal) error
}
type Signal struct {
	Topic   string // 必须 plugin.<你的名字>.<topic>
	Payload string // ≤64KiB
	Trust   Trust
	Trigger *bool
}
```

- 来源由宿主盖成 `plugin:<你的名字>`，你传不进来。目标会话取调用 ctx 里的会话。
- 注入单条 ≤64KiB；每插件每会话每轮 ≤8 条、每分钟 ≤30 条，超限立即报错。`Trigger=true` 走
  与任务汇报同级的起轮路径，受既有队列与预算约束；缺省只进上下文不起轮。
- 信号只在 `plugin.<你的名字>.*` 命名空间内；只有订阅了该 topic 的会话才收到（总线投递、
  四道闸与流水照旧），每分钟 ≤60 条。想定向某会话用注入。
- 两个扩展都需在 `Manifest.Inbound` 里声明；用户可在 `plugins.<你>.<inbound_muted>` 静音。

### 4.11 测试与自检（`pluginapi/plugintest`）

`pluginapi/plugintest` 是给插件测试用的最小替身包（只依赖标准库与 `pluginapi`，不引宿主内部包）：

- `Host`：实现完整 `Host` 接口与 `NoticePoster` / `ContextNoticePoster` / `ViewRefresher` /
  `SecretStore`；`Secrets` 用内存 `SecretsMap`（内核密钥引用），插件自己的命名空间用独立的
  `PluginSecretsMap`（`Get` / `Put` / `Delete`）；`Blobs` 是内存附件库（sha256 去重）、
  `Confirm` 按 `ConfirmAnswer` / `ConfirmErr` 应答；记录 `Logs()` / `Notifications()` /
  `Notices()` / `Refreshes()` / `Confirms()` 供断言。
- `SessionCtx(id)`：构造带会话身份的 ctx，等价宿主在每个入口注入的 `WithSession`。
- `CheckManifest(m)`：自检名字、`API`、`Provides` / `Inbound` 词表、版本号与依赖；
  `CheckFaces(m, fs)` 自检动态插件 `FaceSet` 与 `Provides` 的双向一致；
  `CheckProvides(m, inst)` 自检编译期插件实例与 `Provides` 的双向一致。

```go
h := plugintest.NewHost("my-plugin")
h.SecretsMap["api_key"] = "test-key"          // Host.Secrets() 解析的内核密钥引用
h.PluginSecretsMap["oauth_token"] = "tok"     // 插件自己命名空间（SecretStore）
// 用 h 调 Create / 供给面方法；结束后断言 h.Logs()、h.Notices() ...
if err := plugintest.CheckManifest(myManifest); err != nil { t.Fatal(err) }
```

## 5. Host：你能从宿主拿到什么

`Create(h Host)` 给你的这个句柄是全部宿主服务：

```go
type Host interface {
	Logger() Logger
	Secrets() SecretResolver
	Blobs() BlobStore
	DataDir() string
	WorkDir() string
	Locale() string
	Confirm(ctx context.Context, req ConfirmRequest) (ConfirmAnswer, error)
	Notify(level, text string)
}
```

| 方法 | 用法与边界 |
|---|---|
| `Logger` | 运行日志出口。级别你给，上下文段宿主填成 `plugin:<name>`，事件与处置两句你写，kv 用「名, 值」且名固定英文。**不要自开日志文件** |
| `Secrets` | 按名解析，只给解析不给存储。明文不落到你的落盘面 |
| `Blobs` | 内容寻址附件库：`Put` / `Get` / `Stat`。没有 GC——只管写自己产出的字节 |
| `DataDir` | 插件私有持久目录，跨重启存活。库、索引、游标、迁移快照放这里；宿主不清理、不读内容、不做备份 |
| `WorkDir` | 插件私有临时目录，每次新建实例前清空。中间产物、解包目录放这里 |
| `Locale` | 当前界面语言，`zh` / `en`，整次运行内不变。空串 = 宿主没给，用你自己的缺省 |
| `Confirm` | 需要用户确认的动作必须走这里：权限矩阵、审计、无人值守语义都罩在这一层。带 ctx |
| `Notify` | 系统通知（无 ctx，会话位空；受 `output.notify` 总开关控制，关掉后静默）。消息流内的轻量提示用 `NoticePoster` / `ContextNoticePoster`（见「可选扩展」） |

两个目录的实际位置：`<profile>/plugin-data/<name>` 与 `<profile>/plugin-tmp/<name>`。
建不出来时给空串，插件按「不留存」降级，不因此拒载。

`Host` 只给这八项，**方法集会一直只加独立接口、不扩本体**——扩了会破坏所有实现方。
`Host` 句柄不跨实例使用：`Shutdown` 之后宿主把句柄置失效，再调直接报错。

### 插件密钥存储（`SecretStore`）

插件要自己保存少量凭据（OAuth 令牌、临时 API 会话等）时，对 `Host` 句柄断言可选扩展：

```go
type SecretStore interface {
	Get(ctx context.Context, key string) (string, error)
	Put(ctx context.Context, key, value string) error
	Delete(ctx context.Context, key string) error
}

store, ok := h.(pluginapi.SecretStore)
if !ok {
	// 宿主没接密钥库：按「不留存凭据」降级，不要因此拒绝启用插件
}
```

- **只能读写自己的命名空间**：宿主按插件身份绑定命名空间，插件不能选择或越过；看不到也改不了内核密钥与其他插件。`Host.Secrets()` 与 `secret:<name>` 解析也不读这里，两条路径互不相通。
- **没有回落**：`Get` 只查本插件命名空间；找不到返回错误而不是空串。不回落到环境变量，也不回落到 `SecretProvider`。
- **键名与上限**：键名只允许 `[A-Za-z0-9._-]`，1 到 64 字节，不含分隔符；值非空且不超过 16KiB；每个插件至多 64 条（覆盖已有键不占新名额，删除后释放名额）。空值、超长、非法键名、超配额与密钥库不可读都返回错误。
- **审计**：`Put` 与 `Delete` 由宿主记审计，只记插件名、键名、动作与字节数，**不记值**；`Get` 不记。
- **持久化**：条目随 profile 存在宿主密钥库里，跨重启存活；插件停用或卸载不会自动清除，要清掉请自己调用 `Delete`。密钥库不随异机备份，插件密钥同样不备份。
- **宿主未接密钥库**：断言可能落空或调用返回不可用错误，插件照常装载；按上面的降级分支处理即可。`pluginapi/plugintest.Host` 的 `PluginSecretsMap` 用来在测试里模拟这一命名空间。

### 会话身份：从 ctx 拿

工具执行、命令执行、面板渲染与动作、记忆注入，这四个面都可能需要知道「现在在哪个会话」。
身份只走 ctx，不在任何值类型里：

```go
sid, ok := pluginapi.SessionFrom(ctx) // 空串 = 不注入；ok=false = 这次调用没有会话
```

值类型（`ToolCall` / `ViewAction` / `MemoryRequest`）都不带会话字段，别去找。

## 6. 界面

### 6.1 原则：你交声明，不交像素

契约里没有任何 GUI 类型，也没有回调式绘制。你产出一棵语义组件树，图形界面按自己的
方式渲染，文本界面降级成对齐文本。同一份数据两个消费者。

好处是可预期的：宿主换界面技术栈你不用改，文本界面不是二等公民，你的插件也不会长得
跟别人不一样。

界面**不推送**：宿主打开视图时来取当前帧（`Render`），用户操作时把动作交回来
（`OnAction`），你按自己的状态算出新树返回。状态权威在你这边，宿主只持当前帧。

### 6.2 面板（`view` → `ViewProvider`）

```go
type ViewProvider interface {
	Views() []ViewSpec
	Render(ctx context.Context, viewID string) (Node, error)
	OnAction(ctx context.Context, act ViewAction) (Node, error)
}
```

组件词汇七种：`text` / `markdown` / `table` / `kv` / `list` / `form` / `buttons`。

```go
type Node struct {
	Kind     NodeKind
	Text     string
	Table    *TableSpec
	Items    []string
	Fields   []FormField
	Actions  []Action
	Children []Node
}
```

几点必须知道：

- **`Kind` 零值 = 纯容器**：自身不产生像素与文本行，只按序渲染 `Children`。
  要组合「一张表 + 表上的按钮」就用零值 `Kind`，别借 `list` 充当容器——那会多一行空列表。
- **`Children` 与任何 `Kind` 可以共存**：先画自身，再画子节点。
- **`Render` 会被频繁调用**：读自己的内存状态，别在里面做网络请求。
- **动作带全量表单值**：一次 `ViewAction` 同时带 `ActionID` 与可见表单的当前值。
  没有「只提交某个字段」的路径——要提交按钮，就在 `Actions` 里放一条。
- **文本界面只读**：`form` / `buttons` 照渲染（形状、当前值、编号），但不接交互，
  末行提示「操作请用命令」。想让文本界面也能改，就同时提供命令。
- **入口是命令**：`/plugin view <插件> [<面板ID>]`。只有一个面板时可以省略 ID。

`ViewSpec.Window` 可以申请尺寸（dp）：`Width` / `Height` / `MinWidth` / `MinHeight`，
零值 = 宿主缺省。宿主夹到 `[320,4096]`，最小尺寸不超过声明尺寸。窗口仍然是宿主的：
拿不到句柄，也没有「置顶 / 无边框 / 位置 / 父子窗」。文本界面忽略这些值。

**后台变化请求重绘**：面板是拉模式，宿主只在打开、动作后、重开时来取帧；后台状态变了
（轮询到新数据、异步任务完成）想让已开面板刷新，断言 `Host` 实现 `ViewRefresher`，调
`RefreshView(viewID)`（`viewID` 是你声明的视图 ID）。宿主只给对应已开窗口挂一个重取标记，
多次请求合并到下一帧只拉一次；窗口没开、视图未知或别的插件/视图都不受影响。

### 6.3 设置页（`settings` → `SettingsSectionProvider`）

```go
type SettingsSectionProvider interface {
	Sections() []SettingsSection
	ApplySettings(ctx context.Context, patch SettingsPatch) error
}
```

你声明分区（标题、说明，以及这一段要显示的行），宿主按插件与分区渲染，保存时把**你这一段**的键回传。

- **一页统收、按分区保存**：底栏的「保存并应用」是全量内核配置，与你无关；每个分区
  自带保存按钮，只提交这一段的键。按 `SectionID` 认段，多给的键忽略。
- **值永远现取**：开窗与每次保存成功后各取一次快照，控件按行表重建。做归一（截断、
  夹取）时，界面显示的是生效值，不是用户刚敲进去的值。
- **未知控件种类回落到文本行**：旧宿主读到新种类时降一档显示当前值，不让整行消失。
- **密码字段**：控件种类填 `pluginapi.FieldPassword`（`"password"`）。宿主用掩码编辑器显示、
  **不回显当前值**（不会把你的 `Value` 写进输入框）；`Sections` / `FormField.Value` 留空，不要
  返回明文。用户输入在保存时原样进 `SettingsPatch.Values`（空串也会提交，留空是「不改」还是
  「清空」由你的插件解释）。面板表单的密码字段同一套规则。
- **位置由你声明**：`SettingsSection.Placement` 缺省内联（与插件清单同屏）；
  填 `pluginapi.SettingsPage` 表示这一段参数多、说明长，宿主把这一段放进只属于你这个插件的一页
  （从清单行的「设置…」进入，页内聚焦、带返回）。多少行算多是你的语义，宿主数不出来。
- **搬家是整块的**：任意一段声明为独立页，你这个插件的其余分区也一起搬过去，清单页
  不再留你的任何参数。半页内联、半页独立最糟——用户记不住哪个参数在哪一页。
- **管理归宿主**：清单（开关、状态、供给面摘要、失败原因）由宿主渲染，你只声明参数。
- 参数怎么落盘由你决定（常见是 `<DataDir>/settings.json`），宿主不解析这份文件。

### 6.4 通知

`Host.Notify(level, text)` 发系统通知，与回答通知共用 `output.notify` 总开关（关掉后静默）；
无 ctx，点击通知只呼出窗口。正文由宿主压成单行并剔除控制序列。

消息流内的轻量提示用可选接口：旧 `NoticePoster.PostNotice(level, text)` 无会话上下文；
`ContextNoticePoster.PostNoticeContext(ctx, level, text)` 按 ctx 里的会话身份投递（有会话进该
会话，无会话按插件级提示走全局）。两路都由宿主标注来源 `plugin:<名字>`，呈现时带插件归属；
空文本不发。文本界面降级为状态行。

### 6.5 文案

插件文案不进宿主的内核文案表。你自己带 `zh` / `en` 两份，在 `Manifest.Locales` 里声明，
运行时按 `Host.Locale()` 挑。没带宿主当前那种语言就用自己的缺省。

宿主只翻译自己渲染的壳（窗口标题模板、按钮语义字）。

### 6.6 想自己开窗口？

可以做，但代价自负。契约不提供这条路的接口，你可以直接 `import gio` 自己画——能编进
同一个二进制、能跑，但主题、字体回退、停用关窗、崩溃域全归你。`import gio` 还会让
「契约包零传递依赖」这条稳定性在你这个插件上失效：宿主升级 gio，你就得重编。

走这条路前可以先问宿主「现在长什么样」：可选接口 `UIEnviron` 对 `Host` 句柄做断言：

```go
type UIEnviron interface {
	Environ() UIEnvironment
}
```

快照含前端种类（`gui` / `tui` / `repl`）、深浅、`Scale`、六个语义色
（`BG` / `FG` / `Muted` / `Accent` / `Border` / `Sel`，RRGGBB）、正文与符号字体候选路径。

- **只读、不通知**：深浅色变了不推、不回调。要跟随就自己轮询。
- **没有句柄、没有事件、没有 channel**：只回答状态。
- **只给六个色**，其余是宿主的卡片版式，给出去就把版式变成契约了。
- **字体是 best-effort 路径**：可能空、可能变，缺字形要自己退到无衬线。
- **文本界面只回答种类**：终端背景是用户设的，宿主没有可信的深浅色，编一个比说
  「不知道」更坏。零值快照合法，你必须能退化。

## 7. 生命周期：会被反复启停

```
Registered → Validated → Stopped ──启用──> Active ──禁用──> Draining → Stopped
```

你看到的只有三个时刻：`Create`、`Start`、`Shutdown`。

- **`Create` 每次启用都会调**：重新启用永远是干净的新实例，你不用让初始化可重入。
  代价是全局状态随实例丢弃——这正是启停给用户的预期。
- **`Start` 要快**：同步返回。重活异步做，或首次调用时懒做。
- **任何时刻都可能收到 `Shutdown`**，包括供给面方法执行中。所以每个供给面方法都要认
  ctx 的取消。
- **`Shutdown` 返回即死透**：goroutine 收净、文件句柄落定，不接「复活后再记一笔」。
- **没有暂停档**：临时静默 = 禁用再启用。
- **禁用会先进入 Draining**：宿主先摘掉你的工具、关掉你打开的面板窗、让进行中的一轮
  用旧模型跑完，然后等在途调用结束（限时，超时按失败结果补齐），最后才 `Shutdown`。

启停由用户在设置窗开关或 `/plugin enable|disable` 触发，改动立即生效、不重启。唯一
需要重启的是换二进制本身（新增或删除编进去的插件）。启动时按配置恢复启用状态；
一次启用失败只记一行，不写盘、不影响其他插件。

`/plugin list` 把进程内插件与 MCP 插件合成一张表；你这边的来源显示 `binary`、传输
显示 `in-process`。

## 8. 版本纪律：你的插件能一直编

契约包按「只增不改」演进，这条对你的意义是：升级宿主不用改你的代码。

1. 独立 go.mod，宿主对 `pluginapi` 的依赖是唯一入口，你 `go get` 这一个包就够。
2. 已发布字段不改语义与类型；新字段只加在结构体末尾，并注明零值语义。
3. 新方法只加在新的独立接口上（断言探测），不扩已发布的接口。
4. 接口签名冻结；要改就开 v2 包并存，宿主按 major 各自转换，v1 插件不必动。
5. 每个类型注释带一句兼容承诺：改这个类型会破坏谁的二进制。
6. 契约版本独立于宿主版本：当前是 `v1.2.0`，`require` 写你用到的最低 `pluginapi/v1.x.y`；
   宿主升级不改契约版本，宿主 `2.0` 也不会让契约变成 v2。

你也可以自己留余地：`Manifest.API` 是硬断言，宿主升级到 `api: 2` 时你保持 `API: 1`
会拒载——那时按 v2 的说明改。

## 9. 信任模型与责任

1. **安装即信任**：进程内 Go 插件是编进二进制的代码（动态插件是放进插件目录并启用的源码），
   信任由安装/启用这一动作承载，不由声明承载。宿主不弹功能授权窗，`Capabilities` 只是自述，
   用于展示与审计归组。
2. **功能面不按安全设限**：哪些能力有、哪些没有，看内核有没有对应动作与契约通道，不看
   「危不危险」。宿主拦不住同进程插件自开网络、读写文件或起子进程——契约外行为允许、不审计、
   不承诺，责任归插件，不归宿主。
3. **需要用户确认的动作走 `Host.Confirm`**：内核确认链、审计与无人值守语义都罩在这一层；
   插件自造确认 UI 不算数。这是接入纪律：这一步决定内核是否认可这次批准，不是安全裁决。
4. **密钥走 `Host.Secrets` 按名解析**：别把明文写进配置文件或日志。密钥由用户主动交给插件；
   用后不外传，宿主不负责防外泄。

## 10. 打包与分发

### 10.1 构建器（`cmd/aqbuild`）

参数不认识任何具体插件，只认路径、包名与 tag：

| 参数 | 缺省 | 作用 |
|---|---|---|
| `-plugin` | 必填 | 插件仓库根（含 go.mod），**可重复**；第一个提供接入口文件 |
| `-hook` | `pluginext.go` | 接入口文件（相对第一个 `-plugin`） |
| `-host` | `.` | 宿主仓库根 |
| `-target` | `cmd/aquarius/pluginext.go` | 被替换的宿主接入口（相对 `-host`）；文件不存在即报错 |
| `-pkg` | `./cmd/aquarius` | 要构建的包（相对 `-host`） |
| `-tag` | `tier1sample` | 互斥开关，与接入口文件里的构建约束成对 |
| `-o` | `<第一个插件>/Aquarius-with-plugin[.exe]`（多个插件时 `-with-plugins`） | 产物路径 |
| `-work` | 缓存目录 | modfile、go.sum 副本与 overlay 的落点 |
| `-bundle` | 无 | 随产物一起放的外部程序（相对第一个 `-plugin`，可重复） |
| `-v` | 关 | 打每条 `go` 命令原文，排障用 |

构建过程不改宿主工作副本：所有中间文件落在你这边或缓存目录，跑完宿主 `git status`
一个字节都不变。

**同时带多个插件。** `-plugin` 可以给多次，每个仓库都进同一张依赖视图（`-require` 加
`-replace`）。但接入口文件只有一份——宿主那个文件只能被覆盖一次，这是 Go 构建的边界。
所以多个插件时由第一个仓库提供**聚合入口**：

```go
//go:build tier1sample

package main

import (
	"github.com/Tonyjh07/Aquarius/pluginapi"
	"github.com/Tonyjh07/aq-memory-plugin/memplug"
	"example.com/notes/notes"
)

func externalFactories() []pluginapi.Factory {
	return []pluginapi.Factory{memplug.New(), notes.New()}
}
```

聚合入口必须自包含：各插件自带的 `pluginext.go` 都定义同一个 `externalFactories`，逐个叠上去
会重名；正确写法是 import 每个插件的**工厂包**。插件彼此不需要知道对方存在，聚合只发生在
这份文件里。用 `-hook` 指向这份文件：

```
go run ./cmd/aqbuild -plugin ../aq-memory-plugin -plugin ../aq-notes -hook multi.go
```

两个仓库声明同一个模块路径会被当场拒掉——那种情况下 MVS 只会留一个 `replace`，另一个
插件的包静默缺席，编译错误反而更晚、更难懂。插件名重名则要等到运行时注册表才发现（名字
写在 `Manifest()` 里，构建期读不到）：后来的拒载，日志里记一行「插件 x 未装载」，先登记者
不受影响。

### 10.2 依赖冲突

你和宿主各自的依赖会在同一张模块图里解析，规则是 Go 的常规 MVS：

| 情况 | 结果 |
|---|---|
| 同一个模块，两边版本不同 | 取较高版本。**静默升版**：你写的版本可能被抬高，行为随之变化 |
| 同一模块的两个大版本（`/v2`） | 并存，互不干扰 |
| 你在 go.mod 里写 `replace` | 被忽略：构建读的是宿主那份依赖视图的副本 |
| 两边的 fork 模块路径不同 | 两个包都进二进制，同名类型互不兼容，编译期报错 |
| 两份 `pluginapi` | 构建器强制指向宿主自己那份，`Create(Host)` 签名才对得上 |

实践建议：插件依赖越少越好；要用宿主没有的库时，优先选不与宿主重叠的模块；
真撞上「必须不同版本」的库，考虑把那个库挪到「自带外部进程」那条路里。

### 10.3 自带外部进程

需要宿主没有的库（图表、音视频、某个语言的运行时），或要把一段可能崩的解析隔离出去，
可以自己拉起一个外部程序、自己定协议。**宿主不认识这个进程**：宿主看到的仍是普通插件，
工具面、面板、设置面全走现有契约。

`-bundle <相对插件根>` 把外部程序拷到产物旁边（可重复）。插件靠「自己这个 exe 在哪」
找那个程序，这是唯一不需要配置、也不依赖运行目录的定位方式。构建前就挡掉三种情况：
文件不在、给的是目录、与产物或其他文件同名。

四条硬要求，不是建议：

1. **子进程必须自保：stdin 读到 EOF 就退出。** 宿主崩溃、被任务管理器杀掉时你没机会跑
   `Shutdown`。父亲死了管道必断，这一条不依赖任何合作机制。只在 `Shutdown` 里 kill
   只覆盖「正常停用」一条路径。
2. **日志要接管**：子进程的 stdout / stderr 接进 `Host.Logger()`。不接的话出问题时
   两边都是空白。
3. **能力不透传**：子进程拿不到 `Secrets` / `Blobs` / `Confirm`。要用就你代取代转，
   因此你对子进程负全部信任责任。
4. **协议不外包**：握手、版本拒绝、重连、错误码全是你的事。宿主不检查协议合法性：
   协议由你定，宿主不认识。

该不该划进程边界，看一件事：**这个外部程序需不需要独立的生命周期与容错**。会卡、会崩、
要单独重启 → 值得划；只是当库用 → 直接编进来更简单。

### 10.4 同一个插件，换成动态形态

> **实验性（v1.1.0 起）**：动态插件这一形态的入口契约随版本调整，不承诺跨版本源码兼容。
> 承诺的只有三件事——入口名 `New` / `Commands` / `Run`、`pluginapi.Host` 那半边，以及
> 「一个带 `go.mod` 的目录」这个分发形状。`FaceSet` 的字段集合、目录里 `vendor` 放什么、
> 能 import 哪些包、走 AOT 还是解释，都是实现细节；换装载实现时宿主提供一次性的迁移
> 路径（`aqmigrate` 一类），不保证提供兼容层。承诺面见
> [stability.md](stability.md)「插件契约」。

不想让用户换二进制时，同一份代码可以改成动态插件：放进 `<profile>/plugins/<名字>/`，
运行期解释装载。三条硬约束，前两条是形状、第三条是入口。

1. **一个目录一个包**：源码平铺，子目录不进装载。拆成 `memplug/` + `store/` 这种要并进
   同一个目录。
2. **只能用符号表里的库**：`pluginapi`、宿主预注册的几个第三方库，以及一份标准库子集——
   `bufio` `bytes` `context` `crypto/rand` `encoding/base64` `encoding/hex` `encoding/json`
   `errors` `fmt` `io` `maps` `math` `net` `net/http` `net/url` `os` `os/exec` `os/signal`
   `path` `path/filepath` `regexp` `slices` `sort` `strconv` `strings` `sync` `sync/atomic`
   `time` `unicode` `unicode/utf8`。表外的库 import 即拒载——动态插件不能自带依赖。清单是宿主
   编译期定的：`unsafe` / `syscall` 不在（解释器本就不提供），`os.Exit` 也不在（会带走宿主
   进程）；插件要用清单外的库得先让宿主把它加进符号表，改插件没用。
3. **入口返回 FaceSet，逐面赋值**：

```go
func New(host *pluginapi.Host) (pluginapi.FaceSet, error) {
	i := &inst{...}
	var fs pluginapi.FaceSet
	fs.Instance = i
	fs.Tool = i // 实现了哪个面就赋哪个，没实现的保持 nil
	return fs, nil
}
```

不能照编译期那样「返回 Instance，让宿主自己断言这个实例实现了哪些面」：跨解释边界后宿主看不到
方法集，包装只在你的静态赋值点生成。

还有两条装载期的行为要知道：装载器逐文件解释，同一包里**被引用的文件要排在前面**
（按文件名字典序）；`_test.go` 不装载。手写多文件插件要自己排顺序；工具生成的产物没有
这个问题，它把整包合成一个文件。

#### 用 `aqmigrate` 检查与迁移

```bash
# 只检查：不写文件，报告能不能装
go run ./cmd/aqmigrate -src ../aq-memory-plugin/memplug -merge ../aq-memory-plugin/store

# 检查并迁出一份可放进 plugins 的目录
go run ./cmd/aqmigrate -src ../aq-memory-plugin/memplug \
    -merge ../aq-memory-plugin/store -out ../../plugins/memory
```

| 参数 | 缺省 | 说明 |
|---|---|---|
| `-src` | 必填 | 要迁的包目录（含 `.go` 源码） |
| `-merge` | 无 | 要并进同一个包的兄弟包目录，可重复 |
| `-out` | 无 | 目标插件目录；不给 = 只检查 |
| `-name` | 目标目录名 | 插件名（写进清单） |
| `-pkg` | 沿用源包名 | 目标包名 |
| `-entry` | `New` | 入口函数名 |
| `-json` | 关 | 机器可读报告（有错时退出码非零） |

检查项：包形状（`package main`、一个目录里有多个包、子目录）、每条 import 能不能解释、
有没有动态插件入口、包内类型实现了哪些面。有 error 就不迁——先改代码，别让工具替你猜。

迁移做四件事：把主包与 `-merge` 的包合成一个 `plugin.go`（`_test.go` 不拷、import 去重、
去掉 `store.` 这类限定符）、写 `plugin.json`、生成入口骨架。

`plugin.json` 里的 `provides` / `locales` / `capabilities` 抄自代码里 `Manifest` 的字面量
（`provides` 没声明时退回按方法集推断），`name` 取 `-name`，不给就用目标目录名。所以
**输出目录名就是插件名**：想让它叫 `memory`，就 `-out <profile>/plugins/memory`，跟编译期
的目录一致，别让它在 `/plugin` 里换个名字。

**为什么合成一个文件**：装载器逐文件解释，跨文件的前向引用与文件互相引用都装不上。
合成一份源码后没有顺序问题，代价是丢掉文件边界——你维护的是编译期插件源码，改完重跑工具。

源包里已经有同名函数时（编译期插件骨架普遍有 `func New() pluginapi.Factory`），工具不跟你抢
这个名字：入口改叫 `NewFaceSet`，`plugin.json` 的 `entry.func` 跟着改，并打一行提示。
同一个包里两个 `New` 会让 `go build` 报重复声明，解释装载则会按文件序悄悄覆盖，两种都不该
交给你。

**工具不猜构造**。生成的入口里留一行：

```go
i := &inst{} // TODO: 换成你的构造（要 host 或配置就用构造函数）
```

要传什么、初始化顺序对不对，只有你知道。填完把整个目录拷到 `plugins/`，在 `/plugin`
里启用。

如果你的编译期入口本来就是 `Factory` + `Create` 那套（大多数编译期插件都是），不必手抄
初始化，直接复用它：

```go
inst, err := Factory{}.Create(*host)
if err != nil {
	return pluginapi.FaceSet{}, err
}
i := inst.(*plugin) // 同一个包里的具体类型，解释器内断言成立
```

这样一来迁移只剩两行改动，`Manifest` 与 `Create` 的逻辑也留在原处，不会再出现「编译期入口
与动态入口初始化路径不一致」的分叉。

## 11. 能力边界：能做、内核不变量、未提供与自理

插件系统是面向高级用户与开发者的自由扩展面（安装即信任）。这一节列的是接口范围与
架构边界，不是安全禁令。

**能做**：接新厂商的模型、精确计数、能力探测；任何形状的新工具与新命令；接管记忆
（换存储、换组织、换检索）；新输入摄取与新输出镜像；接新 ASR / TTS 引擎（外置服务
形状的唤醒词、声纹、说话人分离）；接 keychain；贡献设置页、面板与通知。

**内核不变量：经契约通道才能做**（会话树只有内核单写者、节点提交后不可变）：

- **动会话树**：插件拿不到写面；改写用户输入、注入消息、以用户身份提交这些动作，由内核
  决定经哪条入站通道开放；开放后落树与模型看到的是同一份，并带来源标识。
- **注入模型上下文**：`prompt` 的 `Sections` 是受信任的系统段（不能替换 persona），`Notes`
  与 `Injector` 按条声明 `Trust`（缺省外部内容套围栏，显式 `host` 不套），`input` 改写最终
  用户消息（写进树与发给模型的同一份）；记忆段走 `Memory.Recall`。没有替换 system / persona 的入口。
- **界面贡献**：使用契约面的面板、设置页与通知；不暴露 Gio、不改宿主主题。

**接口未提供（有真实用例再开）**：

- 读取会话历史与助手输出的入口、订阅每条用户输入（契约只给当前这一条输入或当前草稿）。
- 插件之间的寻址与直接调用：目前只能经内核的工具注册表绕行。
- 后台任务的台账与进度、消息流装饰接口、状态栏挂件位、面板词汇表扩展。
- 进程内编译插件的运行期装载：动态插件是另一种形态（[dynamic-plugin-design.md](design/dynamic-plugin-design.md)）。

**技术上可行、契约不承诺（自行负责）**：

- 自开网络、自己读写文件：不走审计、不走 `Host.Logger`，密钥自理。
- 自己拉起外部程序、自定协议：宿主不认识那个进程（见「自带外部进程」）。
- 自己拿 gio 开窗口：能跑，但主题、字体回退、停用关窗、崩溃域全归你（见「想自己开窗口」）。
- 后台长任务：生命周期只有 `Start` / `Shutdown` 两个锚点，没有任务台账，半截状态自理。

## 12. 发布前自查

- [ ] `Manifest.Name` 唯一、能当目录名；`API` 用 `pluginapi.APIVersion`。
- [ ] `Provides` 里每一项都有对应实现；没有多余声明。声明了 `input` / `prompt` 就实现了对应接口。
- [ ] 用 `plugintest.CheckManifest` / `CheckProvides`（动态插件用 `CheckFaces`）自检过清单与实现；测试用假 Host 独立跑过。
- [ ] 模型错误按 `ModelError` 分类返回（429 带 `RetryAfter`）；密码字段 `Value` 留空、不回显。
- [ ] 用到 `Injector` / `SignalEmitter` 时，`Manifest.Inbound` 里已声明对应通道。
- [ ] 工具名满足 `[A-Za-z0-9_-]{1,64}`，同轮稳定；`Tools` 不做 IO。
- [ ] 所有需要确认的动作走 `Host.Confirm`；没有自造确认 UI。
- [ ] 没有自开日志文件；日志走 `Host.Logger`，kv 名用英文。
- [ ] 落盘只写 `DataDir` / `WorkDir`；不假设别的路径。
- [ ] 供给面方法认 ctx 取消；`Shutdown` 返回后没有残留 goroutine 与句柄。
- [ ] `Start` 同步返回、不阻塞。
- [ ] 界面文案自带 `zh` / `en`；`Node` 只产出词汇表里的种类。
- [ ] 声明了独立设置页的分区，参数确实多到值得占一页。
- [ ] 用 `-bundle` 时，子进程 stdin EOF 就退出、日志接进了宿主。
- [ ] 在干净仓库里跑一遍 `go run ./cmd/aqbuild -plugin ../myplug`，宿主 `git status` 干净。
