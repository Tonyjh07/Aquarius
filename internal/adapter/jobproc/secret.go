package jobproc

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/domain/secretref"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// resolveSpec 把 spec 里的密钥引用换成真值，返回**交给 exec 的副本**。
//
// 原 spec 不动，所以 Job.Spec、台账、日志头、job_list 与启动对账看到的都是占位符；
// 真值只活在这个副本里。取不到值、位置不合法时整条报错、零值返回——不做半截替换，
// 调用方拿到错误就什么都不执行。
//
// 两条通道都在这里解析：env 的 `secret:NAME` 与 command/args 的 `@@secret:NAME@@`。
// 后者按 argv 处理（值原样放入，不经 shell 引号）——整条 shell 行由 term_exec 自己
// 解析，只有它知道该按哪套 shell 转义。
func (m *Manager) resolveSpec(ctx context.Context, spec port.JobSpec) (port.JobSpec, error) {
	out := spec
	if len(spec.Env) > 0 {
		env, err := m.envVars(ctx, spec.Env)
		if err != nil {
			return port.JobSpec{}, err
		}
		out.Env = env
	}
	if !hasRefs(spec.Command, spec.Args) {
		return out, nil
	}
	// command 与 args 一起解析：同一次调用内的取值缓存与名字去重只做一遍。
	parts := make([]string, 0, len(spec.Args)+1)
	parts = append(parts, spec.Command)
	parts = append(parts, spec.Args...)
	res, err := secretref.ResolveArgv(ctx, parts, m.getter())
	if err != nil {
		return port.JobSpec{}, err
	}
	out.Command = res.Args[0]
	if len(res.Args) > 1 {
		out.Args = res.Args[1:]
	}
	return out, nil
}

// hasRefs 快速判断有没有语法完整的引用：没有就整条原样透传，不读库。
func hasRefs(command string, args []string) bool {
	if secretref.HasRef(command) {
		return true
	}
	for _, a := range args {
		if secretref.HasRef(a) {
			return true
		}
	}
	return false
}

// getter 模型侧取值。nil 库 = 取值一律失败（引用报「用不了」，任务照常可起）。
func (m *Manager) getter() secretref.Getter {
	if m.secrets == nil {
		return nil
	}
	return m.secrets.GetForModel
}

// envVars 解析 env 参数：`secret:NAME` 取库值，其余按普通环境变量。
//
// 名字按 key 排序处理，只为让「先失败的那条」稳定可预期——map 的遍历顺序随机，
// 否则同一条坏配置每次报的错可能不是同一个。
func (m *Manager) envVars(ctx context.Context, in map[string]string) (map[string]string, error) {
	keys := make([]string, 0, len(in))
	for k := range in {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make(map[string]string, len(in))
	for _, k := range keys {
		if !validEnvName(k) {
			return nil, fmt.Errorf("env %q: not a valid environment variable name", k)
		}
		v := in[k]
		name, ok := strings.CutPrefix(v, "secret:")
		if !ok {
			out[k] = v // 普通值：模型自己写的，本来就看得见
			continue
		}
		if err := secretref.CheckName(name); err != nil {
			return nil, fmt.Errorf("env %q: %w", k, err)
		}
		if m.secrets == nil {
			return nil, fmt.Errorf("env %q: %w", k, &secretref.Error{Name: name, Reason: secretref.ReasonMissing})
		}
		val, err := m.secrets.GetForModel(ctx, name)
		if err != nil {
			return nil, fmt.Errorf("env %q: %w", k, &secretref.Error{Name: name, Reason: secretref.ReasonMissing, Err: err})
		}
		out[k] = val
	}
	return out, nil
}

// validEnvName 环境变量名：字母或下划线开头，其余为字母、数字、下划线。
func validEnvName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		switch {
		case c == '_' || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z'):
		case i > 0 && c >= '0' && c <= '9':
		default:
			return false
		}
	}
	return true
}
