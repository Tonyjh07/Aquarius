package llm

// imagepart.go 发请求前的图片收口（四道入库路径共用：长边 1600、字节 20 MiB）。
//
// 为什么在发射这一步收：库里的图来自四条入库路径，上限并不一致——截图工具（D178）与 MCP
// 在入库时已经收到 1600 边，读图与粘贴只卡字节。而厂商那边是**硬限**：DeepSeek 明确要求
// 宽高各 ≤ 8192。一张整页截图宽 1280、高上万，前面几轮都没事，续着跑时被 400 打回
// 「The image is too large to process」。收口只有放在「将要发出去」这一处，才兜得住
// 库里已有的图和以后新加的入库路径。
//
// 为什么缩到 1600 而不是 8192：1600 是全局口径（截图、MCP 都按它入库）——更长的图模型会
// 按内部分辨率重采样，多出的像素只是白烧 token。缩到硬限边上（8191）只是把 400 换成
// 一张更贵的图。
//
// 收过的图按内容哈希缓存：同一张图每轮都要重发，而缩一张 15M 像素的整页截图要几百毫秒，
// 每次请求重做一遍等于给每轮加半秒。

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"image"
	"sync"

	"github.com/Tonyjh07/Aquarius/internal/adapter/imagefit"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// imageFitCacheMax 缓存条目上限：一张图几十 KB 到几 MB，条目再多就该怀疑是不是在跑
// 批量读图；超了整表清空，不追 LRU 的账（命中率本来就集中在最近几张）。
const imageFitCacheMax = 64

type imageFitEntry struct {
	data []byte
	mime string
}

var imageFitCache = struct {
	mu sync.Mutex
	m  map[[32]byte]imageFitEntry
}{m: map[[32]byte]imageFitEntry{}}

// imagePart 把一张图变成可直接进请求体的 (mime, base64)。
//
// 空 MIME 按 PNG 处理（与三条协议的既有默认一致）。合规的图走快路径：只读文件头判定，
// 不哈希、不缓存、不进解码——原图字节完全不动，缓存前缀不受影响。
func imagePart(data []byte, mime string) (string, string) {
	if mime == "" {
		mime = "image/png"
	}
	fitted, outMime := fitImagePart(data, mime)
	return outMime, base64.StdEncoding.EncodeToString(fitted)
}

// fitImagePart 按需收边，返回要发出去的字节与 MIME。
//
// 解不了的图原样发：这里不是丢弃的位置——端点会给出自己的原因，而静默换掉用户的图
// 比一次 400 更难查。
func fitImagePart(data []byte, mime string) ([]byte, string) {
	if len(data) == 0 {
		return data, mime
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return data, mime
	}
	if max(cfg.Width, cfg.Height) <= imagefit.Edge && len(data) <= port.MaxImageBytes {
		return data, mime
	}

	key := sha256.Sum256(data)
	imageFitCache.mu.Lock()
	if e, ok := imageFitCache.m[key]; ok {
		imageFitCache.mu.Unlock()
		return e.data, e.mime
	}
	imageFitCache.mu.Unlock()

	out, outMime, ferr := imagefit.Fit(data, mime)
	if ferr != nil {
		return data, mime
	}
	imageFitCache.mu.Lock()
	if len(imageFitCache.m) >= imageFitCacheMax {
		imageFitCache.m = map[[32]byte]imageFitEntry{}
	}
	imageFitCache.m[key] = imageFitEntry{data: out, mime: outMime}
	imageFitCache.mu.Unlock()
	return out, outMime
}
