package uigui

// settings_skills.go 「技能」页数据面与异步动作（D202/D203）：消费方定义接口与快照
// 类型，装配根实现（`internal/boot/skillsadmin.go`，落在 `skillfs.Installer` 上）。
//
// 与密钥库页的差别：安装/更新会 clone 仓库或下载压缩包（秒级到分钟级），故动作一律
// **异步**（与工具页同规则：旁路 goroutine + 结果通道 + Invalidate），页面只读快照。
//
// 边界（D203 规则三）：只认用户给的路径或链接，不做「技能市场 / 仓库浏览」——安装面
// 越像应用商店，越容易把「远端说了算」的指令包塞进上下文。

import (
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/adapter/uigui/platform"
	"github.com/Tonyjh07/Aquarius/internal/i18n"
)

// SkillsAdmin 技能管理面（装配根实现；线程安全——命令面与次窗 goroutine 共用）。
type SkillsAdmin interface {
	// Snapshot 原子快照（含 Revision，任何变更递增）。
	Snapshot() SkillsSnapshot
	// Install 安装一个来源（路径或 GitHub 链接）；返回用户面结果文案。
	Install(source string) (string, error)
	// Update 更新一个（name 空 = 全部可更新项）；返回用户面结果文案。
	Update(name string) (string, error)
	// Remove 卸载一个安装副本。
	Remove(name string) error
	// Rescan 重新扫描技能根。
	Rescan() error
	// AddDir 追加一个额外技能根（写回 config `skills.dirs`，热生效）。
	AddDir(dir string) error
	// RemoveDir 移除一个额外技能根（兜底根不可删）。
	RemoveDir(dir string) error
	// SetHidden 隐藏 / 恢复一个技能（HOST-4，写回 config `skills.disabled`）。内置与磁盘
	// 技能同一套规则：隐藏后模型看不见也载不到，行仍在页上（否则用户找不到恢复入口）。
	SetHidden(name string, hidden bool) error
}

// SkillsSnapshot 「技能」页只读快照。
type SkillsSnapshot struct {
	// Revision 变更序号（任何装/卸/更新/目录增删/重扫都递增；界面据此重建行）。
	Revision int64
	// Skills 已发现技能（技能根序 + 根内目录名序，与工具描述同源）。
	Skills []SkillState
	// Dirs 生效技能根（按查找顺序；最后一项是兜底根）。
	Dirs []SkillDir
	// Warnings 未加载的条目与原因（用户面，不进模型上下文）。
	Warnings []string
	// ManagedRoot 安装副本根（`<profile>/skills`）；卸载只动这里。
	ManagedRoot string
}

// SkillState 一个已发现技能。
type SkillState struct {
	Name        string
	Description string
	Dir         string // 技能目录绝对路径
	Source      string // 命中的技能根（多根时说明哪一份生效）
	// Managed 目录是否在安装副本根下（决定「卸载」入口显不显示）。
	Managed bool
	// Kind 安装来源种类：git / zip / file / dir；空 = 手工放置或来自外部技能根。
	Kind string
	// Ref 来源（用户给的路径或链接原文）。
	Ref string
	// Updated 最近更新时间（用户面短格式；空 = 未更新过或手工放置）。
	Updated string
	// Updatable 是否有更新动作（git 与压缩包来源可更新；复制来源要重新导入）。
	Updatable bool
	// Builtin 编译进二进制的技能（HOST-3）：没有目录、不能卸载、不归安装面管。
	Builtin bool
	// Hidden 被隐藏的技能（HOST-4；内置与磁盘都有）：仍在页上（要能恢复），但模型侧看不见。
	Hidden bool
}

// SkillDir 一个生效的技能根。
type SkillDir struct {
	Path string
	// Fallback 兜底根（`<profile>/skills`，恒在最后，不可删）。
	Fallback bool
}

// skillActionResult 技能页异步动作结果（回灌状态行）。
type skillActionResult struct {
	status string
	err    error
}

// skillsAsync 技能页动作统一异步执行（旁路 goroutine；任何路径都不阻塞次窗）。
func (u *UI) skillsAsync(f *settingsForm, do func() (string, error)) {
	f.skillWait++
	go func() {
		status, err := do()
		f.skillRes <- skillActionResult{status: status, err: err}
		if f.win != nil {
			f.win.Invalidate()
		}
	}()
}

// drainSkillResults 取尽异步动作结果（帧内非阻塞）。
func (f *settingsForm) drainSkillResults() {
	for {
		select {
		case r := <-f.skillRes:
			if f.skillWait > 0 {
				f.skillWait--
			}
			f.skillsStatus, f.skillsErr = r.status, r.err != nil
			if r.err != nil {
				f.skillsStatus = i18n.Tf("ui.common.failed", "err", r.err.Error())
			}
		default:
			return
		}
	}
}

// syncSkillsSnapshot 技能页原子快照同步（Revision 变了才重建行与按钮）。
func (f *settingsForm) syncSkillsSnapshot() {
	if f.skills == nil {
		return
	}
	cur := f.skills.Snapshot()
	if cur.Revision != f.skillsRev {
		f.skillsRev = cur.Revision
		f.skillsSnap = cur
	}
}

// skillPathPick 选择框回传的一笔结果（平台线程 → 设置窗 goroutine）。
type skillPathPick struct {
	kind platform.PickKind
	path string
}

// pushSkillPick 投递选择框结果（平台线程调用）：通道满即丢（用户重选一次即可），
// 随后对设置窗请求重绘让帧首取走。
func (u *UI) pushSkillPick(p skillPathPick) {
	select {
	case u.skillPicks <- p:
	default:
	}
	if u.wins != nil {
		u.wins.invalidateKind(winSettings)
	}
}

// filePick 通用文件框（会话进出）结果的一笔：purpose 决定「导入这个文件」还是「写到这个
// 落点」，path 是用户选中的路径，filterIndex 是保存框里选中的格式档位（0 起；-1 = 平台
// 报不出，见 platform.Host.FilePicked）。
type filePick struct {
	purpose     platform.FilePurpose
	path        string
	filterIndex int
}

// pushFilePick 投递文件框结果（平台线程调用）：通道满即丢（重选一次即可），随后催历史窗
// 重绘让帧首取走——与技能选择框同一套规则，只是取走的是历史窗。
func (u *UI) pushFilePick(p filePick) {
	select {
	case u.filePicks <- p:
	default:
	}
	if u.wins != nil {
		u.wins.invalidateKind(winHistory)
	}
}

// pushImagePick 图片「另存为」的落点（D379）：平台线程 → 预览窗 goroutine；满即丢，
// 随后请该窗重绘去取（与 pushFilePick 同一条纪律，只是换一个窗）。
func (u *UI) pushImagePick(path string) {
	select {
	case u.imagePicks <- path:
	default:
	}
	if u.wins != nil {
		u.wins.invalidateKind(winImage)
	}
}

// drainSkillPicks 帧首取走选择框结果：**只填来源框**，由用户再点「安装」才写入磁盘
// （D203 规则四：选择动作 ≠ 安装动作，避免误点即复制一整棵树）。
func (f *settingsForm) drainSkillPicks(u *UI) {
	if u == nil || u.skillPicks == nil {
		return
	}
	for {
		select {
		case p := <-u.skillPicks:
			f.skillSource.SetText(p.path)
			hint := i18n.T("ui.settings.skill.pick_dir")
			if p.kind == platform.PickSkillFile {
				hint = i18n.T("ui.settings.skill.pick_file")
			}
			f.skillsStatus, f.skillsErr = i18n.Tf("ui.settings.skill.picked",
				"what", hint, "path", p.path), false
		default:
			return
		}
	}
}

// skillMetaLine 技能行第二行：来源种类 / 更新时间 / 生效目录（用户面短文案）。
func (st SkillState) metaLine() string {
	parts := []string{}
	if st.Builtin {
		// 内置技能没有目录也没有更新时间：只报来源，别把空目录拼成一个「 · 」结尾。
		if st.Hidden {
			return i18n.T("ui.settings.skill.meta.builtin_hidden")
		}
		return i18n.T("ui.settings.skill.meta.builtin")
	}
	switch st.Kind {
	case "git":
		parts = append(parts, i18n.T("ui.settings.skill.meta.git"))
	case "zip":
		parts = append(parts, i18n.T("ui.settings.skill.meta.zip"))
	case "file":
		parts = append(parts, i18n.T("ui.settings.skill.meta.file"))
	case "dir":
		parts = append(parts, i18n.T("ui.settings.skill.meta.dir"))
	default:
		parts = append(parts, i18n.T("ui.settings.skill.meta.manual"))
	}
	if st.Updated != "" {
		parts = append(parts, i18n.Tf("ui.settings.skill.meta.updated", "at", st.Updated))
	}
	parts = append(parts, st.Dir)
	if st.Hidden {
		// 磁盘技能被隐藏（2026-12-03）：目录照报，末尾补一句状态——否则这行与普通技能
		// 长得一模一样，用户会以为它还在模型面前。
		parts = append(parts, i18n.T("ui.settings.skill.meta.hidden"))
	}
	return strings.Join(parts, " · ")
}

// skillDirLabel 技能根展示文案（兜底根注明「兜底」，不写内部字段名）。
func (d SkillDir) skillDirLabel() string {
	if d.Fallback {
		return i18n.Tf("ui.settings.skill.dir_fallback", "path", d.Path)
	}
	return d.Path
}
