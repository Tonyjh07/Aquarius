# 发布产物
<!-- docs-sync: 2026-12-24 @ 0a90274 -->

一次发布产出一组附件，命名与包内结构是**约定**：更新器与发布工具都按它判断
「哪个文件是给谁的」。改命名等于改协议，要先改这里。

## 附件命名

```
Aquarius[-<role>]-v<ver>-<os>-<arch>[.zip|.exe]
```

- `role` 省略 = 全量端（带界面）；`server` / `ui` / `runtime` 与构建期角色同名。
- `os` / `arch` 取 `GOOS` / `GOARCH` 的词（`windows`、`linux`、`darwin`；`amd64`、`arm64`）。
- `ver` 与 git tag 同名，带 `v` 前缀；**文件名里的版本必须与 tag 一致**，不一致的附件
  不参与一键更新（防止发布时配错产物）。

示例：

| 附件 | 谁用 |
|---|---|
| `Aquarius-v1.7.0-windows-amd64.exe` | 人工下载：双击即用 |
| `Aquarius-v1.7.0-windows-amd64.zip` | 一键更新：体积约小 60% |
| `Aquarius-server-v1.7.0-linux-amd64` | 人工下载：`chmod +x` 后运行 |
| `Aquarius-server-v1.7.0-linux-amd64.zip` | 一键更新 |
| `Aquarius-runtime-v1.8.0-linux-amd64` | 纯运行端人工下载：`chmod +x` 后在目标目录运行 |
| `Aquarius-runtime-v1.8.0-darwin-arm64.zip` | Apple 芯片 Mac 的纯运行端：解压后 `chmod +x aquarius-runtime` |

每个角色发**两件**：裸可执行文件给人，压缩包给程序（也给人选，省流量）。两份来自同一次
构建，压缩包内的 `SHA256SUMS.txt` 记录裸文件的哈希——「哪一份是准的」有可查的答案。

## 压缩包结构

```
Aquarius-v1.7.0-windows-amd64.zip
├── aquarius.exe            主文件（与产物同名，Windows 带 .exe）
├── SHA256SUMS.txt          <sha256>  aquarius.exe
├── README.md
├── LICENSE
└── THIRD-PARTY-NOTICES.md
```

- **主文件名固定**：`aquarius` / `aquarius-server` / `aquarius-ui` / `aquarius-runtime`
  （Windows 加 `.exe`）。更新器只取这一个成员，包里别的文件一概不看。
- 除主文件外的文档是给人看的；履行 MPL-2.0 与第三方署名义务靠它们。
- 包内**不放**版本目录，也不放嵌套目录：解压即得到可执行文件。

## 校验

- 哈希只需一处：GitHub 对每个附件返回 `digest`（`sha256:…`），更新器读它。
  不需要另发 `latest.json` 之类清单文件。
- 包里那份 `SHA256SUMS.txt` 是给人手工核对的（`sha256sum -c`）。

## 发布说明

`docs/releases/v<ver>.md` 是 Release 正文的**唯一真源**：下载页上看到的就是这份文件，由
`gh release create --notes-file` 写入，不手改网页。发布后又改了这份文件，要用
`gh release edit <tag> --notes-file docs/releases/<tag>.md` 覆盖过去。

骨架固定，按版本取用，没有内容的节直接省略：

1. `# Aquarius v<ver>` 与一段导语
2. `## 这个版本新增`（按功能分子节）
3. `## 修掉的问题`
4. `## 行为变更`
5. `## 安装`（末尾一句 `**卸载**：…`）
6. `## 已知限制`（上一版的条目用「沿用上一版：…」收成一条）
7. `## 校验`（`-version` 输出 + 手工核对哈希的方法）
8. `## 许可与第三方`

- **一段一行**：文件里不要按字数硬折行。GitHub 把单换行渲染成硬换行，折行会让列表项在
  页面中间断开。
- 面向用户，不写内部决策编号；上一版的 `docs/releases/v1.5.0.md` 是格式参照（折行是旧写法，
  照抄时展开）。

## 怎么发

```bash
go run ./cmd/release -tag v1.7.0        # 产物落在 dist/，并打印下面两条命令
git tag -a v1.7.0 -m "Aquarius v1.7.0"
gh release create v1.7.0 dist/* --title "Aquarius v1.7.0" --notes-file docs/releases/v1.7.0.md
```

`cmd/release` 只碰本地：构建、命名、打包、**跑一次 `-version` 自检**、算哈希、打印命令。
打 tag、推送、上传由人执行（需要凭据，网络不好时要能分步重试）。

发完核对一眼：`gh api repos/<owner>/<repo>/releases/latest` 的 `tag_name` 与各附件的
`digest` 应与本地一致；`go run ./cmd/release -verify v<ver>` 核对线上正文与
`docs/releases/v<ver>.md` 逐字一致（忽略 `docs-sync` 注释、行尾与行尾空白），
不一致就按它提示的 `gh release edit` 覆盖。

## 为什么不是只有一个包

- **裸文件给人**：下载即用，不必先解压再找 exe。
- **压缩包给程序**：59.7 MB 对 24.5 MB，国内网络下差一倍多；解压是更新器自己的事，用户
  看不见。
- **将来的例外**：macOS 的界面端要 `.app`（目录），那时该角色只发 `.zip`。规则按角色定，
  不按项目定。