// Package imagefit 把模型要看的图收进「最长边 + 字节」两道上限。
//
// 为什么单独一个包：图片进库有四条路，上限并不一致——截图工具与 MCP 已经在入库时收到
// 1600 边，读图与粘贴只卡字节。而「模型看的图长边 1600」是一条全局口径（更长的图模型
// 会按内部分辨率重采样，多出的像素只是白烧 token），不该由四条路各写一遍。
//
// 两道尺子的分工：字节上限是硬门槛（20 MiB 的图连传输都会被端点拒），最长边是画质门槛。
// 原图本来就合规时**字节完全不动**——重编码只会掉质量，还会把 JPEG 转成体积大得多的 PNG。
package imagefit

import (
	"bytes"
	"fmt"
	"image"
	_ "image/gif" // 解码器注册：gif/webp 也常进库，缺解码器时超限图既缩不了也解释不了原因
	"image/jpeg"
	"image/png"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

const (
	// Edge 模型所见图片的最长边。与截图工具（D178）的 maxCaptureEdge 同值：那是画布与
	// 模型视野都能舒服吃下的尺寸。
	Edge = 1600
	// maxPixels 解码前的兜底：宽高相乘超过它就不解了。解码是唯一会一次性吃下几百 MB
	// 的操作，而 image.DecodeConfig 只读文件头，用它可以先拒后解。
	maxPixels = 64 << 20
	// scaleRounds 缩一轮不够就再缩：字节上限与边长上限不是一回事（一张纯噪点 PNG 缩到
	// 1600 边也可能超 20 MiB），所以缩完还要按字节复查。
	scaleRounds = 8
)

// Fit 把图片收进字节与最长边两道上限，能原样过就原样过。
//
// 返回的 MIME 可能与入参不同：gif/webp 缩过之后落成 PNG（动图在这一步退化为首帧，
// 模型本来也只看首帧）。原样返回时 MIME 保持不变。
func Fit(data []byte, mime string) ([]byte, string, error) {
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
	if cfg.Width*cfg.Height > maxPixels {
		return nil, "", fmt.Errorf("the %s image is %dx%d, larger than the %d pixel limit", mime, cfg.Width, cfg.Height, maxPixels)
	}
	if longest := max(cfg.Width, cfg.Height); len(data) <= port.MaxImageBytes && longest <= Edge {
		return data, mime, nil
	}

	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, "", fmt.Errorf("the %s image cannot be decoded to shrink it", mime)
	}
	scale := 1.0
	if longest := max(cfg.Width, cfg.Height); longest > Edge {
		scale = float64(Edge) / float64(longest)
	}
	for i := 0; i < scaleRounds; i++ {
		buf := encode(Scale(src, scale), format)
		if len(buf) > 0 && len(buf) <= port.MaxImageBytes {
			return buf, encodeMime(format), nil
		}
		scale *= 0.75
	}
	return nil, "", fmt.Errorf("the %s image stays above %s even after shrinking", mime, humanBytes(port.MaxImageBytes))
}

// Scale 按比例缩放（近似双线性：缩小字重时不至于糊成一片）。scale >= 1 时返回原图。
func Scale(src image.Image, scale float64) image.Image {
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

// encode 按源格式重编码：PNG 留 PNG（截图类内容有大量纯色，JPEG 会把文字糊出彩边），
// JPEG 留 JPEG，其余（gif/webp）落成 PNG。
func encode(img image.Image, format string) []byte {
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

// encodeMime 重编码后的 MIME：与 encode 的分支一一对应。
func encodeMime(format string) string {
	if format == "jpeg" {
		return "image/jpeg"
	}
	return "image/png"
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
