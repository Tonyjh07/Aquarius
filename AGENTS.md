# AGENTS.md — Aquarius 项目协作指南

面向 AI 编码代理的操作说明。**动手前先读 [docs/README.md](docs/README.md)**（文档地图，含节号对照）
与 [docs/contracts.md](docs/contracts.md)（内核契约，权威，中文）；
本文件只放干活需要的规则与命令。规则冲突时：用户显式指令 > 本文件 > 你的习惯做法。
**每篇文档写给谁、管哪部分事实**见 [docs/README.md](docs/README.md)（文档地图），
要改文档先在那里找到它的位置。

## 项目概览

- **Aquarius**：面向个人的极简 AI 助手（对话优先、多模态出入、文档记忆、可插拔工具/模型）。
- **技术栈**：Go ≥ 1.27.5（D30 的 go-sdk 要求 1.25 → D137 为 x/net 漏洞 1.26 → 为清 stdlib 漏洞升到 1.27.2 → 同一理由升到 1.27.3 → 1.27.4 → 1.27.5 清 `net/http` / `http2` / `encoding/json` 四条，GO-2026-7038/7049/7051/7052），单二进制交付（`go build ./cmd/aquarius`），无 cgo，纯 Go 依赖优先。
- **当前状态**：当前版本与已完成事项见 [docs/roadmap.md](docs/roadmap.md)（进度档案：版本索引 + 每版一节 + 早期开发期里程碑附录）；**接下来做什么见
  [docs/plan.md](docs/plan.md)**（规划的唯一维护处，工作稿：会频繁重排，**别的文档不要引用它的
  节号**）；内核契约见 [docs/contracts.md](docs/contracts.md)，暂缓事项见 plan.md 末节。工程经验与边界见
  [docs/development.md](docs/development.md) 的「工程准则与边界」。
  当前开发分支 `main`（`v1.7.0` 已于 2026-12-19 发布）；发版收口后把版本分支并回 `main` 再删。
- **语言约定**：文档与注释用中文；标识符、commit message 用英文。**进入模型上下文的字符串**（system 提示、工具声明与参数描述、工具回填结果/错误）一律英文；**面向用户的界面与命令文案走 `internal/common/i18n` 文案表**（`zh` / `en` 两套，代码里不写中文字面量，D275 / contracts §7.8）；**运行日志的文案同走这套表**（五段式、`internal/boot/logging`，event/action 给 key，D276 / contracts §7.9），上下文标识与 key 名用英文；开发者诊断与测试输出用中文。文档文风按 STC 写；项目词表与例外见 [docs/stc/terms.aquarius.yaml](docs/stc/terms.aquarius.yaml)，规则入口见本文末尾的 STC 段。

## 本机环境

与这台机器绑定的东西——工具链绝对路径、WSL 发行版与已装的 apt 包、镜像与 DNS、临时目录——
写在 `AGENTS.local.md`，**不入库**（`.gitignore` 已排除）。它不是仓库规则的一部分：换一台机器
就没有这份文件，下面各节的命令照常跑，只是要先按 [docs/development.md](docs/development.md)
把工具链、WSL、模块代理配好。本文件只管「需要配什么、为什么」，配成了什么样放在本地那份。

`AGENTS.local.md` 建议只记：Go 用户级 env 的 `CC` 指向、WSL 发行版与一次性 apt 清单、
受限网络下可用的 apt 镜像与 DNS、代理工具的临时目录。

## 硬性规则（违反即错误，无例外）

1. **依赖方向**：`domain` 不得 import 任何端口、适配器或三方 SDK；只允许 `adapter → port ← app → domain`。
2. **节点不可变**：`conversation.Message` 创建后只读。用户"修改"永远走 `Revise`（创建同级新节点），
   `Carry` 模式用**边转移**实现（不许拷贝子树）。
3. **流式不进领域**：增量只流经 UI；一段生成结束一次性 Commit 不可变节点（没有插话时一轮 = 一段，
   有插话才切段，段只由引导消息产生）。落到盘上的节点永远不含「还没定稿的增量」。
4. **两个稳定级**：`internal/port` 可自由重构；`pluginapi/v1` 只增不改（独立 go.mod、
   严格 semver、版本号独立于宿主且只随契约变化打 tag，D407，Tier-3 动态插件共用同一份契约、
   无独立 ABI，D357），类型独立，禁止外部插件编译到内核类型上。
5. **内置不享特权**：内置工具/存储/模态适配器一律经端口契约接入，禁止在 app/domain 里直连具体实现。
6. **插件不得直接操作会话树**：一切经内核中转。
7. **无工作区概念**：不要引入项目根/cwd 工作区/文件索引/文件监听之类的抽象。
8. **密钥安全**：密钥优先经 `port.Secrets` 按名取用；`config model.api_key` 允许明文但启动必警告、空值回落 `secret:AQUARIUS_OPENAI_KEY`（D35）；密钥不写入日志、会话树或附件。
9. **横切能力走装饰器**：重试（含 429 退避）/截断/审计在 main 的装配处叠加端口装饰器，不进插件 API、不散落进业务代码。
10. **决策编号不进用户面**：`D<n>` / `§<n>` / 里程碑（`M0–M4`）/ 内部迭代标记（`S4c`、`S7b`、`Tier-1`）只属于
    `docs/contracts.md`、`docs/overview.md`、`docs/decisions.md`、`docs/decisions-records.md`、`docs/roadmap.md`、`docs/plan.md`
    与**代码注释**。**禁止出现在**：
    - 界面文案（标签、提示、占位、按钮、空态、确认句、关于页）；
    - `port.CommandInfo.Desc` / `Usage`（`/help` 与命令浮层共用的用户面文本）；
    - 会进用户视野的日志与报错（CLI 的 `stderr`/`stdout`、`warnf`/`logf` 的面向用户行）；
    - 面向用户的 README / 示例配置说明。
    用户要读到的是**行为与理由**，不是内部编号（要写「服务端不认的参数会被剔除」，不要写
    「（D34）」）。确需溯源时在**注释**里写编号，用户面只留可理解的说明。新增字符串字面量前先自检；
    测试里锁断言用 `_test.go`（测试输出不面向用户）不受此限。
    **同一口径也管注释**：注释里的编号是溯源锚，不是结论——去掉编号后那一段仍得是一句能读懂的话
    （`// 权限判定：风险档与路径档各管一列（D22）` 可以，`// D22 两列分工` 不行）。
    `internal/boot/comments_test.go` 守着这条：连续注释去掉编号后不足 12 个可见字符即失败。
11. **文档按地图落位，一个事实只在一处成文**：写之前先在 [docs/README.md](docs/README.md) 找到那篇
    的职责；同一件事别在第二处复述一遍（复述的那份迟早和权威处对不上）。分工与流程见
    [文档纪律](#文档纪律)。文档按 [docs/README.md](docs/README.md) 的角色表写，当前为真一律现在时——
    不写批次、版本、未来与沿革；理由进 decisions，未来进 plan 与 next-stage，过去进 roadmap 与 releases。
    用户面与插件作者面文档同样受第 10 条约束，不出现内部编号与术语。
12. **程序加进模型上下文的每一样东西，用户都应当能关掉**：时间注记、环境与宿主信息、工作档位、
    人格尾注入等，凡是程序替用户塞进 system 或请求的内容，都要有明确的关闭入口（配置键、
    `context.disabled`、`prompts.mode_form=off`、`[[none]]` 之类）；关掉之后既不注入，也不在
    界面和命令里假装仍在生效。新加一类注入时，把开关与「关掉之后的行为」放在同一笔里一起做。

## 常用命令

```bash
go build ./cmd/aquarius        # 构建二进制
go test ./...                  # 全量测试
go test -race ./...            # 竞态检测（合入前必过）
go test -tags aqvalidate ./... # 变更后整树自检（改领域变更路径时必跑，D215）
go test ./internal/domain/... -run TestProperty -count=50   # domain 性质测试加密跑
go vet ./...                   # 静态检查
gofmt -l .                     # 格式检查（应无输出）
go run ./cmd/linuxgate         # 非 Windows 门禁：WSL 内 linux 目标的 build + vet（D119）
go run ./cmd/docsync           # 刷新文档头「更新日期 + 代码基线」标记（改过的用今天+HEAD，其余按历史）
go run ./cmd/aqbuild -plugin <插件仓库>   # 构建带某个 Tier-1 插件的二进制（参数见 plugin-guide.md §10.1）
go run ./cmd/aqmigrate -src <插件包目录>   # 检查/迁移成 Tier-3 动态插件（-merge 兄弟包、-out 目标目录，见 plugin-guide.md §10.4）
go run ./cmd/ci                # 本机门禁（default 档，合入前）；-profile=fast / full 见 development.md
go run golang.org/x/vuln/cmd/govulncheck@latest ./...   # 依赖漏洞体检（D137；需网络）
```

- **依赖漏洞体检**（D137）：`govulncheck` 报的是**可达**漏洞（按调用栈判定，不是简单版本比对），
  所以「升了 x/net 却仍报 stdlib」这类结论要以它的输出为准，别凭 CVE 列表猜。用法：改动
  `go.mod`（加/升依赖）后跑一次；`exit status 3` = 有发现，非工具故障。网络不可用时跳过并
  在 PR 说明里注明（不要因为连不上就算门禁失败）。

- **非 Windows 门禁**（`go run ./cmd/linuxgate`）：Gio 在 Linux 上必须 cgo，Windows 上不存在
  「一条 `GOOS=linux go build`」的口径——该工具经 WSL 用原生 Linux 工具链跑 `go build ./...`
  + `go vet ./...`（vet 覆盖 `_test.go`）。前置与网络注意事项见
  [docs/development.md](docs/development.md) 的"非 Windows 门禁"。

- **`-race` 在 Windows 需要 C 编译器**（`-race` 走 cgo）。装一个 MinGW 系的编译器（WinLibs 的
  gcc 或 LLVM-MinGW 的 clang 都行），再把 Go **用户级** env 的 `CC` 指过去
  （`go env -w CC="…\bin\<编译器>.exe"`，写入 `go env GOENV` 那个文件、**不进仓库**），
  之后 `go test -race ./...` 直接可用，不必每次设环境变量或改 `PATH`。
  只把编译器追加到 `PATH` 末尾不够：`PATH` 上常见的第一个 `gcc` 是 Cygwin 的，Go 明确拒绝它
  （`don't use the cygwin compiler to build native Windows programs; use MinGW instead`），
  必须用 `CC` 显式指定。自检 `go env CC`，排障细节见 [docs/development.md](docs/development.md)
  的「环境与门禁」；这台机器上配成了什么写在 `AGENTS.local.md`。

## 代码风格

- `gofmt` 即风格；不引入额外格式化/lint 工具，除非用户要求。
- **行尾一律 LF**，三处同口径：`.gitattributes`（`* text=auto eol=lf`）+ 仓库级 `core.autocrlf=input`、`core.eol=lf`
  （`.git/config`，不改全局）。核对用 `git ls-files --eol`：文本应全为 `i/lf w/lf`，二进制 `-text`。
  若 `gofmt -l .` 突然报出一片文件 = 工作副本被写成了 CRLF（checkout/rebase 老坑），
  `git checkout -- <file>` 让 git 按属性重写，**不要手改文件内容**；本仓无 `.bat/.cmd/.ps1/.sh`，无 CRLF 例外。
- **接口由消费方定义、保持小**（1–3 个方法）；`context.Context` 作为外部调用的第一个参数。
- 错误用 `fmt.Errorf("...: %w", err)` 包装保留错误链；不 panic 做控制流。
- 值对象用具名类型（如 `conversation.MessageID`），不裸用 `string`。
- 导出符号写注释；命名跟 [docs/overview.md](docs/overview.md) 的统一语言对齐（如 Revise/Carry/Fresh/Head/Part/Job）。
- 每个端口的实现在 `internal/adapter/<name>/`，一个适配器一个目录；测试替身放测试文件内或 `internal/adapter/fake/`。

## 编辑 UTF-8 文件的纪律（严禁 PowerShell 替换）

本仓文本（代码注释、文档）以 **UTF-8 中文**为主。改这类文件时按下面来，违反的代价是**把
仓库内容写坏**：

1. **优先用专用编辑工具**（edit/write），不落 shell。
2. 必须走 shell 时，**用 Python**（`python` / `python3` / `py`，PATH 上哪个在就用哪个），
   读写都显式 `encoding="utf-8"`。**严禁用 PowerShell 的 `-replace` / here-string /
   重定向** 去改 UTF-8 文件：PowerShell 5.1 把无 BOM 的脚本按 ANSI 读，脚本里的中文字面量
   先烂一遍，轻则解析失败，重则**把乱码写回文件、静默损坏仓库**（2026-10-09 实测踩中：
   临时补丁脚本全 hang 在编码上，改也不是不改也不是）。
3. **一次性脚本不进仓库**：写到系统临时目录（本机常用哪个见 `AGENTS.local.md`），
   用完删；本仓只留 `.go` 与文档。
4. **写完自查**：`git diff --stat` 看改动面，`git diff` 抽查中文是否完好（注意终端显示本身
   也可能是乱码，以 `git diff` 内容为准）。发现乱码 `git checkout -- <file>` 回滚重做，
   **不要试图去"修那个乱码"**（越修越坏）。
5. 文件写入口径与既有文件一致：UTF-8 **无 BOM**、LF 行尾。

## 测试要求

- **改动 domain**：必须带/改性质测试。核心不变量两条（树合法、节点不可变）必须持续可证；
  改到变更路径（`AppendCommitted`/`Revise`/`Prune`/`InsertCommitted`）时，另跑
  `go test -tags aqvalidate ./...`（该构建下每次变更后自检整树，D215）。
- **改动 app**：用脚本流 LLM + 收集器 Presenter + 脚本队列 Prompter 做交互回放（golden 测试），
  禁止测试里起真实网络。
- **改动 adapter**：跑该适配器的契约测试（临时目录/假 server）；LLM 适配器用录制流回放。
- **端到端验收**（如"摄取 → 附件入库 → 装配内联"）：可在测试中借用真实适配器（临时目录）串联，
  但**生产代码**的跨层直连仍被禁止（依赖铁律只约束非测试代码）。
- **改动 mcpgate/插件宿主**：用测试内假 MCP server（stdio）覆盖：发现、调用、超时、崩溃重启、授权拒绝。
- 新行为补测试，修 bug 先写复现测试。全部测试 + `go vet` + `gofmt` 通过才算完成。

## 文档纪律

一套事实一套写法，读者不同不等于可以各写一份结论。

| 写什么 | 放哪 | 别放什么 |
|---|---|---|
| 代理必须遵守的硬性规则、命令、提交要求 | 本文件（AGENTS.md） | 流程细节、设计理由 |
| 普通开发规则、门禁、测试手段、How-to | [docs/development.md](docs/development.md) | 硬性规则（以本文件为准） |
| **未来**做什么、顺序与批次 | [docs/plan.md](docs/plan.md) | 已拍板的结论、做完的事 |
| **做过**什么、对应哪条决策 | [docs/roadmap.md](docs/roadmap.md) | 计划、待办 |
| 决策索引：一行结论 + 状态；规则与预算在 [docs/decisions.md](docs/decisions.md) | [docs/decisions.md](docs/decisions.md)；展开记录在 [docs/decisions-records.md](docs/decisions-records.md) | 规格复述、实现步骤、状态与排期 |
| 内核**现在为真**的规格 | [docs/contracts.md](docs/contracts.md) | 演化史、否决理由 |
| 用户怎么做 / 字段与权限 / 磁盘形状 | guide · configuration · usage · storage | 内部编号、设计推演 |
| 当前为真文档的现时态、角色边界、禁内部编号与临时材料引用 | [docs/README.md](docs/README.md)「文档角色与现时态」、[internal/boot/docs_test.go](internal/boot/docs_test.go) | 批次、版本、沿革、内部编号、plan 指针 |

- **一个事实一处权威**，别处只留一句结论加指向。同一件事不要在两篇里各写一遍——尤其别在 plan 里
  复述决策、在 decisions 里复述规格、在 roadmap 里写待办。
- **够格才进 decisions，默认不发号**：调参、样式、动画曲线、导出呈现、单次修复只写提交说明与
  roadmap，不发号、不进索引；触及 `go.mod` / domain 持久化结构 / config schema / `pluginapi`
  协议 / 磁盘格式才发号（完整分流表见 decisions.md 文件头第 3 条）。**编号是历史地址，不是质量
  认证**——它只说明这条结论曾在某时点被记录，当前真值看状态列。实现口径（谁先关、等几秒、用哪个
  字段）进 contracts 或代码注释；配置默认值进 configuration；做完的事进 roadmap。决策正文写动机
  与否决，不抄步骤。
- **先文档后代码**：设计有变，先改对应篇目（+ 够格时补 decisions），再动代码。改完按
  [docs/README.md](docs/README.md) 的节号对照表检查别处的引用是否还指得对。
- **改动某篇某节之后**：按文件名搜一遍别处是否残留旧口径（口径变了就是事实变了，不只是「补一句」）。
- **改了 `docs/**/*.md` 或 `README.md` → 提交前跑 `go run ./cmd/docsync`**：它把标记写成
  「代码基线」`date(X) @ X`——内容改过的用今天 + HEAD，没改过的按 git 历史找回最近一次内容
  改动的日期与其父提交。**写与验是同一个式子**：钩子用 `docsync -staged` 在提交那一刻验
  （索引里的值必须等于这次提交的规范值），门禁用 `docsync -check` 按当前状态重算验。标记
  是 HTML 注释，渲染后不出现，别手写、别删。**不单独为刷新标记成笔**：正文没变就别碰标记；
  把漂移的旧值改成规范值可以单独成笔（那是修），偶尔滞后一两个提交属正常。
- 编号不进用户面（硬性规则 10）；存档（`docs/archive/`）只读；本机路径不进仓库文档。

## 提交与 PR

- Commit message（**标题与正文一律英文**，祈使句）：`feat: ...` / `fix: ...` / `test: ...` / `docs: ...` / `refactor: ...`。
  正文同样用英文写「为什么这么改」，决策编号、路径、标识符照原样嵌在英文句子里，不要整段中文。
- **一笔 = 一件能独立回退、独立说清的事，按自然边界算，不按文件数或步骤数算**：一次实现里只有能单独
  回退、单独解释的改动才值得分开；同一目标下的机械推进——同一重构按文件逐个拆、同一功能的第 1/2/3 步、
  实现与它的测试——必须合成一笔。不为「历史整齐」「方便 review」硬拆。
- PR 说明里写清：改了什么、对应哪一篇的哪一节/哪条决策（如 D22）、如何验证。
- **代码、决策记录、contracts 同步与测试合成一笔**：触发理由与否决项写进提交正文。不拆
  `decide` / `mark done` 两笔——拆开后两个中间态都不能独立回退：回退代码留下文档声称已完成，
  回退文档留下代码没有动机。**文档自己就是交付物时**才单独成笔：规则文本修正、防空刷 hook、
  文档标记刷新、归档压缩、存量编号批量降级。
- **推送由用户执行**：代理做完提交与本地门禁就停，`push`（含 `--force-with-lease` 与改写历史后的强推）
  只在用户明确要求时做；用户没说推，就把提交留在本地并告知待推。

### 发版与版本 tag

- **版本信息单独成笔、tag 打在它上面**：发版时把「Windows 资源版本 + 发布说明」收成一笔
  提交（如 `chore(release): v0.1.0`），**`vX.Y.Z` 版本 tag 指的就是这一笔**——不要打在之前
  任意一笔功能提交上，也不要让版本号散落在多笔里。
- 该笔通常包含：`docs/releases/vX.Y.Z.md`（发布说明）、`cmd/aquarius/winres/winres.json` 的
  `fixed` / `info` 两处版本（改了才动）、以及 `go generate ./cmd/aquarius` 重生成的
  `rsrc_windows_<arch>.syso`。三者口径必须一致（`-ldflags -X main.version`、资源版本、
  发布说明里的 `-version` 示例输出）。
- **tag 用 annotated**：`git tag -a vX.Y.Z -m "Aquarius vX.Y.Z"`，与提交说明同口径。
- 推送分支与 tag、创建 GitHub release 由**用户**执行（推送的一般规则见上一条）；代理做完提交与本地
  门禁即可，不打 tag（除非用户明确要求）。
- 发版前门禁 + 构建核对见 `docs/development.md`「发版构建」；核对方式：用发版那组
  `-ldflags` 实际构建一次并跑 `-version`，确认输出与发布说明写的一致。

## 目录速查

```
cmd/aquarius/        入口薄壳（version 注入、pluginext 编译期接入口、Windows 资源）
cmd/aquarius-server/ 服务器产物入口（固定 server 角色，用 `-tags nogui` 编）
cmd/aquarius-ui/     界面端入口（固定 ui 角色，带 GUI，等远程协议）
cmd/aquarius-runtime/ 运行端入口（固定 runtime 角色，用 `-tags nogui` 编）
cmd/iconify/         开发工具：图标集生成（多尺寸 PNG / ICO / ICNS，纯 Go 无三方依赖）
cmd/linuxgate/       开发工具：非 Windows 门禁（WSL 内跑 linux 目标 build + vet，D119）
cmd/ci/              开发工具：本机门禁编排（fast / default / full 三档，pre-push hook）
cmd/docsync/         开发工具：维护文档头「更新日期 + 代码基线」标记
assets/              源图标 icon.png 与生成物 icon/（README、Windows 资源嵌入共用）
pluginapi/v1/        对外稳定契约（Tier-1 插件唯一依赖；独立 go.mod，D29）
internal/            顶层只有三类：层（domain/port/app/plugin/adapter/boot）、跨层共用件（common）、
                     守卫（arch）。白名单由 internal/arch 的 TestTopLevelOnlyLayers 守着；新包按
                     依赖归位，不新增顶层类别
internal/domain/     conversation（会话树/Part/Revise）、tool（Spec/Call/Result）、perm（权限矩阵）
internal/port/       全部端口契约（逐个端口的权威说明见 docs/contracts.md §5；这一行不逐个罗列）；
                     port/uiapi 是界面契约类型的中性包（设置窗快照/补丁、工具页、欢迎页等，uigui 用
                     类型别名复用同名，别往里加渲染实现）；port/wire 是跨进程事件线格式的唯一真源
internal/app/        agent（Turn 循环）、prompt（装配/水位）、session（命令/摄取分派）、
                     est（token 计数链）、plugins/model/compact_prompt（M4 命令面与压缩提示词）；
                     app/replay 会话重放
internal/plugin/     Tier-2 MCP 宿主：config/session（声明与宿主契约）、host（发现合并/grant/
                     生命周期，§6.4）。Tier-1 在 internal/plugin/tierone/（注册表与状态机）与
                     internal/adapter/plugingo/（宿主适配）
internal/adapter/    每个适配器一个子目录：llm（含 llm/tokenizer 精确计数）、toolbuiltin（memory_*/
                     file_*/think/sleep/computer_*/job_*）、toolrun、storejson、memoryfs、repl、blobfs、
                     jobproc、ingestfile、ingestclip、notify、atomicfile、decorate（横切装饰器）、
                     mcpgate（MCP client → port 投影，D30）、acpgate（ACP 外部代理网关，D244）、
                     plugingo（Tier-1 Go 插件宿主）、uitui（bubbletea TUI，D33）、uigui（Gio 悬浮球
                     GUI，D43/§15）、uicommon（多前端共用的输入切分/命令分派）、computerwin（Windows
                     桌面 UIA 读与动作，D408）、computerstub（非 Windows 桩）、screencap（Windows
                     私有截屏原语，只供 computerwin 复用）、
                     asrchat/asrwhisper/asropenai/asrfunasr/asrdeepseek、mimotts/vitstts/gptsovitstts/
                     ttsdeepseek、starlarkrun（run_code 脚本解释器，D319）、zhconv（繁转简，内嵌 OpenCC
                     词典）、outputtts、micwin、ingestmic、audioplay、vadsilero（Silero VAD，D295）、
                     secretbin、probe、skillfs、decide（决策客户端，D281/D290）、exchange（会话导出/
                     导入，D242/D249）、characterfs（角色卡，D243/D247）、filesapi（DeepSeek Files API，
                     D315）、pathres（路径真实落点解析，toolrun 与 acpgate 共用的权限判据）、
                     webbrave/webchain/webdeepseek/webfetchlocal；inhistory 是 GUI/TUI 共用的磁盘输入
                     历史（前端自己的记事本，不进内核事实）；computerqueue 是桌面操作的串行槽装饰器
internal/boot/       装配根包（wiring：config → bootstrap → 端口装配含装饰器 → 插件宿主 → UI
                     启动与主循环；对外只暴露 Run 与 Opts，职责与边界见 development.md）；
                     boot/logging 是运行日志唯一输出口（五段式，只 import common，只有装配根与
                     cmd 可直接 import——适配器拿的是注入的回调）
internal/common/     跨层共用件（只依赖标准库与 common 自身，谁都能 import）：i18n 界面文案
                     （zh.go / en.go 两张表 + 取词口）、modeltext 模型面英文文案、legal 法律正文
                     （go:embed）、releaseasset 发布附件命名
internal/arch/       架构守卫测试（唯一无生产代码的顶层目录）：分层方向、顶层白名单、聚合根
                     map 封装等
```

<!-- stc:start -->
<!-- stc:mode=default -->
## 中文写作：STC（Simplified Technical Chinese）

写中文时必须按 STC 写。每次会话首次处理中文任务前，必须读取 `.workbuddy/skills/stc/SKILL.md`。
相对路径以保存本段的 AGENTS.md 或 CLAUDE.md 所在目录为基准。
按入口说明读取当前任务的细则。已读取的规则可复用；任务类型变化时，补读对应细则。
默认表达自然、简短、准确。

- 用户指定的内容、数量、格式和文体优先。交付前核对数量、必含内容和格式，修正遗漏。
- 保留事实、名称、数字、否定词和不确定性。同一个对象和动作保持同一叫法。
- 合并重复的事实、职责、理由和边界，删除客套和无关解释，保留任务所需的信息。
- 任务回执按 C10 分为“做完了”“需要你”“知会”。没有事项写“无”。普通问答和成品正文使用自身结构。
<!-- stc:end -->

## 中文易错写法（写完自查）

`stc check` 是启发式的：会把术语当成行话报，也会漏掉真正别扭的句子。下面这些是本仓反复
踩过的，写文档、注释、文案时先自己对一遍。

### 必须改

| 反例 | 问题 | 改成 |
|---|---|---|
| ✗ 对举句式（不是…而是…） | 要读者回读一遍 | 直接说后一半，前一半作补语 |
| ✗ 「它 / 我们 / 他 / 大家」当主语 | 指代谁得数上一句 | 写对象名字（「这条消息」「客户端」「用户」） |
| ✗ 「进行」当动词（收集、转交、处理） | 空动词，看不出做了什么 | 具体动词：收集 / 跑 / 收尾 / 完成 |
| ✗ 「若干 / 一些 / 部分」 | 数量含糊，读者据以行动不了 | 给数或给范围（「3 条」「十几分钟」） |
| ✗ 「进一步 / 大幅 / 显著」 | 程度含糊 | 给数字，或删掉这个词 |
| ✗ 「抓手 / 闭环 / 赋能 / 无缝对接」 | 行话，看不出机制 | 说清具体动作（「命中半径」「首尾对上」） |
| ✗ 一句话超过 40 字 | 一句里塞了几件事 | 拆成两句，或改成列举 |
| ✗ 句中的「（不是 X）」 | 排除说明要读者倒推 | 要么写成正常分句，要么删掉 |

前六条是硬要求，新写的句子必须满足；长句与括号说明只约束新写的内容，历史段落不追着改
（那会变成重写文档）。

### 保持原样（本仓例外）

下面这些是准确的术语或本义，`stc check` 也会报。行首的 ✗ 表示「别按建议改」，不是写法错误：

- ✗ 「」『』 直角引号（G17）：本仓中文统一用它，不换 “” ‘’。
- ✗ 「对齐」：几何（左对齐、右对齐、对齐主窗 DPI）与「与配置对齐」都是准确动词。
- ✗ 「链路本地」：link-local，网络术语。
- ✗ 「抓手」在关系图里指命中半径（`relGrabSlop`），不是黑话。
- ✗ 「无缝」在动画里指无接缝切换，用的是本义。
- ✗ 「显著大于」出现在测试断言里：说的是观感差异，不改成数字。
- ✗ 「实现」「部分」「相关」当名词用（实现规格、降级实现、主体的一部分）：正常用法。
- ✗ i18n 文案表里的中文：用户界面文本，按产品叫法走，不按文风改。

例外登记在 `docs/stc/terms.aquarius.yaml` 的「项目例外」段，新增例外先补在那里。

### 怎么跑

改完中文，对动过的文件跑一遍：

```bash
node .workbuddy/skills/stc/tools/cli.mjs check <文件或目录> --profile for-document | grep -v '（G17'
```

代码注释也按 `for-document` 查（默认的 `for-web-dev` 只看字符串）。引号例外（G17，保留「」）
已拍板，理由与另几条例外见 docs/stc/terms.aquarius.yaml 的「项目例外」段——过滤掉再看，
其余逐条判断；「待确认」不强制改，但保留要有理由。存量段落不追着改：改到哪段，顺手把那段
按 STC 重写（docs/README.md「文风」的存量分层），不单独发起纯风格清扫。
