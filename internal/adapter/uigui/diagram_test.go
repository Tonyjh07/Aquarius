package uigui

// diagram_test.go mermaid 图渲染（MERMAID-1）。
//
// 出图用例默认跳过，用法同 showcase：
//
//	AQ_SHOT=/c/Users/me/AppData/Local/Temp/shots go test ./internal/adapter/uigui -run TestDiagramShots

import (
	"image"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gioui.org/io/input"

	"github.com/luo-studio/go-mermaid/displaylist"
)

const diagramFlow = `flowchart TD
    A[用户输入] --> B{是否含图片}
    B -->|是| C[视觉模型]
    B -->|否| D[文本模型]
    C --> E[合并回复]
    D --> E
    E --> F[(会话树)]`

const diagramSeq = `sequenceDiagram
    participant U as 用户
    participant A as 助手
    U->>A: 这条消息有多长
    A-->>U: 大约 120 个 token
    Note over U,A: 估算只算输入`

const diagramClass = `classDiagram
    class Message {
        +ID id
        +string role
        +Commit() error
    }
    class Node {
        +Message msg
    }
    Message <|-- Node`

const diagramER = `erDiagram
    SESSION ||--o{ MESSAGE : contains
    MESSAGE ||--o{ PART : has`

const diagramState = `stateDiagram-v2
    [*] --> Idle
    Idle --> Streaming : send
    Streaming --> Idle : commit
    Streaming --> [*]`

func diagramSources() map[string]string {
	return map[string]string{
		"flow":  diagramFlow,
		"seq":   diagramSeq,
		"class": diagramClass,
		"er":    diagramER,
		"state": diagramState,
	}
}

// TestDiagramRenders 五类图都能出图，且不是一张空白：线稿掩码里有墨、底色层有覆盖。
func TestDiagramRenders(t *testing.T) {
	t.Parallel()
	ink := color.NRGBA{R: 0x22, G: 0x28, B: 0x32, A: 0xFF}
	for name, src := range diagramSources() {
		src := src
		t.Run(name, func(t *testing.T) {
			inkImg, washImg, ok := diagramDraw(src, 13, 320, ink, washOf(ink))
			if !ok {
				t.Fatalf("图没画出来：%s", src)
			}
			if inkImg.Bounds().Empty() || inkImg.Bounds().Dx() > 320*4 {
				t.Fatalf("尺寸异常：%v", inkImg.Bounds())
			}
			if !hasInk(inkImg) {
				t.Fatal("线稿层全透明——什么都没画上")
			}
			if !hasInk(washImg) {
				t.Fatal("底色层全透明——形状没填上")
			}
		})
	}
}

// washOf 与渲染入口同一口径的底色（测试里不经过主题）。
func washOf(ink color.NRGBA) color.NRGBA {
	ink.A = diagWashAlpha
	return ink
}

// hasInk 图里有没有非透明像素（掩码层画上了东西）。抽稀取点足够：空白图从第一张起就全零。
func hasInk(img *image.RGBA) bool {
	for y := img.Bounds().Min.Y; y < img.Bounds().Max.Y; y++ {
		for x := img.Bounds().Min.X; x < img.Bounds().Max.X; x++ {
			if img.RGBAAt(x, y).A > 0 {
				return true
			}
		}
	}
	return false
}

// TestDiagramUnsupportedTypeFallsBack 不支持的图类型回落代码卡，并带一行说明。
func TestDiagramUnsupportedTypeFallsBack(t *testing.T) {
	t.Parallel()
	blocks := parseMarkdown("```mermaid\nmindmap\n  root((主题))\n```")
	if len(blocks) != 1 || blocks[0].kind != mdCode {
		t.Fatalf("应回落代码卡：%+v", blocks)
	}
	if blocks[0].note == "" {
		t.Fatal("不支持的图类型要在卡脚说明一行")
	}
	if blocks[0].text == "" {
		t.Fatal("源码要保留，用户得看得见原文")
	}
}

// TestDiagramSupportedTypeParses 认得出的类型进图块，源码原样保存（复制/回落都用它）。
func TestDiagramSupportedTypeParses(t *testing.T) {
	t.Parallel()
	blocks := parseMarkdown("前言\n\n```mermaid\n" + diagramFlow + "\n```\n")
	var got *mdBlock
	for i := range blocks {
		if blocks[i].kind == mdDiagram {
			got = &blocks[i]
		}
	}
	if got == nil {
		t.Fatalf("flowchart 应进图块：%+v", blocks)
	}
	if got.text != diagramFlow {
		t.Fatalf("图源被改写：%q", got.text)
	}
	if n := mdKeys(*got); n != 1 {
		t.Fatalf("图块应占一枚行选键，得到 %d", n)
	}
}

// TestDiagramOtherLangsUntouched 别的围栏语言照旧走代码卡（别把 ```go 当图）。
func TestDiagramOtherLangsUntouched(t *testing.T) {
	t.Parallel()
	blocks := parseMarkdown("```go\nflowchart TD\n```")
	if len(blocks) != 1 || blocks[0].kind != mdCode || blocks[0].note != "" {
		t.Fatalf("非 mermaid 围栏不该变：%+v", blocks)
	}
}

// TestDiagramMeasurerCJKWidth 中文标签必须量得比 Inter 宽：库的默认度量没有 CJK 字形，
// 按它排出来的框装不下中文（这是 plan 要求换宿主字体的直接理由）。
func TestDiagramMeasurerCJKWidth(t *testing.T) {
	// 不并行：这里要装一次字体候选表（生产由 newTheme 装，单测里没人调它）。
	setDiagramFontPaths(newPlatform(Options{}, true).SystemFontCandidates())
	face, mt := diagramFace(13)
	if face == nil {
		t.Skip("本机没有可用的中文字体")
	}
	m := &diagMeasurer{face: face, px: 13, lineH: mt.lineH}
	w, h := m.Measure("用户输入", "node")
	if w < 13*3.5 {
		t.Fatalf("四个汉字的宽只有 %.1fpx（≈%.2f em/字），明显偏窄", w, w/13/4)
	}
	if h <= 0 || h != mt.lineH {
		t.Fatalf("行高应等于 ascent+descent：%.2f vs %.2f", h, mt.lineH)
	}
}

// TestDiagramBlockWidth 图块要按可用宽报宽（不是图宽）：气泡宽度由最宽那块决定，
// 图窄却报窄的话，居中偏移会以比气泡还宽的行宽为参照系，把图推到气泡外面去。
func TestDiagramBlockWidth(t *testing.T) {
	t.Parallel()
	th := testTheme()
	gtx, _ := frameGtxSize(new(input.Router).Source(), 400, 300)
	d := mdDiagramLayout(gtx, th, diagramFlow, nil, 0, image.Point{}, nil)
	if d.Size.X != gtx.Constraints.Max.X {
		t.Fatalf("块宽 = %d，应占满可用宽 %d", d.Size.X, gtx.Constraints.Max.X)
	}
	if d.Size.Y <= 0 {
		t.Fatal("块高应大于 0")
	}
}

// TestDiagramLabelLift 同一锚点上的多条边标签要错开：状态图的正反两条转移都落在同一条
// 直线的同一个中点，不错开就是两行字叠在一起。
func TestDiagramLabelLift(t *testing.T) {
	t.Parallel()
	items := []displaylist.Item{
		displaylist.Edge{Points: []displaylist.Point{{X: 0, Y: 0}, {X: 0, Y: 10}}},
		displaylist.Text{Pos: displaylist.Point{X: 5, Y: 5}, Lines: []string{"send"}, Role: displaylist.RoleEdgeLabel},
		displaylist.Text{Pos: displaylist.Point{X: 5, Y: 5}, Lines: []string{"commit"}, Role: displaylist.RoleEdgeLabel},
		displaylist.Text{Pos: displaylist.Point{X: 20, Y: 5}, Lines: []string{"单条"}, Role: displaylist.RoleEdgeLabel},
	}
	lift := diagLabelLift(items, 6)
	if lift == nil {
		t.Fatal("同锚点的两条标签应给出偏移")
	}
	if lift[1] == 0 || lift[2] == 0 || lift[1] == lift[2] {
		t.Fatalf("两条标签没有错开：%v / %v", lift[1], lift[2])
	}
	if lift[1]+lift[2] != 0 {
		t.Fatalf("错开应关于中点对称：%v", lift[1]+lift[2])
	}
	if lift[3] != 0 {
		t.Fatalf("单条标签不该被挪：%v", lift[3])
	}
}

// TestDiagramNoteCardHeight 卡脚说明要占高度：加了一行字，卡必须跟着长高，不然说明
// 会压到正文最后一行上。
func TestDiagramNoteCardHeight(t *testing.T) {
	t.Parallel()
	u := newFrameUI()
	gtx, _ := frameGtxSize(new(input.Router).Source(), 600, 400)
	plain := mdCodeCard(gtx, u.th, mdBlock{kind: mdCode, lang: "mermaid", text: "mindmap\n root"}, nil, 0, image.Point{}, nil)
	noted := mdCodeCard(gtx, u.th, mdBlock{kind: mdCode, lang: "mermaid", text: "mindmap\n root",
		note: "该图类型暂不支持渲染"}, nil, 0, image.Point{}, nil)
	if noted.Size.Y <= plain.Size.Y {
		t.Fatalf("带说明的卡没有变高：%d vs %d", noted.Size.Y, plain.Size.Y)
	}
}

// TestDiagramEmptySource 空图源不出图（调用方回落代码卡）。
func TestDiagramEmptySource(t *testing.T) {
	t.Parallel()
	if _, _, _, ok := diagramImage("   \n", 13, 320, color.NRGBA{A: 255}, color.NRGBA{A: 1}); ok {
		t.Fatal("空图源不该出图")
	}
}

// TestDiagramShots 出图：人眼确认框线、箭头、中文标签、深浅主题与窄窗缩放。
func TestDiagramShots(t *testing.T) {
	dir := os.Getenv("AQ_SHOT")
	if dir == "" {
		t.Skip("设 AQ_SHOT=<目录> 才出图")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	b.WriteString("**1. 中文标签的流程图**\n\n```mermaid\n")
	b.WriteString(diagramFlow)
	b.WriteString("\n```\n\n**2. 时序图**\n\n```mermaid\n")
	b.WriteString(diagramSeq)
	b.WriteString("\n```\n\n**3. 类图**\n\n```mermaid\n")
	b.WriteString(diagramClass)
	b.WriteString("\n```\n\n**4. ER 图**\n\n```mermaid\n")
	b.WriteString(diagramER)
	b.WriteString("\n```\n\n**5. 状态图**\n\n```mermaid\n")
	b.WriteString(diagramState)
	b.WriteString("\n```\n\n**6. 不支持的类型（应回落代码卡 + 说明）**\n\n```mermaid\nmindmap\n  root((主题))\n    分支一\n```\n\n")
	b.WriteString("**7. 语法错（应回落代码卡，不崩）**\n\n```mermaid\nflowchart TD\n    A[ --> B\n```\n")
	reply := b.String()

	shotChat(t, filepath.Join(dir, "diagram-light.png"), 900, 2600, false, "画几个图看看", reply)
	shotChat(t, filepath.Join(dir, "diagram-dark.png"), 900, 2600, true, "画几个图看看", reply)
	shotChat(t, filepath.Join(dir, "diagram-narrow.png"), 460, 2600, false, "画几个图看看", reply)

	// 公式与图同屏：两套渲染互不挤。
	mixed := "先看公式：\n\n$$\\frac{a}{b} = \\sqrt{c}$$\n\n再看图：\n\n```mermaid\n" + diagramFlow + "\n```\n"
	shotChat(t, filepath.Join(dir, "diagram-mixed.png"), 760, 1400, false, "同屏", mixed)
}
