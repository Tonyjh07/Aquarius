package uigui

import (
	"os"
	"strings"
	"sync"

	"gioui.org/font"
	"gioui.org/font/gofont"
	"gioui.org/font/opentype"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget/material"
)

// monoFace 代码块等宽字体面（newTheme 从集合挑 Mono 系；零值 = 回落正文体，D65）。
//
// 要锁而不是裸变量：主题是**每窗各建一份**（winmgr 每窗独立 Shaper），建窗与主窗帧循环
// 里读 monoFace 画代码块是两条 goroutine——「组装期写定、帧循环只读」只在单窗时成立。
var (
	monoFaceMu sync.RWMutex
	monoFace   font.Font
)

// codeFont 代码块等宽字体面（读侧）；未组装主题时返回零值 = 回落正文体。
func codeFont() font.Font {
	monoFaceMu.RLock()
	defer monoFaceMu.RUnlock()
	return monoFace
}

// setCodeFont 写侧，只在 newTheme 里调用。
func setCodeFont(f font.Font) {
	monoFaceMu.Lock()
	monoFace = f
	monoFaceMu.Unlock()
}

// faceCache 进程内共享的字体集合（D240）：候选表内容 → 解析结果。
//
// 为什么要缓存：解析一份中文字体（msyh.ttc）约 75～80MB，而这份数据——字体表与字形轮廓
// ——在 opentype.ParseCollection 返回之后就完全只读。每个窗口各解析一遍是纯重复。
//
// 键取候选表的**内容**而不是「只解析一次」的开关：生产所有窗口走同一个平台实例、候选恒
// 定，正常路径因此只有一份；测试里不同平台给不同候选时不会串味。
var faceCache struct {
	mu    sync.Mutex
	byKey map[string][]text.FontFace
}

// sharedFaces 取（必要时解析并缓存）候选表对应的字体集合。返回值**封住了容量**，调用方
// 不能用 append 改写共享底层数组（与 gofont.Collection 同一条防护）。
//
// symbols 是符号回退面（可空）：排在集合末尾，只补主面缺的几何符号（折叠三角、勾叉之类）。
// 缓存键含两份候选表——测试里换符号表不会被旧结果串味。
//
// 并发安全：解析在锁内完成，同一候选表只会解析一次；解析结果只读，可被多个 Shaper 同时
// 使用——每个 Shaper 仍各自建 Face 与字形尺寸缓存，共享的只有字体表与字形轮廓。
func sharedFaces(candidates, symbols []string) []text.FontFace {
	key := strings.Join(candidates, "\x00") + "\x01" + strings.Join(symbols, "\x00")
	faceCache.mu.Lock()
	defer faceCache.mu.Unlock()
	if faceCache.byKey == nil {
		faceCache.byKey = make(map[string][]text.FontFace)
	}
	if faces, ok := faceCache.byKey[key]; ok {
		return faces
	}
	var faces []text.FontFace
	if cjk := loadCJKFaces(candidates); len(cjk) == 0 {
		// gofont 集合是共享返回，先复制一层再追加，免得把符号面写进它的底层数组。
		faces = append(faces, gofont.Collection()...)
	} else {
		faces = append(faces, cjk...)
		faces = append(faces, monoFontFaces()...)
	}
	faces = append(faces, loadSymbolFaces(symbols)...)
	faces = faces[:len(faces):len(faces)] // 封容量：防调用方 append 改写共享底层数组
	faceCache.byKey[key] = faces
	return faces
}

// newTheme 主题组装（§15.4 骨架：系统中文字体优先——gofont 无 CJK，spike 实证路径；
// 失败回落 gofont）。字体集合恒补 Go Mono 系面（markdown 代码块等宽，D65；CJK 缺字
// 由 typesetting FontMap 自动回落中文字面）。字体**路径**由平台层给（各平台常见 CJK
// 字体位置不同），解析与回落是中性逻辑。
//
// 字体集合进程内共享一份（D240）：解析结果只读，多窗复用省下每窗 75～80MB；但 Shaper
// 仍每窗各建一份（首次排版要为该 Shaper 解析字形轮廓，那份数据按 Shaper 存）。
func newTheme(candidates, symbols []string) *material.Theme {
	th := material.NewTheme()
	faces := sharedFaces(candidates, symbols)
	setCodeFont(pickMonoFace(faces))
	// 图内文字也用这份候选表（D367）：库默认的内嵌 Inter 没有 CJK 字形，中文标签会
	// 按它量出偏窄的框并直接溢出。这里只记路径，第一次要画图时才解析。
	setDiagramFontPaths(candidates)
	th.Shaper = text.NewShaper(text.WithCollection(faces))
	return th
}

// monoFontFaces gofont 集合中的 Mono 系面（等宽拉丁；正体在前优先）。
func monoFontFaces() []text.FontFace {
	var out []text.FontFace
	for _, f := range gofont.Collection() {
		if strings.Contains(strings.ToLower(string(f.Font.Typeface)), "mono") {
			out = append(out, f)
		}
	}
	return out
}

// pickMonoFace 从字体集合挑等宽正体面（未找到 = 零值回落）。
func pickMonoFace(faces []text.FontFace) font.Font {
	for _, f := range faces {
		if strings.Contains(strings.ToLower(string(f.Font.Typeface)), "mono") &&
			f.Font.Weight == font.Normal && f.Font.Style == font.Regular {
			return f.Font
		}
	}
	for _, f := range faces {
		if strings.Contains(strings.ToLower(string(f.Font.Typeface)), "mono") {
			return f.Font
		}
	}
	return font.Font{}
}

// mdHeadingSp 标题字号阶梯（D65）：h1 20sp → h2 17sp → h3 15sp，h4 以下与正文同大。
// **层级主力是字号**（D147）：CJK 只有 Regular/Bold 两面，SemiBold 会吸附到 Bold，
// 所以标题必须靠字号拉开，不能指望再加一个中间字重档。
func mdHeadingSp(th *material.Theme, level int) unit.Sp {
	switch level {
	case 1:
		return th.TextSize * 20.0 / 16.0
	case 2:
		return th.TextSize * 17.0 / 16.0
	case 3:
		return th.TextSize * 15.0 / 16.0
	default:
		return th.TextSize * 14.0 / 16.0
	}
}

// loadCJKFaces 挑系统字体里的**默认家族**（§15.6 spike 实证：msyh.ttc → opentype；
// 非 Windows 由平台层给常见 CJK 字体路径，全缺失 = nil → 上层回落 gofont）。
//
// 语义是「首个能解析的候选胜出」——候选表的其余项（msyhbd/simhei/simsun）只在首选
// 缺失时才轮到，其余项**不参与**字重分层。字重能生效是因为 Gio 的 shaper 默认还会扫描
// 整机字体库（WithCollection 是**追加**而非替换），粗体面由系统那份提供；若改用
// text.NoSystemFonts()，粗体才会真的退化成常规（D147）。
func loadCJKFaces(paths []string) []text.FontFace {
	for _, p := range paths {
		src, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		faces, err := opentype.ParseCollection(src)
		if err != nil || len(faces) == 0 {
			continue
		}
		return faces
	}
	return nil
}

// loadSymbolFaces 符号回退面：逐个候选解析，缺失或坏文件跳过。
//
// 与 loadCJKFaces 的「首个胜出」不同，这里**全部追加**：符号字体各自覆盖的区段不一样
// （Segoe UI Symbol 有几何图形但缺 CJK 标点，DejaVu 反之），多一份只在缺字时才被选中，
// 不会改变正常排版。
func loadSymbolFaces(paths []string) []text.FontFace {
	var out []text.FontFace
	for _, p := range paths {
		src, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		faces, err := opentype.ParseCollection(src)
		if err != nil || len(faces) == 0 {
			continue
		}
		out = append(out, faces...)
	}
	return out
}
