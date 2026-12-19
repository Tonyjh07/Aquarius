<p align="center">
  <img src="assets/icon/icon-128.png" alt="Aquarius 图标" width="128">
</p>

# Aquarius
<!-- docs-sync: 2026-12-19 @ c700454 -->

面向个人的 AI 助手。对话优先，支持图片、文档与语音输入，长期记忆以 markdown 文档存放，模型与工具均可替换。Go 编写，交付单个二进制。

> 项目使用 AI 辅助开发

## 功能

- **会话树**：改一条消息会从该节点分叉，新旧分支并存，随时回溯、切换。
- **运行中插话**：生成中也能接着说，排队或插到本轮之前，待发消息可改档、拉回或丢弃。
- **上下文压缩**：手动、超阈值自动与模型自触发三条路；失败时回退到裁剪最旧消息。
- **多模态输入**：文件与剪贴板摄取，文档自动转文本，图片直接进入对话。
- **语音与桌面操作**（Windows）：语音转写回填输入框、回答可朗读；能列窗口、读界面元素、截屏（默认整桌面），打开开关后还能按按钮、给输入框赋值。
- **记忆即文档**：markdown 文件就是记忆，用户可直接编辑，模型经工具读写。
- **内置工具**：文件读写与精确替换、命令执行、后台任务、联网搜索、网页抓取。
- **技能**：Agent Skills 格式，与 Claude Code、OpenCode 等技能目录通用，正文按需载入。
- **权限分级**：五档权限，越界调用逐次确认；确认框可当场改档，或点「以后都允许」不再询问。
- **MCP 扩展**：接入现成的 MCP server 即得新工具，与内置工具同权。
- **外部代理转交**：把跨多文件的活交给另一个代理程序，在后台跑完并把报告送回会话。
- **插件**：编译进二进制或运行期装载；能提供模型、记忆、语音等能力与自己的设置页。
- **会话进出与角色卡**：会话可导出导入、兼容常见格式；TavernCard 角色卡读入即可开新会话。
- **界面与形态**：桌面悬浮球（默认）、终端界面与行式命令行；另有浏览器连接的无界面服务器版。
- **本地优先**：数据全在 `~/.aquarius/`，按 profile 整目录隔离；卸载即删程序与该目录。
- **平台支持**：Windows 桌面版为主要形态，服务器版跨 Windows / Linux / macOS 发布；Linux 桌面版可自行构建；macOS 桌面版未测试、不承诺。

实验能力：程序化工具调用、模型辅助决策与动态插件，形态随版本调整，见[稳定声明](docs/stability.md)。

## 构建

需要 Go ≥ 1.27.5。带界面的产物在 Linux 上依赖 cgo 与 X11/Wayland 开发库；服务器版与运行端用 `-tags nogui` 编，不链 Gio，`CGO_ENABLED=0` 即可交叉编译。

```bash
go build ./cmd/aquarius                        # 全量端；Windows 上产物为 aquarius.exe
go build -tags nogui ./cmd/aquarius-server     # 服务器版：固定角色，不带界面
go build ./cmd/aquarius-ui                     # 界面端：固定角色，连接远程服务器
go build -tags nogui ./cmd/aquarius-runtime    # 运行端：固定角色，不带界面
./aquarius -version                            # 版本、平台、Go 版本、角色与构建变体
./aquarius                                     # 首次运行生成 ~/.aquarius/
```

发版构建与质量门禁见[开发指南](docs/development.md)。

## 使用

1. 首次启动只有一个五步引导窗，保存后主窗才起来：选界面语言、读并同意条款、填模型接入、看基本用法、确认保存。模型接入页可点「稍后配置」先跳过。
2. 密钥可写成 `secret:<名字>`，真实值存本机加密密钥库或同名环境变量，配置文件只留引用；在设置窗里直接填明文也会自动转入密钥库。
3. `/help` 列出全部命令。日常用法见[用户手册](docs/guide.md)，命令与参数逐条见[参考手册](docs/usage.md)。

数据在 `~/.aquarius/`（`-data` 可改位置），按 profile 整目录隔离；细节见[存储布局](docs/storage.md)。

## 文档

| 文档 | 内容 |
|---|---|
| [docs/guide.md](docs/guide.md) | **用户手册**：安装、对话、附件、语音、分支、设置窗逐页、服务器版、故障排查 |
| [docs/usage.md](docs/usage.md) | 参考手册：命令与参数、内置工具、压缩、权限等级 |
| [docs/configuration.md](docs/configuration.md) | 配置参考：`config.json` 逐字段、覆盖顺序、密钥规则 |
| [docs/storage.md](docs/storage.md) | 数据布局与备份：目录树、会话文件、恢复 |
| [docs/stability.md](docs/stability.md) | **稳定声明**：数据兼容承诺、平台支持、不承诺项 |
| [docs/plugin-guide.md](docs/plugin-guide.md) | **插件作者指南**：形态选型、最小骨架、清单、供给面、界面贡献、打包分发 |

设计、决策、进度与开发指南在 [docs/README.md](docs/README.md) 的文档地图里按读者分列；有冲突时以地图指出的权威篇章与[决策记录](docs/decisions.md)为准。

## 状态

当前发布 **v1.7.0**（2026-12-19），说明见[发布说明](docs/releases/v1.7.0.md)。完整版本线见 [docs/roadmap.md](docs/roadmap.md)，接下来做什么见 [docs/plan.md](docs/plan.md)，对外承诺见[稳定声明](docs/stability.md)。

## 许可证

[Mozilla Public License 2.0](LICENSE)
