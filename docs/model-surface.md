# 模型面文案披露与防漂移
<!-- docs-sync: 2026-12-19 @ ad6e57e -->

> 本文管**进入模型上下文的内置英文文案**：范围、权威处、旁表约定与维护流程。
> 逐条清单在 [model-surface/texts.md](model-surface/texts.md)（生成），中文参考译文与可选说明在
> [model-surface/annotations.zh.yaml](model-surface/annotations.zh.yaml)（手写旁表）。
> 内核其他规格见 [contracts.md](contracts.md)，文档地图见 [README.md](README.md)。

## 为什么要这份披露

进入模型上下文的英文不是界面文案，也不走 `internal/common/i18n`：它们决定模型看到的世界，改一个词就可能改变行为。
散落在代码里时，审阅者只能读源码、读者也分不清哪句是出厂固定文案、哪部分是用户数据或模型自己写的。
这份披露把两类东西摆到明面：

- **原文**：代码里实际拼进请求的英文（提示词片段、注入围栏、状态说明、压缩模板、任务/观察器/转交报告、工具声明）；
- **译文与说明**（可选）：中文参考译文，以及这段文案在什么情况下写入、为什么存在，供审阅与排障时对照。

防漂移靠生成与门禁，不靠人工同步：固定文案集中在 `internal/common/modeltext`，工具声明留在各自的真实注册里，
文档由 `cmd/modelsurface` 从两边生成；原文变了而旁表没跟上，`-check` 会失败。

## 范围

**披露**：

- `internal/common/modeltext.Catalog()` 登记的固定文案：人格与角色卡、`@env`/`@host`/`@mode` 模块、说明与注记、
  注入围栏、时钟与截断注记、压缩摘要提示词、技能注入包装、工具空值与失败占位、记忆标题、
  后台任务/观察器/转交的回执与报告、图表修复与手动重画指令、启动对账报告、`context_compact` 文案。
- 内置工具声明：`toolbuiltin` 注册的全部工具与 `app.CompactTool` 的 `context_compact`，取
  `Spec()` 中的工具名、`Risk`、`Description` 与参数 `Schema`（`Describe` 是确认弹窗的用户面摘要，
  不进模型上下文，不列出）。

**不披露**（不是出厂固定文案，或不由内核负责）：

- 用户输入、文件内容、工具/命令的实际输出、观察器探针输出、外部代理交付的报告正文——它们是数据；
  外壳标签若由内核写死，则属于上面的固定文案（例如围栏与「不可信数据」说明）。
- 模型自己生成的文本与摘要正文。
- 插件、MCP 服务与第三方工具自带的声明：由各自包维护，内核不替它们担保。
- 内置工具执行期的逐条回执与报错仍随各工具实现维护（共享占位、任务/观察器/转交/图表与对账模板已登记）；
  它们不在这份清单里，改动由各自测试锁定。

工具声明在文档里用一个代表性注册结果展示：捕获、桌面、宿主事实、转交与技能目录用最小桩打开，
使按配置才注册的工具也被列全。`delegate` 的 `Available agents` 与 `skill` 的 `<available_skills>`
两段在运行期按配置动态生成，文档里以占位条目示意其形状。

## 权威分工

一套事实只在一处：

| 事实 | 权威处 | 别处不重复 |
|---|---|---|
| 固定英文原文与稳定 key | `internal/common/modeltext`（`Catalog()` 与具名常量/构造函数） | 旁表只存指纹，不再抄一份原文 |
| 工具声明原文 | `internal/adapter/toolbuiltin` 与 `app.CompactTool` 的 `Spec()` | 文档从真实注册生成 |
| 中文参考译文与何时/为何 | `docs/model-surface/annotations.zh.yaml` | 只供人读，不进运行时，Go 代码里不出现中文 |
| 逐条英文原文 + 译文 + 说明清单 | `docs/model-surface/texts.md`（生成，不要手改） | 其他文档不抄条目内容 |
| 范围、约定与维护流程 | 本文 | — |

为什么固定文案单独成包而不是做成运行时查表：调用方直接引常量或具名构造函数，格式串留在 `fmt.Sprintf`
调用处，`go vet` 的 printf 动词检查照常覆盖；运行时不做 key 查表，也不把中文或说明带进二进制。
旁表里的中文因此只存在于文档，不触碰「进入模型上下文的字符串一律英文」的口径。

## 旁表约定

`annotations.zh.yaml` 的每个条目按稳定 key 索引：

- `source`：原文的 SHA-256 指纹（`sha256:…`），门禁据此发现英文已变；
- `zh`：中文参考译文，必填。含 `fmt` 占位符的条目，译文里的实参槽位与格式动词须与原文一致
  （`%s`、`%d`、`%q`、`%.0fs`、`%[1]s` 等按实参序号比较，译文可调整语序但不得漏、错类型）；
- `when` / `why`：可选，分别写「什么情况下把这段写进上下文」与「为什么要有它」。两者缺失不算失败。

工具描述也用同一张旁表，键为 `tool_spec.<工具名>.description`，同样校验指纹与必填译文。
参数 `Schema` 是结构化声明，原文直接展示，不另设译文。

## 生成与门禁

```bash
go run ./cmd/modelsurface              # 校验旁表并重写 docs/model-surface/texts.md
go run ./cmd/modelsurface -check       # 只校验：旁表问题 + 生成文档是否最新（门禁用）
go run ./cmd/modelsurface -ack <key>   # 只刷新该 key 的原文指纹（其他条目不动）
```

`-check` 与 `cmd/ci` 的 `modelsurface` job 会拦下：

- 固定文案缺 `zh`，或 `zh` 的占位符与原文不一致；
- `source` 与当前原文指纹不符（英文改了，旁表没跟上）；
- 旁表里出现 `Catalog()` 与工具清单都不认识的键（孤儿键，通常来自删除或改名后忘了清理）；
- 工具描述缺译文或指纹不符；
- `docs/model-surface/texts.md` 与当前生成结果不一致（忘了重新生成）。

`when` / `why` 缺失不会失败。指纹存在只表示「英文当前是什么」，不承诺译文仍然准确；
改英文时仍要先核对译文语义再 `-ack`——`-ack` 只承认这一条的当前原文，不会顺带改译文。

## 改文案的步骤

1. **改固定文案**：改 `internal/common/modeltext` 的实现；需要新增一条时同步登记进 `Catalog()`（key 稳定、类别归属清楚）。
2. **改工具声明**：直接改对应工具 `Spec()`（仍在原包），不用登记进 `modeltext`。
3. 跑 `go run ./cmd/modelsurface -check`，按报错定位要更新的旁表条目。
4. 更新 `annotations.zh.yaml` 里该条的 `zh`（以及相关的 `when` / `why`）。
5. 跑 `go run ./cmd/modelsurface -ack <key>` 承认这一条的指纹，再跑 `go run ./cmd/modelsurface`
   重写 `texts.md`。
6. 再跑 `go run ./cmd/modelsurface -check` 与相关测试后提交；`texts.md` 与旁表一起进这笔提交。

只改译文或说明时不需要 `-ack`：更新 YAML 后直接重新生成文档即可。

## 边界与约定

- 新增进入模型上下文的固定英文时必须走 `internal/common/modeltext`（常量或具名构造函数），不在业务代码里另写一份字面量。
- 模型面文案一律英文；中文译文与说明只写进旁表。面向用户的界面与日志仍走 `internal/common/i18n`，两套不混。
- 权限档位不进模型面：工具声明与固定文案只写工具固有行为与会话态事实（无人值守说明、`refused` /
  `user denied` 拒绝前缀区分），不出现 `strict` / `full-access` 等档位名或「要不要确认」的枚举（D401）。
- 稳定 key 是旁表的地址：改名等于删一条加一条，需要同时更新旁表并跑一次 `-ack`。
- 生成文档的头部标记由 `cmd/docsync` 维护，不要手改；`cmd/modelsurface` 写文件时会保留原有标记。
