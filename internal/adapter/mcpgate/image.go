package mcpgate

import (
	"bytes"
	"context"
	"fmt"
	"image"
	_ "image/gif" // 解码器注册：MCP 图片常见 gif/webp，缺解码器时超限图既缩不了也解释不了原因
	"image/jpeg"
	"image/png"
	"path"
	"strings"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// 图片落库的两把尺子。
//
// 字节上限沿用读图/粘贴共用的 port.MaxImageBytes：同一条口子不该有两套上限，
// 否则「20 MiB 能贴不能收」这种差异无从解释。
//
// 最长边上限与截图工具同值：那是画布与模型视野都能舒服吃下的尺寸。超过它的图
// 即便字节没超，直接送模型也只是白烧 token —— 一张 6000 宽的截图被模型按内部
// 分辨率重采样，细节一点没多。
const (
	maxImageEdge = 1600
	// maxImagePixels 解码前的兜底：宽高相乘超过它就不解了。解码是唯一会一次性
	// 吃下几百 MB 的操作，而 image.DecodeConfig 只读文件头，用它可以先拒后解。
	maxImagePixels = 64 << 20
	// scaleRounds 缩一轮不够就再缩：字节上限与边长上限不是一回事（一张纯噪点
	// PNG 缩到 1600 边也可能超 20 MiB），所以缩完还要按字节复查。
	scaleRounds = 8
)

// storeImage 把一张图片落进附件库并回填引用。
//
// 返回的 note 非空表示没能落地，内容是写给模型看的一句原因（英文，进模型上下文）。
// 这里不返回 error：一张图存不下不该让整次工具调用失败 —— 同一次返回里的文本
// 仍然有价值，而「工具报错」会让模型以为整个调用白做了。
func (s *Server) storeImage(ctx context.Context, data []byte, mime, name string) (tool.ImageRef, string) {
	if len(data) == 0 {
		return tool.ImageRef{}, "the tool returned an empty image"
	}
	if s.blobs == nil {
		return tool.ImageRef{}, "the image could not be attached: this build has no attachment store"
	}
	out, outMime, err := fitImage(data, mime)
	if err != nil {
		return tool.ImageRef{}, "the image could not be attached: " + err.Error()
	}
	ref, err := s.blobs.Put(ctx, bytes.NewReader(out), outMime, name)
	if err != nil {
		return tool.ImageRef{}, "the image could not be stored: " + err.Error()
	}
	return tool.ImageRef{Hash: ref.Hash, MIME: ref.MIME, Name: ref.Name, Size: ref.Size}, ""
}

// fitImage 把图片收进字节与边长两道上限，能原样过就原样过。
//
// 顺序是有讲究的：先 DecodeConfig 只看头（便宜且不分配像素缓冲），能在头上判定的
// 情形绝不进解码；确实要缩才解一次。原图本来就合规时**字节完全不动** —— 重编码
// 只会掉质量，还会把 JPEG 转成体积大得多的 PNG。
func fitImage(data []byte, mime string) ([]byte, string, error) {
	cfg, format, cerr := image.DecodeConfig(bytes.NewReader(data))
	if cerr != nil {
		// 解不了的格式（或坏数据）只要不超字节上限就照原样落：落库不等于要能缩，
		// 用户看图那条链路自己认得格式。
		if len(data) <= port.MaxImageBytes {
			return data, mime, nil
		}
		return nil, "", fmt.Errorf("the %s image is %s and its format cannot be decoded to shrink it", mime, humanBytes(int64(len(data))))
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return nil, "", fmt.Errorf("the %s image reports an empty size", mime)
	}
	if cfg.Width*cfg.Height > maxImagePixels {
		return nil, "", fmt.Errorf("the %s image is %dx%d, larger than the %d pixel limit", mime, cfg.Width, cfg.Height, maxImagePixels)
	}
	longest := max(cfg.Width, cfg.Height)
	if len(data) <= port.MaxImageBytes && longest <= maxImageEdge {
		return data, mime, nil
	}

	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, "", fmt.Errorf("the %s image cannot be decoded to shrink it", mime)
	}
	scale := 1.0
	if longest > maxImageEdge {
		scale = float64(maxImageEdge) / float64(longest)
	}
	for i := 0; i < scaleRounds; i++ {
		buf := encodeImage(scaleImage(src, scale), format)
		if len(buf) > 0 && len(buf) <= port.MaxImageBytes {
			return buf, encodeMime(format), nil
		}
		scale *= 0.75
	}
	return nil, "", fmt.Errorf("the %s image stays above %s even after shrinking", mime, humanBytes(port.MaxImageBytes))
}

// scaleImage 按比例最近邻之外的近似双线性缩放（与截图工具同一套重采样，
// 缩小字重时不至于糊成一片）。
func scaleImage(src image.Image, scale float64) image.Image {
	if scale >= 1 {
		return src
	}
	b := src.Bounds()
	w := max(1, int(float64(b.Dx())*scale+0.5))
	h := max(1, int(float64(b.Dy())*scale+0.5))
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, b, draw.Src, nil)
	return dst
}

// encodeImage 按源格式重编码：PNG 留 PNG（截图类内容有大量纯色，JPEG 会把文字
// 糊出彩边），JPEG 留 JPEG，其余（gif/webp）落成 PNG —— 落库只求可读，动图在
// 这一步退化为首帧。
func encodeImage(img image.Image, format string) []byte {
	var buf bytes.Buffer
	if format == "jpeg" {
		_ = jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85})
	} else {
		_ = png.Encode(&buf, img)
	}
	if buf.Len() == 0 {
		// 编码失败（理论上不会）时退回空切片，由调用方按「缩不了」处理。
		return nil
	}
	return buf.Bytes()
}

// encodeMime 重编码后的 MIME：与 encodeImage 的分支一一对应。
func encodeMime(format string) string {
	if format == "jpeg" {
		return "image/jpeg"
	}
	return "image/png"
}

// mimeExt 给落库的文件名配个后缀：附件列表与另存为都按后缀认类型。
func mimeExt(mime string) string {
	switch strings.ToLower(strings.TrimSpace(mime)) {
	case "image/png":
		return "png"
	case "image/jpeg", "image/jpg":
		return "jpg"
	case "image/gif":
		return "gif"
	case "image/webp":
		return "webp"
	case "image/bmp":
		return "bmp"
	default:
		return "bin"
	}
}

// imageName 图片在附件库里的名字：工具名 + 序号，或资源 URI 的最后一段。
// 名字会出现在「哪次调用带回了这张图」的提示与另存为对话框里，所以要有区分度。
func imageName(toolName string, n int, mime string) string {
	base := sanitizeName(toolName)
	if base == "" {
		base = "mcp-image"
	}
	return fmt.Sprintf("%s-%d.%s", base, n, mimeExt(mime))
}

// resourceImageName 内嵌图片资源的名字取 URI 末段（没有就用序号）。
func resourceImageName(uri string, n int, mime string) string {
	base := sanitizeName(path.Base(strings.TrimSpace(uri)))
	if base == "" || base == "." || base == "/" {
		return imageName("mcp-image", n, mime)
	}
	if strings.Contains(base, ".") {
		return base
	}
	return base + "." + mimeExt(mime)
}

// sanitizeName 文件名只留可移植字符：MCP 的工具名与 URI 都来自第三方，
// 可能带路径分隔符、空格与控制字符。
func sanitizeName(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			b.WriteRune(r)
		case r == ' ' || r == '/':
			b.WriteByte('-')
		}
	}
	return strings.Trim(b.String(), "-.")
}

// humanBytes 与读图工具同一口径的字节数写法（报错里给实际大小）。
func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit && exp < 3; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGT"[exp])
}
