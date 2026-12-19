package upgrade

// upgrade.go 一键更新的文件搬运（UPDATE-U2）：下载 → 校验 → 放到待换位置 → 下次启动换上去。
//
// 为什么不在下载完就地替换程序文件：Windows 不允许覆盖正在运行的 exe。换文件只能发生在
// 「下一次启动的最早期」——那时旧镜像还没被这个进程占住（重命名允许，覆盖不允许），
// 一次 rename 就完成，失败还能把旧文件改回来。
//
// 四道边界：
//   - **哈希是前提**：没有 sha256 的产物不下载、不替换（清单里缺哈希的条目在解析时就被丢掉）；
//   - **不动正在运行的文件**：本包只写 `<exe>.new` 与一份元数据，替换是启动路径的事；
//   - **大小有上限**：下载流按 512 MiB 截断，地址指错时不至于把磁盘写满；
//   - **失败可回滚**：换文件的第二步失败就把旧文件改回去，程序照常启动。

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/common/releaseasset"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

const (
	// maxDownload 单次下载上限。产物是几十 MB 量级，超过这个数说明地址指错了。
	maxDownload = 512 << 20
	// newSuffix 待换文件后缀：与 exe 同目录，替换时不需要跨卷。
	newSuffix = ".new"
	// metaSuffix 待换文件的元数据（版本 + 哈希）。
	metaSuffix = ".new.json"
	// oldSuffix 换文件过程中旧文件的临时名（成功后删除）。
	oldSuffix = ".old"
	// timeout 单次下载的总时限（大文件经由中转时不会太快）。
	timeout = 10 * time.Minute
)

// ErrNoAsset 清单里没有当前平台与角色的产物（或那条产物缺哈希）。
var ErrNoAsset = errors.New("upgrade: no asset for this platform")

// Installer 下载器。dir 是暂存目录（`<profile>/update`），不与 exe 同目录。
type Installer struct {
	dir string
	hc  *http.Client
}

// New 造一个下载器。dir 为空 = 只能 Stage 已经存在的文件（测试用）。
func New(dir string) *Installer {
	return &Installer{dir: dir, hc: &http.Client{Timeout: timeout}}
}

// Pick 选当前平台与当前角色的产物。哈希为空的条目在清单解析时已被丢掉，这里再挡一次。
//
// 只挑压缩包：人手动下载时更愿意点裸文件，所以发布侧两种形状都发；程序这一侧固定用包
// （体积小 60%，解压是一行代码的事）。角色必须对上——服务器换成带界面的包，在无图形
// 环境的机器上根本起不来。
func Pick(rel port.Release, role, goos, goarch string) (port.Asset, error) {
	for _, a := range rel.Assets {
		if a.Role != role || a.OS != goos || a.Arch != goarch {
			continue
		}
		if a.URL == "" || a.SHA256 == "" {
			continue
		}
		if n, ok := releaseasset.Split(a.Name); !ok || !n.Packed {
			continue
		}
		return a, nil
	}
	return port.Asset{}, ErrNoAsset
}

// Download 下载发布侧的压缩包并校验，返回包文件路径。
//
// 先写 `.part`，哈希对上才改名成 `.ready.zip`：中途断掉或校验失败都不会留下一个看起来
// 能用的文件。解压是下一步（Extract）——整包哈希保证的是「这个包就是那个包」。
func (i *Installer) Download(ctx context.Context, asset port.Asset, version string) (string, error) {
	if i.dir == "" {
		return "", errors.New("upgrade: no staging dir")
	}
	if asset.URL == "" || asset.SHA256 == "" {
		return "", ErrNoAsset
	}
	if err := os.MkdirAll(i.dir, 0o755); err != nil {
		return "", fmt.Errorf("upgrade: %w", err)
	}
	base := safeName(version) + "-" + safeName(asset.OS) + "-" + safeName(asset.Arch)
	part := filepath.Join(i.dir, base+".part")
	ready := filepath.Join(i.dir, base+".ready.zip")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, asset.URL, nil)
	if err != nil {
		return "", fmt.Errorf("upgrade: %w", err)
	}
	resp, err := i.hc.Do(req)
	if err != nil {
		return "", fmt.Errorf("upgrade: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("upgrade: unexpected status %d", resp.StatusCode)
	}
	f, err := os.OpenFile(part, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return "", fmt.Errorf("upgrade: %w", err)
	}
	h := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, maxDownload+1))
	closeErr := f.Close()
	switch {
	case copyErr != nil:
		_ = os.Remove(part)
		return "", fmt.Errorf("upgrade: %w", copyErr)
	case closeErr != nil:
		_ = os.Remove(part)
		return "", fmt.Errorf("upgrade: %w", closeErr)
	case n > maxDownload:
		_ = os.Remove(part)
		return "", fmt.Errorf("upgrade: payload exceeds %d bytes", maxDownload)
	}
	if got := hex.EncodeToString(h.Sum(nil)); !strings.EqualFold(got, asset.SHA256) {
		_ = os.Remove(part)
		return "", fmt.Errorf("upgrade: checksum mismatch (want %s, got %s)", asset.SHA256, got)
	}
	if err := os.Rename(part, ready); err != nil {
		_ = os.Remove(part)
		return "", fmt.Errorf("upgrade: %w", err)
	}
	return ready, nil
}

// Extract 从压缩包里取出主文件写到 dst。
//
// 整包哈希在下载时已经校过，这里只负责挑文件与设权限：Windows 打的 zip 不保留 Unix
// 可执行位，解出来默认不可执行，所以写完显式 chmod 0755。
//
// 只认一个成员名（`aquarius[-role][.exe]`）：包里有别的文件一概不看，包内路径也不参与
// 拼接——省掉「路径穿越」这一整类担心。
func Extract(archive, member, dst string) error {
	if archive == "" || member == "" || dst == "" {
		return errors.New("upgrade: extract needs an archive, a member and a target")
	}
	r, err := zip.OpenReader(archive)
	if err != nil {
		return fmt.Errorf("upgrade: %w", err)
	}
	defer func() { _ = r.Close() }()
	for _, f := range r.File {
		if path.Base(f.Name) != member || f.FileInfo().IsDir() {
			continue
		}
		return writeMember(f, dst)
	}
	return fmt.Errorf("upgrade: %s is not in the archive", member)
}

// writeMember 解出单个成员。失败不留半成品。
func writeMember(f *zip.File, dst string) error {
	in, err := f.Open()
	if err != nil {
		return fmt.Errorf("upgrade: %w", err)
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return fmt.Errorf("upgrade: %w", err)
	}
	if _, err := io.Copy(out, io.LimitReader(in, maxDownload+1)); err != nil {
		_ = out.Close()
		_ = os.Remove(dst)
		return fmt.Errorf("upgrade: %w", err)
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(dst)
		return fmt.Errorf("upgrade: %w", err)
	}
	// 权限显式给：zip 里的 mode 位在 Windows 上打包时不存在，Unix 上也可能是 0644。
	if err := os.Chmod(dst, 0o755); err != nil {
		_ = os.Remove(dst)
		return fmt.Errorf("upgrade: %w", err)
	}
	return nil
}

// meta 待换文件的元数据。启动时凭它判断「这份 .new 是谁、校验对不对」。
type meta struct {
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
}

// Stage 把已校验的文件放到 `<exe>.new`，并写元数据。**不改动 exe 本身**。
//
// 跨卷时复制（暂存目录在 profile 里，exe 可能在另一个盘），复制后再算一遍哈希——搬一次
// 也可能写坏，而这一步是最后一次能发现它的机会。
func Stage(exe, ready, version, sha string) error {
	if ready == "" || exe == "" {
		return errors.New("upgrade: stage needs an executable and a verified file")
	}
	target := exe + newSuffix
	if err := copyFile(ready, target); err != nil {
		return fmt.Errorf("upgrade: %w", err)
	}
	if got, err := fileSHA(target); err != nil || !strings.EqualFold(got, sha) {
		_ = os.Remove(target)
		if err != nil {
			return fmt.Errorf("upgrade: %w", err)
		}
		return fmt.Errorf("upgrade: staged copy failed verification")
	}
	data, err := json.Marshal(meta{Version: version, SHA256: strings.ToLower(sha)})
	if err != nil {
		return fmt.Errorf("upgrade: %w", err)
	}
	if err := os.WriteFile(exe+metaSuffix, data, 0o644); err != nil {
		_ = os.Remove(target)
		return fmt.Errorf("upgrade: %w", err)
	}
	return nil
}

// Result 换文件的结果。
type Result struct {
	// Applied 这次启动真的换上了新文件。
	Applied bool
	// Version 换上去的版本号（未换时为空）。
	Version string
}

// Apply 启动最早期调用：有待换文件就换上，没有就返回零值。
//
// 顺序是「旧 → .old、.new → 旧位、删 .old」；第二步失败就把第一步改回去，宁可留着旧版本
// 也不能让 exe 消失。任何一步失败的残局都在下次启动被清理（没有元数据或哈希对不上的
// `.new` 直接删掉）。
func Apply(exe string) (Result, error) {
	if exe == "" {
		return Result{}, nil
	}
	target := exe + newSuffix
	if _, err := os.Stat(target); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Result{}, nil
		}
		return Result{}, fmt.Errorf("upgrade: %w", err)
	}
	m, err := readMeta(exe + metaSuffix)
	if err != nil || m.SHA256 == "" {
		// 来历不明的 .new：删掉比猜它是什么安全。
		_ = os.Remove(target)
		_ = os.Remove(exe + metaSuffix)
		return Result{}, fmt.Errorf("upgrade: pending file has no usable metadata")
	}
	if got, err := fileSHA(target); err != nil || !strings.EqualFold(got, m.SHA256) {
		_ = os.Remove(target)
		_ = os.Remove(exe + metaSuffix)
		if err != nil {
			return Result{}, fmt.Errorf("upgrade: %w", err)
		}
		return Result{}, fmt.Errorf("upgrade: pending file failed verification")
	}
	old := exe + oldSuffix
	_ = os.Remove(old) // 上次换到一半留下的残骸
	if err := os.Rename(exe, old); err != nil {
		return Result{}, fmt.Errorf("upgrade: %w", err)
	}
	if err := os.Rename(target, exe); err != nil {
		if rbErr := os.Rename(old, exe); rbErr != nil {
			return Result{}, fmt.Errorf("upgrade: replace failed (%w) and rollback failed (%w)", err, rbErr)
		}
		return Result{}, fmt.Errorf("upgrade: %w", err)
	}
	_ = os.Remove(old)
	_ = os.Remove(exe + metaSuffix)
	return Result{Applied: true, Version: m.Version}, nil
}

// readMeta 读元数据；不存在或解不开都当「没有可用元数据」。
func readMeta(path string) (meta, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return meta{}, err
	}
	var m meta
	if err := json.Unmarshal(data, &m); err != nil {
		return meta{}, err
	}
	return m, nil
}

// fileSHA 算文件摘要（小写十六进制）。
func fileSHA(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// copyFile 复制文件（跨卷安全）；失败时删掉半成品。
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(dst)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(dst)
		return err
	}
	return nil
}

// safeName 把版本号与平台名压成安全的文件名片段。
func safeName(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "unknown"
	}
	return b.String()
}

// CurrentPlatform 当前平台的 GOOS / GOARCH（单独抽出来，便于测试换值）。
func CurrentPlatform() (string, string) { return runtime.GOOS, runtime.GOARCH }
