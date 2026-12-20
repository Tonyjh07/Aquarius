package port

// 运行环境（SRV4b）：服务器侧对已注册运行端的只读视图与当前段的绑定事实。
//
// 这里只放跨层共享的值与只读接口；注册表、反向调用和工具代理的实现都在适配器里。
// 全量端本地模式不启用环境子系统，工具面与今天逐字相同。

import (
	"context"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
)

// EnvOfflineCode 环境离线时工具结果的原因码（OK=false 的 Err 前缀）。
// 环境离线是工具级失败，不是 Turn 级基础设施错误——不中断这一轮，不重试，不漂移。
const EnvOfflineCode = "env_offline"

// EnvInfo 一个运行环境的声明与在线状态。
type EnvInfo struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Platform  string   `json:"platform,omitempty"`
	WorkDir   string   `json:"workdir,omitempty"`
	PathStyle string   `json:"path_style,omitempty"`
	Tools     []string `json:"tools,omitempty"`
	Online    bool     `json:"online"`
}

// EnvBinding 一个段绑定的运行环境快照（ctx 里传递的就是它）。
type EnvBinding struct {
	ID        string
	Name      string
	Platform  string
	WorkDir   string
	PathStyle string // posix / windows；跨端路径判定不依赖服务器宿主 OS
	Online    bool
}

// EnvChangedEvent 会话绑定变化（自动解析、/bind 或空绑定）：界面据此刷新环境 chip。
// 模型面的事实由 RoleInject 环境注记节点承载，这条事件只给界面。
type EnvChangedEvent struct {
	Session conversation.ID `json:"session,omitempty"`
	Binding EnvBinding      `json:"binding"`
	Chosen  bool            `json:"chosen"`
}

// EnvDirectory 服务器侧环境目录（envhub 实现；app 只读它来解析默认环境与 /bind 列表）。
type EnvDirectory interface {
	// List 已知环境（含离线但保留声明的）；顺序稳定：在线在前，其次按注册顺序。
	List() []EnvInfo
	// Lookup 按 ID 找已知环境。
	Lookup(id string) (EnvInfo, bool)
	// Default 新会话/未决定时的默认环境：服务器第 0 号环境（若启用），否则第一个在线
	// 运行端；都没有返回 false（空绑定）。实现方不在这里改绑定状态。
	Default() (EnvInfo, bool)
}

type envBindingKey struct{}

// WithEnvBinding 把当前段绑定的环境放进 ctx（Agent 在段起点放一次，段内不再变）。
func WithEnvBinding(ctx context.Context, b EnvBinding) context.Context {
	return context.WithValue(ctx, envBindingKey{}, b)
}

// EnvBindingFrom 取当前段的绑定关系；没有环境子系统的构建返回 false。
func EnvBindingFrom(ctx context.Context) (EnvBinding, bool) {
	b, ok := ctx.Value(envBindingKey{}).(EnvBinding)
	return b, ok
}

// EnvJobPolicy 服务器下发的 job_run 执行策略（SRV4b）：运行端按它执行，
// 不读运行端本地配置。WaitLimit=0 / AutoBackground=nil 时运行端用自身缺省。
type EnvJobPolicy struct {
	WaitLimit      time.Duration
	AutoBackground *bool
}

type envJobPolicyKey struct{}

// WithEnvJobPolicy 把本次远程调用的 job_run 执行策略放进 ctx（运行端代理执行前设置）。
func WithEnvJobPolicy(ctx context.Context, p EnvJobPolicy) context.Context {
	return context.WithValue(ctx, envJobPolicyKey{}, p)
}

// EnvJobPolicyFrom 取远程调用带来的 job_run 策略；本地工具不带该值。
func EnvJobPolicyFrom(ctx context.Context) (EnvJobPolicy, bool) {
	p, ok := ctx.Value(envJobPolicyKey{}).(EnvJobPolicy)
	return p, ok
}
