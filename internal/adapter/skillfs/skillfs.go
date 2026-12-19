// Package skillfs 实现 port.SkillCatalog（§5.15 / D201）：从有序技能根发现
// Agent Skills（一个目录 + SKILL.md），解析 YAML frontmatter 并按开放规范校验。
//
// 三条边界：
//   - 没有工作区概念（硬性规则 7）：技能只能来自显式目录，绝不按 cwd 向上找；
//   - 坏条目**跳过并记警告**，不阻断启动——一个装坏的技能不该让助手起不来；
//   - 不做文件监听：目录内容变化由装配根/设置页显式 Rescan（硬性规则 7）。
package skillfs

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

const (
	// skillFileName 技能包的入口文件名（开放规范固定值，大小写敏感）。
	skillFileName = "SKILL.md"
	// scanDepth 每个技能根向下找几层（根自身 = 0）：2 层足够覆盖「一个仓库里放多套技能」。
	scanDepth = 2
	// maxSkillFileBytes SKILL.md 上限：规范建议正文 < 500 行；超过这个大小基本是误放的文件。
	maxSkillFileBytes = 1 << 20
	// maxNameLen 规范要求 name ≤ 64。
	maxNameLen = 64
	// maxDescLen 规范要求 description ≤ 1024。
	maxDescLen = 1024
)

// Options 装配参数。
type Options struct {
	// Dirs 技能根（**绝对路径**、按声明序，先命中者胜）。不存在的根只记警告。
	// 调用方负责把兜底目录（<profile>/skills）排在最后。
	Dirs []string
	// Disabled 用户隐藏的技能名（config `skills.disabled`）。隐藏后 List 与 Load 都当它
	// 不存在——模型看不见也载不到，效果等同没装；但名字仍被原所有者占着（安装面照样拒
	// 同名、另一根的同名照样按重复跳过），否则「隐藏之后装个同名的」会悄悄顶替一份没人在
	// 看的副本。内置与磁盘技能同一套规则：这条配置由设置面的开关写，用户手改错名字时
	// 不该产生别的影响（认不出的名字只留在名单里，不会凭空造出条目）。
	Disabled []string
}

// Catalog 技能清单（内存快照 + 显式重扫）。
type Catalog struct {
	dirs []string

	mu       sync.RWMutex
	skills   []entry
	hidden   []port.SkillInfo // 被隐藏的条目（内置与磁盘都在这里，只进用户面）
	warnings []string
	disabled map[string]bool
}

// entry 一条已通过校验的技能。
type entry struct {
	info port.SkillInfo
	path string // SKILL.md 绝对路径（内置技能为空）
	// builtin 非空 = 编译进二进制的技能：正文来自内存，没有目录也没有续读（HOST-3）。
	builtin *Builtin
}

// New 建目录并扫描一次。扫描失败不返回错误：坏目录/坏技能都进 Warnings。
func New(opts Options) *Catalog {
	c := &Catalog{dirs: normalizeDirs(opts.Dirs), disabled: disabledSet(opts.Disabled)}
	c.Rescan()
	return c
}

// disabledSet 隐藏名单 → 查表（去空、去重；大小写按名字规则本来就全小写）。
func disabledSet(names []string) map[string]bool {
	if len(names) == 0 {
		return nil
	}
	out := make(map[string]bool, len(names))
	for _, n := range names {
		if n = strings.TrimSpace(n); n != "" {
			out[n] = true
		}
	}
	return out
}

// normalizeDirs 去空、去重、规约路径（**不做**相对→绝对：无 cwd 可依，相对路径直接丢）。
func normalizeDirs(dirs []string) []string {
	out := make([]string, 0, len(dirs))
	seen := map[string]bool{}
	for _, d := range dirs {
		d = strings.TrimSpace(d)
		if d == "" || !filepath.IsAbs(d) {
			continue
		}
		d = filepath.Clean(d)
		if seen[d] {
			continue
		}
		seen[d] = true
		out = append(out, d)
	}
	return out
}

// Rescan 重新扫描全部技能根（启动、安装/卸载后、设置页「重新扫描」）。
//
// 内置技能先入列（HOST-3）：它们排清单最前，且先占住名字——用户在磁盘上放一份同名的，
// 会被当作重复跳过并给一句「与内置技能冲突」，而不是悄悄盖掉内置的那份。
//
// 隐藏名单在**扫完之后**才切（HOST-4，2026-12-03 扩到磁盘技能）：先扫全量再分区，隐藏的
// 条目还能带着目录与来源进 Hidden()，用户面才认得出「它是谁、在哪儿」。也正因为切得晚，
// 名字占位与「重复跳过」的判定不受隐藏影响——隐藏不是让位。
func (c *Catalog) Rescan() {
	all := make([]entry, 0, len(builtinSkills))
	warnings := make([]string, 0)
	owner := map[string]string{} // name → 目录（同名先命中者胜；内置以 "builtin" 占位）
	c.mu.RLock()
	dirs := append([]string(nil), c.dirs...)
	gone := make(map[string]bool, len(c.disabled))
	for n, v := range c.disabled {
		gone[n] = v
	}
	c.mu.RUnlock()
	for i := range builtinSkills {
		b := &builtinSkills[i]
		// 名字先占住（不管隐藏与否）：隐藏之后装一份同名的，安装面会拒；磁盘上放一份
		// 同名的，这里照样跳过。用户的意思通常是「这条别烦我」，不是「换成我那份」。
		owner[b.Name] = builtinSource
		all = append(all, entry{builtin: b, info: port.SkillInfo{
			Name:        b.Name,
			Description: b.Description,
			Source:      builtinSource,
			Builtin:     true,
		}})
	}
	for _, root := range dirs {
		fi, err := os.Stat(root)
		if err != nil || !fi.IsDir() {
			warnings = append(warnings, i18n.Tf("skill.err.catalog_dir_missing", "dir", root))
			continue
		}
		c.scanRoot(root, &all, &warnings, owner)
	}
	skills := make([]entry, 0, len(all))
	hidden := make([]port.SkillInfo, 0)
	for _, e := range all {
		if gone[e.info.Name] {
			hidden = append(hidden, e.info)
			continue
		}
		skills = append(skills, e)
	}
	c.mu.Lock()
	c.skills, c.hidden, c.warnings = skills, hidden, warnings
	c.mu.Unlock()
}

// scanRoot 深度优先（目录名序）扫描一个根：命中 SKILL.md 的目录即技能，不再往下找。
func (c *Catalog) scanRoot(root string, skills *[]entry, warnings *[]string, owner map[string]string) {
	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		path := filepath.Join(dir, skillFileName)
		if fi, err := os.Stat(path); err == nil && !fi.IsDir() {
			c.addSkill(dir, path, root, skills, warnings, owner)
			return
		}
		if depth >= scanDepth {
			return
		}
		ents, err := os.ReadDir(dir)
		if err != nil {
			*warnings = append(*warnings, i18n.Tf("skill.err.catalog_dir_unreadable", "dir", dir, "err", err))
			return
		}
		for _, e := range ents {
			if !e.IsDir() || strings.HasPrefix(e.Name(), ".") || e.Name() == "node_modules" {
				continue
			}
			walk(filepath.Join(dir, e.Name()), depth+1)
		}
	}
	walk(root, 0)
}

// addSkill 解析 + 校验一条候选；任何不合规都只记警告。
func (c *Catalog) addSkill(dir, path, root string, skills *[]entry, warnings *[]string, owner map[string]string) {
	fm, _, _, err := readSkill(path)
	if err != nil {
		*warnings = append(*warnings, i18n.Tf("skill.err.skill_skipped", "dir", dir, "detail", err))
		return
	}
	base := filepath.Base(dir)
	if fm.Name != base {
		*warnings = append(*warnings, i18n.Tf("skill.err.skill_skipped", "dir", dir,
			"detail", i18n.Tf("skill.err.name_dir_mismatch", "name", fm.Name)))
		return
	}
	if prev, ok := owner[fm.Name]; ok {
		if prev == builtinSource {
			*warnings = append(*warnings, i18n.Tf("skill.err.skill_builtin_conflict", "name", fm.Name, "dir", dir))
			return
		}
		*warnings = append(*warnings, i18n.Tf("skill.err.skill_duplicate", "name", fm.Name, "prev", prev, "dir", dir))
		return
	}
	owner[fm.Name] = dir
	*skills = append(*skills, entry{
		info: port.SkillInfo{
			Name:        fm.Name,
			Description: fm.Description,
			Dir:         dir,
			Source:      root,
		},
		path: path,
	})
}

// List 实现 port.SkillCatalog（技能根序 + 根内目录名序，确定性）。
func (c *Catalog) List(ctx context.Context) ([]port.SkillInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]port.SkillInfo, 0, len(c.skills))
	for _, e := range c.skills {
		out = append(out, e.info)
	}
	return out, nil
}

// Load 实现 port.SkillCatalog：**每次现读**（用户改了 SKILL.md 不必重扫即可生效）。
func (c *Catalog) Load(ctx context.Context, name string) (port.SkillContent, error) {
	if err := ctx.Err(); err != nil {
		return port.SkillContent{}, err
	}
	name = strings.TrimSpace(name)
	c.mu.RLock()
	var found *entry
	for i := range c.skills {
		if c.skills[i].info.Name == name {
			e := c.skills[i]
			found = &e
			break
		}
	}
	c.mu.RUnlock()
	if found == nil {
		return port.SkillContent{}, fmt.Errorf("%w: %q", port.ErrSkillNotFound, name)
	}
	// 内置技能：正文来自二进制（HOST-3）。没有路径也没有续读——正文本来就只有几 KiB，
	// 不需要按行分页，`Path` 留空让工具层跳过续读提示。
	if found.builtin != nil {
		return port.SkillContent{
			Info:     found.info,
			Body:     found.builtin.Body,
			BodyLine: 1,
		}, nil
	}
	fm, body, bodyLine, err := readSkill(found.path)
	if err != nil {
		return port.SkillContent{}, fmt.Errorf("skill %q: %w", name, err)
	}
	if fm.Name != name {
		return port.SkillContent{}, fmt.Errorf("skill %q: %s now declares name %q", name, found.path, fm.Name)
	}
	return port.SkillContent{
		Info:     found.info,
		Body:     body,
		Path:     found.path,
		BodyLine: bodyLine,
	}, nil
}

// Warnings 实现 port.SkillCatalog：被跳过/被覆盖条目的说明（面向用户）。
func (c *Catalog) Warnings(ctx context.Context) []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]string, len(c.warnings))
	copy(out, c.warnings)
	return out
}

// Dirs 当前生效的技能根（只读快照；装配根/设置页展示用）。
func (c *Catalog) Dirs() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]string, len(c.dirs))
	copy(out, c.dirs)
	return out
}

// SetDirs 替换技能根并重扫（设置页「技能」页增删目录）：调用方负责把兜底根排最后。
// 相对路径仍按启动规则丢弃（无 cwd 可依）。
func (c *Catalog) SetDirs(dirs []string) {
	c.mu.Lock()
	c.dirs = normalizeDirs(dirs)
	c.mu.Unlock()
	c.Rescan()
}

// SetDisabled 替换隐藏名单并重扫（设置面「隐藏 / 恢复」开关）：调用方负责先写回 config。
func (c *Catalog) SetDisabled(names []string) {
	next := disabledSet(names)
	c.mu.Lock()
	c.disabled = next
	c.mu.Unlock()
	c.Rescan()
}

// Hidden 被用户隐藏的技能（HOST-4）：`/skill list` 与设置面要能看见「它还在、只是关掉了」，
// 否则用户找不到恢复入口。内置与磁盘技能都在这里，`Builtin` 区分两者的标签。进的是用户面
// 清单，不是 port.SkillCatalog——模型侧看不到它，这正是隐藏的目的。
func (c *Catalog) Hidden() []port.SkillInfo {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return append([]port.SkillInfo(nil), c.hidden...)
}

// Has 这个名字在不在清单里（含隐藏的）：设置面「隐藏 / 恢复」只认真正存在的技能，
// 拿一个拼错的名字去开关只会写进一份谁也读不到的名单。
func (c *Catalog) Has(name string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	for _, e := range c.skills {
		if e.info.Name == name {
			return true
		}
	}
	for _, h := range c.hidden {
		if h.Name == name {
			return true
		}
	}
	return false
}

// Names 按名字排序的可用技能名（工具报「名字打错了」时给候选，长度由调用方截断）。
func (c *Catalog) Names() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]string, 0, len(c.skills))
	for _, e := range c.skills {
		out = append(out, e.info.Name)
	}
	sort.Strings(out)
	return out
}

// errSkillFileTooLarge 超限文件不上模型面（避免把误放的日志当技能正文回填）。
// 零宽结构体：errors.Is 靠类型相等比较，文案在 Error() 里才取词（启动时才定语言）。
type skillFileTooLargeError struct{}

func (skillFileTooLargeError) Error() string { return i18n.T("skill.err.file_too_large") }

var errSkillFileTooLarge error = skillFileTooLargeError{}
