package mcpgate

import (
	"bytes"
	"context"
	"fmt"
	"path"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/adapter/imagefit"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
)

// storeImage 把一张图片落进附件库并回填引用。
//
// 两把尺子（最长边与字节上限）由 imagefit 提供：与读图、粘贴、发请求前那道收口共用同一
// 套口径，否则「20 MiB 能贴不能收」这种差异无从解释，而模型视野的 1600 边也不该由每条
// 入库路径各写一遍。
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
	out, outMime, err := imagefit.Fit(data, mime)
	if err != nil {
		return tool.ImageRef{}, "the image could not be attached: " + err.Error()
	}
	ref, err := s.blobs.Put(ctx, bytes.NewReader(out), outMime, name)
	if err != nil {
		return tool.ImageRef{}, "the image could not be stored: " + err.Error()
	}
	return tool.ImageRef{Hash: ref.Hash, MIME: ref.MIME, Name: ref.Name, Size: ref.Size}, ""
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
