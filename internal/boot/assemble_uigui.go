//go:build !nogui

package boot

// 界面装配的 GUI 分支（D43/§15）：带 Gio 的构建才有这一段。不带图形的产物（服务器、
// runtime）用 `-tags nogui` 编译，这里整块不参与，`CGO_ENABLED=0` 才过得去。

import (
	"io"
	"path/filepath"
	"sort"

	"github.com/Tonyjh07/Aquarius/internal/adapter/characterfs"
	"github.com/Tonyjh07/Aquarius/internal/adapter/uigui"
	"github.com/Tonyjh07/Aquarius/internal/boot/logging"
)

// newGUIUI 造 Gio 悬浮窗前端（设置窗数据面在这里一次性接齐）。
func (w *wiring) newGUIUI(stdin io.Reader, stdout io.Writer) uiFrontend {
	// GUI（D43/§15）：悬浮窗事件循环自驱；位置记忆落 profile 内（§15.1）。
	// 不进 CI 图形路径（§15.5：GUI 测试全走 headless，门禁/e2e 仍 repl）。
	// 设置窗「角色」页只读数据面（§5.17）：角色卡目录晚于 UI 就绪，故现取。
	charView := newCharactersView(func() *characterfs.Store { return w.characters })
	ui := uigui.New(uigui.Options{
		Log:         w.logFrom,                          // D288：托盘 / 快捷键 / 图标 / 首帧的诊断走运行日志（不再直写 stdout）
		StartupMark: w.markStartup,                      // startup.go：首帧揭示时回填，并在这里收总账
		Views:       pluginViews{reg: w.pluginRegistry}, // D346：/plugin view 打开的面板（拉模式取帧）
		// D347：插件自己声明的参数（设置窗「插件」页的分区表与提交）。
		PluginSettings:      pluginSettings{reg: w.pluginRegistry},
		PluginAdmin:         pluginAdminGUI{tierOneAdmin{w: w}},
		Memory:              memoryAdmin{w: w}, // D372：设置窗「记忆」页的来源选择器
		Status:              w.uiStatus,
		Activity:            w.guiActivity,
		Settings:            w.settingsSnapshot,
		Session:             sessionSettingsAdmin{w: w}, // CFGSC：设置窗「本会话」页（读活会话、写立即生效）
		Presets:             presetsAdmin{w: w},         // PRESET：设置窗「预设」页（预设表 / 删除回落 / 存为预设）
		Backup:              &backupUIAdmin{w: w},       // BACKUP：设置窗「备份」页（目标编辑 / 状态 / 快照 / 恢复向导）
		ApplySettings:       w.applySettings,
		Profiles:            &profilesManager{dataDir: w.dir, current: w.profileName, profileCfg: w.cfgPath},                                                                                   // D110③：profile 区
		ProviderMgr:         &providerManager{cfgPath: w.cfgPath, secrets: w.secrets, bin: w.secretsBin, stderr: w.stderr, probe: w.probeForSettings, onStore: func() { w.secretsRev.Add(1) }}, // D110②：provider 编辑区（D161：明文入库；D163：写进密钥库后递增快照 Revision；能力探测走 /model probe 同一写回）
		Tree:                sessionTree{p: &w.sessPtr},                                                                                                                                        // D80/§7.5：分叉条只读数据面
		Commands:            sessionCommands{p: &w.sessPtr},                                                                                                                                    // D103：补全浮层命令清单只读数据面
		ModelCands:          &modelCandidates{w: w, cfgPath: w.cfgPath},                                                                                                                        // D383：模型候选（补全的 `/model` 参数位与设置窗「选」共用一份分组清单）
		Lister:              sessionList{p: &w.sessPtr},                                                                                                                                        // D120⑥：会话历史窗左栏只读数据面
		Search:              sessionSearch{p: &w.sessPtr},                                                                                                                                      // P4-4：历史窗跨会话搜索（后台 goroutine 调，读盘）
		Trash:               sessionTrash{p: &w.sessPtr},                                                                                                                                       // TRASHUI：历史窗回收站视图只读数据面
		Usage:               sessionUsage{p: &w.sessPtr},                                                                                                                                       // USAGEUI：历史窗用量视图（后台 goroutine 调，读盘）
		Jobs:                jobsPanel{p: &w.jobPanels},
		DelegateRuns:        delegatePanel{p: &w.jobPanels},
		Indexer:             w.exchange,                                  // D249：导入多会话归档时先取清单（勾选面板）
		PosFile:             filepath.Join(w.profileDir, "gui_pos.json"), // 位置记忆随 profile 走（D110 修订①）
		Hotkey:              w.cfg.UI.Hotkey,
		Placeholder:         w.cfg.UI.InputPlaceholder, // D279：占位灰字（空 = 内置文案随语言；保存后热更）
		Pending:             w.pendingInput,            // D272：生成中键入的消息停在这里
		History:             w.inputHistory(),
		Drafts:              w.draftStore(),       // 输入历史写入磁盘（与 TUI 同一份文件）
		Keys:                w.keys,               // §5.19：三键（启动时已校验）                                                                                                                                                   // 全局呼出快捷键（§15.1；空 = 默认 Alt+A）
		Theme:               w.cfg.UI.Theme,       // 主题档 system|light|dark（§15.4/D61；空 = system）
		ThemePreset:         w.cfg.UI.ThemePreset, // 配色预设（§15.4/THEME；空/未知 = aqua）
		Scale:               w.cfg.UI.Scale,       // 元素缩放倍率（D90/§15.8；0 = 1.0，UI 侧夹取）
		FontSize:            w.cfg.UI.FontSize,    // 正文字号 sp（D90；0 = 15）
		WindowWidth:         w.cfg.UI.WindowWidth, // 主窗像素尺寸（D90；0 = 缺省 608×460dp）
		WindowHeight:        w.cfg.UI.WindowHeight,
		Welcome:             &welcomeManager{cfgPath: w.cfgPath, secrets: w.secrets, bin: w.secretsBin, stderr: w.stderr, hotkey: w.cfg.UI.Hotkey, onStore: func() { w.secretsRev.Add(1) }}, // D141：欢迎 / 首次运行引导数据面（D163：明文写进密钥库后递增快照 Revision）
		Tools:               &toolsAdmin{w: w},                                                                                                                                              // D143：工具与 MCP 管理面（host/runner 由 wiring 后绑定，开窗时已就绪）
		MCP:                 &mcpAdmin{w: w},                                                                                                                                                // v1.2.0：MCP 声明增删改与连通测试（写盘 + 宿主登记 + 立即连接）
		Perms:               permSettings{w: w},                                                                                                                                             // D331：权限档热切换（确认卡选档 / 运行中菜单改档不等轮末）
		Modes:               modeSettings{w: w},                                                                                                                                             // MODE-2：工作档位 chip 的选档（会话内，不写配置）
		Efforts:             effortSettings{w: w},                                                                                                                                           // MODE-2：面板推理强度刻度（全局写盘，热路径）
		Secrets:             &secretsAdmin{w: w},                                                                                                                                            // D161：密钥库管理面（secretsBin 由 bootstrap 填，开窗时已就绪）
		DataDir:             &dataDirAdmin{w: w},                                                                                                                                            // 数据目录删除入口：标记待删，进程退出前删整个数据根（datadiradmin.go）
		Delegates:           &delegateAdmin{w: w},                                                                                                                                           // D270：外部代理管理面（显示配置事实 + 现探 PATH，改动重启生效）
		Tasks:               &taskAdmin{w: w},                                                                                                                                               // 自动化页：主动任务列表与操作（复用 task.Service 的同一套子命令）
		Signals:             w.signalAdminUI(),                                                                                                                                              // 自动化页：信号最近流水与死信只读快照
		Skills:              &skillsAdmin{w: w},                                                                                                                                             // D202/D203：技能管理面（清单来自 skillfs.Catalog，安装走 skillfs.Installer）
		Characters:          charView.snapshot,                                                                                                                                              // §5.17：角色卡清单只读快照（动作经 /character 命令通道）
		PreviewPrompts:      w.previewPrompts,                                                                                                                                               // D144：人格组合预览（当前表单 → 最终 system 文本）
		ApplyPromptTemplate: w.applyPromptTemplate,                                                                                                                                          // D154：人格模板窄写回（遮罩「默认模板」页签保存）
		Voice:               w.voiceSlot(),                                                                                                                                                  // D179：空输入时右钮 = 录音键（录→转写→回填，不自动发送）；识别未配置则为 nil（右钮保持发送）
		PreviewVoice:        w.previewVoice,                                                                                                                                                 // D179：设置窗「语音」页试听
		Blobs:               w.blobs,                                                                                                                                                        // D187：Ctrl+V 贴图直入附件库（nil = 禁用该入口）
		Storage:             blobAdmin{store: w.store, blobs: w.blobFS},                                                                                                                     // BLOBGC：设置窗「存储」页的占用与清理（扫全量会话，故装配在这一层）
		Version:             w.version,                                                                                                                                                      // 设置窗「关于」页的构建版本（-ldflags 注入；dev = 开发构建）
		Update:              w.updateManager(),                                                                                                                                              // UPDATE：关于页的「检查更新」（nil = 开关关掉或没有来源）
		BuildPlugins:        buildPluginNames(),                                                                                                                                             // 带插件的构建：关于页提示「更新会替换整个程序」
		Logs:                logReader{dir: logging.Dir(w.profileDir)},                                                                                                                      // 设置窗「日志」页：按天切分的那几个文件（D305）
	})
	// D141：`ui.welcomed` 缺失 → 启动后自动开一次欢迎窗；完成或显式关闭即置位。
	// D263 起 welcomed 缺位的 gui 启动已由装配前向导接管（跳过也置位），这里只剩
	// 置位失败等兜底情形——宁可多弹一次，不让用户无引导地面对空配置。
	if !w.cfg.UI.Welcomed {
		ui.OpenWelcome()
	}
	return ui
}

// setPlaceholder 占位文字热更（D279）：换槽即下一帧换字。
func (w *wiring) setPlaceholder(text string) {
	if gui, ok := w.ui.(*uigui.UI); ok {
		gui.SetPlaceholder(text)
	}
}

// guiActivity 向 Gio 提供全实例活动投影（MA3c）：执行槽表（焦点/运行中/完成计数）
// 加上确认中转的每会话挂起确认数。可跨 goroutine 调用；sessHostPtr 原子取，
// ctlConfirms 在 UI 启动前由 ensureCtlRuntime 建好且此后不再改动。
func (w *wiring) guiActivity() uigui.ActivitySnapshot {
	var snap uigui.ActivitySnapshot
	if h := w.sessHostPtr.Load(); h != nil {
		focus, acts := h.activities()
		snap.Focus = focus
		for _, a := range acts {
			snap.Sessions = append(snap.Sessions, uigui.SessionActivity{
				ID: a.ID, Busy: a.Busy, Done: a.Done,
			})
		}
	}
	if b := w.ctlConfirms; b != nil {
		for id, n := range b.PendingBySession() {
			if n <= 0 {
				continue
			}
			found := false
			for i := range snap.Sessions {
				if snap.Sessions[i].ID == id {
					snap.Sessions[i].Pending = n
					found = true
					break
				}
			}
			if !found {
				snap.Sessions = append(snap.Sessions, uigui.SessionActivity{ID: id, Pending: n})
			}
		}
	}
	sort.Slice(snap.Sessions, func(i, j int) bool {
		return snap.Sessions[i].ID < snap.Sessions[j].ID
	})
	return snap
}
