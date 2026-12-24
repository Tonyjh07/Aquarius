// Command release 打一份发布产物：按矩阵构建、以约定命名、打包、自检、算哈希，最后打印
// 待执行的 tag 与上传命令。
//
// 它只碰本地。打 tag、推送、上传都留给发版的人：那些动作需要凭据、会对外产生事实，
// 不该由一个脚本代劳（也便于网络不好时分步重试）。
//
// 命名与包内结构是约定的一部分，权威说明在 docs/releases/README.md：
//
//	Aquarius[-<role>]-v<ver>-<os>-<arch>[.zip|.exe]
//
// 每个角色两件产物：裸可执行文件（人工下载，双击即用）与压缩包（一键更新用，体积约
// 小 60%）。压缩包里除主文件外带 README / LICENSE / THIRD-PARTY-NOTICES 与一份
// SHA256SUMS.txt。
package main

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/common/releaseasset"
)

// target 一份产物：哪个入口、什么角色、什么平台。
type target struct {
	// entry 入口包目录（cmd/ 下的名字）。
	entry string
	// role 与构建期角色同名；空 = 全量端。
	role   string
	goos   string
	goarch string
	// nogui 服务器/运行端不带界面（`-tags nogui`，且不需要 cgo）。
	nogui bool
}

// matrix 默认矩阵：全量端只有 Windows（Gio 窗口），服务器端与纯运行端跨平台。
//
// macOS 的界面端要 `.app` 包与签名，不在这一版范围内；服务器端与运行端不需要图形，直接编。
// Windows 运行端用全量端的 `-mode=runtime`，不单独发一份 aquarius-runtime.exe。
func matrix() []target {
	return []target{
		{entry: "aquarius", role: "", goos: "windows", goarch: "amd64"},
		{entry: "aquarius-server", role: "server", goos: "windows", goarch: "amd64", nogui: true},
		{entry: "aquarius-server", role: "server", goos: "linux", goarch: "amd64", nogui: true},
		{entry: "aquarius-server", role: "server", goos: "darwin", goarch: "arm64", nogui: true},
		{entry: "aquarius-server", role: "server", goos: "darwin", goarch: "amd64", nogui: true},
		{entry: "aquarius-runtime", role: "runtime", goos: "linux", goarch: "amd64", nogui: true},
		{entry: "aquarius-runtime", role: "runtime", goos: "darwin", goarch: "arm64", nogui: true},
		{entry: "aquarius-runtime", role: "runtime", goos: "darwin", goarch: "amd64", nogui: true},
	}
}

func main() {
	tag := flag.String("tag", "", "version to build, e.g. v1.6.0 (must match the git tag)")
	out := flag.String("out", "dist", "output directory")
	only := flag.String("only", "", "build a single platform (GOOS/GOARCH, e.g. linux/amd64)")
	skipSelfTest := flag.Bool("skip-selftest", false, "skip the -version self-test (cross builds cannot run here anyway)")
	verify := flag.String("verify", "", "check that the published release body equals docs/releases/<tag>.md")
	checkAPI := flag.Bool("check-pluginapi", false, "compare the pluginapi export surface with its latest tag and exit")
	flag.Parse()

	if *checkAPI {
		if err := runPluginAPICheck(); err != nil {
			fmt.Fprintln(os.Stderr, "release:", err)
			os.Exit(1)
		}
		return
	}

	if *verify != "" {
		if err := verifyNotes(*verify); err != nil {
			fmt.Fprintln(os.Stderr, "release:", err)
			os.Exit(1)
		}
		return
	}

	if err := run(*tag, *out, *only, !*skipSelfTest); err != nil {
		fmt.Fprintln(os.Stderr, "release:", err)
		os.Exit(1)
	}
}

// verifyNotes 核对线上 Release 正文与仓库里的发布说明是否同一份。
//
// 发布说明的唯一真源是 docs/releases/<tag>.md；线上正文只能由 --notes-file 写入。
// 发布后又改了说明却忘了同步，就会出现「文档一套、下载页另一套」。比对前去掉
// docs-sync 注释、统一行尾、去掉每行行尾空白与文末空行，只关心人读到的文字。
func verifyNotes(tag string) error {
	tag = strings.TrimSpace(tag)
	if !strings.HasPrefix(tag, "v") || len(tag) < 2 {
		return fmt.Errorf("version must look like v1.6.0, got %q", tag)
	}
	notes := filepath.Join("docs", "releases", tag+".md")
	file, err := os.ReadFile(notes)
	if err != nil {
		return fmt.Errorf("%s: %w", filepath.ToSlash(notes), err)
	}
	cmd := exec.Command("gh", "release", "view", tag, "--json", "body", "-q", ".body")
	cmd.Stderr = os.Stderr
	body, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("gh release view %s: %w", tag, err)
	}
	if normalizeNotes(string(file)) != normalizeNotes(string(body)) {
		return fmt.Errorf("%s differs from the published release body; sync it with:\n  gh release edit %s --notes-file %s", tag, tag, filepath.ToSlash(notes))
	}
	fmt.Printf("%s: release notes match %s\n", tag, filepath.ToSlash(notes))
	return nil
}

// normalizeNotes 把一份发布说明收成可比较的形式：LF 行尾、无 docs-sync 注释、无行尾空白、无文末空行。
func normalizeNotes(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	var lines []string
	for _, line := range strings.Split(s, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "<!-- docs-sync:") {
			continue
		}
		lines = append(lines, strings.TrimRight(line, " \t"))
	}
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return strings.Join(lines, "\n")
}

func run(tag, out, only string, selfTest bool) error {
	tag = strings.TrimSpace(tag)
	if !strings.HasPrefix(tag, "v") || len(tag) < 2 {
		return fmt.Errorf("version must look like v1.6.0, got %q", tag)
	}
	// 发布说明是发版的必填项：没有它，Release 页面就是一片空白。
	notes := filepath.Join("docs", "releases", tag+".md")
	if _, err := os.Stat(notes); err != nil {
		return fmt.Errorf("%s is missing: write the release notes first", filepath.ToSlash(notes))
	}
	pluginapi, err := checkPluginAPI()
	if err != nil {
		return err
	}
	if len(pluginapi.breaking) > 0 {
		return pluginAPIBreakingError(pluginapi)
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}

	for _, t := range matrix() {
		platform := t.goos + "/" + t.goarch
		if only != "" && only != platform {
			continue
		}
		if err := buildOne(tag, out, t, selfTest); err != nil {
			return fmt.Errorf("%s %s: %w", t.entry, platform, err)
		}
	}

	printNextSteps(out, tag, notes, pluginapi)
	return nil
}

// buildOne 编一个产物，然后出「裸文件 + 压缩包」两件。
func buildOne(tag, out string, t target, selfTest bool) error {
	bin := releaseasset.Member(t.role, t.goos)
	path := filepath.Join(out, bin)
	ldflags := "-s -w -X main.version=" + tag

	args := []string{"build", "-trimpath", "-buildvcs=false"}
	if t.nogui {
		args = append(args, "-tags", "nogui")
	}
	args = append(args, "-ldflags", ldflags, "-o", path, "./cmd/"+t.entry)

	env := append(os.Environ(), "GOOS="+t.goos, "GOARCH="+t.goarch)
	if t.nogui {
		// 服务器与运行端产物要静态、能扔进任何最小镜像：不带 cgo 就没有 libc 依赖。
		env = append(env, "CGO_ENABLED=0")
	}
	cmd := exec.Command(goBin(), args...)
	cmd.Env = env
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return err
	}

	// 裸文件按约定改名（`aquarius` → `Aquarius-v1.6.0-windows-amd64.exe`）。
	ext := ""
	if t.goos == "windows" {
		ext = ".exe"
	}
	bare := filepath.Join(out, releaseasset.File(t.role, tag, t.goos, t.goarch, ext))
	if err := os.Rename(path, bare); err != nil {
		return err
	}

	if selfTest && t.goos == runtime.GOOS && t.goarch == runtime.GOARCH {
		if err := selfTestBinary(bare, tag, t); err != nil {
			return fmt.Errorf("self-test: %w", err)
		}
	}

	sum, err := fileSHA(bare)
	if err != nil {
		return err
	}
	archive := filepath.Join(out, releaseasset.File(t.role, tag, t.goos, t.goarch, ".zip"))
	if err := pack(archive, bare, bin, sum); err != nil {
		return err
	}
	fmt.Printf("%-12s %-14s %s\n", t.goos+"/"+t.goarch, filepath.Base(archive), sum[:12])
	return nil
}

// selfTestBinary 跑一次 `-version`：注入的版本号与角色必须对得上。
//
// 只对本机平台的产物做（交叉编译出来的东西在这里根本跑不起来）。
// 这一步抓的是「产物拿错入口」与「ldflags 没生效」——两种错误肉眼很难在矩阵里发现。
func selfTestBinary(bin, tag string, t target) error {
	cmd := exec.Command(bin, "-version")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s -version: %w (%s)", filepath.Base(bin), err, strings.TrimSpace(string(out)))
	}
	text := string(out)
	if !strings.Contains(text, tag) {
		return fmt.Errorf("version %q not in output: %s", tag, strings.TrimSpace(text))
	}
	want := "role: full"
	if t.role != "" {
		want = "role: " + t.role
	}
	if !strings.Contains(text, want) {
		return fmt.Errorf("expected %q in output: %s", want, strings.TrimSpace(text))
	}
	return nil
}

// pack 打压缩包：主文件 + 文档 + SHA256SUMS.txt。
//
// 用 Go 的 archive/zip 而不是系统工具：Windows 上打的包不保留 Unix 可执行位，更新器解出来
// 会自己 chmod；但至少包内结构由这段代码决定，不依赖哪台机器上的哪个 zip 版本。
func pack(archive, bare, member, sum string) error {
	out, err := os.Create(archive)
	if err != nil {
		return err
	}
	defer func() { _ = out.Close() }()
	zw := zip.NewWriter(out)
	add := func(name string, body []byte, mode os.FileMode) error {
		h := &zip.FileHeader{Name: name, Method: zip.Deflate}
		h.SetMode(mode)
		w, err := zw.CreateHeader(h)
		if err != nil {
			return err
		}
		_, err = w.Write(body)
		return err
	}
	// 主文件：直接流进去，不整份读进内存（产物是几十 MB）。
	if err := addFile(zw, member, bare); err != nil {
		return err
	}
	for _, doc := range []string{"README.md", "LICENSE", "THIRD-PARTY-NOTICES.md"} {
		body, err := os.ReadFile(doc)
		if err != nil {
			return fmt.Errorf("%s: %w", doc, err)
		}
		if err := add(doc, body, 0o644); err != nil {
			return err
		}
	}
	if err := add("SHA256SUMS.txt", []byte(sum+"  "+member+"\n"), 0o644); err != nil {
		return err
	}
	return zw.Close()
}

// addFile 把一个文件流式写进包。
func addFile(zw *zip.Writer, name, path string) error {
	h := &zip.FileHeader{Name: name, Method: zip.Deflate}
	h.SetMode(0o755)
	w, err := zw.CreateHeader(h)
	if err != nil {
		return err
	}
	in, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	_, err = io.Copy(w, in)
	return err
}

// fileSHA 算文件的 sha256（小写十六进制）。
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

// goBin 找 go：允许用环境变量覆盖（本机 PATH 常常不含 Go）。
func goBin() string {
	if p := os.Getenv("AQUARIUS_GO"); p != "" {
		return p
	}
	return "go"
}

// printNextSteps 打印发版的后半段：建 tag、建 Release、核对，以及 pluginapi 契约 tag
// （只有契约面有变化时才打，版本号与宿主版本无关）。
func printNextSteps(out, tag, notes string, pluginapi pluginapiCheck) {
	fmt.Println()
	fmt.Println("artifacts are in", filepath.ToSlash(out))
	fmt.Println()
	fmt.Println("next (tag, push and upload are yours to run):")
	fmt.Printf("  git tag -a %s -m \"Aquarius %s\"\n", tag, tag)
	fmt.Printf("  git push origin %s\n", tag)
	fmt.Printf("  gh release create %s %s/* --title \"Aquarius %s\" --notes-file %s\n", tag, filepath.ToSlash(out), tag, filepath.ToSlash(notes))
	printPluginAPINextSteps(pluginapi)
	fmt.Println()
	fmt.Println("then check what the update checker will see:")
	fmt.Println("  gh api repos/<owner>/<repo>/releases/latest --jq '.tag_name, (.assets[] | \"\\(.name) \\(.digest)\")'")
	fmt.Println("and that the release body matches the notes:")
	fmt.Printf("  go run ./cmd/release -verify %s\n", tag)
}
