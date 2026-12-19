package boot

// 人格与工作档位的装配（从 run 里抽出来的一段）：运行环境块、模块树、两个组合器、
// 以及默认工作档位与判据落位的校验。
//
// 为什么单独成文件：run 贴着函数行数上限（funcsize_test 有基线），而这段与「顺序骨架」
// 关系不大——它产出的四样东西后面才被用，抽出来之后 run 只剩调用与错误分支。

import (
	"github.com/Tonyjh07/Aquarius/internal/app"
	"github.com/Tonyjh07/Aquarius/internal/boot/logging"
)

// personaSetup 本段产物：两个组合器（Agent 兜底提示 / 会话 persona）与工作档位两值。
type personaSetup struct {
	agent, sess        *app.PersonaComposer
	presets            *livePresets
	modeTier, modeForm string
}

// buildPersona 构造人格组合器与档位。
//
// D144：模块树在这里展开一次——Agent 那份每请求用（兜底提示），会话那份在建会话时
// 展开（@env.date 取当天）。
//
// HOST-1：宿主自述是内置模块 `@host`（默认人格引用它，用户自定义人格可引用或忽略）。
// 只写「这条构建里为真」的：写错比不写更糟，模型据此决定用图还是用文字、把结果塞气泡
// 还是写文件。渲染能力一栏按界面形态给（公式与图只在 GUI 里出像素）。
//
// MODE-1：默认档与判据形态在**建会话**时就定下——`@mode` 组里挂不挂三档判据由它决定
// （inline 只留共同前言），所以必须赶在组合器之前；词表外启动报错。
func (w *wiring) buildPersona() (personaSetup, error) {
	// D37：运行环境块（随 config 快照进 persona）——平台、终端形态与 TERM、特权沙盒目录。
	runtimeEnv := w.runtimeEnv()
	spec := w.cfg.promptSpec()
	spec.Host = w.hostFacts()
	spec.Host.HelpTool = true // HelpTool：host_help 已注册，末行指向它（HOST-2）
	modeTier, err := w.cfg.promptMode()
	if err != nil {
		return personaSetup{}, err
	}
	modeForm, err := w.cfg.promptModeForm()
	if err != nil {
		return personaSetup{}, err
	}
	spec.ModeForm = modeForm
	agent := app.NewPersonaComposer(spec, runtimeEnv, nil)
	sess := app.NewPersonaComposer(spec, runtimeEnv, systemClock{}.Now)
	if _, missing := agent.Compose(); len(missing) > 0 {
		w.log.Warn(logging.Boot, "log.boot.persona_missing", "log.act.skip_missing",
			"missing", missing)
	}
	// PRESET：预设名先校验（@ 开头的名字在启动期就报错），再建展开目录。
	if _, err := w.cfg.presetNames(); err != nil {
		return personaSetup{}, err
	}
	cat := newPresetCatalog(spec, runtimeEnv, w.cfg.Prompts.Presets)
	presets := newLivePresets(cat, w.saveSessionPreset)
	w.presetLive = presets
	return personaSetup{agent: agent, sess: sess, presets: presets, modeTier: modeTier, modeForm: modeForm}, nil
}
