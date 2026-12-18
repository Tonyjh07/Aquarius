<p align="center">
  <img src="assets/icon/icon-128.png" alt="Aquarius 图标" width="128">
</p>

# Aquarius
<!-- docs-sync: 2026-12-18 @ 79058cd -->

面向个人的 AI 助手。对话优先，支持图片、文档与语音输入，长期记忆以 markdown 文档存放，模型与工具均可替换。Go 编写，交付单个二进制。

> 项目使用 AI 辅助开发

## 功能

- **会话树**：消息创建后只读；修订一条会从该节点分叉，新旧分支并存，可随时回溯切换。节点可改父，每次搬运留一条可撤销的记录。
- **运行中插话**：生成中还能接着说；`Enter` 排队，`Shift+Enter` 插到本轮之前，待发条里的气泡可改档、拉回或丢弃。
- **会话进出**：`/export`、`/import` 搬出搬入；`aqx` 无损，也认 ChatGPT / OpenAI / SillyTavern 形状，Open WebUI 导出只读，历史窗里可批量导出或删除。
- **角色卡**：只读导入 TavernCard（PNG / JSON / `.charx`），用卡开新会话，常驻世界书与示例对话可注入；带触发词的条目按最近几条消息命中后才注入。
- **界面语言**：简体中文与 English 两套，默认跟随系统界面语言；在设置窗「常规」页或首次启动时切换，重启生效。
- **上下文压缩**：`/compact` 手动、超阈值自动、模型自触发三条路；压缩失败时回退到裁剪最旧消息。
- **多模态输入**：文件与剪贴板摄取，pdf/docx/xlsx/html 自动转文本，图片直接进入对话。
- **语音输入与朗读**（Windows）：空输入时发送键变麦克风，转写结果回填输入框而不自动发送；说话按停顿自动分段、逐段转写，纯静音不产生任何东西；回答可朗读，音色与试听在设置窗「语音」页，本地 whisper 接法录音不出本机。
- **截图问答**（Windows）：能列窗口、抓全屏，也能抓被其它窗口遮挡的窗口，图片直接进对话。
- **完成通知**：回答提交后弹系统通知。
- **记忆即文档**：markdown 文件就是记忆，用户可直接编辑，模型经工具读写。
- **内置工具**：文件读写与精确替换编辑、命令执行、后台任务、联网搜索与网页抓取、技能载入。
- **程序化工具调用**（实验）：`tools.mode: "ptc"` 时模型写一段脚本批量调工具。中间结果不出脚本、不占上下文，脚本内确认过的调用不再重复弹窗；`/code` 回看最近一次脚本。缺省 `native` 不变，字段与限额见配置参考。
- **外部代理转交**：跨多文件的活整个交给另一个代理程序（ACP 接入），由那个程序用自己的工具循环在后台跑完，把报告送回发起会话；清单在设置窗「外部代理」页直接增删改，代理愿意走协议时，读写与命令逐条可审。
- **技能**：Agent Skills 格式（目录 + `SKILL.md`），与 Claude Code、OpenCode 等技能目录通用；单文件、文件夹、压缩包或 GitHub 链接都能导入，正文按需载入。
- **权限分级**：`always-ask` / `read-only` / `strict`（默认）/ `permissive` / `full-access` 五档，越界调用逐次确认；`always-ask` 读、写、工具调用每次必问（`think`/`sleep`/`ask_user` 除外），不用例外表、也没有「以后都允许」。其余各档单个工具可在设置窗改成「询问」或「允许」，确认框里也能当场改档、点「以后都允许」不再询问；无人值守时改为当场拒绝并说明。
- **模型辅助决策**（实验）：挂一个判定模型，把「明显该批」的确认替你挡掉；默认关，可先跑影子模式只记不改。阈值与端点都在配置里。
- **MCP 扩展**：stdio 与 streamable HTTP 两种传输，接入现成 server 即得新工具，与内置工具同权。
- **插件两种形态**：编译期插件用 `go run ./cmd/aqbuild -plugin <插件目录>` 编进二进制（`-plugin` 可重复）；动态插件把 Go 源码放进 `profiles/<name>/plugins/<名字>/`，启动时装载、改完 `/plugin reload` 即生效，不必重编宿主（实验性，见稳定声明）。两种形态都能提供模型、记忆、语音、摄取、输出与密钥兜底，也能带自己的设置页与管理面板。启停与授权在设置窗「插件」页或 `/plugin`。
- **本地优先**：数据全在 `~/.aquarius/`，profile 整目录隔离；卸载即删程序与该目录。
- **平台支持**：Windows 为完整形态。Linux 与 macOS 可构建运行，界面功能较少。
- **三种界面**：桌面悬浮球为默认，也可切终端界面或行式命令行。

## 构建

需要 Go ≥ 1.27.5。带界面的产物在 Linux 上依赖 cgo 与 X11/Wayland 开发库；服务器与运行端用 `-tags nogui` 编，不链 Gio，`CGO_ENABLED=0` 即可交叉编译、进没有图形库的镜像。

```bash
go build ./cmd/aquarius         # 全量端，Windows 上产物为 aquarius.exe；-mode 可切角色
go build -tags nogui ./cmd/aquarius-server  # 服务器：固定角色，不认 -mode，不带界面
go build ./cmd/aquarius-ui      # 界面端：固定角色，要连远程服务器
go build -tags nogui ./cmd/aquarius-runtime # 运行端：固定角色，不带界面
CGO_ENABLED=0 GOOS=linux go build -tags nogui ./cmd/aquarius-server  # 静态产物，直接进镜像
./aquarius -version         # 版本、平台、Go 版本、角色与构建变体（gui / nogui）
./aquarius                  # 首次运行生成 ~/.aquarius/
./aquarius replay <会话ID>   # 看这个会话动过哪些文件、从历史里恢复（见开发指南）
./aquarius replay <ID> --run --repro   # 按原路径真复现整条工具链（含命令），默认关闭（见开发指南）
```

发版构建与质量门禁见[开发指南](docs/development.md)。

## 服务器模式（试运行）

`aquarius-server` 不带界面，起的是 HTTP + SSE 端点（协议 v1），浏览器打开监听地址就是界面：

```bash
./aquarius-server -data ~/aq-data                    # 只听 127.0.0.1:8765，本机免令牌
./aquarius-server -listen 0.0.0.0:8765 -token <口令>  # 出回环必须给令牌，否则拒绝启动
```

浏览器打开 `http://<地址>:8765/`：发消息、看流式、答确认、停止本轮都在这一页。第三方客户端接
同样几个端点即可：`GET /events`（下行）、`POST /input|/command|/confirm|/cancel`、
`GET /snapshot`。第一版只在这些端点上做「用」，服务器配置与密钥仍在受信入口（命令行与配置文件）。

## 使用

1. 首次启动只有一个五步引导窗，保存后主窗才起来：选界面语言、读并同意条款、填模型接入、看基本用法、确认保存。模型接入页可点「稍后配置」先跳过，之后再在设置窗「模型服务」页补，或直接编辑 `~/.aquarius/profiles/default/config.json`。
2. 密钥可写成 `secret:<名字>`，真实值存本机加密密钥库或同名环境变量，配置文件里只留引用。设置窗里直接填明文也行——保存时明文会转入密钥库、config 只留引用；直接手工写进 config 的明文仍可用，但启动时会打印警告。
3. `/help` 列出全部命令。日常用法见[用户手册](docs/guide.md)，命令与参数逐条见[参考手册](docs/usage.md)。
4. 想加技能：设置窗「技能」页导入，或 `/skill install <路径或链接>`；`/skill list` 看已装清单。
5. 想加插件：编译期插件用 `go run ./cmd/aqbuild -plugin ../你的插件` 编进自建二进制；动态插件把源码目录放进 `profiles/<name>/plugins/<插件>/`，再 `/plugin reload`。启停与授权在设置窗「插件」页或 `/plugin`，写插件的入门见[插件指南](docs/plugin-guide.md)，已写好的编译期插件可以用 `go run ./cmd/aqmigrate` 转成动态形态。

数据在 `~/.aquarius/`（`-data` 可改位置）。根目录只存当前 profile 指针，主配置、会话、记忆与附件都在 `profiles/<name>/` 下。`--profile` 临时切换，或在设置窗改后重启生效。

## 文档

| 文档 | 内容 |
|---|---|
| [docs/guide.md](docs/guide.md) | **用户手册**：安装、对话、附件、语音、分支、设置窗逐页、故障排查 |
| [docs/usage.md](docs/usage.md) | 参考手册：命令与参数、内置工具、压缩、权限等级 |
| [docs/configuration.md](docs/configuration.md) | 配置参考：`config.json` 逐字段、覆盖顺序、密钥规则 |
| [docs/storage.md](docs/storage.md) | 数据布局与备份：目录树、会话文件、`.bak` 恢复 |
| [docs/plugin-guide.md](docs/plugin-guide.md) | 插件作者指南：形态选型、最小骨架、清单、供给面、界面贡献、打包分发 |

设计、决策、进度与开发指南等在 [docs/README.md](docs/README.md) 里按读者分列（文档地图）。
有冲突时以[文档地图](docs/README.md) 指出的那一篇与[决策记录](docs/decisions.md)为准。

## 状态

`v1.6.0` 已于 2026-12-15 发布：同一个程序多了一个服务器版，装在常开的机器上用浏览器连过去
用；关于页能查有没有新版本，勾选一键更新后程序自己下载、校验并在下次启动换好；下载页的
每个文件按桌面版 / 服务器版等角色分开命名，更新器只取压缩包。带内置插件的构建只提示、不给
一键更换；自己 `go build` 出来的开发版不联网。
插件契约在 v1 系列内只增不改（承诺见[稳定声明](docs/stability.md)）。已完成的里程碑见
[docs/roadmap.md](docs/roadmap.md)，接下来做什么见 [docs/plan.md](docs/plan.md)。

## 许可证

[Mozilla Public License 2.0](LICENSE)
