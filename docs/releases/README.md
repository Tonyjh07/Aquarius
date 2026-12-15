# 发布产物
<!-- docs-sync: 2026-12-15 @ 0d46dc0 -->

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
| `Aquarius-v1.6.0-windows-amd64.exe` | 人工下载：双击即用 |
| `Aquarius-v1.6.0-windows-amd64.zip` | 一键更新：体积约小 60% |
| `Aquarius-server-v1.6.0-linux-amd64` | 人工下载：`chmod +x` 后运行 |
| `Aquarius-server-v1.6.0-linux-amd64.zip` | 一键更新 |

每个角色发**两件**：裸可执行文件给人，压缩包给程序（也给人选，省流量）。两份来自同一次
构建，压缩包内的 `SHA256SUMS.txt` 记录裸文件的哈希——「哪一份是准的」有可查的答案。

## 压缩包结构

```
Aquarius-v1.6.0-windows-amd64.zip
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

## 怎么发

```bash
go run ./cmd/release -tag v1.6.0        # 产物落在 dist/，并打印下面两条命令
git tag -a v1.6.0 -m "Aquarius v1.6.0"
gh release create v1.6.0 dist/* --title "Aquarius v1.6.0" --notes-file docs/releases/v1.6.0.md
```

`cmd/release` 只碰本地：构建、命名、打包、**跑一次 `-version` 自检**、算哈希、打印命令。
打 tag、推送、上传由人执行（需要凭据，网络不好时要能分步重试）。

发完核对一眼：`gh api repos/<owner>/<repo>/releases/latest` 的 `tag_name` 与各附件的
`digest` 应与本地一致。

## 为什么不是只有一个包

- **裸文件给人**：下载即用，不必先解压再找 exe。
- **压缩包给程序**：59.7 MB 对 24.5 MB，国内网络下差一倍多；解压是更新器自己的事，用户
  看不见。
- **将来的例外**：macOS 的界面端要 `.app`（目录），那时该角色只发 `.zip`。规则按角色定，
  不按项目定。