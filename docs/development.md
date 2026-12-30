# 开发指南
<!-- docs-sync: 2026-12-30 @ 77a9b85 -->

> 本文汇编自 [AGENTS.md](../AGENTS.md)（规则原文以其为准）与 [contracts.md](contracts.md)；
> 测试策略与门禁以本文为准。面向：后续贡献者与 AI 编码代理。

## 环境与门禁

```bash
go build ./cmd/aquarius        # 构建全量二进制（带 -mode）
go build -tags nogui ./cmd/aquarius-server # 构建服务器产物（固定角色，不注册 -mode，不链 GUI）
go build -tags nogui ./cmd/aquarius-runtime # 构建纯运行端产物（固定角色，不注册 -mode，不链 GUI）
go test ./...                  # 全量测试
AQUARIUS_UI_LANG=en go test ./...   # 全量测试在英文界面语言下再跑一遍（i18n 期望值门禁）
go test -race ./...            # 竞态检测（合入前必过）
go test -tags aqvalidate ./... # 变更后整树自检（改领域变更路径时必跑，D215）
go test ./internal/domain/... -run TestProperty -count=50   # 性质测试加密跑
go vet ./...                   # 静态检查
gofmt -l .                     # 格式检查（应无输出）
go run ./cmd/linuxgate         # 非 Windows 门禁（WSL 内 build + vet，见下）
```

- 语言约定：文档/注释中文；标识符、commit message 英文祈使句。
- **Windows 下 `-race` 需要 CGO + C 编译器**（`-race` 走 cgo，说"需要 C 工具链"没错）。
  装一个 MinGW 系的编译器（WinLibs 的 gcc 或 LLVM-MinGW 的 clang 都行），再把 Go **用户级**
  env 的 `CC` 指到编译器的可执行文件：`go env -w CC="…\bin\<编译器>.exe"`（写在 `go env GOENV`
  指向的文件里，**不入库**）。只把编译器加进 `PATH` 末尾**不够**：`PATH` 上常见的第一个
  `gcc` 是 Cygwin 的，Go 明确拒绝这个编译器——`runtime/cgo: #error "don't use the cygwin compiler to
  build native Windows programs; use MinGW instead"`——所以必须用 `CC` 显式指定。
  自检 `go env CC` 指向该编译器后，`go test -race ./...` 直接可用，无需临时环境变量。
  WinLibs 的安装与取路径：`winget install BrechtSanders.WinLibs.MCF.UCRT`、
  `(Get-Command gcc -All | ? { $_.Source -notmatch 'msys64' })[0].Source`。
- 全部测试**默认不起真实网络**：LLM 用脚本流/httptest 假 SSE 服务，存储用临时目录；
  门控的真实 MCP 验收（`AQUARIUS_E2E_REAL_MCP=1`，拉现成 npx server）除外，缺省 skip。

### 本机门禁（`cmd/ci`）

上面那一串命令由 `go run ./cmd/ci` 收成三档，按「多久跑一次」切，后一档包含前一档：

```bash
go run ./cmd/ci                  # default 档：合入前（缺省）
go run ./cmd/ci -profile=fast    # 二十秒：gofmt / 文档标记 / 模型面文案 / 行尾 / vet
go run ./cmd/ci -profile=full    # 发版前：另加 -race、非 Windows 门禁、依赖漏洞体检
go run ./cmd/ci --install-hooks  # 装 pre-push hook，推送前自动跑 fast
go run ./cmd/ci -list            # 看清单；-only=a,b 只跑指定项；-jobs=N 手动加并行度
```

- **档位与耗时**：fast 5 项约 20 秒、default 12 项约 6 分钟、full 15 项约 8 分钟（本机实测，
  冷缓存会更久）。真正的门禁仍是上面
  那些命令，`ci` 只是编排与记账，不改变任何一条的判据。
- **独立模块各跑各的**（`test:pluginapi`）：`pluginapi/` 有自己的 go.mod，根模块的 `./...`
  不跨模块边界，所以 `pluginapi/` 的契约测试（零依赖、接口形状）由一条带工作目录的 job 进去跑。
  `cmd/ci` 守这条：仓库里每多一个一级子模块的 `go.mod`，就得有对应 job，否则测试一条都不执行
  而门禁照样绿。
- **模型面文案门禁**（`modelsurface`）：模型上下文里的固定英文与工具声明要和中文旁表、
  生成的 [model-surface/texts.md](model-surface/texts.md) 对齐；范围、约定与改文案步骤见
  [model-surface.md](model-surface.md)。
- **行尾门禁**（`eol`）：受控文本文件在**工作副本**里必须是 LF。`.gitattributes` 的
  `* text=auto eol=lf` 只在比对时把 CRLF 折成 LF，于是工作副本被写成 CRLF 时 `git status`
  照样报干净，而构建读的是盘上的字节——内嵌资源会因此与干净 clone 构建出来的不一致。v1.4.0
  踩过这一次（D395）：两个内嵌 md 变 CRLF，同一提交的产物差 512 字节、哈希对不上。判据按
  git 的 `ls-files` 走，二进制按「前 8 KiB 有 NUL」跳过。
- **能力探测**：`-race` 要 C 工具链、`linuxgate` 要 WSL、漏洞体检要出网。探测不到的 job
  记「跳过」而不是失败；漏洞体检失败同样降级为跳过——本机没装或断网不等于代码坏了。
- **干净环境复查**（`envclean`）：清掉 `AQUARIUS_*` 与各家密钥后重跑组装与探针那几个包。
  这一档挡的是「测试偷偷用上本机配好的密钥」这类问题。**注意这一档不是沙箱**：同机跑 CI 挡不住
  全部环境依赖，这一档只覆盖已知最容易出问题的几处。
- **证据**：每轮写 `.ci/last.json`（不入库），记提交号、工作区是否脏、每条的结论与耗时。
  fast 档会顺带报上一轮 default / full 的结果与提交号；对不上时明确写「之后的改动未覆盖」，
  避免拿旧结果当新结果。
- **pre-push hook** 只跑 fast 档，挡的是「格式没跑、vet 报错」这类；hook 不替代 default。
  hook 由程序生成（本仓不存 shell 脚本），覆盖前会备份别人写的 hook。
- **不进任何档位的两件**：GUI 真窗冒烟（`AQUARIUS_GUI_SMOKE=1`，要显示环境）与真实 MCP
  验收（`AQUARIUS_E2E_REAL_MCP=1`，要拉现成的 npx server）。这两项靠人工跑，档位里不含。
- **迁到托管 runner**：`--json` 输出整轮结果，那边调 `go run ./cmd/ci --profile=full
  --json=ci-report.json` 即可。job 定义里没有平台概念，换环境只改 workflow 文件。

### 非 Windows 门禁（D119）

GUI（`uigui`）依赖 Gio，而 **Gio 在 Linux 上必须 cgo**（X11/Wayland/EGL/Vulkan/GL 全走
cgo；`CGO_ENABLED=0 GOOS=linux` 时 `gioui.org/internal/vk` 报「build constraints exclude
all Go files」，加 `-tags novulkan` 又栽在 `gioui.org/internal/gl` 的 `Functions` 无定义）。
所以**不存在**「Windows 上一条 `GOOS=linux go build ./...` 验完」的规则——Linux 目标需要
Linux 的 C 工具链与开发头。Windows 宿主的规则 = **在 WSL 里用原生 Linux 工具链跑**：

```bash
go run ./cmd/linuxgate          # 缺省：WSL 发行版 Ubuntu，目标 linux/amd64，build + vet
go run ./cmd/linuxgate -test    # 另跑 Linux 下的 go test ./...（发布前用）
go run ./cmd/linuxgate -distro <发行版> -proxy <模块代理>
```

工具缺省做两件事（与本地门禁同一套规则）：`go build ./...` + `go vet ./...`；加 `-test` 再跑
Linux 下的 `go test -count=1 ./...`（发布前用）。**vet 会一并类型检查 `_test.go`**，
能挡住「测试文件依赖 Windows 专属符号」这类只在非 Windows 才暴露的缺口。
非 Windows 宿主（真 Linux/macOS）直接本地跑同一命令。本机已配成什么样（发行版名、工具链
位置、镜像与 DNS）记在不入库的 `AGENTS.local.md`。

WSL 里的一次性前置（Gio 的 cgo 依赖）：

```bash
sudo apt-get install -y golang-go xorg-dev libx11-xcb-dev libxkbcommon-dev \
    libxkbcommon-x11-dev libwayland-dev libegl1-mesa-dev libvulkan-dev
```

- 发行版自带的 `golang-go` 往往落后于 `go.mod` 要求，而工具刻意固定 `GOTOOLCHAIN=local`
  （不自动下载）。做法：把模块缓存里已下载的 linux 工具链解到用户级目录，再把工具链的 `bin`
  前置到 `~/.profile` 的 `PATH`（**不要 sudo**，`apt` 装不动工具链版本）。版本号随
  `go.mod` 一起升，`linuxgate` 报「requires go >= x.y.z」即为此。
- 受限网络：`proxy.golang.org` 与 `go.dev` 可能不通，apt 可换 `mirrors.aliyun.com`、
  Go 模块走 `goproxy.cn`（`cmd/linuxgate` 的 `-proxy` 缺省即此）。DNS 解析异常时改
  `/etc/resolv.conf` 后 `wsl --shutdown` 重启。具体镜像与 DNS 地址随网络环境变，
  不必写进本文。
- 工具缺省**共享 Windows 侧的 `GOMODCACHE`**（`-modcache` 可覆盖），避免在 WSL 内重下
  2GB 级依赖；`GOCACHE` 用 WSL 原生目录（构建缓存不跨系统复用）。
- 门禁只覆盖编译 + vet，**不跑 Linux 下的 GUI/交互**（WSL 无 X 显示）；非 Windows 的功能
  对等分级见 [gui-design.md](design/gui-design.md) §15.6 与 D111，平台层完成后按降级清单走查。
- Windows 行为回归仍以本地门禁 + `AQUARIUS_GUI_SMOKE=1` 冒烟为准，不要用 Linux 门禁替代。

### 不带界面的构建（`nogui`）

服务器与运行端用 `-tags nogui` 编：GUI 的装配段整块不参与，`CGO_ENABLED=0` 也过得去，
产物是静态二进制，能进没有 X11/EGL 的镜像。发布矩阵里的服务器与运行端都覆盖
`linux/amd64`、`darwin/arm64`、`darwin/amd64`；Windows 运行端继续用全量端的 `-mode=runtime`，
不单独发 `aquarius-runtime.exe`。macOS 目标只做交叉编译检查，不在门禁里运行；Unix 的进程、
路径与工具行为由 `linuxgate -test` 在 Linux 下覆盖。

```bash
CGO_ENABLED=0 GOOS=linux go build -tags nogui ./cmd/aquarius-server
CGO_ENABLED=0 GOOS=linux go build -tags nogui ./cmd/aquarius-runtime
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -tags nogui ./cmd/aquarius-runtime
go vet -tags nogui ./...        # 让 nogui 变体也过一遍类型检查（含 _test.go）
```

- 分档点只有四处：`internal/boot` 的 `assemble_uigui.go`/`assemble_nogui.go`（GUI 分支与
  占位文字）、`uienv_gui.go`/`uienv_nogui.go`（界面环境快照）、`welcome_setup.go`/
  `welcome_setup_nogui.go`（装配前向导窗）、`capture_gui.go`/`capture_nogui.go`（截屏端口），
  外加 `variant_gui.go`/`variant_nogui.go` 的 `buildHasGUI`。其余 boot 文件不认识 `uigui`。
- 界面契约类型（设置窗快照、补丁、补丁项等）住在中性的 `internal/port/uiapi`；`uigui` 用
  `type X = uiapi.X` 保名，两边的渲染与测试都不用改名。**新增跨端类型加在 `uiapi`**，
  只属于 GUI 的实现（`uigui.New`、`Options`、`UI`、`RunSetupWindow`）才留在 `uigui`。
- 无图形产物里没有桌面操作端口，工具面因此不出现 `computer_read` / `computer_act`（端口恒为 nil，
  注册门直接跳过）；这两个名字仍在 `Names()` 里，管理页可见。
- 忘了加 `-tags nogui` 会得到一份仍链 Gio 的产物：`-version` 第二行报 `build: gui`，
  用它区分。

### 服务器前端与线格式（协议 v1）

服务器角色（`aquarius-server`，或 `aquarius -mode=server`）不开本地界面，起 HTTP + SSE：

- `internal/port/wire`：线格式的唯一真源。信封 `{seq, session, type, payload}`，`ErrorEvent` 投影成
  `{code, message, transient}`，大帧按 `wire.Split` 切成 base64 块（单块 32 KiB 上限）。改字段只增不改。
  多界面端协议（SRV3b/D405）：`GET /events?session=&client_id=&name=&platform=&token=` 带初始订阅，
  `POST /view {connection_id, session}` 切订阅；带会话的事件只发订阅者，`sessions`、`confirm.request`、
  `confirm.resolved`、`session.deleted` 广播所有连接。上行 `/input`、`/command`、`/cancel`、`/confirm`
  全部带 `session` 与 `client_id`；会话管理用独立请求-响应 `POST /sessions/new|rename|delete`
  （删除幂等，首删返回 `deleted:true` 并广播 `session.deleted`，再删返回 `deleted:false, gone:true`）。
  握手 `Hello` 带 `DeviceID`、`Name`、`Seq`；确认先答者胜，后到者收 409（带赢家 `by/by_id/allow`）。
  `GET /snapshot?session=` 带 `seq` 水位与参与者、在线客户端列表；客户端先接 SSE 再取快照，丢弃
  `seq <= snapshot.seq` 的缓冲事件。`/tree`、`/node`、`/messages` 接受 `session` 参数。
- `internal/adapter/httplink`：通用 HTTP + SSE 连接层与服务端实现，把内核能力按会话接到 HTTP 上；
  鉴权、按会话订阅广播、确认仲裁、输入/命令队列、快照与会话/树/状态投影都在这里。`Options.Backend`
  由消费方定义（按会话列快照、读树与节点、取消息分页、投递输入与命令、取消该会话当前轮、新建/
  重命名/删除会话），装配根在 `internal/boot/serverbackend.go` 提供服务器实现。`client.go` 是对外的
  JSON/SSE 客户端，`remoteui` 复用。页面本身不认识，由装配根注入界面端处理器（`Options.UI`）。
- `internal/adapter/remoteui`：桌面界面端适配器，复用 `httplink` 客户端。维护每会话快照缓存与订阅
  状态，把服务器事件解回前端事件喂给 `uigui`，把输入、停止、确认与会话操作发回服务器；设备身份存
  本端 profile 的 `ui_identity.json`。`aquarius-ui` 与 `aquarius -mode=ui` 走 `internal/boot/assemble_remoteui.go`
  的独立装配路径：不装配本地会话存储、LLM、插件、任务与审计，只读窗口位置与主题偏好，写本端日志。
- `internal/adapter/uiweb`：Web 界面端，内嵌 `page.html` 与 `assets/echarts.min.js`
  （`go:embed`），`Handler()` 返回首页与 `/assets/` 静态资源处理器；`httplink` 把 `/assets/`
  作为无用户数据的公开资源放行，其余页面与 API 走令牌校验。Web 端只依赖嵌入资源，不依赖
  `httplink`。当前会话由页面自己记住，请求带 `session` 与 `client_id`；点击左栏只在本地切订阅
  并拉快照，不把 `/switch` 发给服务器。
- 运行端与环境绑定（SRV4b/D411）：服务器角色挂载 `/runtime/`（`POST /register`、`GET /events?conn=`、
  `POST /heartbeat`、`POST /result`），注册必须带 `path_style`（posix/windows）；运行端
  `aquarius-runtime` / `-mode=runtime` 用 `-connect` 主动登记并经 SSE 接收 `runtime.call`，断线指数
  退避重连（1s 起翻倍封顶 30s）。`file_*` 与整组 `job_*` 在服务器角色由 `envhub.ProxyTool`
  原位代理到当前段绑定的运行端，文件目标的权限申报按绑定环境申报的 `path_style` 解析（不依赖服务器宿主 OS），
  全量端本地模式不启用环境子系统、工具面与请求不变。`job_run` 的等待上限与自动转后台策略随调用下发；
  密钥引用在服务器侧解析成具体值后随调用下发（运行端不读本地密钥库）；远端任务不进入服务器任务表/等待条。
  会话绑定存在会话元数据（`Environment` / `EnvChosen`），`/bind [<环境 ID|名称>|none]` 只在 turn 边界换绑；
  注记是独立的 `RoleInject` `TrustHost` 节点（`Source=env:<id>` 或 `env`），按正文判变化追加（同一 ID
  元数据变化也会刷新），system 前缀仅追加一条不含环境信息的固定规则句（注意 `context.disabled` 的
  note 位可关）。快照新增可选 `env`（绑定与已知环境），绑定变化广播 `type:"env"`，确认请求与裁决载荷带
  可选 `env`；待答确认在快照与握手补发都按会话过滤。工具/命令/插件/外部代理确认与 `ask_user` 等待前
  会保存会话并写标记 sidecar `<profile>/pending-confirms.json`，只有返回答案才清、ctx 取消保留；重启恢复
  时对 Head 未前进的会话追加正文为 `pending confirm lost after restart` 的 `OutcomeError` assistant
  节点并记审计。
- 监听参数走命令行（`-listen` / `-token` / `-allow-no-token` / `-connect` / `-name`），不进配置：
  非回环缺令牌默认拒绝启动，显式 `-allow-no-token` 才允许启动并记一条警告；配置了 `-token` 时
  未授权请求一律 401。
- 下行断了不补播：客户端重连后重新接 SSE 并拉 `/snapshot?session=`（会话尾部、进行中草稿、
  待答确认、会话级设置投影、参与者、状态与忙碌标记、`seq` 水位），丢弃旧事件再按序应用增量。
- 多会话工作台：`GET /sessions` 返回 `{version, available, current, sessions:[{id, title, updated_at, messages, current, busy, pending}]}`；
  未接会话列表时 `available=false`。`watchSessions` 每 250ms 比较一次投影，变化时推
  `type:"sessions"` 事件，客户端据此同步列表、忙碌与待确认计数；确认请求、裁决与握手补发都带
  `session`。`GET /log` 返回最近 20 行 `{"lines": ...}`，未接日志时返回 503。
  页面在多会话列表或布局初始化失败时退回单会话视图，并可用 `?layout=single` 手动进入。

两处与流量有关的约定，改之前先看这行的理由：

- **增量合批（40 ms 窗口）**。一条增量一帧时，正文只占一帧的 3%–10%，其余是信封与字段名；
  400 token/s 下客户端那 64 帧缓冲只够 0.16 秒，网络抖一下就断流。合批把帧率钉成跟墙钟走
  （30 / 100 / 400 token/s 都落在 25 帧/秒上下），首字延迟最多 40 ms。两条配套规则：序号在
  发帧时分配（否则客户端把合批当丢帧），空转后的第一个 token 不等窗口（久无输出再开口不慢）。
  非增量事件到达前必先冲刷，顺序不能乱。增量自带 `reasoning` 与 `summary` 两个标记，且两者
  都参与合批分组——推理、正文、摘要拼进同一帧，前端就再也分不开了。
- **工具输出摘帽**。`wire.ClipOutput` 只留头 8 KiB 与尾 4 KiB，中间记成 `omitted` 字节数。
  理由是一次 100 KB 的输出会被 `tool_result` 与 `committed` 各搬一遍，超阈值还要 base64 再涨
  三成；两头都留是因为退出码与报错末行在末尾。切点退回 rune 边界，半个字符会变成替换字符。
- **控制命令走独立短队列**（`quit` / `switch` / `new`）：内核忙正是人想切会话或退出的时刻，
  那条命令不该排在 32 条输入后面，更不该吃 503。停止不走这里，它有 `POST /cancel` 直连。

## 代码分层速查

```
cmd/aquarius      入口薄壳（version 注入、pluginext 编译期接入口、Windows 资源）
cmd/aqbuild       带编译期插件构建（-plugin 可重复）
cmd/aqmigrate     编译期插件 → 动态插件的检查与迁移
cmd/{ci,docsync,modelsurface,linuxgate,iconify}  门禁 / 文档基线 / 模型面文案披露 / Linux 门禁 / 图标生成
internal/boot     装配根包（唯一知道"具体实现"的地方，见下节）
internal/app      agent(Turn 循环) · prompt(装配/水位/记忆注入) · session(命令) · est(token 计数链)
internal/port     端口 = 接口 + DTO（消费方定义、1–3 方法、ctx 首参）
internal/domain   conversation(树) · tool(值对象) · perm(权限矩阵) —— 零依赖
internal/adapter  llm(含 llm/tokenizer) / repl / storejson / memoryfs / toolbuiltin / toolrun
                  + Tier-3：yaeplug(动态插件装载器) / plugingo(插件样例)
                  + M3：blobfs / jobproc / ingestfile / ingestclip / notify / atomicfile
                  + M4：decorate(装饰器) / mcpgate(MCP→port) / uitui(TUI)
                  + M5：uigui(Gio 悬浮球 GUI) / uigui/platform(平台能力：纯 Go、不依赖 gio，
                        Windows 实测实现 + 非 Windows 降级实现，D111)
                  （一个适配器一个目录；其余按字母序排，`ls internal/adapter` 是权威清单）
pluginapi         对外稳定契约（独立 go.mod、只增不改；作者面 plugin-guide.md，内核侧 plugin-design.md）

接口由消费方定义；错误 `fmt.Errorf("...: %w")` 包装；值对象具名类型；
导出符号写注释；命名与 [overview.md](overview.md) 的统一语言一致（Revise/Carry/Fresh/Head/Part/Job）。

**port 侧重构核对清单**（pluginapi 防腐，plugin-design.md §5）：改了某个 port 类型的
字段 → 先开 [plugin-design.md](design/plugin-design.md) §1.2 的防腐映射点列表找到对位的 v1 类型 →
逐点核对语义有没有变 → 有语义变化（不只是搬运）就补决策记录；新增 v1 类型先在映射点
列表补行再写代码。

`uigui/platform` 的分家规则（D111 修订）：平台能力只在 `platform` 包实现（`*_windows.go` /
`*_other.go` 同签名），`uigui` 侧声明所需接口并断言 `*platform.Plat` 满足——**少一个平台方法
就编译不过**。平台向 UI 回传只经 `platform.Host` 的动作枚举（菜单命令 ID / 显隐 / 退出 /
选中文件 / 系统主题变化），业务语义留在 `uigui`。headless 测试装假平台（`fakeplat_test.go`），
不触真 Win32/真外壳。

## 装配根包（internal/boot）

`internal/boot` 是可 import 的装配根：配置加载与写入、profile 与 bootstrap、端口装配
（含装饰器叠加）、插件宿主（Tier-1 编译期 / Tier-2 MCP / Tier-3 动态）接线、doctor/crash/notify 等杂项、
UI 启动选择（gui/tui/repl）与主循环全在这一个包里。

- **对外只暴露 `Run(opts)` 与 `Opts`**：装配细节不外泄，其余符号一律非导出。
- **依赖方向**：`boot → port/app/adapter/domain` 单向；`cmd/aquarius` 是唯一调用方。
- **cmd/aquarius 只留三样**：`var version`（`-ldflags -X main.version` 的注入目标，
  经 Opts 传给 Run）、`pluginext.go`
  （cmd/aqbuild 的 overlay 替换目标，路径硬编码在 aqbuild 里，不能搬；工厂经 Opts 传入）、
  `resources.go` + `winres/` + `*.syso`（链接器按包目录纳入资源）。
- 多 Agent 装配在此包上扩，单实例行为不变是前置验收。

## 测试手段（按层选）

| 层 | 手段 | 样板位置 |
|---|---|---|
| arch | **架构守卫**：`go/parser` 读全仓生产文件的 import，断言分层方向（`adapter → port ← app → domain`）与两条反向约束（`cmd` 只进不出、`uigui` 不被内部包依赖）；`internal/` 顶层白名单只许层、`common` 与 `arch`，`common` 是只能依赖标准库与自身的叶子层、`boot` 不被其他内部层 import；判定函数另有正反例自检，防「永远绿」；另断言聚合根不导出 map 字段（导出即等于「只有方法能改树」失效） | `internal/arch/arch_test.go` |
| arch | **注释守卫**：连续 `//` 注释去掉决策编号后不足 12 个可见字符即失败（编号可以当索引或溯源，不能代替说明） | `internal/boot/comments_test.go` |
| docs | **文档角色守卫**（docs_test.go）：用户面/作者面禁内部编号与 Tier 叫法；当前为真禁版本/批次/未来词与 plan 指针；全仓文档禁临时材料引用。角色清单与规则见 docs/README.md「文档角色与现时态」 | `internal/boot/docs_test.go` |
| docs | **决策索引守卫**：`docs/decisions-records.md` 里每个 `### Dn` 小节，索引表必须有一行对应（**只查这一个方向**——索引可以先有结论、正文后补）；记录不得再写状态；取号规则（`D265–D267` 区间、`D269、D270` 并列）另有正反例自检，防守卫「永远绿」 | `internal/boot/decisions_test.go` |
| cmd | **跨包对账守卫**：AST 取 `uigui` 的 `uiCmd*` 常量与 `uiCommandTable`，与内核 `app.CommandCatalog()` 双向对账；再扫 `uigui` 全部生产文件，`port.Command{Name: …}`、`postCommand` / `commandLine` 的名字位只许是 `uiCmd*` 标识符，写裸字符串即失败。arch 禁 `uigui → app`，所以对账点只能落在装配根 | `internal/boot/ui_command_contract_test.go` |
| cmd | **规模守卫**：AST 统计非测试 `.go` 里超过 100 行的函数，总数只许减不许增（基线写在常量里，改动基线要连理由一起写），另设单函数行数上限；成功路径也打印实测值，免得下次收紧基线只能靠猜 | `internal/boot/funcsize_test.go` |
| i18n | **不可并行守卫**：切 `i18n.Use` 语言槽的文件里，顶层测试一律不许加 `t.Parallel()`（进程级状态，并行即互相污染）。判据按**文件**给——切语言槽的调用可能藏在 helper 里；按 AST 认 `*testing.T` 形参挑顶层测试，再扫函数体里任何 `.Parallel()` 调用，`t.Run` 子测试里的也算命中 | `internal/common/i18n/lock_parallel_test.go` |
| domain | **性质测试**：随机 Append / Revise(Fresh\|Carry\|Clone) / Prune / Checkout 序列 → 两条不变量恒成立；Carry 边转移后被转移子树零拷贝、身份与内容字节级不变（仅直接孩子的 `Parent` 边改写）；Clone 深拷贝子树与原子树零共享、原子树字节级不变；节点形态校验含「思考分片与工具分片只有 assistant 可携带」「工具分片 CallID 节点内唯一」；`Snapshot` → `Restore` 往返得到同一棵树，坏快照被拒；快照比对证明不可变 | `domain/conversation/property_test.go` |
| domain | **变更后自检**：`go test -tags aqvalidate ./...` 下四条变更路径（`AppendCommitted`/`Revise`/`Prune`/`InsertCommitted`，含 Revise 的 carry/clone 提前返回分支）末尾各跑一次全树 `Validate`；生产构建为常量 `false`，检查被编译掉、零开销。`validate_tag_test.go` 双向验证这条开关本身（开 tag 时弄坏树必须被拒，不开时自动跳过） | `domain/conversation/validate_tag_test.go` |
| app | **交互回放**：脚本流 LLM + 收集器 Presenter + 脚本队列 Prompter；摄取管线用假 Transcriber；思考入树的分片顺序与回传开关两态装配 | `app/fakes_test.go`、`app/agent_test.go` |
| app | **golden 回放**：命令脚本 → 归一化 transcript（ID 归一为标签）与 `testdata/golden/` 基准比对；改语义后 `go test ./internal/app -run TestGoldenReplay -update` 重写基准并人工检视 | `app/golden_test.go` |
| adapter | **契约测试**：storejson / blobfs / jobproc / memoryfs 用临时目录；LLM 用 httptest 假 SSE 录制流回放；toolrun 全等级矩阵表 + 脚本确认器 | `adapter/storejson/store_test.go`、`adapter/llm/openai_test.go`、`adapter/toolrun/runner_test.go` |
| tokenizer | **官方向量比对**：期望值由 Python `tokenizers` 一次性生成入库（`testdata/gen_*.py`）；fixture 全离线跑，真实 DeepSeek 词表向量需 `AQUARIUS_TOKENIZER_JSON=<路径>`（缺省跳过） | `adapter/llm/tokenizer/tokenizer_test.go` |
| MCP | **假 server 契约**：测试内起假 MCP server（stdio）跑通发现 / 调用 / 超时 / 崩溃重启 / 授权拒绝 | `internal/adapter/mcpgate/mcpgate_test.go` |
| e2e | **进程内装配回放**：`run(args, stdin, stdout, stderr)` + 假服务喂 stdin 断言 stdout（含工具确认 y/n、权限等级矩阵、`job_run`/`job` 流程）；编译出二进制后由 repl 适配器喂 stdin 断言 stdout 也可，装配假 MCP server 验证 `mcp:` 工具完整流程 | `internal/boot/main_test.go` |

修 bug 先写复现测试；新行为补测试。测试替身放测试文件内或 `internal/adapter/fake/`。
测试文件不受分层铁律约束——借用真实适配器做跨层验收（如「摄取 → 附件入库 → 装配内联」）是允许的。

**测试必须能在干净环境里跑**：不设任何环境变量、不依赖本机特有的路径/密钥/服务，`go test ./...`
就该全绿。要某个环境变量，用例自己 `t.Setenv` 显式给（含显式置空断言「缺失路径」）。反例：
配置里漏写 `keys` 会让启动回落到 `secret:AQUARIUS_OPENAI_KEY`，在没设该变量的机器上直接
FAIL——这不是被测代码坏了，是测试自己没自足。同理，**测试替身里任何会让 handler panic、
连接中断的写法都要当失败处理**：探测把网络错误判成「无结论」，于是期望「无结论」的用例会
假绿（`probe_test.go` 的假服务曾用 `WriteHeader(0)`，视觉分支从没真正走到）。

**测试期望值跟 key 走**（i18n）：断言里的界面文案期望值从 `internal/common/i18n` 表取
（`i18n.T` / `i18n.Tf` 拼出整句再比，不写死中文），被测代码与断言读同一张表，语言定成哪种
两边都一致。`internal/common/i18n` 的 `TestNoCJKExpectations` 扫四类期望位置（strings 判定实参、
`==`/`!=` 操作数、`want` 赋值/字段）锁住这条；确属测试数据（用户数据 / 模型输出 / 写入磁盘的内容 /
协议或配置值）的进该文件里的 `testDataLiterals` 白名单并写理由。`uigui` 的 `TestMain` 用
`AQUARIUS_UI_LANG` 选语言（缺省 zh），门禁 `AQUARIUS_UI_LANG=en go test ./...` 是这个变量的作用面。

### 外部代理的协议验证（testy）

`fs` 与 `terminal` 这两组回调不靠真代理做回归：真代理要登录、要真实模型，一轮几十秒到几分钟，
结果还随模型波动。协议面交给官方 Rust SDK 里的测试代理 `testy`（`agent-client-protocol-test`）
——确定性、无模型、无 key：

```bash
git clone --depth 1 https://github.com/agentclientprotocol/rust-sdk.git
cd rust-sdk
cargo build -p agent-client-protocol-test --bin testy
AQUARIUS_TESTY=<clone>/target/debug/testy.exe go test ./internal/adapter/acpgate -run TestTesty -v
```

`callbacks` 按固定顺序发八个反向请求：权限反问、`fs` 两个、`terminal` 五个，末尾是
`elicitation`。本构建没申报 form elicitation，所以整轮以 `-32602` 收尾——**这是确定性的预期，
不是失败**，断言写成「八个回调全到 + 最后这条已知错误」。

两个坑：本机 cargo 的 crates-io 镜像缺 `agent-client-protocol-schema 1.15.1`，要把 workspace
`Cargo.toml` 里的 `=1.15.1` 降到 `=1.15.0`，再 `cargo update -p agent-client-protocol-schema
--precise 1.15.0`（改 `CARGO_HOME`、换镜像都绕不过：cargo 拒绝把同一个 URL 定义成两个 source）；
testy 会往会话 `cwd` 写 `testy-write.txt`，用临时目录跑。

不进 `cmd/ci`：要 cargo 构建，二进制放系统临时目录会被清掉。真代理那一层（主流代理会不会真的改走
回调）只在对方换实现时复核，结论见 [contracts.md](contracts.md) §5.18。

## 工程准则与边界

> 这些是**长期有效的规则**，不是待办——所以留在本文，不进 [plan.md](plan.md)（那份文件会被
> 频繁重排，装不下「永远成立」的东西）。来源：v0.1.0 发布前的三方代码 review 逐条核实
> 后的取舍；被证伪的提议列在最后一节，不重复讨论。

### 沿用的经验

- **守门测试必须自检**。`TestGuardCatchesViolation` 不是摆设：判定函数喂正反例，才不会被
  「规则写错 / 扫描根找错 / 跳过规则吃掉整棵树」这类事故变成永远绿。
- **手抄的期望表是 bug 的温床**。命令清单那一次，测试自带一份硬编码
  清单，把错误固化成了断言。改成从源码反推之后，「只改一半」必然变红。
- **API 只为下一笔的删除而存在，就不值得单独提交**。原计划里「加访问器」与「迁回算法」是两笔，
  但中间那层 API 只服务于下一笔的删除，合并后历史反而更清楚。
- **导出 map = 约束作废**。结构表私有化之后「只有方法能改树」才是编译器保证的事；配套的
  arch 守卫（D216）是防止下次「就先导出一下方便」。
- **领域不该为持久化形状负责**。`storejson` 自带 wire DTO 之后，`.bak` 兼容成了适配器自己的
  验收项，domain 的 JSON tag 一并删掉——留着只会让人以为直接 Marshal 就能存整棵树。
- **同类改动按「测试也要改」估工期**。聚合根私有化那一笔，测试侧约 150 处
  `.Nodes`/`.Children`/`.RevisedFrom` 直读要改走访问器（同包测试只改字段名，跨包测试必须换 API），
  实际改动面远大于生产代码的 23 处。
- **每笔删除都要在提交说明里写出删除量**。追加容易验证（编译过、测试绿），删除很难验证，
  于是历史天然偏向只增不减；净删除不写出来就等于看不见。
- **主窗上的浮层卡片要自己登记形状，且只登记卡片盒本身**。整窗合成（`fadeFrame`）只保留
  `u.record` 登记过的像素，没登记的按「这里没有内容」剔掉：卡片压在气泡、面板上的部分还在，
  伸到转写区以外（比如一张居中卡比转写区还高）的那一块整块消失，实机上看起来就是「卡片只
  显示在已有形状上面」。反过来的坑同样存在：主窗没有阴影可用（D282：整窗一张 ULW 位图，分层
  靠面阶与 1dp 描边），**为阴影外扩一圈登记，保住的那一圈是画布底色**，实机上读作「卡后面还
  有一张卡」——桌面从圆角透出来的地方最明显。截图测试直接渲 ops、绕过这层合成，只能靠断言守
  （`TestRiskRegistersShapes`：登记框必须**等于**卡片盒）。
  浮层卡还有两件必须一起定：**登记用 `recordFlat`**（带渐变只作用于登记形状，卡画在带上会跟
  背景一起被淡化，模态卡不能半透明）；**卡的落位收在内容面内**（不跨进内容面与输入栏之间的
  透明缝隙）。
- **离屏那遍的 `layout.Context` 要用「活的」Source，不能用零值**。合成路径（`fadeState.render`）
  拼 Context 时若 `Source` 留零值，`Enabled()` 为假，`material` 的按钮、勾选框、开关会按
  `f32color.Disabled` 上色（向亮度灰混 80%、压到 75% 不透明）——而这一遍的像素就是上屏内容，
  实机上于是「危险红的按钮成了灰红、勾选框成了灰块」。测试看不出来：截图测试直接渲 ops，走的是
  启用态的上下文。给离屏状态配一个自己的 `input.Router`（`Enabled` 为真、但从不 `Frame`，所以
  不消费任何事件），并用 `TestFadeRenderEnabled` 守住。
- **回看要吃结构，不能吃拼段**。`NodeText` 是正文分片拼成的一段（`/edit` 缺省合段的逆运算，
  给编辑预填用），思考与工具分片在那里**按设计不存在**。任何「让我看看当时发生了什么」的
  视图都必须按分片取（`NodeParts`）；反过来，这种视图也**不能提供编辑**——保存路径只收一段
  文本，拼平再提交就把思考与工具丢了，而且丢得没有痕迹。

### 边界（同类改动沿用）

不引入工作区/cwd/文件索引之类的抽象；`/rm` 的确认提示照旧走同一份子树统计数据，数据面不变；
测试文件不强制私有化（读公共访问器即可）。这些边界在 v0.2.0 的归位批次里同样成立过——
`uigui` 的文件组织、`SessionDeps` 拆分、`relmap` 两档去留都属于规划里写明范围的事，
不借「工程准则」之名顺手做。

### 已否决的提议（核实后的取舍，备查、不排期）

> **不做项**：以下各条不排期，也不再进 [plan.md](plan.md)。Review 里提出但经核实不成立的，
> 与经实测收益不抵代价的，都记在这里备查。

- 「`port` 里放业务纯函数（`ResolveJobID` 等）违规」——[contracts.md](contracts.md) §5 明文允许无状态纯函数助手；
  真问题是同一套前缀解析策略曾有 4 份实现，两份分别在 `port/job.go`、`port/watch.go`，另一份
  在 `app` 的手写循环里——这四份实现已经合并成 `port.MatchPrefix`。
- 「`mcpgate → plugin` 依赖方向错」——方向是对的（`plugin` 只依赖 `domain`/`port`，`mcpgate`
  是插件宿主的协议适配器）；[overview.md](overview.md) 依赖图已补上 `internal/plugin`。
- 「`PromptPart.Kind` 用裸 `string` 违规」——设计原本就这么定（[contracts.md](contracts.md) §5.1）。要改得先改设计，
  所以这项改动排在 v0.2.0 的收口批次里，不是当下就能顺手换的。
- **`uigui` 拆成 `uikit` / `settings` / `relmap` 三个子包**（D234）：2026-10-25 实测，三包合计
  只占 `uigui` 的 24%（33 文件 11,448 行），搬完父包仍 1.5 万行、最大单文件不变，
  **买不到「单文件太大」这条收益**。代价是 391 处按类型改的字段访问、75 个白盒测试的夹具重写
  （Go 禁止本包测试 → 子包 → 本包成环）、装配根 261 处换限定名。更便宜的那半件
  （只拆文件、不建包）已于 2026-10-30 完成。除非出现第二个前端或第二个主题消费者，
  重启时先重算收益，别从「搬三个包」开始。

## How-to

### 新增一个端口适配器

1. 先在 [contracts.md](contracts.md) §5/§5.11 补契约与矩阵行（**先改文档再改代码**，[decisions.md](decisions.md) 补决策如适用）；
2. `internal/port` 定义/复用接口（消费方定义、保持小）；
3. `internal/adapter/<name>/` 实现 + 同目录契约测试（临时目录 / 假 server）；
4. `internal/boot` 装配注入；横切能力（重试（含退避）/硬保底截断/审计）在装配根做装饰器，不进适配器。

### 新增一个内置工具（M2 起）

1. [contracts.md](contracts.md) §4.3 工具表加行（名称/说明/Risk）；
2. 实现 `port.Tool`（`Spec()` + `Execute(ctx, call)`），放 `internal/adapter/toolbuiltin/`；
   **文件类**再实现 `port.FileTarget` 自申报 `(path, op)`（D25：ToolRunner 据此查
   路径格；不申报则按执行类看工具列 Risk）；
3. 在 `internal/boot` 经 `toolbuiltin.New(...)` 产出、`toolrun.New/runner.Add` 注册——
   **禁止**在 app/domain 直连；确认/超时/裁剪由 ToolRunner 统一执行；
4. 契约测试覆盖：调用、参数解析、FileTarget 申报；Runner 侧补矩阵判定、确认拒绝、
   超时、结果截断（样板 `toolrun/runner_test.go`）。

### 新增一个斜杠命令

1. [contracts.md](contracts.md) §7.3 命令表加行；
2. `internal/app/commands.go` 的 `commandTable` **加一条记录**——元数据（名字们 / 参数用例 /
   描述 / **逐参数声明 `Params`**）与处理函数同一行，`/help`、补全浮层与执行分派都读这张
   表，因此**没有第二处要改**（D245/D250）。`Params` 逐条写清「这个位置能填什么」：枚举给
   `Values`（有权威常量表就从那里取，别抄一份）、自由文本给一句 `Desc`，与 `Usage` 由
   `TestCommandParamsMatchUsage` 对账。只吃参数的处理函数用表里的适配器接上，命令输出仍走
   返回字符串；MCP prompts 类动态命令不进这张表——经 `SetDynamicCommands` 注册，静态表未
   命中时才查（静态命令优先，§6.1 扩展点 #4）；
3. 命令输出走返回字符串（装配根交给 UI），轮次输出走 Presenter——app 不碰 IO；
4. `session_test.go` / `plugins_test.go` 补命令测试（注入替身直接构造 Session）。

### 新增一档权限等级

1. **先改 [contracts.md](contracts.md) §9 矩阵表 + [decisions.md](decisions.md) 决策**；
2. `internal/domain/perm`：`Levels` 切片 + `File`/`Tool` 判定 + `perm_test` 全表断言
   （`Matrix()` 展示由判定推导，勿硬编码第二份）；
3. config 模板与校验无需变（`Parse` 自动接受新枚举）。

### 更换项目图标与 Windows 资源

1. 源图放 `assets/icon.png`（512×512、正方形、透明底 PNG；白底图会把方角带进产物）；
2. `go run ./cmd/iconify` 重新生成 `assets/icon/`：面积平均缩放的 16–256 PNG、
   `aquarius.ico`、`aquarius.icns`（容器手写、纯 Go 无三方依赖，测试覆盖编解码）；
3. Windows 程序图标与版本信息：`go generate ./cmd/aquarius`——按 `cmd/aquarius/winres/winres.json`
   重生成 `rsrc_windows_<arch>.syso` 并随包提交（`go run ...@v0.3.3` 走模块缓存，不进 go.mod）。
   文件名构建约束保证这些对象只链入 Windows 目标，`GOOS=linux/darwin` 交叉编译不受影响；
   改版本号同步改 winres.json 的 `fixed`/`info` 两处。

### 怎么看运行日志

排障先看日志，别先加打印：一行五段（时间 / 级别 / 上下文 / 事件 / 行动），字段与出口见
[contracts.md](contracts.md) §7.9。

- **在哪**：`<data>/profiles/<profile>/logs/aquarius-YYYY-MM-DD.log`（`-data` 缺省时
  `~/.aquarius`）；按天切，单文件超 4 MiB 轮转一代到 `.1`，保留 7 天。GUI 双击启动没有
  控制台，`debug` / `info` 只在这里。
- **stderr 上有什么**：`warn` 以上同一套单行（日志包自己写的，不是另一份文案）。
- **调级别**：`-log-level debug` > `AQUARIUS_LOG_LEVEL` > `ui.log_level`；只调这一次就用 flag，
  别改配置。非法值启动报错，不静默回落。
- **给机器读**：`-log-format json` 一行一条，`ctx` / `event` / `action` 是 key（不随界面语言变），
  `msg` / `act` 是当前语言的译文，`kv` 是占位符取值——按 `event` 聚合、按 `ctx` 过滤都在这份
  形态上做。
- **加一条新日志**：装配根用 `w.note` / `w.noteText`，适配器经注入的 `port.Log`（不 import
  日志包）。事件 key 后面紧跟行动 key（`log.act.*`），五段缺一段 `internal/boot/logging/lock_test.go`
  就失败；`fmt.Fprint*(…stderr…)` 也过不了那把锁（白名单只有 `fatal`、向导取消报因、TUI 崩溃
  兜底与本包自己）。
- **看资源占用**：`AQ_PERF_LOG=<文件路径>` 启动，每 5 秒往该文件写一行——帧率、单帧耗时、
  分配率、GC 次数与 CPU 占比、`heapInuse` / `heapLive` / `sys`、goroutine 数（D386）。默认
  关闭，不开时零开销；只读 runtime 指标，不碰界面状态。现场「挂久了变卡」「内存涨到过 GB」
  先拿这份曲线定位，别靠任务管理器猜：帧率非零 = 有东西在唤帧，分配率高 = 每帧重建太狠，
  GC 占比高 = 堆贴着上限，goroutine 只涨不落 = 有循环没退出。

### 重放一个会话（`aquarius replay`）

会话里记着每次工具调用的原始参数与当时结果（D95），那本身就是一份操作日志。`replay` 拿它
做事，不需要模型、不需要 GUI，也不进正在对话的那个进程（D387）：

```
aquarius replay <会话ID|前缀>            # 只出计划与产物账本，磁盘一个字节不动
aquarius replay <ID> --run --into out/   # 影子推演，把产物写到 out/ 下（保留原目录层级）
aquarius replay <ID> --run --restore     # 写回原路径（只写不删）——误删之后捞回来
aquarius replay <ID> --run --live --into out/   # 安全真执行：文件工具，路径映射到 out/
aquarius replay <ID> --run --repro       # 真复现：原参数、原路径重放全部工具（含命令）
```

- **三个执行面**：影子（内存推演，缺省）、安全真执行（`--live`）与真复现（`--repro`）。影子面
  始终跑一遍，它是唯一能落盘的来源；`--live` 按原参数把**文件工具**再跑一遍，写类映射到
  `--into`，原路径不动；`--repro` 则是要"照当时那样真的再来一遍"时用的——按原参数、**原路径**、
  原顺序执行**全部工具**，包括 `job_run` 写脚本再执行、`job_*` 起的长任务这些"账外动作"。
- **真复现的前置条件与口径**：`--repro` 会碰原路径，**默认关闭**，必须显式点名。开跑前先打印
  一条提示：这些文件要与 AI 改动前完全一致，否则编辑可能因找不到原文而失败。写入/执行出错
  记成 `WARN` 并继续往后跑（复现要看的是整条链跑完后的状态），**不计入失败数、不改退出码**；
  影子面推演不下去而真执行却过了，会单独报一条警告——那正是文件状态已经偏离当时的信号。
  `--repro` 与 `--live` / `--restore` / `--into` 互斥：三者的目标路径口径不同，并存只会让人误判
  写到了哪里。命令里的 `@@secret:NAME@@` 引用在重放里取不到值（不建密钥库），会作为警告记下。
- **先看账本**：每个路径的写/改/删次数、终态字节、能否复原。这个会话**只编辑过、从没写过**
  的文件没有完整基线，账本标成「无基线」并且不会被写出——历史里只有若干 old→new 片段，
  拼不出整篇。
- **账外动作**：`job_run` / `run_code` / `job_*` / `delegate*` 里的 `rm`、脚本、重定向改了
  什么，历史里只有输出文本，复原它等于猜。账本按工具名点出条数，那些改动要靠 `--until`
  截断到某个时刻再人工核对。
- **安全规则**（代码里落成，不是文档约定）：不带 `--run` 不落盘；`--live` 的写类调用必须给
  `--into`（原路径一个字节都不动）；`--live` 的删除缺省不执行（要开得单独 `--delete`）。
  `--repro` 是这三条之外的显式例外：它按原路径执行一切，所以默认关闭、开跑前提示前置条件。
  `--restore` 与 `--repro` 的落盘触发器彼此独立——真复现不再用影子 dump 覆盖真执行的结果。
- **时间窗**：`--until "2026-12-07 23:59"` 回到那一刻的文件状态——同一路径写多次只有最后一版，
  要中间版本就按时间截断重放。
- **退出码**：有失败步骤返回 1，接在脚本里能直接判「这次重放有没有问题」。真复现里的
  `WARN` 不算失败，所以命令即使复现出一堆警告仍返回 0——警告本身已经逐条打在输出与 `--json`
  的 `counts.warn` 里。

影子面的替换语义是唯一一段复制了 `file_edit` 逻辑的代码（`replay.applyEdit`），
`TestShadowMatchesFileEdit` 把同一批动作分别喂给影子树与真工具逐字节比对——语义一旦漂移，
那条测试先红。

## 发版构建

一条命令出全部产物：

```bash
go run ./cmd/release -tag v1.7.0
```

- **产物与命名**在 [releases/README.md](releases/README.md)（附件格式的唯一说明处）。名字不是
  随手起的：更新器按它挑包，改命名等于改协议。
- **工具做什么**：按矩阵构建（`-trimpath -buildvcs=false`，`-ldflags "-s -w -X main.version=<tag>"`；
  服务器三个加 `-tags nogui` 与 `CGO_ENABLED=0`），按约定改名，打 zip（内含主文件 +
  `SHA256SUMS.txt` + 三个文本），对本机平台的产物跑一次 `-version` **自检**（版本号与角色必须
  对得上），最后打印 `git tag` / `gh release create` 命令与 pluginapi 契约 tag 判定。
- **工具不做什么**：不建 tag、不推送、不上传。那些动作要凭据、会对外产生事实，网络不好时
  还得能分步重试——留给人。
- **前置**：`docs/releases/<tag>.md` 必须已写好（缺了工具直接报错，避免发出一个空说明的版本）。
- **`-s -w` 剥调试信息**：Windows/amd64 上 83 MB 降到 60 MB，启动不变慢。代价是崩溃栈只有
  函数名与地址。日常开发用 `go build ./cmd/aquarius`，不要顺手加上这组参数。
- **Windows 资源版本**在 `cmd/aquarius/winres/winres.json`（`fixed` / `info` 两处），发版前与
  ldflags 同步改，再 `go generate ./cmd/aquarius` 重生成 `.syso` 并提交。
- **许可与署名**：MPL-2.0 与第三方署名义务靠包里那三个文本履行。依赖有增减时，先按
  `THIRD-PARTY-NOTICES.md` 顶部命令核对清单再打包。
- **发版前**：全量门禁（含 `-race` 与 `linuxgate`）+ `govulncheck`，再从一个**干净 clone**
  跑一次 `cmd/release`（排除工作区未跟踪文件与本地 `go.work` 的影响）。
- **发完核对**：`gh api repos/<owner>/<repo>/releases/latest` 的 `tag_name` 与各附件 `digest`
  应与本地 sha256 一致。这一步抓「传错包」。
- **说明同步**：`go run ./cmd/release -verify <tag>` 核对线上 Release 正文与
  `docs/releases/<tag>.md` 一致（忽略 `docs-sync` 注释与行尾差异）；发布后又改了说明，
  用 `gh release edit <tag> --notes-file docs/releases/<tag>.md` 覆盖。发布说明的骨架与
  书写规则见 [releases/README.md](releases/README.md)。
- 发布说明放 `docs/releases/<tag>.md`，与 tag 一起提交；内容面向用户，不写内部决策编号。
- **契约 tag 独立于宿主版本**：`pluginapi` 是独立 module，版本只描述契约本身（D407）——
  契约只增不改的新增（新接口、结构体末尾新字段、新常量）→ 下一次发版随 release 提交打
  `pluginapi/v1.<N+1>.0`；导出面不变、只改实现的兼容修正 → 补丁号 `pluginapi/v1.<N>.<M+1>`；
  没有契约变化（注释、测试、`go.mod`、宿主内部代码）→ **不打 tag**，不随宿主版本递增。
  发版预检（`cmd/release` 构建前自动跑；`go run ./cmd/release -check-pluginapi` 可单跑）用
  最新 `pluginapi/v1.x.y` tag 对比工作区导出面与函数体：删改已有导出符号 / 字段 / 接口方法
  → 直接拒发版（必须开 `pluginapi/v2` 独立目录模块，module path `…/pluginapi/v2`、tag 前缀
  `pluginapi/v2/v2.x.y`）；有新增或仅实现变更 → 下一步打印该打的 tag 命令；无变化 → 明示
  不打 tag。当前契约 tag 是 `pluginapi/v1.0.0`、`pluginapi/v1.1.0`、`pluginapi/v1.2.0`。

## 文档头部标记（代码基线）

`docs/` 各篇与 `README.md` 的首个 H1 下面有一行标记，记「这份文档内容对应的代码基线」：

```markdown
# 用户手册
<!-- docs-sync: 2026-10-21 @ f1b9ed1 -->
```

- 标记是 HTML 注释：源码里一眼可见，**渲染后不出现**——面向用户的文档不该露出提交号。
- 值只有一个式子：**`date(X) @ X`，X = 该文档内容最近一次对齐的那笔提交**。内容相对 HEAD
  改过（要提交的那一版）→ X = HEAD，文档不改代码，它对齐的是这笔内容改动之前的基线；
  内容与 HEAD 相同 → X = 历史里最近一次内容改动提交的父提交。
- 由 `cmd/docsync` 维护，不手写：

```bash
go run ./cmd/docsync                # 写：把工作区的文档校正成规范值
go run ./cmd/docsync -staged        # 验：索引里的文档（提交钩子用）
go run ./cmd/docsync -check         # 验：当前状态（门禁；干净检出上等价于验 HEAD）
go run ./cmd/docsync -commit HEAD   # 只刷新该提交改过的文档（事后补，之后跟一笔小提交）
```

- **写与验是同一个式子**，差别只在什么时候跑：值是对「下一笔提交」的断言，只有提交那一刻
  能判定，所以钩子跑 `-staged`；提交之后再由 `-check` 按当前状态重算一遍，防止有人绕钩子
  溜进去。两种情形算出的值一致，所以提交前跑与事后补跑等价，重复跑不改任何文件。
- **标记不是邮戳，别空刷**：正文没变就别碰标记。判据不是「diff 里有没有别的行」，而是
  「值等不等于规范值」——把日期刷成今天而正文没动会被钩子拦下；反过来，把漂移的旧值改成
  规范值是允许的（那是修，不是刷）。`-all` 已删除：它写出的值不可能是规范值。真的只想
  留下痕迹，就写进提交说明。
- **提交前有钩子拦**：`git config core.hooksPath .githooks` 启用后，`.githooks/pre-commit`
  只做两件事——staged 的 Go 文件没 gofmt、staged 的文档标记不等于这次提交的规范值（缺标记
  与格式不对也在这里拦）。钩子不改文件也不改索引；拦下时按提示跑一次 docsync 再 `git add`。
  钩子只做快速拦截，全量检查仍以 `go run ./cmd/ci` 为准。
- 历史扫描按「去掉标记行之后的内容」比对，只改标记的提交跳过——批量补标记不会把全仓日期
  算成同一天，缺标记的文档也走这条规则补齐。
- 覆盖 `docs/**/*.md` 与根 `README.md`；`AGENTS.md` 不参与（与代码同批改，标记会立刻过时）。

## 提交规范

- 祈使句英文：`feat:` / `fix:` / `test:` / `docs:` / `refactor:`。**一笔 = 一件能独立回退、独立说清的事**，
  按自然边界算而非文件数或步骤数：一次重构按文件逐个拆、一个功能的第 1/2/3 步、实现与对应测试，
  都合成一笔，别硬拆成多笔。
- **决策与 contracts 随代码同笔**：一笔里需要记决策或同步规格时，代码、索引行、contracts 与测试
  一起提交，不拆 `decide` / `mark done` 两笔（两个中间态都不能独立回退）；文档自身就是交付物时
  除外。口径见 [AGENTS.md](../AGENTS.md)「提交与 PR」。
- 写文档、写面向人的注释时按 STC 写（规则与项目词表见[文档地图](README.md)）。
- PR/提交说明写清：改了什么、对应哪一篇的哪节/哪条决策（如 D22）、如何验证。
- **改某篇某节 → 按节号对照表检查别处的引用还指不指得对**（见[文档地图](README.md)）；
  已完成的写进 `docs/roadmap.md`，还没做的写进 `docs/plan.md`（两者不混写）。
- 质量门禁全绿（含 `-race`）才算完成。
