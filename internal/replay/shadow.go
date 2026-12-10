package replay

import (
	"bytes"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Shadow 影子文件树：把文件动作作用在内存里，推演「这一串操作跑完，磁盘上应该是什么样」。
//
// 它存在的两个理由：
//   - 恢复不需要真的执行工具。写类调用的参数里已经有完整内容，直接落到内存树再一次性
//     写出，比"再执行一遍 file_write"少一次权限判定、少一半失败面；
//   - 推演能回答"这条编辑还改得动吗"。误删之后再重放编辑，old_string 十有八九已经不在了
//     ——影子面把它记成一条失败步骤，而不是把一份错的内容写回磁盘。
//
// 不做时间旅行：同一路径写多次只有最后一版，中间版本不保留。要中间版本请按时间窗
// 截断重放（`--until`），那本来就是「回到某个时刻」的正确表达方式。
type Shadow struct {
	files map[string]*ShadowFile
	order []string // 首次出现序：报告按它列，不同平台的文件系统遍历顺序没有意义
}

// ShadowFile 一个路径在推演结束时的状态。
type ShadowFile struct {
	// Path 原始绝对路径（未映射）。
	Path string
	// Content 推演出的内容；Base=false 时为空（没有可复原的基线）。
	Content []byte
	// Base 是否有完整内容基线（这个会话写过它，或它本来就是空的）。
	//
	// false 只可能来自「这个会话只编辑过它、从没写过它」——文件是用户自己建的，
	// 历史里只有若干 old→new 片段，拼不出整篇。账本会把它标成不可复原。
	Base bool
	// Present 推演结束时它应该存在（删过且之后没再写 = false）。
	Present bool
	// Writes / Edits / Deletes 各动作的次数（账本用）。
	Writes, Edits, Deletes int
	// Failed 推演中失败的步数（编辑找不到原文、多处匹配）。
	Failed int
	// LastAt 最后一次有效动作的时间。
	LastAt time.Time
	// LastN 最后一次有效动作的序号（报告里的 [#N]）。
	LastN int
	// Notes 失败与不可推演的说明（去重后按出现序）。
	Notes []string
}

// NewShadow 建一棵空树。
func NewShadow() *Shadow { return &Shadow{files: map[string]*ShadowFile{}} }

// File 取某个路径的终态；不存在返回 nil。
func (s *Shadow) File(path string) *ShadowFile { return s.files[path] }

// Paths 出现过的路径（首次出现序）。
func (s *Shadow) Paths() []string { return append([]string(nil), s.order...) }

// Files 全部终态，按首次出现序。
func (s *Shadow) Files() []*ShadowFile {
	out := make([]*ShadowFile, 0, len(s.order))
	for _, p := range s.order {
		out = append(out, s.files[p])
	}
	return out
}

// SortedFiles 按路径排序的终态（JSON 输出与跨平台比对用）。
func (s *Shadow) SortedFiles() []*ShadowFile {
	out := s.Files()
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

func (s *Shadow) file(path string) *ShadowFile {
	if f, ok := s.files[path]; ok {
		return f
	}
	f := &ShadowFile{Path: path}
	s.files[path] = f
	s.order = append(s.order, path)
	return f
}

// Apply 把一条调用作用到树上，返回这一步的结局。
//
// 非文件类调用直接返回 (false, nil)——影子面只推演文件，其余调用的"结果"是模型看到的
// 文本，重演它没有任何可验证的产物。
func (s *Shadow) Apply(op Op) (Step, bool) {
	act, ok := ActionOf(op)
	if !ok {
		return Step{}, false
	}
	step := Step{Op: op, Kind: StepOK}
	f := s.file(act.Path)
	f.LastAt, f.LastN = op.At, op.N

	switch act.Kind {
	case ActionWrite:
		f.Content = []byte(act.Content)
		f.Base = true
		f.Present = true
		f.Writes++
	case ActionDelete:
		// 删除不抹内容：恢复的全部价值就在这里。Present 落下，账本知道它不该出现。
		f.Deletes++
		f.Present = false
	case ActionEdit:
		f.Edits++
		if !f.Base {
			f.Failed++
			f.Note("no full baseline in this conversation: the file was never written here, so its text cannot be rebuilt")
			step.Kind = StepFailed
			step.Err = "no baseline"
			return step, true
		}
		updated, err := applyEdit(f.Content, act)
		if err != nil {
			f.Failed++
			f.Note(err.Error())
			step.Kind = StepFailed
			step.Err = err.Error()
			return step, true
		}
		f.Content = updated
	}
	step.Bytes = len(f.Content)
	return step, true
}

// applyEdit 与 file_edit 的替换语义对齐（D172）：
//   - 精确子串，出现次数必须恰好 1，除非 replace_all；
//   - 行尾按文件的实际情况比对（基线是 CRLF 就先把给的 \n 规约成 \r\n）；
//   - BOM 不参与比对、原样保留。
//
// 这是影子面里唯一一段「复制语义」的代码，因此有 TestShadowMatchesFileEdit 把同一批动作
// 分别喂给影子树与真工具，逐字节比对——语义一旦漂移，那条测试先红。
func applyEdit(base []byte, act FileAction) ([]byte, error) {
	if act.Old == "" {
		return nil, errors.New("empty old_string")
	}
	if act.Old == act.Content {
		return nil, errors.New("old_string equals new_string")
	}
	bom, body := splitBOM(base)
	crlf := bytes.Contains(body, []byte("\r\n"))
	oldStr, newStr := act.Old, act.Content
	if crlf {
		oldStr, newStr = toCRLF(oldStr), toCRLF(newStr)
	}
	n := strings.Count(string(body), oldStr)
	switch {
	case n == 0:
		return nil, errors.New("old_string not found")
	case n > 1 && !act.ReplaceAll:
		return nil, fmt.Errorf("old_string appears %d times (use replace_all)", n)
	}
	out := bytes.ReplaceAll(body, []byte(oldStr), []byte(newStr))
	return append(bom, out...), nil
}

// splitBOM 切出 UTF-8 BOM 前缀（与 file_edit 同规则）。
func splitBOM(raw []byte) (bom, body []byte) {
	const u = "\ufeff"
	if bytes.HasPrefix(raw, []byte(u)) {
		return raw[:len(u)], raw[len(u):]
	}
	return nil, raw
}

// toCRLF 把裸 \n 变 \r\n（已有的 \r\n 不重复加）。
func toCRLF(s string) string {
	if !strings.Contains(s, "\n") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 16)
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' && (i == 0 || s[i-1] != '\r') {
			b.WriteString("\r\n")
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// Note 记一条去重说明。
func (f *ShadowFile) Note(msg string) {
	for _, n := range f.Notes {
		if n == msg {
			return
		}
	}
	f.Notes = append(f.Notes, msg)
}

// size 恢复用的字节数（无基线为 0）。
func (f *ShadowFile) size() int { return len(f.Content) }
