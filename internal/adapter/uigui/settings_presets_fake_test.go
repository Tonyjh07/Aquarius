package uigui

// 预设页测试（PRESET）的测试替身；页面行为测试在 settings_presets_test.go。

import "errors"

type fakePresetsAdmin struct {
	snap      PresetsSnapshot
	saved     []PresetSaveCall
	deleted   []string
	deleteRes PresetDeleteResult
	err       error
}

type PresetSaveCall struct {
	Name, UserName string
	Persona        []string
}

func (a *fakePresetsAdmin) Snapshot() PresetsSnapshot { return a.snap }

func (a *fakePresetsAdmin) Save(name, userName string, persona []string) error {
	a.saved = append(a.saved, PresetSaveCall{Name: name, UserName: userName, Persona: append([]string(nil), persona...)})
	return a.err
}

func (a *fakePresetsAdmin) Delete(name string) (PresetDeleteResult, error) {
	a.deleted = append(a.deleted, name)
	if a.err != nil {
		return PresetDeleteResult{}, a.err
	}
	return a.deleteRes, nil
}

var _ PresetsAdmin = (*fakePresetsAdmin)(nil)

var errPresetFake = errors.New("preset failed")
