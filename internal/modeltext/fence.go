package modeltext

import "strings"

// NeutralizeFence 中和注入正文里的围栏闭合标签（大小写不敏感），防止一段外部文本
// 提前收尾围栏、把后文伪装成宿主说明。
func NeutralizeFence(s string) string {
	lower := strings.ToLower(s)
	for {
		i := strings.Index(lower, InjectFenceClose)
		if i < 0 {
			return s
		}
		s = s[:i] + injectFenceCloseEscaped + s[i+len(InjectFenceClose):]
		lower = strings.ToLower(s)
	}
}

// EscapeFenceAttr 转义围栏属性值：引号与尖括号是标签边界字符，来源名可能来自外部。
func EscapeFenceAttr(s string) string {
	r := strings.NewReplacer(`"`, "&quot;", "<", "&lt;", ">", "&gt;")
	return r.Replace(s)
}
