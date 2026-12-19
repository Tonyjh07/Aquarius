//go:build !nogui

package boot

// 欢迎 / 首次运行引导的装配根侧测试（D141）：密钥可解析性判定矩阵（含「明文不阻断」
// 与「探测不打明文警告」）、数据面（快照 / Apply 覆盖首条 / MarkWelcomed / 连通性测试）、
// 装配前启动流三结局（取消 / 继续启动 / 仍不完整报因）、教程文案与真实命令清单对照。
// 一律假宿主 + 假 server，禁真实网络、禁真开窗。

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/adapter/uigui"
	"github.com/Tonyjh07/Aquarius/internal/app"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/common/legal"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// readCfgMap 读回 config 原文（无关键保留/清点用）。
func readCfgMap(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读 %s: %v", path, err)
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("解析 %s: %v", path, err)
	}
	return m
}

// TestAPIKeyGapMatrix D141 判定矩阵：引用可解析/缺失、空值回落默认引用、明文不报、
// 引用缺变量名；探测**不打印明文警告**（警告只由 resolveAPIKey 真实路径发一次，
// 对照见 TestSetupWizardPlaintextNotBlocked）。
func TestAPIKeyGapMatrix(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name    string
		ref     string
		env     string
		envVal  string
		wantGap bool
	}{
		{"引用可解析", "secret:KA", "KA", "k", false},
		{"引用缺失", "secret:KA", "KA", "", true},
		{"空值回落默认引用缺失", "", "DEEPSEEK_API_KEY", "", true},
		{"空值回落默认引用可解析", "", "DEEPSEEK_API_KEY", "k", false},
		{"明文不阻断", "sk-plain", "", "", false},
		{"引用缺变量名", "secret:", "", "", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if c.env != "" {
				t.Setenv(c.env, c.envVal)
			}
			gap := apiKeyGap(ctx, providerConfig{Name: "p", Keys: []keyConfig{{APIKey: c.ref}}}, testSecrets(t))
			if (gap != "") != c.wantGap {
				t.Fatalf("gap = %q, wantGap = %v", gap, c.wantGap)
			}
		})
	}
}

// TestMissingKeysCoversFallback D141：primary 与 fallback[] 逐条探测——降级目标缺密钥
// 同样阻断（否则降级时才炸，D110 修订③「提前建客户端」同规则）。
func TestMissingKeysCoversFallback(t *testing.T) {
	ctx := context.Background()
	t.Setenv("KA", "k")
	t.Setenv("KB", "")
	m := &modelConfig{
		Providers: []providerConfig{
			{Name: "a", BaseURL: "http://a/v1", Keys: []keyConfig{{APIKey: "secret:KA"}}, Models: []modelEntry{{Name: "m1"}}},
			{Name: "b", BaseURL: "http://b/v1", Keys: []keyConfig{{APIKey: "secret:KB"}}, Models: []modelEntry{{Name: "mb"}}},
		},
		Primary:  "a",
		Fallback: []fallbackEntry{{Provider: "b"}},
	}
	got := missingKeys(ctx, m, testSecrets(t))
	if len(got) != 1 || !strings.Contains(got[0], `provider "b"`) {
		t.Fatalf("缺失清单 = %+v, want 仅 provider b", got)
	}
	m.Fallback = nil
	if got := missingKeys(ctx, m, testSecrets(t)); len(got) != 0 {
		t.Fatalf("无 fallback 时不应报: %+v", got)
	}
}

// TestWelcomeManagerSnapshot 快照：primary provider 三项 + `ui.welcomed`；密钥永不入快照；
// 读失败/无 provider = 零值（不阻断开窗）。
func TestWelcomeManagerSnapshot(t *testing.T) {
	cfgPath, cfg := writeProvidersConfig(t)
	m := &welcomeManager{cfgPath: cfgPath, secrets: testSecrets(t), hotkey: "Ctrl+B"}
	snap := m.Snapshot()
	if snap.Provider != "a" || snap.BaseURL != "http://a/v1" || snap.Models != "m1" {
		t.Fatalf("快照 = %+v", snap)
	}
	if snap.Welcomed || snap.Hotkey != "Ctrl+B" {
		t.Fatalf("标记/快捷键 = %+v", snap)
	}
	if strings.Contains(fmt.Sprintf("%+v", snap), "secret:") || strings.Contains(fmt.Sprintf("%+v", snap), "KA") {
		t.Fatalf("密钥引用不得进快照（D35）: %+v", snap)
	}
	if _, err := os.Stat(cfgPath); err != nil {
		t.Fatal(err)
	}
	_ = cfg
	if got := (&welcomeManager{cfgPath: "missing.json", secrets: testSecrets(t)}).Snapshot(); got.Provider != "" {
		t.Fatalf("缺失文件快照应为零值: %+v", got)
	}
}

// TestWelcomeManagerIssues 末页检查（D278）：现探、现成句——语言取**问的那一刻**，
// 于是第 1 页切过语言之后给的就是新语言（早先这段句子在开窗之前拼好，切语言也不变，
// 还会在第 1 页就红一段）。密钥可用时为空。
func TestWelcomeManagerIssues(t *testing.T) {
	defer i18n.Use(i18n.SelectionZh)
	i18n.Use(i18n.SelectionZh)
	cfgPath, _ := writeProvidersConfig(t) // 两条 provider 分别引用 secret:KA / secret:KB
	t.Setenv("KA", "")
	t.Setenv("KB", "")
	m := &welcomeManager{cfgPath: cfgPath, secrets: testSecrets(t)}

	zh := m.Issues()
	if len(zh) != 2 {
		t.Fatalf("两条 provider 都缺密钥，应有 2 条: %+v", zh)
	}
	if !strings.Contains(zh[0], i18n.Tf("cmd.welcome.key.fetch_failed", "provider", strconv.Quote("a"), "err", "")) {
		t.Fatalf("中文句子应指名 provider 与原因: %q", zh[0])
	}

	i18n.Use(i18n.SelectionEn)
	en := m.Issues()
	if len(en) != 2 || !strings.Contains(en[0], "could not be resolved") {
		t.Fatalf("切到英文后应给英文句子: %+v", en)
	}
	if en[0] == zh[0] {
		t.Fatalf("切到英文后句子应跟着变（早先这句在开窗之前就定死了）: %q", en[0])
	}

	i18n.Use(i18n.SelectionZh)
	t.Setenv("KA", "k")
	t.Setenv("KB", "k")
	if got := m.Issues(); len(got) != 0 {
		t.Fatalf("密钥可用时应为空: %+v", got)
	}
}

// TestWelcomeManagerApply 写回（D141）：覆盖 `providers[0]` 三项 + primary + `ui.welcomed`；
// 无关键（tokenizer / 自定义键）按原条目保留；`model.name` 不在新 models 内 ⇒ 改写为
// models[0]（否则旧模型名发给新端点）。密钥规则见 D161：填的明文入库、config 只留引用。
func TestWelcomeManagerApply(t *testing.T) {
	cfgPath, _ := writeProvidersConfig(t)
	ch, bin := testChain(t, nil)
	stores := 0
	m := &welcomeManager{cfgPath: cfgPath, secrets: ch, bin: bin, stderr: io.Discard, onStore: func() { stores++ }}
	err := m.Apply(uigui.WelcomePatch{
		Provider: "myapi", BaseURL: "http://my/v1", APIKey: "sk-plain", Models: "mm1, mm2",
	})
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if stores != 1 {
		t.Fatalf("onStore 调用 = %d, want 1（填入明文写进密钥库；D163）", stores)
	}
	generic := readCfgMap(t, cfgPath)
	model := generic["model"].(map[string]any)
	providers := model["providers"].([]any)
	if len(providers) != 2 {
		t.Fatalf("providers 数 = %d, want 2（只覆盖首条，第二条原样保留）", len(providers))
	}
	first := providers[0].(map[string]any)
	if first["name"] != "myapi" || first["base_url"] != "http://my/v1" {
		t.Fatalf("providers[0] = %+v", first)
	}
	// D161：明文已被改写成 `secret:<名>`（沿用原引用名，引用不 churn），值落在库内；
	// config 里搜不到明文。
	if got := firstKeyRef(first); got != "secret:KA" {
		t.Fatalf("api_key 应改写为引用: %+v", first)
	}
	if got, _ := bin.Get(context.Background(), "KA"); got != "sk-plain" {
		t.Fatalf("明文应已入库原引用名槽位: %q", got)
	}
	if raw, _ := os.ReadFile(cfgPath); strings.Contains(string(raw), "sk-plain") {
		t.Fatalf("config 里不该再出现明文密钥")
	}
	if fmt.Sprint(modelNames(first)) != "[mm1 mm2]" {
		t.Fatalf("models = %v", first["models"])
	}
	if first["tokenizer"] != "" || first["custom_hint"] != "keep-me" {
		t.Fatalf("无关键应保留: %+v", first)
	}
	if model["primary"] != "myapi" {
		t.Fatalf("primary = %v", model["primary"])
	}
	if model["name"] != "mm1" {
		t.Fatalf("model.name 应改写为新 models[0]: %v", model["name"])
	}
	if ui := generic["ui"].(map[string]any); ui["welcomed"] != true {
		t.Fatalf("ui.welcomed 应置位: %v", ui)
	}
	if second := providers[1].(map[string]any); second["name"] != "b" || firstKeyRef(second) != "secret:KB" {
		t.Fatalf("第二条应原样保留: %+v", second)
	}
}

// firstKeyRef / modelNames 读泛键写回后的 provider 条目（D173 形状：keys[] / models[]）。
func firstKeyRef(p map[string]any) string {
	keys, _ := p["keys"].([]any)
	if len(keys) == 0 {
		return ""
	}
	km, _ := keys[0].(map[string]any)
	s, _ := km["api_key"].(string)
	return s
}

func modelNames(p map[string]any) []string {
	list, _ := p["models"].([]any)
	out := make([]string, 0, len(list))
	for _, mv := range list {
		if m, ok := mv.(map[string]any); ok {
			if n, _ := m["name"].(string); n != "" {
				out = append(out, n)
			}
		}
	}
	return out
}

// TestWelcomeManagerApplyKeepsKeyOnEmpty D141：api_key 留空 = 保持原值（只写不回显）——
// 首条原引用不被清掉。
func TestWelcomeManagerApplyKeepsKeyOnEmpty(t *testing.T) {
	cfgPath, _ := writeProvidersConfig(t)
	m := &welcomeManager{cfgPath: cfgPath, secrets: testSecrets(t), stderr: io.Discard}
	if err := m.Apply(uigui.WelcomePatch{Provider: "a", BaseURL: "http://a/v2", Models: "m1"}); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	first := readCfgMap(t, cfgPath)["model"].(map[string]any)["providers"].([]any)[0].(map[string]any)
	if got := firstKeyRef(first); got != "secret:KA" {
		t.Fatalf("留空应保持原引用: %+v", first)
	}
	if first["base_url"] != "http://a/v2" {
		t.Fatalf("base_url 应更新: %+v", first)
	}
}

// TestWelcomeManagerApplyDropsDanglingFallback D141：providers[0] 改名后，旧名留在
// fallback 内即成悬挂引用（启动 normalize 会 fail-fast）——写回时清理。
func TestWelcomeManagerApplyDropsDanglingFallback(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	cfg := `{"model":{"providers":[
	  {"name":"a","base_url":"http://a/v1","keys":[{"api_key":"secret:KA"}],"models":[{"name":"m1"}]},
	  {"name":"b","base_url":"http://b/v1","keys":[{"api_key":"secret:KB"}],"models":[{"name":"mb"}]}],
	  "primary":"b","fallback":[{"provider":"a"}],"name":"mb"},"ui":{"kind":"repl"}}`
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	m := &welcomeManager{cfgPath: cfgPath, secrets: testSecrets(t), stderr: io.Discard}
	if err := m.Apply(uigui.WelcomePatch{Provider: "a2", BaseURL: "http://a2/v1", Models: "m1"}); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	generic := readCfgMap(t, cfgPath)
	model := generic["model"].(map[string]any)
	if model["primary"] != "a2" {
		t.Fatalf("primary = %v", model["primary"])
	}
	if fb, _ := model["fallback"].([]any); len(fb) != 0 {
		t.Fatalf("改名的悬挂 fallback 应清理: %v", fb)
	}
	// 结果必须能通过启动校验（normalize 是 fail-fast 的守门人）。
	var typed fileConfig
	data, _ := os.ReadFile(cfgPath)
	if err := json.Unmarshal(data, &typed); err != nil {
		t.Fatal(err)
	}
	if err := typed.Model.normalize(); err != nil {
		t.Fatalf("写回结果应能通过 normalize: %v", err)
	}
}

// TestWelcomeManagerApplyValidation 校验矩阵：三类必填项缺失即报因、不写入磁盘。
func TestWelcomeManagerApplyValidation(t *testing.T) {
	cfgPath, cfg := writeProvidersConfig(t)
	m := &welcomeManager{cfgPath: cfgPath, secrets: testSecrets(t), stderr: io.Discard}
	cases := []struct {
		name string
		p    uigui.WelcomePatch
		want string
	}{
		{"名字空", uigui.WelcomePatch{BaseURL: "http://x/v1", Models: "m"}, "名字"},
		{"base_url 空", uigui.WelcomePatch{Provider: "x", Models: "m"}, "base_url"},
		{"models 空", uigui.WelcomePatch{Provider: "x", BaseURL: "http://x/v1"}, "模型名"},
	}
	for _, c := range cases {
		if err := m.Apply(c.p); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%s: err = %v, want 含 %q", c.name, err, c.want)
		}
	}
	if got, _ := os.ReadFile(cfgPath); string(got) != cfg {
		t.Fatal("校验失败不得写盘")
	}
}

// TestWelcomeManagerMarkWelcomed 仅置标记：其余 ui 键（kind 等）保留。
func TestWelcomeManagerMarkWelcomed(t *testing.T) {
	cfgPath, _ := writeProvidersConfig(t)
	m := &welcomeManager{cfgPath: cfgPath, secrets: testSecrets(t), stderr: io.Discard}
	if err := m.MarkWelcomed(); err != nil {
		t.Fatalf("MarkWelcomed: %v", err)
	}
	ui := readCfgMap(t, cfgPath)["ui"].(map[string]any)
	if ui["welcomed"] != true || ui["kind"] != "repl" {
		t.Fatalf("ui 段 = %v", ui)
	}
}

// TestWelcomeManagerTest 连通性测试：patch 自建一次性 client 拉 /models（假 server）；
// 密钥留空 = 取 config 内 providers[0] 原值；失败路径报因。
func TestWelcomeManagerTest(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/models" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"data":[{"id":"m1"}]}`))
	}))
	t.Cleanup(srv.Close)

	cfgPath, _ := writeProvidersConfig(t)
	t.Setenv("KA", "k")
	m := &welcomeManager{cfgPath: cfgPath, secrets: testSecrets(t), stderr: io.Discard}
	if err := m.Test(uigui.WelcomePatch{Provider: "a", BaseURL: srv.URL, Models: "m1"}); err != nil {
		t.Fatalf("Test: %v", err)
	}
	t.Setenv("NOPE", "")
	if err := m.Test(uigui.WelcomePatch{Provider: "x", BaseURL: srv.URL, APIKey: "secret:NOPE", Models: "m"}); err == nil {
		t.Fatal("密钥环境变量缺失应报因")
	}
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(bad.Close)
	if err := m.Test(uigui.WelcomePatch{Provider: "x", BaseURL: bad.URL, APIKey: "sk-x", Models: "m"}); err == nil {
		t.Fatal("401 应报错")
	}
}

// TestSetupWizardContinuesAfterDone D141 启动流②（真首跑路径）：profile 配置**不存在**
// ⇒ 写模板（ui.kind=gui）→ 模型密钥引用取不到 ⇒ 开向导窗（此处换假宿主）→ 用户填好保存
// ⇒ **重新读配置、同进程继续启动**。判据 = 内核真的走起来了（repl 启动提示出现）且
// 「已生成配置」只报一次（重跑 bootstrap 不得重复报，firstRun 每次重算）。
// 假宿主写回 repl 形态，是为了在门禁里不真开 GUI 窗（真实向导改的是 gui profile 的 provider 段）。
func TestSetupWizardContinuesAfterDone(t *testing.T) {
	srv, _ := scriptServer(t, []string{"好的"})
	dir := t.TempDir() // 空目录 = 真首跑
	t.Setenv("DEEPSEEK_API_KEY", "")
	t.Setenv("AQ_KEY", "k")
	profCfg := filepath.Join(dir, "profiles", "default", "config.json")
	calls := 0
	defer swapSetupWindowRunner(func(req uigui.SetupRequest) (uigui.SetupOutcome, error) {
		calls++
		// 首跑路径的次序事实：模板已写入磁盘（写模板先于开窗），问题清单指名默认环境变量。
		if got, err := os.ReadFile(profCfg); err != nil || !strings.Contains(string(got), `"kind": "gui"`) ||
			!strings.Contains(string(got), "secret:DEEPSEEK_API_KEY") {
			t.Errorf("向导窗应在模板写入磁盘之后打开: err=%v cfg=%s", err, got)
		}
		if req.Theme != "system" {
			t.Errorf("向导窗应带 ui.theme 档（模板 system）: %q", req.Theme)
		}
		if !req.NeedKey {
			t.Error("缺密钥时应标记 NeedKey（末页据此做启动前检查）")
		}
		cfg := fmt.Sprintf(`{"model":{"providers":[{"name":"openai","base_url":%q,"keys":[{"api_key":"secret:AQ_KEY"}],"models":[{"name":"m1"}]}],"name":"m1"},"ui":{"kind":"repl","welcomed":true}}`, srv.URL)
		if err := os.WriteFile(profCfg, []byte(cfg), 0o644); err != nil {
			t.Errorf("假宿主写回失败: %v", err)
		}
		if err := req.Mgr.SetConsent(legal.TermsVersion, legal.PrivacyVersion); err != nil {
			t.Errorf("假宿主写回同意失败: %v", err)
		}
		return uigui.SetupDone, nil
	})()
	var out, errBuf bytes.Buffer
	if code := run([]string{"-data", dir}, strings.NewReader(""), &out, &errBuf); code != 0 {
		t.Fatalf("code = %d, stderr = %s", code, errBuf.String())
	}
	if calls != 1 {
		t.Fatalf("向导窗调用 %d 次, want 1", calls)
	}
	if !strings.Contains(out.String(), i18n.T("cmd.boot.banner")) {
		t.Fatalf("保存后应继续启动（内核起来）: stdout = %q, stderr = %q", out.String(), errBuf.String())
	}
	written := i18n.Tf("boot.config_written",
		"path", filepath.Join(dir, "profiles", "default", "config.json"),
		"profile", "default",
		"pointer", filepath.Join(dir, "config.json"))
	if n := strings.Count(out.String(), written); n != 1 {
		t.Fatalf("「已生成配置」应只报一次（重跑 bootstrap 的 firstRun 需重算）: %d 次，stdout = %q", n, out.String())
	}
}

// TestWelcomeManagerSetConsent 只写两份文档各自的同意版本：其余 ui 键与 provider 原封不动
// （条款改版那次重过不能顺手把 provider 覆盖一遍），旧单版本键被清掉，非法版本拒写。
func TestWelcomeManagerSetConsent(t *testing.T) {
	cfgPath, _ := writeProvidersConfig(t)
	if err := persistConfig(cfgPath, func(generic map[string]any) {
		uiSec, _ := generic["ui"].(map[string]any)
		uiSec["consent_version"] = 1 // 旧单版本记录，应由新写入迁走
	}); err != nil {
		t.Fatalf("预置旧同意键: %v", err)
	}
	m := &welcomeManager{cfgPath: cfgPath, secrets: testSecrets(t), stderr: io.Discard}
	if err := m.SetConsent(legal.TermsVersion, legal.PrivacyVersion); err != nil {
		t.Fatalf("SetConsent: %v", err)
	}
	cfg := readCfgMap(t, cfgPath)
	ui := cfg["ui"].(map[string]any)
	if got, _ := ui["consent_terms"].(float64); int(got) != legal.TermsVersion {
		t.Fatalf("consent_terms = %v, want %d", ui["consent_terms"], legal.TermsVersion)
	}
	if got, _ := ui["consent_privacy"].(float64); int(got) != legal.PrivacyVersion {
		t.Fatalf("consent_privacy = %v, want %d", ui["consent_privacy"], legal.PrivacyVersion)
	}
	if _, ok := ui["consent_version"]; ok {
		t.Fatalf("旧单版本键应被删除: %v", ui)
	}
	if ui["kind"] != "repl" {
		t.Fatalf("其余 ui 键应保留: %v", ui)
	}
	provs := cfg["model"].(map[string]any)["providers"].([]any)
	if len(provs) != 2 {
		t.Fatalf("provider 不该被动过: %v", provs)
	}
	if name, _ := provs[0].(map[string]any)["name"].(string); name != "a" {
		t.Fatalf("providers[0] 被改写了: %v", provs[0])
	}
	if err := m.SetConsent(0, 0); err == nil {
		t.Fatal("非法版本应拒写")
	}
	if err := m.SetConsent(legal.TermsVersion, 0); err == nil {
		t.Fatal("隐私政策版本为 0 应拒写")
	}
}

// TestNeedsConsentPerDocument 两份文档各自比较：任一份落后就要重新同意，两份都落后也
// 只重过第 2 页；已同意版本高于当前（回退到旧二进制）不打扰。
func TestNeedsConsentPerDocument(t *testing.T) {
	cases := []struct {
		name           string
		terms, privacy int
		want           bool
	}{
		{"both current", legal.TermsVersion, legal.PrivacyVersion, false},
		{"only privacy behind", legal.TermsVersion, legal.PrivacyVersion - 1, true},
		{"only terms behind", legal.TermsVersion - 1, legal.PrivacyVersion, true},
		{"none agreed", 0, 0, true},
		{"ahead of current", legal.TermsVersion + 1, legal.PrivacyVersion + 1, false},
	}
	for _, c := range cases {
		w := &wiring{cfg: &fileConfig{}}
		w.cfg.UI.ConsentTerms, w.cfg.UI.ConsentPrivacy = c.terms, c.privacy
		if got := w.needsConsent(); got != c.want {
			t.Fatalf("%s: needsConsent = %v, want %v", c.name, got, c.want)
		}
	}
}

// TestLegacyConsentVersionReadsAsBothDocs 旧单版本同意键（consent_version）只在两份新键都缺
// 时按两份同版读取；新键已写时旧键不再参与比较（迁移后的混合态不把版本拉回去）。
func TestLegacyConsentVersionReadsAsBothDocs(t *testing.T) {
	dir := t.TempDir()
	legacy := filepath.Join(dir, "legacy.json")
	if err := os.WriteFile(legacy, []byte(`{"ui":{"kind":"repl","consent_version":1}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadConfig(legacy)
	if err != nil {
		t.Fatalf("loadConfig legacy: %v", err)
	}
	if terms, privacy := cfg.UI.consentVersions(); terms != 1 || privacy != 1 {
		t.Fatalf("旧单版本应读成两份同版: terms=%d privacy=%d", terms, privacy)
	}
	mixed := filepath.Join(dir, "mixed.json")
	if err := os.WriteFile(mixed, []byte(`{"ui":{"kind":"repl","consent_terms":1,"consent_privacy":2,"consent_version":1}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg2, err := loadConfig(mixed)
	if err != nil {
		t.Fatalf("loadConfig mixed: %v", err)
	}
	if terms, privacy := cfg2.UI.consentVersions(); terms != 1 || privacy != 2 {
		t.Fatalf("新键已写时旧键不该覆盖: terms=%d privacy=%d", terms, privacy)
	}
}

// TestWelcomeManagerApplyWritesConsent 首次引导保存时一并留痕（勾选 + 保存 = 同意这一版）。
func TestWelcomeManagerApplyWritesConsent(t *testing.T) {
	cfgPath, _ := writeProvidersConfig(t)
	m := &welcomeManager{cfgPath: cfgPath, secrets: testSecrets(t), stderr: io.Discard}
	if err := m.Apply(uigui.WelcomePatch{
		Provider: "openai", BaseURL: "http://127.0.0.1:1/v1", Models: "m1",
		ConsentTerms: legal.TermsVersion, ConsentPrivacy: legal.PrivacyVersion,
	}); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	ui := readCfgMap(t, cfgPath)["ui"].(map[string]any)
	if got, _ := ui["consent_terms"].(float64); int(got) != legal.TermsVersion {
		t.Fatalf("consent_terms = %v", ui["consent_terms"])
	}
	if got, _ := ui["consent_privacy"].(float64); int(got) != legal.PrivacyVersion {
		t.Fatalf("consent_privacy = %v", ui["consent_privacy"])
	}
	if ui["welcomed"] != true {
		t.Fatalf("welcomed 应同时置位: %v", ui)
	}
}

// TestSetupWizardRunsOnFirstRunEvenWithKey D210（用户实测故障的回归）：**首跑**即使
// 密钥已能从环境变量取到，也必须开装配前向导。
//
// 复现过的观感：模板里的引用是 `secret:DEEPSEEK_API_KEY`，用户恰好设了这个环境变量，
// 于是 `missingKeys` 为空、向导被跳过；可模板里 `ui.welcomed = false`，主窗起来后又自动
// 弹了应用内欢迎窗——**欢迎窗与主窗同屏**，用户不知道该跟哪个走，填进去的 key 也落在了
// 「应用内引导」这条较晚的路径上。
//
// 判据：① 密钥可用（不报缺）也照样调一次向导；② 跳过后 `welcomed` 置位（用户显式关闭 =
// 已看，D263）且**继续启动**（密钥可用，跳过不该替用户做退出的决定）；③ 主窗不再二次开窗
// ——由 `welcomed` 已置位保证。
func TestSetupWizardRunsOnFirstRunEvenWithKey(t *testing.T) {
	dir := t.TempDir()                          // 空目录 = 真首跑（bootstrap 会写模板）
	t.Setenv("DEEPSEEK_API_KEY", "sk-from-env") // 模板引用恰好解析得出来
	profCfg := filepath.Join(dir, "profiles", "default", "config.json")
	var reqs []uigui.SetupRequest
	defer swapSetupWindowRunner(func(req uigui.SetupRequest) (uigui.SetupOutcome, error) {
		reqs = append(reqs, req)
		return uigui.SetupCancelled, nil
	})()
	w := &wiring{stdout: io.Discard, stderr: io.Discard}
	if err := w.bootstrap(dir, "", "", ""); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	if !w.firstRun {
		t.Fatal("空目录 bootstrap 应标记首跑")
	}
	code, done := w.setupWizard(context.Background(), dir, "", "", "")
	if done || code != 0 {
		t.Fatalf("setupWizard = (%d, %v), want (0, false)——密钥可用时跳过应继续启动", code, done)
	}
	if len(reqs) != 1 {
		t.Fatalf("首跑应开一次向导窗（密钥可用也要确认），实际 %d 次", len(reqs))
	}
	if reqs[0].NeedKey {
		t.Fatal("密钥可用时不该标记 NeedKey")
	}
	cfg := readCfgMap(t, profCfg)
	if ui, _ := cfg["ui"].(map[string]any); ui["welcomed"] != true {
		t.Fatalf("跳过应置位 welcomed（显式关闭 = 已看）: %+v", ui)
	}
	if !w.cfg.UI.Welcomed {
		t.Fatal("内存态 welcomed 应同步置位（主窗不再自动弹应用内欢迎窗）")
	}
}

// TestSetupWizardSkippedWhenWelcomedAndKeyOK 日常启动不再打扰：welcomed 已置位且密钥
// 可用（= 已引导过、配置能用）时不开向导——向导只拦「缺密钥」与「welcomed 缺位」（D263）
// 两种情形。
//
// 直接调 setupWizard（不跑 run）：gui 形态的全量 run 会进真实事件循环，门禁里不能走。
func TestSetupWizardSkippedWhenWelcomedAndKeyOK(t *testing.T) {
	dir := t.TempDir()
	writeProfileLayout(t, dir, fmt.Sprintf(`{"model":{"providers":[{"name":"openai","base_url":"http://127.0.0.1:1/v1","keys":[{"api_key":"secret:AQ_KEY"}],"models":[{"name":"m1"}]}],"name":"m1"},"ui":{"kind":"gui","welcomed":true,"consent_terms":%d,"consent_privacy":%d}}`, legal.TermsVersion, legal.PrivacyVersion))
	t.Setenv("AQ_KEY", "k")
	calls := 0
	defer swapSetupWindowRunner(func(uigui.SetupRequest) (uigui.SetupOutcome, error) {
		calls++
		return uigui.SetupCancelled, nil
	})()
	w := &wiring{stdout: io.Discard, stderr: io.Discard}
	if err := w.bootstrap(dir, "", "", ""); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	if w.firstRun {
		t.Fatal("该 profile 不是首跑（配置已存在）")
	}
	code, done := w.setupWizard(context.Background(), dir, "", "", "")
	if done || code != 0 {
		t.Fatalf("setupWizard = (%d, %v), want (0, false)", code, done)
	}
	if calls != 0 {
		t.Fatalf("已引导过且密钥可用时不应开向导窗，实际 %d 次", calls)
	}
}

// TestSetupWizardRunsWhenWelcomedMissing D263（v0.3.0 实测双窗的回归）：上次跳过退出后
// `welcomed` 仍缺位、密钥可用、非首跑——装配前向导必须再接管一次，而不是放行到主窗、
// 让应用内欢迎窗与主窗同屏。`firstRun` 只说明「配置文件刚生成」，跨启动存活的引导标记
// 只有 `ui.welcomed`。假宿主这次交回 Done 且不写盘，顺带钉住「Done ⇒ 已引导」的收口。
func TestSetupWizardRunsWhenWelcomedMissing(t *testing.T) {
	dir := t.TempDir()
	writeProfileLayout(t, dir, `{"model":{"providers":[{"name":"openai","base_url":"http://127.0.0.1:1/v1","keys":[{"api_key":"secret:AQ_KEY"}],"models":[{"name":"m1"}]}],"name":"m1"},"ui":{"kind":"gui"}}`)
	t.Setenv("AQ_KEY", "k")
	profCfg := filepath.Join(dir, "profiles", "default", "config.json")
	calls := 0
	defer swapSetupWindowRunner(func(req uigui.SetupRequest) (uigui.SetupOutcome, error) {
		calls++
		// 真实宿主保存时会连同同意一起写入磁盘；假宿主也要留下这条记录，否则装配根的
		// 兜底检查会按「未同意」拦下（D278 决策 2）。
		if err := req.Mgr.SetConsent(legal.TermsVersion, legal.PrivacyVersion); err != nil {
			t.Errorf("写回同意失败: %v", err)
		}
		return uigui.SetupDone, nil
	})()
	w := &wiring{stdout: io.Discard, stderr: io.Discard}
	if err := w.bootstrap(dir, "", "", ""); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	if w.firstRun {
		t.Fatal("该 profile 不是首跑（配置已存在）")
	}
	code, done := w.setupWizard(context.Background(), dir, "", "", "")
	if done || code != 0 {
		t.Fatalf("setupWizard = (%d, %v), want (0, false)——完成后应继续启动", code, done)
	}
	if calls != 1 {
		t.Fatalf("welcomed 缺位时应再开一次向导窗，实际 %d 次", calls)
	}
	cfg := readCfgMap(t, profCfg)
	if ui, _ := cfg["ui"].(map[string]any); ui["welcomed"] != true {
		t.Fatalf("Done 应保证 welcomed 置位（装配根收口）: %+v", ui)
	}
}

// TestSetupWizardSkipMissingKeyStillExits D263 的另一半：密钥取不到时跳过 = 程序起不来，
// 仍退出 0（可见报因见 welcome_windows_test.go 的消息框断言），且不得置位 welcomed——
// 下次启动再引导一次。
func TestSetupWizardSkipMissingKeyStillExits(t *testing.T) {
	dir := t.TempDir()
	writeProfileLayout(t, dir, `{"model":{"providers":[{"name":"openai","base_url":"http://127.0.0.1:1/v1","keys":[{"api_key":"secret:AQ_MISSING"}],"models":[{"name":"m1"}]}],"name":"m1"},"ui":{"kind":"gui"}}`)
	t.Setenv("AQ_MISSING", "")
	profCfg := filepath.Join(dir, "profiles", "default", "config.json")
	defer swapSetupWindowRunner(func(uigui.SetupRequest) (uigui.SetupOutcome, error) {
		return uigui.SetupCancelled, nil
	})()
	var errBuf bytes.Buffer
	w := &wiring{stdout: io.Discard, stderr: &errBuf}
	if err := w.bootstrap(dir, "", "", ""); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	code, done := w.setupWizard(context.Background(), dir, "", "", "")
	if !done || code != 0 {
		t.Fatalf("setupWizard = (%d, %v), want (0, true)", code, done)
	}
	if !strings.Contains(errBuf.String(), "AQ_MISSING") {
		t.Fatalf("stderr 应指名缺失的环境变量: %q", errBuf.String())
	}
	cfg := readCfgMap(t, profCfg)
	if ui, _ := cfg["ui"].(map[string]any); ui["welcomed"] == true {
		t.Fatalf("密钥缺失的跳过不得置位 welcomed: %+v", ui)
	}
}

// 取不到的引用）⇒ 只尝试一次、启动仍失败（退出 1）——不循环弹窗。
//
// D278 决策 3 之后报因换了出口：`still_incomplete` 那道闸删了（否则第 3 页的「稍后配置」
// 会在最后一步被一句「配置仍不完整」挡住），真缺密钥时由装配期 `buildClient` 报同一条
// 事实——同样指名是哪个 provider、哪个环境变量。
// TestSetupWizardDoneWithoutKeyStartsAtAssembly 缺密钥不再是启动期 fatal（D278 决策 3
// 的延伸）：provider 配置保留、装配出带报因的占位，主窗照常进，发消息时才指出该设哪个
// 环境变量。原先这里断言「退出 1」，与向导页「稍后配置」的承诺相反。
func TestSetupWizardDoneWithoutKeyStartsAtAssembly(t *testing.T) {
	dir := t.TempDir()
	writeProfileLayout(t, dir, `{"model":{"providers":[{"name":"openai","base_url":"http://127.0.0.1:1/v1","keys":[{"api_key":"secret:AQ_MISSING"}],"models":[{"name":"m1"}]}],"name":"m1"},"ui":{"kind":"gui"}}`)
	t.Setenv("AQ_MISSING", "")
	w := &wiring{stdout: io.Discard, stderr: io.Discard}
	if err := w.bootstrap(dir, "", "", ""); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	if err := w.buildLLMs(); err != nil {
		t.Fatalf("缺密钥不该让装配失败: %v", err)
	}
	if w.primary == nil || w.primary.Name != "openai" {
		t.Fatalf("provider 配置应保留，得到 %+v", w.primary)
	}
	// 报因来自发消息那一刻：指名 provider 与取不到的那个引用（含环境变量名）。
	_, err := w.client.Generate(context.Background(), port.GenerateRequest{})
	if err == nil || !strings.Contains(err.Error(), "AQ_MISSING") {
		t.Fatalf("Generate 应报出缺失的引用: %v", err)
	}
}

// TestSetupWizardCancelledExitsZero D141 启动流①：已存在的配置缺密钥 + 用户取消 ⇒ 退出 0
// 并指出缺哪个 provider 的哪个环境变量（不再是 fatal 英文错误框）。
func TestSetupWizardCancelledExitsZero(t *testing.T) {
	dir := t.TempDir()
	writeProfileLayout(t, dir, `{"model":{"providers":[{"name":"openai","base_url":"http://127.0.0.1:1/v1","keys":[{"api_key":"secret:AQ_MISSING"}],"models":[{"name":"m1"}]}],"name":"m1"},"ui":{"kind":"gui"}}`)
	t.Setenv("AQ_MISSING", "")
	defer swapSetupWindowRunner(func(uigui.SetupRequest) (uigui.SetupOutcome, error) {
		return uigui.SetupCancelled, nil
	})()
	var out, errBuf bytes.Buffer
	if code := run([]string{"-data", dir}, strings.NewReader(""), &out, &errBuf); code != 0 {
		t.Fatalf("code = %d, want 0（stderr=%s）", code, errBuf.String())
	}
	if !strings.Contains(errBuf.String(), "AQ_MISSING") {
		t.Fatalf("应指名缺失的环境变量: %q", errBuf.String())
	}
}

// TestSetupWizardSkippedForREPL D141：tui/repl 不走向导窗——密钥缺失仍走内核装配期的
// fatal 报因（旧规则）。
func TestSetupWizardSkippedForREPL(t *testing.T) {
	dir := t.TempDir()
	writeProfileLayout(t, dir, `{"model":{"providers":[{"name":"openai","base_url":"http://127.0.0.1:1/v1","keys":[{"api_key":"secret:AQ_MISSING"}],"models":[{"name":"m1"}]}],"name":"m1"},"ui":{"kind":"repl"}}`)
	t.Setenv("AQ_MISSING", "")
	calls := 0
	defer swapSetupWindowRunner(func(uigui.SetupRequest) (uigui.SetupOutcome, error) {
		calls++
		return uigui.SetupCancelled, nil
	})()
	var out, errBuf bytes.Buffer
	if code := run([]string{"-data", dir}, strings.NewReader(""), &out, &errBuf); code != 1 {
		t.Fatalf("code = %d, want 1", code)
	}
	if calls != 0 {
		t.Fatalf("repl 形态不应开向导窗（调用 %d 次）", calls)
	}
	if !strings.Contains(errBuf.String(), "AQ_MISSING") {
		t.Fatalf("stderr = %q", errBuf.String())
	}
}

// TestSetupWizardPlaintextNotBlocked D141：明文密钥不阻断启动、不开向导窗；明文警告只在
// 真实构造路径（resolveAPIKey）发**一次**（探测不打警告——否则同一 provider 警告两遍）。
func TestSetupWizardPlaintextNotBlocked(t *testing.T) {
	srv, _ := scriptServer(t, []string{"好的"})
	dir := t.TempDir()
	writeProfileLayout(t, dir, fmt.Sprintf(`{"model":{"providers":[{"name":"p","base_url":%q,"keys":[{"api_key":"sk-plain"}],"models":[{"name":"m1"}]}],"name":"m1"},"ui":{"kind":"repl","welcomed":true}}`, srv.URL))
	calls := 0
	defer swapSetupWindowRunner(func(uigui.SetupRequest) (uigui.SetupOutcome, error) {
		calls++
		return uigui.SetupCancelled, nil
	})()
	var out, errBuf bytes.Buffer
	if code := run([]string{"-data", dir}, strings.NewReader(""), &out, &errBuf); code != 0 {
		t.Fatalf("code = %d, stderr = %s", code, errBuf.String())
	}
	if calls != 0 {
		t.Fatalf("明文密钥不应触发向导窗（调用 %d 次）", calls)
	}
	if n := strings.Count(errBuf.String(), i18n.Tf("cmd.secrets.warn.plaintext", "provider", strconv.Quote("p"))); n != 1 {
		t.Fatalf("明文警告应恰好一次（探测不得重复打）: %d 次，stderr = %q", n, errBuf.String())
	}
}

// TestWelcomeTutorialCommandsExist D141 对照测试：教程页展示的命令必须真实存在于内核
// 命令清单（单一事实源 = internal/app 的 commandCatalog）——命令改了没同步教程即失败。
func TestWelcomeTutorialCommandsExist(t *testing.T) {
	known := map[string]bool{}
	for _, ci := range app.CommandCatalog() {
		for _, n := range ci.Names {
			known["/"+n] = true
		}
	}
	if len(known) == 0 {
		t.Fatal("命令清单为空，对照无意义")
	}
	for _, c := range uigui.TutorialCommands() {
		name := strings.Fields(c[0])[0]
		if !known[name] {
			t.Errorf("教程页命令 %q 不在内核命令清单内（清单改了没同步教程）", name)
		}
	}
}

// TestSetupWizardSkipWithoutProviderStarts D278 决策 3：一条 provider 都没有时，页 3 的
// 「稍后配置」= 交回 Done 而不写 provider ⇒ 照常启动（可启动空态），welcomed 由装配根置位，
// 不再有 `still_incomplete` 那道 fatal。
func TestSetupWizardSkipWithoutProviderStarts(t *testing.T) {
	dir := t.TempDir()
	profCfg := filepath.Join(writeProfileLayout(t, dir, `{"model":{"providers":[]},"ui":{"kind":"gui"}}`), "config.json")
	defer swapSetupWindowRunner(func(req uigui.SetupRequest) (uigui.SetupOutcome, error) {
		// 用户在第 3 页按「稍后配置」，第 2 页的同意仍然写入磁盘（D278 决策 2/3）。
		if err := req.Mgr.SetConsent(legal.TermsVersion, legal.PrivacyVersion); err != nil {
			t.Errorf("写回同意失败: %v", err)
		}
		return uigui.SetupDone, nil
	})()
	w := &wiring{stdout: io.Discard, stderr: io.Discard}
	if err := w.bootstrap(dir, "", "", ""); err != nil {
		t.Fatalf("空 providers 不该让 bootstrap 失败: %v", err)
	}
	if p := w.cfg.Model.primaryProvider(); p != nil {
		t.Fatalf("空 providers 的 primary 应为 nil，得到 %+v", p)
	}
	code, done := w.setupWizard(context.Background(), dir, "", "", "")
	if done || code != 0 {
		t.Fatalf("setupWizard = (%d, %v), want (0, false)——跳过应继续启动", code, done)
	}
	cfg := readCfgMap(t, profCfg)
	if ui, _ := cfg["ui"].(map[string]any); ui["welcomed"] != true {
		t.Fatalf("Done 应收口置位 welcomed: %+v", ui)
	}
	if provs, _ := cfg["model"].(map[string]any)["providers"].([]any); len(provs) != 0 {
		t.Fatalf("跳过不该凭空写出一条 provider: %+v", provs)
	}
}

// TestBuildLLMsWithoutProvider 空态装配：不建客户端、不 fatal，占位 LLM 的两条方法都回
// 「还没有配置模型提供商」（D278 决策 3）。
func TestBuildLLMsWithoutProvider(t *testing.T) {
	w := &wiring{stderr: io.Discard, cfg: &fileConfig{}}
	if err := w.cfg.Model.normalize(); err != nil {
		t.Fatalf("normalize: %v", err)
	}
	if err := w.buildLLMs(); err != nil {
		t.Fatalf("空态装配不该失败: %v", err)
	}
	want := i18n.T("cmd.asm.err.no_provider")
	if _, err := w.client.Generate(context.Background(), port.GenerateRequest{}); err == nil ||
		err.Error() != want {
		t.Fatalf("Generate = %v, want %q", err, want)
	}
	if _, err := w.client.Models(context.Background()); err == nil || err.Error() != want {
		t.Fatalf("Models = %v, want %q", err, want)
	}
}
