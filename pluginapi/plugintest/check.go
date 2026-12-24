// check.go 清单/面自检 helper：让插件作者在启用之前发现声明与实现不一致（PLGDX）。
//
// 这里只做作者侧自检，不是宿主校验的替代：宿主仍会在启动期按自己的规则拒载并报因。
// 本包只依赖标准库与 pluginapi，所以规则按契约词表镜像一份；错误文案用英文，
// 因为本包不引 i18n 文案表（面向插件作者的测试工具输出）。

package plugintest

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/Tonyjh07/Aquarius/pluginapi"
)

// knownProvides 供给面词表（与宿主 tierone 校验表同口径）。
var knownProvides = []string{
	"llm", "tool", "memory", "ingest", "output",
	"transcribe", "synthesize", "secrets", "command", "view", "settings",
	"input", "prompt",
}

// knownInbound 入站通道词表。
var knownInbound = []string{"inject", "signal"}

// CheckManifest 自检清单：名字、API 版本、Provides/Inbound 词表、版本号与依赖声明。
// 返回 nil = 通过；否则错误消息逐条列出问题（多条以 "; " 连接）。
func CheckManifest(m pluginapi.Manifest) error {
	var errs []string
	if err := checkPluginName(m.Name); err != nil {
		errs = append(errs, err.Error())
	}
	if m.API != pluginapi.APIVersion {
		errs = append(errs, fmt.Sprintf("API=%d; host contract API is %d", m.API, pluginapi.APIVersion))
	}
	seenPort := make(map[string]bool, len(m.Provides))
	for _, p := range m.Provides {
		if !contains(knownProvides, p) {
			errs = append(errs, fmt.Sprintf("unknown provides face %q", p))
			continue
		}
		if seenPort[p] {
			errs = append(errs, fmt.Sprintf("duplicate provides face %q", p))
		}
		seenPort[p] = true
	}
	seenCh := make(map[string]bool, len(m.Inbound))
	for _, ch := range m.Inbound {
		if !contains(knownInbound, ch) {
			errs = append(errs, fmt.Sprintf("unknown inbound channel %q", ch))
			continue
		}
		if seenCh[ch] {
			errs = append(errs, fmt.Sprintf("duplicate inbound channel %q", ch))
		}
		seenCh[ch] = true
	}
	if m.Version != "" && !validSemver(m.Version) {
		errs = append(errs, fmt.Sprintf("Version=%q is not valid semver (MAJOR.MINOR.PATCH)", m.Version))
	}
	seenDep := make(map[string]bool, len(m.Depends))
	for _, dep := range m.Depends {
		if err := checkPluginName(dep.Name); err != nil {
			errs = append(errs, "Depends: "+err.Error())
		} else if dep.Name == m.Name {
			errs = append(errs, "Depends cannot reference the plugin itself")
		}
		if dep.MinVersion != "" && !validSemver(dep.MinVersion) {
			errs = append(errs, fmt.Sprintf("Depends[%s].MinVersion=%q is not valid semver", dep.Name, dep.MinVersion))
		}
		if dep.Name != "" {
			if seenDep[dep.Name] {
				errs = append(errs, fmt.Sprintf("duplicate Depends entry %q", dep.Name))
			}
			seenDep[dep.Name] = true
		}
	}
	return joinErrors(errs)
}

// CheckFaces 自检动态插件（Tier-3）的 FaceSet 与 Manifest.Provides 是否一致：
// Instance 必填、声明了的面必须赋值、赋了值的面必须声明（双向检查）。
func CheckFaces(m pluginapi.Manifest, fs pluginapi.FaceSet) error {
	var errs []string
	if fs.Instance == nil {
		errs = append(errs, "FaceSet.Instance must not be nil")
	}
	declared := make(map[string]bool, len(m.Provides))
	for _, p := range m.Provides {
		get, ok := faceAssigned(p)
		if !ok {
			errs = append(errs, fmt.Sprintf("unknown provides face %q", p))
			continue
		}
		declared[p] = true
		if !get(fs) {
			errs = append(errs, fmt.Sprintf("provides face %q declared but FaceSet field is nil", p))
		}
	}
	for _, p := range knownProvides {
		if declared[p] {
			continue
		}
		if get, _ := faceAssigned(p); get(fs) {
			errs = append(errs, fmt.Sprintf("FaceSet sets undeclared provides face %q", p))
		}
	}
	return joinErrors(errs)
}

// CheckProvides 自检编译期插件（Tier-1）的实例与 Manifest.Provides 是否一致：
// 声明了的面必须由实例实现、实现了的面必须声明。
func CheckProvides(m pluginapi.Manifest, inst pluginapi.Instance) error {
	if inst == nil {
		return errors.New("instance must not be nil")
	}
	var errs []string
	declared := make(map[string]bool, len(m.Provides))
	for _, p := range m.Provides {
		ok, known := implementsFace(inst, p)
		if !known {
			errs = append(errs, fmt.Sprintf("unknown provides face %q", p))
			continue
		}
		declared[p] = true
		if !ok {
			errs = append(errs, fmt.Sprintf("provides face %q declared but instance does not implement it", p))
		}
	}
	for _, p := range knownProvides {
		if declared[p] {
			continue
		}
		if ok, _ := implementsFace(inst, p); ok {
			errs = append(errs, fmt.Sprintf("instance implements provides face %q but manifest does not declare it", p))
		}
	}
	return joinErrors(errs)
}

// faceAssigned 一个供给面在 FaceSet 上对应的字段是否有值。
func faceAssigned(port string) (func(pluginapi.FaceSet) bool, bool) {
	switch port {
	case "llm":
		return func(fs pluginapi.FaceSet) bool { return fs.LLM != nil }, true
	case "tool":
		return func(fs pluginapi.FaceSet) bool { return fs.Tool != nil }, true
	case "memory":
		return func(fs pluginapi.FaceSet) bool { return fs.Memory != nil }, true
	case "ingest":
		return func(fs pluginapi.FaceSet) bool { return fs.Ingest != nil }, true
	case "output":
		return func(fs pluginapi.FaceSet) bool { return fs.Output != nil }, true
	case "transcribe":
		return func(fs pluginapi.FaceSet) bool { return fs.Transcribe != nil }, true
	case "synthesize":
		return func(fs pluginapi.FaceSet) bool { return fs.Synthesize != nil }, true
	case "secrets":
		return func(fs pluginapi.FaceSet) bool { return fs.Secrets != nil }, true
	case "command":
		return func(fs pluginapi.FaceSet) bool { return fs.Command != nil }, true
	case "view":
		return func(fs pluginapi.FaceSet) bool { return fs.View != nil }, true
	case "settings":
		return func(fs pluginapi.FaceSet) bool { return fs.Settings != nil }, true
	case "input":
		return func(fs pluginapi.FaceSet) bool { return fs.Input != nil }, true
	case "prompt":
		return func(fs pluginapi.FaceSet) bool { return fs.Prompt != nil }, true
	}
	return nil, false
}

// implementsFace 实例是否实现了某个供给面的接口。
func implementsFace(inst pluginapi.Instance, port string) (bool, bool) {
	switch port {
	case "llm":
		_, ok := inst.(pluginapi.LanguageModel)
		return ok, true
	case "tool":
		_, ok := inst.(pluginapi.ToolProvider)
		return ok, true
	case "memory":
		_, ok := inst.(pluginapi.Memory)
		return ok, true
	case "ingest":
		_, ok := inst.(pluginapi.Ingestor)
		return ok, true
	case "output":
		_, ok := inst.(pluginapi.OutputAdapter)
		return ok, true
	case "transcribe":
		_, ok := inst.(pluginapi.Transcriber)
		return ok, true
	case "synthesize":
		_, ok := inst.(pluginapi.Synthesizer)
		return ok, true
	case "secrets":
		_, ok := inst.(pluginapi.SecretProvider)
		return ok, true
	case "command":
		_, ok := inst.(pluginapi.CommandProvider)
		return ok, true
	case "view":
		_, ok := inst.(pluginapi.ViewProvider)
		return ok, true
	case "settings":
		_, ok := inst.(pluginapi.SettingsSectionProvider)
		return ok, true
	case "input":
		_, ok := inst.(pluginapi.InputTransformer)
		return ok, true
	case "prompt":
		_, ok := inst.(pluginapi.PromptContributor)
		return ok, true
	}
	return false, false
}

// checkPluginName 与宿主同一套插件名规则：非空、不含冒号/空白/路径分隔符，不是 . 或 ..。
func checkPluginName(name string) error {
	if name == "" {
		return errors.New("plugin name is empty")
	}
	if strings.ContainsAny(name, ": \t") {
		return fmt.Errorf("plugin name %q must not contain ':' or whitespace", name)
	}
	if name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
		return fmt.Errorf("plugin name %q must not be a path component", name)
	}
	return nil
}

// validSemver 检查 MAJOR.MINOR.PATCH 三段非负整数（与宿主清单校验同口径）。
func validSemver(s string) bool {
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return false
	}
	for _, p := range parts {
		if p == "" {
			return false
		}
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return false
		}
		// Atoi 接受 "+1"/"-0" 这类形态：必须是纯数字。
		for _, c := range p {
			if c < '0' || c > '9' {
				return false
			}
		}
	}
	return true
}

func contains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

func joinErrors(errs []string) error {
	if len(errs) == 0 {
		return nil
	}
	return errors.New(strings.Join(errs, "; "))
}
