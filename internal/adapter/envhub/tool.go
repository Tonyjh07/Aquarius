package envhub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/domain/perm"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
	"github.com/Tonyjh07/Aquarius/internal/port/envwire"
)

// ProxyTool 把一个环境工具（文件/任务/桌面）代理到当前段绑定的运行环境。
//
// 声明（名称、描述、Schema、风险档）原样取服务器本地同版本工具：运行端只申报工具名，
// 不拥有描述与参数 Schema。执行走 envhub.Call；未绑定环境或环境离线均以 OK=false 回填，
// 不重试、不回落本机实现。
type ProxyTool struct {
	orig port.Tool
	hub  *Hub
	name string
}

var (
	_ port.Tool        = (*ProxyTool)(nil)
	_ port.FileTarget  = (*ProxyTool)(nil)
	_ port.SecretRefs  = (*ProxyTool)(nil)
	_ port.Interactive = (*ProxyTool)(nil)
)

// NewProxyTool 包装一个内置环境工具；非环境工具不要走这里。
func NewProxyTool(orig port.Tool, hub *Hub) *ProxyTool {
	return &ProxyTool{orig: orig, hub: hub, name: orig.Spec().Name}
}

// Spec 声明原样来自服务器本地构建。
func (t *ProxyTool) Spec() tool.Spec { return t.orig.Spec() }

// Available 会话级工具面过滤：没有绑定时环境工具不出现；绑定未知环境（服务器重启后
// 运行端尚未回连）仍保留声明，调用时明确报 env_offline；已知环境按运行端申报清单过滤。
func (t *ProxyTool) Available(ctx context.Context) bool {
	b, ok := port.EnvBindingFrom(ctx)
	if !ok || b.ID == "" {
		return false
	}
	info, known := t.hub.Lookup(b.ID)
	if !known {
		return true
	}
	for _, n := range info.Tools {
		if n == t.name {
			return true
		}
	}
	return false
}

// Execute 把调用转发到绑定的运行端。
func (t *ProxyTool) Execute(ctx context.Context, call tool.Call) (tool.Result, error) {
	if err := ctx.Err(); err != nil {
		return tool.Result{}, err
	}
	b, ok := port.EnvBindingFrom(ctx)
	if !ok || b.ID == "" {
		return tool.Result{CallID: call.ID, OK: false,
			Err: "no runtime environment is bound for this turn"}, nil
	}
	args := call.Args
	if prep, ok := t.orig.(port.EnvArgsPreparer); ok {
		prepared, err := prep.PrepareEnvArgs(ctx, call.Args, b.PathStyle == "windows")
		if err != nil {
			return tool.Result{}, err // 引用取不到/非法：整条不发出，按工具错误回填
		}
		args = prepared
	}
	req := envwire.Call{Tool: t.name, Args: args}
	if jp, ok := t.orig.(port.JobRunPolicyProvider); ok {
		wait, auto := jp.JobRunPolicy()
		if wait > 0 {
			req.WaitMS = int(wait / time.Millisecond)
		}
		ab := auto
		req.AutoBackground = &ab
	}
	if sid, ok := port.SessionIDFrom(ctx); ok {
		req.Session = string(sid)
	}
	if dl, ok := ctx.Deadline(); ok {
		if ms := int(time.Until(dl) / time.Millisecond); ms > 0 {
			req.TimeoutMS = ms
		}
	}
	res, err := t.hub.Call(ctx, b.ID, req)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return tool.Result{}, err
		}
		label := b.Name
		if label == "" {
			label = b.ID
		}
		if errors.Is(err, ErrUnknownEnv) || errors.Is(err, ErrEnvOffline) {
			return tool.Result{CallID: call.ID, OK: false,
				Err: fmt.Sprintf("%s: environment %q is offline", port.EnvOfflineCode, label)}, nil
		}
		return tool.Result{CallID: call.ID, OK: false, Err: err.Error()}, nil
	}
	out := tool.Result{
		CallID: call.ID,
		OK:     res.OK,
		Output: res.Output,
		Err:    res.Err,
		JobID:  res.JobID,
	}
	if len(res.Images) > 0 {
		out.Images = make([]tool.ImageRef, 0, len(res.Images))
		for _, im := range res.Images {
			out.Images = append(out.Images, tool.ImageRef{Hash: im.Hash, MIME: im.MIME, Name: im.Name, Size: im.Size})
		}
	}
	if res.ErrCode != "" {
		if out.Err == "" {
			out.Err = res.ErrCode
		} else if !strings.HasPrefix(out.Err, res.ErrCode) {
			out.Err = res.ErrCode + ": " + out.Err
		}
	}
	return out, nil
}

// Target 按绑定环境的路径语义解析文件目标，保留权限判定。
//
// 不能直接委托原工具：原工具的 targetPath 用宿主 filepath.IsAbs/Clean，Linux 服务器看
// Windows 的 `C:\x`、Windows 服务器看 POSIX 的 `/home/x` 都会误判为非绝对路径。已知
// PathStyle（注册时已校验）按远端语义判定与规整；只有服务器重启后尚未回连、目录里查不到的
// 绑定才没有样式，那种调用本身会在执行时报 env_offline，这里退回原工具只影响粗判。
func (t *ProxyTool) Target(ctx context.Context, call tool.Call) (string, perm.Op, bool) {
	if _, ok := t.orig.(port.FileTarget); !ok {
		var zero perm.Op
		return "", zero, false
	}
	if b, ok := port.EnvBindingFrom(ctx); ok && (b.PathStyle == "posix" || b.PathStyle == "windows") {
		p, ok := remoteTargetPath(b.PathStyle, call.Args)
		if !ok {
			var zero perm.Op
			return "", zero, false // 已知远端语义：相对/非法路径不交给宿主语义兜底
		}
		return p, fileTargetOp(t.name), true
	}
	if ft, ok := t.orig.(port.FileTarget); ok {
		return ft.Target(ctx, call)
	}
	var zero perm.Op
	return "", zero, false
}

// remoteTargetPath 从调用参数取 path，并按远端路径语义判定「绝对路径」并规整。
func remoteTargetPath(style string, raw json.RawMessage) (string, bool) {
	var a struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(raw, &a); err != nil {
		return "", false
	}
	p := strings.TrimSpace(a.Path)
	if p == "" {
		return "", false
	}
	switch style {
	case "posix":
		if !strings.HasPrefix(p, "/") {
			return "", false
		}
		return path.Clean(p), true
	case "windows":
		slash := strings.ReplaceAll(p, `\`, "/")
		unc := strings.HasPrefix(slash, "//")
		drive := len(slash) >= 3 && isASCIILetter(slash[0]) && slash[1] == ':' && slash[2] == '/'
		if !unc && !drive {
			return "", false
		}
		cleaned := path.Clean(slash)
		if unc {
			cleaned = "/" + cleaned // path.Clean 会把开头的 // 压成 /
		}
		return cleaned, true
	default:
		return "", false
	}
}

func isASCIILetter(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// fileTargetOp 文件目标对应读还是写（与 toolbuiltin 的申报一致）。
func fileTargetOp(name string) perm.Op {
	switch name {
	case "file_write", "file_edit", "file_delete":
		return perm.OpWrite
	default:
		return perm.OpRead
	}
}

// SecretRefs 委托原工具的密钥引用扫描。
func (t *ProxyTool) SecretRefs(ctx context.Context, call tool.Call) []string {
	if s, ok := t.orig.(port.SecretRefs); ok {
		return s.SecretRefs(ctx, call)
	}
	return nil
}

// Interactive 原工具声明交互式等待时不套默认超时。
func (t *ProxyTool) Interactive() bool {
	if i, ok := t.orig.(port.Interactive); ok {
		return i.Interactive()
	}
	return false
}
