# Tier-3 动态插件（运行期装载）设计规格
<!-- docs-sync: 2026-12-23 @ 02f0e9f -->

> 定位：第三种插件形态——**进程内解释装载普通 Go 源码、运行期从目录扫描、不用重编宿主**。
> 三级模型的总形状见 [contracts.md](../contracts.md) §6.2；Tier-1 的完整契约见
> [plugin-guide.md](../plugin-guide.md)（作者面）与 [plugin-design.md](plugin-design.md)（内核侧）；
> 本文不重复也不改动上述两篇的结论。路线变更的动机与否决见 [decisions.md](../decisions.md) 的
> D357（取代 D344 的 wasm 路线）。

## 1. 定位与范围

Tier-3 回答的是 Tier-1 答不了的那个问题：**插件作者怎么做到「不改上游仓库、不重编宿主」**。
答案是宿主里嵌一个 yaegi 解释器，插件是一份普通 Go 源码，放进目录就能用。

三句边界，先立住：

1. **装的是 Go 源码，不是编译产物**：yaegi（纯 Go 解释器，Traefik 出品）在进程内解释执行，
   宿主仍然无 cgo、单二进制，插件作者连编译器都不用装。
2. **供给面与 Tier-1 同权**：插件实现 pluginapi/v1 的接口，宿主按同一套 type-assert 纪律
   挂载——工具、命令、面板、摄取、输出、模型、语音、记忆、密钥全部开放，联网自由。
3. **信任模型 = 本机可信代码（同 Tier-1），不是沙箱**：用户在管理面启用一个插件，即
   对它的源码给出完整信任——放行子进程、联网、宿主服务，不做运行时降权。与 Tier-2（进程隔离）、
   Tier-1（编译期、同信任级）构成三级阶梯；Tier-3 的独特卖点是「即放即用 + 能力全量」，
   不是隔离。

D344 的 wasm 路线（只工具面 + 强沙箱）被 D357 取代：与 MCP 的差异化不足，且自由联网
（宿主代理 socket）会亲手拆沙箱边界。wasm 档的隔离需求由 Tier-2 的进程形态承担。

三档统一按「安装/启用即信任」，宿主不对功能面做安全裁决，`capabilities` 只作展示与审计
归组；需用户知情与可关的是来源标注、注入开关与确认链（D419）。隔离与信任是两件事。

## 2. 为什么是 yaegi

Go 没有可用的运行期编译代码加载。四条路的结论（wasm 路线的否决见 D357）：

| 路线 | 结论 |
|---|---|
| `plugin` 包 | 否：Windows 不支持、没有卸载、两边构建参数必须一致 |
| `-buildmode=c-shared` | 否：要 cgo、双 Go runtime 同进程 |
| 交给独立进程（MCP 已覆盖） | 不是「运行期装载」的答案，是另一个形态 |
| **yaegi 解释器** | 是：纯 Go、Windows 可用、加载源码零编译、真 Go 接口零 ABI |

代价要认：解释执行比原生慢数倍；不是安全沙箱（同进程，坏插件能伤宿主）；插件自起的
goroutine 在卸载时回收不掉；泛型支持有缺口、yaegi v2 过渡期有跟进成本。这些限制与
「同权能力 + 零编译」是同一笔账。

## 3. 宿主侧形状

- **解释器**：yaegi `interp.Interp`，每插件一个实例。符号表 = 标准库**子集**
  （`internal/adapter/yaeplug/stdlibsub`，范围与取舍见 §4 第 2 条）+ pluginapi 导出表
  （`pluginapi.Exports()`，v1 新增文件）
  + 接口包装表：yaegi extract 为 pluginapi 生成的 `_X` 包装类型（实例的供给面要
  以二元接口穿出解释边界，包装类型只被宿主装载器持有，放 `adapter/yaeplug`，
  冻结模块不背这坨生成代码）。
- **接入点**：与 Tier-1 同一个——解释出的 `Factory` 交给 tierone 注册表（Registry 增加
  动态注册入口），状态机、启停写回 config、`/plugin` 管理面、记忆独占校验全部复用
  Tier-1 的既有实现，零重造。
- **挂载**：tierone 现有的 `implements()` assertion 词表原样工作——动态插件的实例实现了
  哪些接口，就挂哪些面，与编译期插件无任何区别。
- **宿主服务**：`pluginHostFor` 同权注入（目录、locale、Secrets/Blobs/Confirmer/Environ）。
  Tier-3 与 Tier-1 同信任级别，不设服务差等。

## 4. 解释器装配与黑名单

1. **加载**：读插件目录的非测试 `.go` 文件（`_test.go` 跳过），按文件名序逐个
   `interp.Eval`，最后按清单入口取工厂。逐文件意味着同一包里「后面文件定义的符号，
   前面的文件看不见」——被引用的文件文件名要排在前面（作者侧的迁移工具把整包合成一个
   文件，绕开这条）。
2. **符号边界与标准库范围**：符号表 = **标准库子集**（`internal/adapter/yaeplug/stdlibsub`）
   + pluginapi 导出表 + 预注册第三方表，不用 yaegi 的全量 `stdlib.Symbols`。原因在体积：
   全量表用 `reflect.ValueOf` 引用 317 个包的导出符号，链接器的死代码消除一个都删不掉，
   `database/sql`、`debug/elf`、`net/http/httptest` 这些插件永远走不到的包会全进二进制
   （同一份源码实测 81 → 72 MiB；只 import 解释器的空程序 31.5 → 8.0 MiB）。yaegi 作者
   在 traefik/yaegi#1555 给的口径也是「自己写一份只含需要的包的 stdlib」。

   清单（30 个）：`bufio` `bytes` `context` `crypto/rand` `encoding/base64` `encoding/hex`
   `encoding/json` `errors` `fmt` `io` `maps` `math` `net` `net/http` `net/url` `os`
   `os/exec` `os/signal` `path` `path/filepath` `regexp` `slices` `sort` `strconv` `strings`
   `sync` `sync/atomic` `time` `unicode` `unicode/utf8`。加一个包：从 yaegi 同版本的
   stdlib 目录拷 `go1_22_<名字>.go`、把 package 行改掉、同步本节清单——清单同时是
   `SupportedImports()` 的内容，所以迁移检查工具与装载器永远同口径。

   排除项：`unsafe` / `syscall`（yaegi 的受限 stdlib 本就不提供）；`os.Exit` 从 `os`
   包里剔除（yaegi 自己也把它换成了 panic wrapper，剔除让缺符号在装载期就报出来，
   而不是等调用才炸）。

   **`os/exec` 是手写表**：yaegi 的生成清单里根本没有它（只有 `os os/signal os/user`），
   没有 `go1_22_*.go` 可拷，`stdlibsub/exec.go` 是一张十来行的 `reflect.ValueOf` 表
   （类型 + 包级函数，`Cmd` 的方法由解释器反射自动获得）。这张表不随 gofmt / vet
   校验，标准库增删导出符号时它不会报错——加符号要手工补一行，`TestExecSubprocess`
   真跑一次子进程把「能拉起、能取回 stdout」钉住。

   这不是安全边界——解释代码仍可做进程内任何 Go 能做的事——只是防「写坏」与体积取舍：
   全量表的代价是每个用户都背十几兆自己用不到的代码。
3. **预注册第三方符号表**：stdlib 之外，宿主可把精选第三方库的符号表（yaegi extract
   生成，contrib 形状）编进二进制，动态插件即可 import 该库。逐库评估后只增不改：纯 Go、
   许可入 THIRD-PARTY-NOTICES、体积与依赖风险过审才进表；插件作者不能自带依赖——表里没有
   的库 import 即报因。首批清单（随 T3 落盘，逐库实测锁在 `thirdparty_test.go`）：
   `gopkg.in/yaml.v3`、`github.com/BurntSushi/toml`、`github.com/google/uuid`、
   `golang.org/x/net/html`、`golang.org/x/text/encoding`（含 `simplifiedchinese`）、
   `golang.org/x/text/transform`、`golang.org/x/crypto/ssh`（ssh 只进表不联动网络，
   握手由插件自己写）。
3. **panic 边界**：宿主在每次跨解释器调用处 recover；插件 panic = 该次调用失败 +
   日志一行，实例照 Tier-1 的死亡重建纪律处理。
4. **panic = 该次调用失败，实例不自动重建**：装载器在每次跨解释器调用处 recover，
   panic 收成该次调用失败 + 一条报因，实例保持 Active、下一次调用照常进来。没有
   「死亡」态与自动重启循环（Tier-2 的限次退避为子进程崩溃而设，解释器场景实例没死）；
   重建 = 既有启停语义——重新启用即 Create 新实例，不复用旧实例。
5. **不试图杀 goroutine**：插件自起的 goroutine 在卸载后仍存活（yaegi 固有），文档警告
   作者：长驻 goroutine 由插件自己管理生命周期，宿主不提供杀死手段。

## 5. 供给面与接入

与 Tier-1 完全同表：`ToolProvider`（工具）、`CommandProvider`（命令）、`ViewProvider`
（面板）、`Ingestor`（摄取）、`OutputAdapter`（输出）、`LanguageModel`（模型）、
`Transcriber`/`Synthesizer`（语音）、`Memory`（记忆接管，独占语义照 D342）、
`SecretProvider`（密钥兜底，照 D356）。消费语义也逐条照 D356：llm 链中一环、语音
启用即接管（第一个赢）、摄取内置优先、输出扇出、密钥兜底。

唯一的新约定是入口：插件包须暴露

```go
func New(cfg *v1.Host) (v1.FaceSet, error)
```

形式的工厂函数（名字与签名在 §6 清单里声明），FaceSet 的各供给面字段由作者在自己的
具体实例上赋值，拿到的集合走 tierone 的既有生命周期（Start/Shutdown）与挂载纪律。

**为什么入口返回 FaceSet 而不是 `v1.Instance`**：yaegi 解释出的值只能在**静态赋值点**
生成二元接口的包装（`interp.genInterfaceWrapper`），运行期 type assertion 与编译侧
reflect 都看不到解释类型的方法集——实例若只以 `v1.Instance` 穿过解释边界，宿主就再也
断不出它还实现了 ToolProvider 等其它面。让作者在返回处逐面赋值，包装器恰好在每个面
上生成一次；作者侧的写法是字段赋值（实测成立），不是组合字面量直接塞具体值（实测
不包装、跨边界即 panic）：

```go
func New(cfg *v1.Host) (v1.FaceSet, error) {
	i := &inst{...}
	var fs v1.FaceSet
	fs.Instance = i
	fs.Tool = i // 实现了哪个面就赋哪个，没实现的保持 nil
	return fs, nil
}
```

作者侧把已有插件改造成这个入口（检查、摊平目录、生成骨架）见
[plugin-guide.md](../plugin-guide.md)「同一个插件，换成动态形态」，工具是 `cmd/aqmigrate`。

装载器对 FaceSet 与清单 `provides` 做一致性校验（声明了面但字段为 nil、或赋了未声明的
面，都拒载并报因），然后把 FaceSet 装进一个固定转发适配器交给 tierone——tierone 的
`implements()` 词表、`checkProvides` 自检、记忆独占校验看到的仍是普通实例，零改动。

## 6. 发现与清单

与 Tier-2 同一个目录、同一个文件名；清单不再有 `mcp` 段，`entry` 段标识 Tier-3
（Tier-2 的发现扫描遇到带 `entry` 段的清单静默跳过）：

```
<profile>/plugins/<name>/plugin.json   {"name": "...", "entry": {...}, ...}
<profile>/plugins/<name>/*.go          插件源码（可多文件，一个包）
```

```json
{
  "name": "unit-convert",
  "entry": {"pkg": "plugin", "func": "New"},
  "provides": ["tool", "command"],
  "capabilities": [],
  "locales": ["zh", "en"],
  "risk": "safe"
}
```

- `entry` 声明工厂函数所在包名与函数名（函数签名固定为 §5 的
  `func New(cfg *v1.Host) (v1.FaceSet, error)` 形状，签名不符即拒载并报因）。
- `provides` 用 tierone 的供给面词表名（`tool` / `command` / `view` / `llm` /
  `memory` / `ingest` / `output` / `transcribe` / `synthesize` / `secrets` /
  `settings`）：它就是 `v1.Manifest.Provides` 的来源，驱动 provides 自检与记忆
  独占校验，也是装载器对 FaceSet 做一致性校验的基准。缺省 = 不供给任何端口。
- `capabilities` 沿用 Tier-2 的展示语义（`network` 等），只进 `/plugin` 展示与
  审计归组，不触发授权。
- `locales` 是插件自带的 UI 文案语种，进 `v1.Manifest.Locales`，缺省 = 无 UI 文案。
- `version` 可选，填语义化版本 `MAJOR.MINOR.PATCH`，进 `v1.Manifest.Version`。`depends` 可选数组，每项字段为 `name` / `min_version` / `optional`，进 `v1.Manifest.Depends`。语法、版本下限与依赖图校验统一由 tierone 的清单校验执行，本包只做 JSON 解析与字段映射。
- `api` 字段**没有**：进程内只有一份 pluginapi，契约版本由宿主单方面决定（§8.3），
  插件用了 v1 没有的符号 = 解释报因，自然暴露版本差。
- `risk` 缺省按发现源默认 **Confirm**（同 D328 的 plugins 目录规则）。
- 清单里的 `name`、目录名必须一致：目录名是给人看的删除对象，不一致会让人删错。
- 实际挂载哪些面由 FaceSet 与 `provides` 一致性校验共同决定（§5）；`capabilities`
  声明而实例没实现的，管理面标「声明未生效」。

## 7. 启停与运维

1. 状态键沿用 `plugins.<name>.enabled`（D31 语义）：键缺失 = 启用。
2. **启动时扫描**：启动期扫目录、逐个解释装载并按 config 恢复启停，失败只记一行、
   不写盘；**运行时重扫**：`/plugin reload` 手动触发，不做文件监听自动重载。重扫的
   语义：目录还在的插件停掉活实例、重新解释、换上新工厂与清单（tierone 的 Swap）；
   目录已删除的插件停掉并摘除条目（tierone 的 Unregister）；新目录照常注册。之后全部
   动态插件按 config 恢复启停（与启动扫描同一语义，不写盘）。编译期插件不参与重扫。
   动态插件有活跃硬依赖方时，停掉、换装或卸载按级联停用处理。依赖方被停用并标出阻塞原因。重新注册或换装完成后，按依赖方持久化的启用意图恢复；依赖方意图不改写。
3. 启用、停用走 tierone 状态机，全程不重启进程。清单校验、硬依赖拓扑与意图见 contracts §6.6。级联启停与等待依赖记日志和审计。
4. 运行期故障（panic / 拒载）→ 实例标记死亡并在下次启用时重建；重建限次 + 退避，
   数值沿用 Tier-2 的常量（3 次、1 秒起）。
5. `/plugin list` 里显示 `source: plugins`、`transport: dynamic`；审计口径与 Tier-1
   同一句实话：调用记在审计日志的工具名下，反查不到所属插件。
6. 设置窗的插件页只读展示，不提供安装入口（装插件 = 用户往目录里放文件）。

## 8. 版本纪律

1. **契约就是 pluginapi/v1，无独立 ABI**：v1 只增不改的既有纪律（manifest.go）覆盖
   动态插件；yaegi 的解释器版本兼容由依赖升级时的全量门禁兜住，不单独承诺。
2. `pluginapi.Exports()` 是 v1 的新增文件：符号表只增不改，接口签名冻结纪律不变。
3. 插件源码依赖宿主 pluginapi 的哪个版本，由宿主解释器单方面决定（进程内只有一份）；
   插件用了 v1 没有的符号 = 拒载并报因，自然暴露版本差。

## 9. 能力边界清单

**能做（信任模型内不设限）**：pluginapi/v1 的全部供给面；预注册范围内的标准库与第三方库
（§4 第 2 条清单）；自由联网（`net/http`，可自建客户端）；拉起本地子进程并经
stdio/TCP/HTTP 与外部程序通信（`os/exec`）；拿宿主注入的密钥与附件库；
对 `<profile>/plugin-data/<name>` 做持久化；本地化文案；注册信号处理器覆盖宿主的
Ctrl+C 语义（`os/signal` 多订阅者并存，`signal.Reset` 可回退）。

**不提供 / 不承诺（不是安全边界）**：进程隔离（崩溃伤宿主——panic 有边界但资源不隔离）；卸载杀
goroutine（作者自管）；强沙箱（要隔离走 Tier-2）；性能敏感的纯计算（解释慢，走 Tier-1
编译期）；`unsafe` / `syscall`（符号表不含，不是沙箱）；自带第三方依赖（符号表里没有的库
import 即报因，可用面见 §4 预注册表与标准库清单）。

## 10. 验收

形态是「往目录里放一份 Go 源码，`/plugin enable` 之后六面能力全量生效」：

1. **装载端到端**：testdata 动态插件（工具 + 命令 + 面板三面）装载、取面、调用、
   错误回传各一条；rebuildTierOneCommands 与 pluginview 的既有测试路径复用。
2. **边界**：插件调 `os.Exit` 被符号黑名单拒（解释报错，宿主存活）；插件 panic 被
   recover 成该次调用失败，实例保持可用、下次调用照常。
3. **隔离**：工具与命令按统一命名空间与渐进短名走（D358）——两个动态插件同名工具
   不互相覆盖（撞名者以全名可达）；一个插件拒载不影响另一个（软启动）。
4. **管理面**：`/plugin list` 能看到（transport: dynamic）、启停即时生效、config 写回
   正确、`/plugin reload` 重建实例。
5. **回归**：默认构建不引入任何插件；pluginapi 的独立性测试守住 v1 只依赖标准库
   （Exports 文件也不例外）。
