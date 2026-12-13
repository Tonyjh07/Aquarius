package app

import (
	"context"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/perm"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// 命令面四个具名端口的测试替身（P2-4）。放在非 _test 文件里会污染生产包，
// 所以集中写在 _test 里；各替身只记调用、不碰 IO。

// fakePerms app.PermissionSettings 替身：记录写回次序，可选地把开关同步回本地变量。
type fakePerms struct {
	unattended bool
	levels     []perm.Level
	unattend   []bool
	err        error
	// live 活等级（D331）：真实实现把档位落在装配根的持有者上，Session 经 func 读它。
	// 替身也得有一份，否则「切换后报告」看到的是从未变过的缺省档。
	live perm.Level
}

var _ PermissionSettings = (*fakePerms)(nil)

func (f *fakePerms) Unattended() bool { return f.unattended }

func (f *fakePerms) PersistUnattended(on bool) error {
	if f.err != nil {
		return f.err
	}
	f.unattend = append(f.unattend, on)
	f.unattended = on
	return nil
}

func (f *fakePerms) PersistLevel(level perm.Level) error {
	if f.err != nil {
		return f.err
	}
	f.levels = append(f.levels, level)
	f.live = level
	return nil
}

// SetLiveLevel 会话级改档只切活值（CFGSC）：不记进 levels——那份记录的是「写回 config」
// 的次数，会话级改动不该出现在里面。
func (f *fakePerms) SetLiveLevel(level perm.Level) { f.live = level }

// SetLiveUnattended 同上。
func (f *fakePerms) SetLiveUnattended(on bool) { f.unattended = on }

// Level 活等级读侧（注入 SessionDeps.Level）。
func (f *fakePerms) Level() perm.Level {
	if f.live == "" {
		return perm.DefaultLevel
	}
	return f.live
}

// fakeWatchCancel app.WatcherCanceller 替身：记录被撤销的会话。
type fakeWatchCancel struct{ cancelled []conversation.ID }

var _ WatcherCanceller = (*fakeWatchCancel)(nil)

func (f *fakeWatchCancel) CancelSession(id conversation.ID) {
	f.cancelled = append(f.cancelled, id)
}

// fakeMemories app.MemoryOpener 替身：记录被打开的记忆文档名。
type fakeMemories struct {
	opened []string
	path   string
	err    error
}

var _ MemoryOpener = (*fakeMemories)(nil)

func (f *fakeMemories) Open(name string) (string, error) {
	f.opened = append(f.opened, name)
	if f.err != nil {
		return "", f.err
	}
	if f.path != "" {
		return f.path, nil
	}
	return "/tmp/" + name, nil
}

// fakeModels app.ModelCatalog + app.ModelProbe 替身（模型面测试用）：一次性给全读侧
// 快照与探测结论，并按需记录探测目标。
type fakeModels struct {
	models   []port.ModelInfo
	listErr  error
	status   ModelStatus
	report   ProbeReport
	probeErr error
	probed   []string
}

var (
	_ ModelCatalog = (*fakeModels)(nil)
	_ ModelProbe   = (*fakeModels)(nil)
)

// fakeModelSwitch app.ModelSwitcher 替身：记录解析过的模型名与真正落位的那一次，可令其失败。
type fakeModelSwitch struct {
	resolved []string
	applied  []port.ModelRef
	err      error
	// ret 非零 = 原样作为返回值（模拟带 provider 的切换）；零值 = 只回裸名。
	ret port.ModelRef
}

var _ ModelSwitcher = (*fakeModelSwitch)(nil)

// Resolve 记下解析了什么；返回的引用按「裸名」形态给（Provider 空 = 指当前那家），
// 需要验证命名空间行为的用例直接看 resolved 里的原文。
func (f *fakeModelSwitch) Resolve(name string) (port.ModelRef, error) {
	if f.err != nil {
		return port.ModelRef{}, f.err
	}
	f.resolved = append(f.resolved, name)
	if f.ret.Model != "" {
		return f.ret, nil
	}
	return port.ModelRef{Model: name}, nil
}

// Apply 记录运行态落位（CFGSC 之后「写盘」与「切换」是两步）。
func (f *fakeModelSwitch) Apply(r port.ModelRef) { f.applied = append(f.applied, r) }

// capsPtr 取能力位的指针形式（`ModelStatus.Caps` 用 nil 表示「未声明」，
// 测试里要写「声明了三项中某几项」就得取地址）。
func capsPtr(c port.ModelCaps) *port.ModelCaps { return &c }

// setCaps 换能力位声明；nil 表示「未声明」。
func (f *fakeModels) setCaps(c *port.ModelCaps) { f.status.Caps = c }

func (f *fakeModels) Models(ctx context.Context) ([]port.ModelInfo, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	return f.models, nil
}

func (f *fakeModels) Current() ModelStatus { return f.status }

func (f *fakeModels) Probe(_ context.Context, model string) (ProbeReport, error) {
	f.probed = append(f.probed, model)
	return f.report, f.probeErr
}
