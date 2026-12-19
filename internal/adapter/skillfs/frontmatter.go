package skillfs

import (
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

// namePattern 开放规范对 name 的要求：小写字母/数字，段间单个连字符，首尾非连字符。
var namePattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// frontmatter SKILL.md 的 YAML 头（只取驱动行为的字段：其余键原样忽略，
// `allowed-tools` 等实验字段不驱动任何行为，见 D201 规则一）。
type frontmatter struct {
	Name          string `yaml:"name"`
	Description   string `yaml:"description"`
	License       string `yaml:"license"`
	Compatibility string `yaml:"compatibility"`
}

// readSkill 读取并解析一个 SKILL.md：返回 frontmatter、正文（frontmatter 之后、行尾归一
// 为 LF、未截断）与正文首行在文件里的行号（1 基，供 file_read 续读对齐）。
func readSkill(path string) (fm frontmatter, body string, bodyLine int, err error) {
	f, err := os.Open(path)
	if err != nil {
		return fm, "", 0, fmt.Errorf("%s: %w", i18n.T("skill.err.read_skill_md"), err)
	}
	defer f.Close()

	// 多读 1 字节用于判定超限（不把整份超大文件读进来）。
	data, err := io.ReadAll(io.LimitReader(f, maxSkillFileBytes+1))
	if err != nil {
		return fm, "", 0, fmt.Errorf("%s: %w", i18n.T("skill.err.read_skill_md"), err)
	}
	if len(data) > maxSkillFileBytes {
		return fm, "", 0, errSkillFileTooLarge
	}
	return parseSkillText(data)
}

// parseSkillText 解析 SKILL.md 的文本形态。抽出来是因为内置技能（HOST-3）来自 embed 的
// 字节而不是磁盘：校验规则必须与用户装的技能完全一致，否则内置那两篇会成为唯一的例外。
func parseSkillText(data []byte) (fm frontmatter, body string, bodyLine int, err error) {
	text := normalizeText(data)

	lines := strings.Split(text, "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return fm, "", 0, errors.New(i18n.T("skill.err.no_frontmatter"))
	}
	close := -1
	for i := 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "---" {
			close = i
			break
		}
	}
	if close < 0 {
		return fm, "", 0, errors.New(i18n.T("skill.err.frontmatter_unclosed"))
	}
	if err := yaml.Unmarshal([]byte(strings.Join(lines[1:close], "\n")), &fm); err != nil {
		return fm, "", 0, fmt.Errorf("%s: %w", i18n.T("skill.err.frontmatter_yaml"), err)
	}
	fm.Name = strings.TrimSpace(fm.Name)
	fm.Description = strings.TrimSpace(fm.Description)
	if err := validateFrontmatter(fm); err != nil {
		return fm, "", 0, err
	}

	// 正文：结束分隔线之后；跳过紧接的空行，但行号继续往后续读对齐。
	start := close + 1
	for start < len(lines) && strings.TrimSpace(lines[start]) == "" {
		start++
	}
	return fm, strings.Join(lines[start:], "\n"), start + 1, nil
}

// normalizeText 去 BOM、CRLF/CR 归一为 LF（Windows 上编辑过的技能文件是常态）。
func normalizeText(data []byte) string {
	s := string(data)
	s = strings.TrimPrefix(s, "\ufeff")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return s
}

// validateFrontmatter 校验必填字段（规范规则；这里只拦「模型会因此误判」的错）。
func validateFrontmatter(fm frontmatter) error {
	if fm.Name == "" {
		return errors.New(i18n.T("skill.err.name_missing"))
	}
	if len(fm.Name) > maxNameLen {
		return errors.New(i18n.Tf("skill.err.name_too_long", "max", maxNameLen))
	}
	if !namePattern.MatchString(fm.Name) {
		return errors.New(i18n.Tf("skill.err.name_invalid", "name", fm.Name))
	}
	if fm.Description == "" {
		return errors.New(i18n.T("skill.err.desc_missing"))
	}
	if n := utf8.RuneCountInString(fm.Description); n > maxDescLen {
		return errors.New(i18n.Tf("skill.err.desc_too_long", "max", maxDescLen, "n", n))
	}
	return nil
}
