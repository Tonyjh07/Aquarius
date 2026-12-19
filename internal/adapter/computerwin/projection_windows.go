//go:build windows

package computerwin

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

const (
	defaultMaxNodes = 1500
	defaultMaxChars = 24000
	maxNameRunes    = 120
	maxValueRunes   = 200
)

// nodeData 一次快照读取所需的元素缓存属性；投影不碰 COM，只看这份值。
type nodeData struct {
	ControlType int32
	Name        string
	Value       string
	Actions     []string
}

// projectSource 把快照遍历抽象成按引用计数的树：真实实现走 UIA 缓存子节点，测试用内存树。
// children 返回的直接子节点引用归调用方持有；keep 把引用转交快照，其余由投影逐个 release。
type projectSource[T any] interface {
	read(T) (nodeData, error)
	children(T) ([]T, error)
	keep(T, port.ComputerElementID, []string)
	release(T)
}

type snapshotProjection struct {
	Text      string
	Nodes     int
	Truncated bool
}

type projector[T any] struct {
	src       projectSource[T]
	maxNodes  int
	maxChars  int
	lines     []string
	nodes     int
	chars     int
	truncated bool
}

func projectSnapshot[T any](src projectSource[T], root T, maxNodes, maxChars int) (snapshotProjection, error) {
	if maxNodes <= 0 {
		maxNodes = defaultMaxNodes
	}
	if maxChars <= 0 {
		maxChars = defaultMaxChars
	}
	p := &projector[T]{src: src, maxNodes: maxNodes, maxChars: maxChars}
	proceed, err := p.walk(root, 0)
	if err != nil {
		return snapshotProjection{}, err
	}
	_ = proceed
	return snapshotProjection{Text: strings.Join(p.lines, "\n"), Nodes: p.nodes, Truncated: p.truncated}, nil
}

// walk 返回 false 表示预算已满：调用方不必再处理后续兄弟节点（未处理的引用要由调用方释放）。
func (p *projector[T]) walk(el T, depth int) (bool, error) {
	data, err := p.src.read(el)
	if err != nil {
		p.src.release(el)
		return false, err
	}
	name := cleanNodeText(data.Name, maxNameRunes)
	value := cleanNodeText(data.Value, maxValueRunes)
	actions := normalizeActions(data.Actions)
	emit := name != "" || value != "" || len(actions) > 0
	if !emit {
		// 纯容器不输出行，子节点沿用当前缩进。
		ok, err := p.walkChildren(el, depth)
		p.src.release(el)
		return ok, err
	}
	if p.nodes >= p.maxNodes {
		p.truncated = true
		p.src.release(el)
		return false, nil
	}
	id := port.ComputerElementID("e" + strconv.Itoa(p.nodes+1))
	line := formatNodeLine(id, controlTypeName(data.ControlType), name, value, actions, depth)
	addChars := utf8.RuneCountInString(line)
	if p.nodes > 0 {
		addChars++ // 行间换行
	}
	if p.chars+addChars > p.maxChars {
		p.truncated = true
		p.src.release(el)
		return false, nil
	}
	p.lines = append(p.lines, line)
	p.nodes++
	p.chars += addChars
	p.src.keep(el, id, actions)
	return p.walkChildren(el, depth+1)
}

func (p *projector[T]) walkChildren(el T, depth int) (bool, error) {
	kids, err := p.src.children(el)
	if err != nil {
		return false, err
	}
	for i, kid := range kids {
		ok, err := p.walk(kid, depth)
		if err != nil {
			// 当前 kid 已在 read/children 失败路径释放；其余兄弟仍未处理，统一释放。
			for _, rest := range kids[i+1:] {
				p.src.release(rest)
			}
			return false, err
		}
		if !ok {
			for _, rest := range kids[i+1:] {
				p.src.release(rest)
			}
			return false, nil
		}
	}
	return true, nil
}

func normalizeActions(in []string) []string {
	var hasInvoke, hasValue bool
	for _, a := range in {
		switch a {
		case port.ActInvoke:
			hasInvoke = true
		case port.ActSetValue:
			hasValue = true
		}
	}
	out := make([]string, 0, 2)
	if hasInvoke {
		out = append(out, port.ActInvoke)
	}
	if hasValue {
		out = append(out, port.ActSetValue)
	}
	return out
}

func formatNodeLine(id port.ComputerElementID, role, name, value string, actions []string, depth int) string {
	var b strings.Builder
	for i := 0; i < depth; i++ {
		b.WriteString("  ")
	}
	b.WriteString("- [")
	b.WriteString(string(id))
	b.WriteString("] ")
	b.WriteString(role)
	if name != "" {
		b.WriteByte(' ')
		b.WriteString(strconv.Quote(name))
	}
	if value != "" {
		b.WriteString(" value=")
		b.WriteString(strconv.Quote(value))
	}
	if len(actions) > 0 {
		b.WriteString(" actions=")
		b.WriteString(strings.Join(actions, ","))
	}
	return b.String()
}

// cleanNodeText 把换行与控制字符压成空格、合并空白并限长；引号留给 strconv.Quote 转义。
func cleanNodeText(s string, limit int) string {
	var b strings.Builder
	b.Grow(len(s))
	lastSpace := false
	for _, r := range s {
		if r == '\n' || r == '\r' || r == '\t' || r == 0x7f || unicode.IsControl(r) {
			r = ' '
		}
		if unicode.IsSpace(r) {
			if lastSpace {
				continue
			}
			r = ' '
			lastSpace = true
		} else {
			lastSpace = false
		}
		b.WriteRune(r)
	}
	out := strings.TrimSpace(b.String())
	if limit > 0 && utf8.RuneCountInString(out) > limit {
		rs := []rune(out)
		if limit <= 3 {
			return string(rs[:limit])
		}
		return string(rs[:limit-3]) + "..."
	}
	return out
}

// controlTypeName 把 UIA ControlTypeId 映射成稳定的角色名（Windows SDK 取值）。
func controlTypeName(id int32) string {
	switch id {
	case 50000:
		return "Button"
	case 50001:
		return "Calendar"
	case 50002:
		return "CheckBox"
	case 50003:
		return "ComboBox"
	case 50004:
		return "Edit"
	case 50005:
		return "Hyperlink"
	case 50006:
		return "Image"
	case 50007:
		return "ListItem"
	case 50008:
		return "List"
	case 50009:
		return "Menu"
	case 50010:
		return "MenuBar"
	case 50011:
		return "MenuItem"
	case 50012:
		return "ProgressBar"
	case 50013:
		return "RadioButton"
	case 50014:
		return "ScrollBar"
	case 50015:
		return "Slider"
	case 50016:
		return "Spinner"
	case 50017:
		return "StatusBar"
	case 50018:
		return "Tab"
	case 50019:
		return "TabItem"
	case 50020:
		return "Text"
	case 50021:
		return "ToolBar"
	case 50022:
		return "ToolTip"
	case 50023:
		return "Tree"
	case 50024:
		return "TreeItem"
	case 50025:
		return "Custom"
	case 50026:
		return "Group"
	case 50027:
		return "Thumb"
	case 50028:
		return "DataGrid"
	case 50029:
		return "DataItem"
	case 50030:
		return "Document"
	case 50031:
		return "SplitButton"
	case 50032:
		return "Window"
	case 50033:
		return "Pane"
	case 50034:
		return "Header"
	case 50035:
		return "HeaderItem"
	case 50036:
		return "Table"
	case 50037:
		return "TitleBar"
	case 50038:
		return "Separator"
	case 50039:
		return "SemanticZoom"
	case 50040:
		return "AppBar"
	default:
		return "Other"
	}
}
