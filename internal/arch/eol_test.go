package arch

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// crlfAllowed 明确需要 CRLF 的夹具（目前没有）。
//
// 留这张表不是给「懒得改」兜底：行尾夹具本身是测试输入的一部分（例如某天要验
// 「CRLF 的 CSV 也能读」），那种文件必须 CRLF，写在这里说明理由即可。
var crlfAllowed = map[string]string{}

// TestTrackedTextFilesUseLF 受控文本文件在工作副本里必须是 LF。
//
// 为什么单立一条：`.gitattributes` 写的是 `* text=auto eol=lf`，它在**比对**时会把
// CRLF 折成 LF，于是工作副本被写成 CRLF 时 `git status` 依然报干净——文件违反行尾
// 策略，git 却什么都不说。这条缝在 v1.4.0 发版时真的漏过去了：`assets/data-readme`
// 下两个 md 被写成 CRLF，而它们正好由 `go:embed` 打进二进制，同一提交、同一条命令
// 构建出来的产物比从 tag 干净 clone 的大 512 字节，哈希也就对不上。
//
// 口径落在**工作副本**而不是索引：错的从来不是提交（提交是按 eol=lf 归一过的），
// 是构建时读到的那些字节。所以这里读盘、不看 `git show`。
//
// 文件清单用 `git ls-files`：受控才在承诺范围内。没有 git 就跳过——判不了「受控」
// 时宁可明说跳过，也不要靠遍历目录猜（未跟踪的临时文件会把门禁吵成噪音）。
func TestTrackedTextFilesUseLF(t *testing.T) {
	root, _ := moduleRoot(t)
	list, err := exec.Command("git", "-C", root, "ls-files", "-z").Output()
	if err != nil {
		t.Skipf("读不到受控文件清单（git 不可用？）：%v", err)
	}
	var (
		bad     []string
		scanned int
	)
	for _, raw := range bytes.Split(list, []byte{0}) {
		if len(raw) == 0 {
			continue
		}
		rel := string(raw)
		if _, ok := crlfAllowed[rel]; ok {
			continue
		}
		data, readErr := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if readErr != nil {
			if os.IsNotExist(readErr) {
				continue // 已删未提交：由 git status 管，不归这条管
			}
			t.Fatalf("读 %s 失败：%v", rel, readErr)
		}
		if isBinary(data) {
			continue // 二进制里出现 \r\n 是两个字节，不是行尾
		}
		scanned++
		if n := bytes.Count(data, []byte("\r\n")); n > 0 {
			bad = append(bad, rel+"（"+strconv.Itoa(n)+" 处 CRLF）")
		}
	}
	if scanned < 100 {
		t.Fatalf("只扫到 %d 个文本文件，门禁等于没跑", scanned)
	}
	if len(bad) > 0 {
		sort.Strings(bad)
		t.Fatalf("下列受控文本文件在工作副本里是 CRLF，应改回 LF（git status 不会报，见函数注释）：\n  %s",
			strings.Join(bad, "\n  "))
	}
}

// isBinary 按 git 的判据粗筛：前 8 KiB 出现 NUL 即当二进制。
//
// 不用扩展名白/黑名单：名单永远少一项，而 NUL 是「这不是文本」的直接证据。
func isBinary(data []byte) bool {
	head := data
	if len(head) > 8000 {
		head = head[:8000]
	}
	return bytes.IndexByte(head, 0) >= 0
}
