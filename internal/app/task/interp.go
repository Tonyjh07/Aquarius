package task

import (
	"errors"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

// interp.go 任务文本插值：`${date}` `${time}` `${profile}` `${task}` `${trigger}` `${run}`
// `${signal}` `${task_dir}`。`$${` 表示字面 `${`；未知变量加载时报错（拼错变量名不该
// 静默变成空串让任务跑偏）。

// Vars 一次展开可用的变量值。
type Vars struct {
	Date    string
	Time    string
	Profile string
	Task    string
	Trigger string
	Run     string
	Signal  string
	TaskDir string
}

var knownInterpVars = map[string]bool{
	"date": true, "time": true, "profile": true, "task": true,
	"trigger": true, "run": true, "signal": true, "task_dir": true,
}

// Expand 展开模板里的全部变量；未知变量返回错误（带变量名，定位由调用方补）。
func Expand(s string, v Vars) (string, error) {
	if !strings.Contains(s, "${") {
		return s, nil
	}
	var b strings.Builder
	b.Grow(len(s) + 32)
	for i := 0; i < len(s); {
		if strings.HasPrefix(s[i:], "$${") {
			b.WriteString("${")
			i += 3
			continue
		}
		if strings.HasPrefix(s[i:], "${") {
			end := strings.IndexByte(s[i+2:], '}')
			if end < 0 {
				return "", errors.New(i18n.Tf("task.err.interp_unclosed", "name", s[i:]))
			}
			name := s[i+2 : i+2+end]
			val, ok := lookupVar(name, v)
			if !ok {
				return "", errors.New(i18n.Tf("task.err.interp_unknown", "name", name))
			}
			b.WriteString(val)
			i += 2 + end + 1
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String(), nil
}

func lookupVar(name string, v Vars) (string, bool) {
	switch name {
	case "date":
		return v.Date, true
	case "time":
		return v.Time, true
	case "profile":
		return v.Profile, true
	case "task":
		return v.Task, true
	case "trigger":
		return v.Trigger, true
	case "run":
		return v.Run, true
	case "signal":
		return v.Signal, true
	case "task_dir":
		return v.TaskDir, true
	}
	return "", knownInterpVars[name]
}

// ValidateTemplate 校验模板里所有变量已知且括号成对；返回第一个出错的变量描述。
func ValidateTemplate(s string) error {
	_, err := Expand(s, Vars{
		Date: "d", Time: "t", Profile: "p", Task: "k", Trigger: "g", Run: "r", Signal: "s", TaskDir: "x",
	})
	if err == nil {
		return nil
	}
	// 占位值不含 `$`，展开后的模板不会产生新的变量引用；错误直接透传给调用方定位。
	return err
}
