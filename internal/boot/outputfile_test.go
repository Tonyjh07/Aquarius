package boot

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/adapter/outputfile"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
	"github.com/Tonyjh07/Aquarius/internal/port/uiapi"
)

// TestOutputsPresenterFileMirrorOnlyText 回答镜像走同一输出扇出：仅完成态 assistant
// 的正文分片落盘，思考/工具/历史回放/未完成态都不进；写失败只记日志，Emit 不失败且
// 内层仍收到事件。
func TestOutputsPresenterFileMirrorOnlyText(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	inner := &fakePresenter{}
	mirror := outputfile.New(dir, "mirror.md")
	var logged []error
	p := &outputsPresenter{
		inner: inner,
		outs:  []port.OutputAdapter{mirror},
		log:   func(err error) { logged = append(logged, err) },
	}
	ce := port.CommittedEvent{
		Session: "C1",
		Message: conversation.Message{
			Role:    conversation.RoleAssistant,
			Outcome: conversation.OutcomeDone,
			Content: []conversation.Part{
				{Kind: conversation.PartText, Text: "visible answer"},
				{Kind: conversation.PartThinking, Text: "hidden thought"},
				{Kind: conversation.PartTool, Tool: &conversation.ToolPart{Name: "job_run", Args: []byte(`{"x":1}`)}},
			},
		},
	}
	ctx := context.Background()
	_ = p.Emit(ctx, port.DeltaEvent{})
	_ = p.Emit(ctx, ce)
	_ = p.Emit(ctx, port.HistoryEvent{Session: "C1", Message: ce.Message})
	_ = p.Emit(ctx, port.CommittedEvent{Session: "C1", Message: conversation.Message{
		Role: conversation.RoleAssistant, Outcome: conversation.OutcomeCancelled,
		Content: []conversation.Part{{Kind: conversation.PartText, Text: "cancelled"}},
	}})
	_ = p.Emit(ctx, port.CommittedEvent{Session: "C1", Message: conversation.Message{
		Role: conversation.RoleUser, Outcome: conversation.OutcomeDone,
		Content: []conversation.Part{{Kind: conversation.PartText, Text: "user line"}},
	}})
	raw, err := os.ReadFile(filepath.Join(dir, "mirror.md"))
	if err != nil {
		t.Fatalf("read mirror: %v", err)
	}
	text := string(raw)
	if !strings.Contains(text, "visible answer") {
		t.Fatalf("正文未写入: %q", text)
	}
	for _, banned := range []string{"hidden thought", "job_run", "cancelled", "user line"} {
		if strings.Contains(text, banned) {
			t.Fatalf("不应进镜像文件: %q (file=%q)", banned, text)
		}
	}
	if n := strings.Count(text, "## "); n != 1 {
		t.Fatalf("应只写一条回答，实际块数 = %d: %q", n, text)
	}
	if len(logged) != 0 {
		t.Fatalf("正常写入不应记日志: %v", logged)
	}

	// 写失败（路径是目录）：记一次日志、Emit 仍成功、内层照常收到事件。
	mirror.SetPath(dir)
	inner.events = nil
	if err := p.Emit(ctx, ce); err != nil {
		t.Fatalf("写失败不应让 Emit 失败: %v", err)
	}
	if len(inner.events) != 1 {
		t.Fatalf("内层事件数 = %d", len(inner.events))
	}
	if len(logged) != 1 || !strings.Contains(logged[0].Error(), dir) {
		t.Fatalf("写失败应记一条带路径日志: %v", logged)
	}
}

// TestApplyOutputFileHotSwitch 设置窗热生效路径：挂上 → 改道 → 清空停写，均由
// 同一个适配器完成且立即对后续回答生效。
func TestApplyOutputFileHotSwitch(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	inner := &fakePresenter{}
	w := &wiring{profileDir: dir}
	w.presenter = &outputsPresenter{inner: inner, log: func(error) {}}
	emit := func(text string) {
		t.Helper()
		if err := w.presenter.Emit(context.Background(), assistantCommit(text, conversation.OutcomeDone)); err != nil {
			t.Fatalf("emit %q: %v", text, err)
		}
	}

	w.applyOutputFile("a.md")
	emit("first")
	w.applyOutputFile("b.md")
	emit("second")
	w.applyOutputFile("")
	emit("third")

	aRaw, err := os.ReadFile(filepath.Join(dir, "a.md"))
	if err != nil {
		t.Fatalf("read a: %v", err)
	}
	if !strings.Contains(string(aRaw), "first") || strings.Contains(string(aRaw), "second") || strings.Contains(string(aRaw), "third") {
		t.Fatalf("a.md 内容 = %q", string(aRaw))
	}
	bRaw, err := os.ReadFile(filepath.Join(dir, "b.md"))
	if err != nil {
		t.Fatalf("read b: %v", err)
	}
	if !strings.Contains(string(bRaw), "second") || strings.Contains(string(bRaw), "third") {
		t.Fatalf("b.md 内容 = %q", string(bRaw))
	}
	// 清空后再启用：同一适配器重新挂上并继续追加到新路径。
	w.applyOutputFile("c.md")
	emit("fourth")
	cRaw, err := os.ReadFile(filepath.Join(dir, "c.md"))
	if err != nil || !strings.Contains(string(cRaw), "fourth") {
		t.Fatalf("c.md = %q, err = %v", string(cRaw), err)
	}
}

// TestOutputFilePersistAndValidate 设置写回：output.file 去空白后写入/读回，空串清空；
// 控制字符与指向已有目录的路径在写盘前拒收。
func TestOutputFilePersistAndValidate(t *testing.T) {
	t.Parallel()
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(cfgPath, []byte(defaultConfig), 0o644); err != nil {
		t.Fatalf("写模板: %v", err)
	}
	if err := persistSettingsTextKeys(cfgPath, uiapi.SettingsPatch{
		Theme: "system", OutputFile: "  notes/replies.md  ",
	}); err != nil {
		t.Fatalf("persist output.file: %v", err)
	}
	if snap := readTextSettings(cfgPath); snap.OutputFile != "notes/replies.md" {
		t.Fatalf("OutputFile 读回 = %q", snap.OutputFile)
	}
	raw, _ := os.ReadFile(cfgPath)
	if !strings.Contains(string(raw), `"file": "notes/replies.md"`) {
		t.Fatalf("config 未写入 file: %s", raw)
	}
	if err := persistSettingsTextKeys(cfgPath, uiapi.SettingsPatch{Theme: "system", OutputFile: "bad\npath"}); err == nil {
		t.Fatal("含换行的路径应被拒")
	}
	if err := os.Mkdir(filepath.Join(filepath.Dir(cfgPath), "adir"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := persistSettingsTextKeys(cfgPath, uiapi.SettingsPatch{Theme: "system", OutputFile: "adir"}); err == nil || !strings.Contains(err.Error(), "adir") {
		t.Fatalf("指向目录的路径应被拒: %v", err)
	}
	if err := persistSettingsTextKeys(cfgPath, uiapi.SettingsPatch{Theme: "system", OutputFile: ""}); err != nil {
		t.Fatalf("clear output.file: %v", err)
	}
	if snap := readTextSettings(cfgPath); snap.OutputFile != "" {
		t.Fatalf("清空后 OutputFile = %q", snap.OutputFile)
	}
}

// TestOutputFileRunMirrorE2E 装配管线：output.file 配相对路径时按 profile 目录落盘，
// repl 会话的一轮回答追加进镜像文件。
func TestOutputFileRunMirrorE2E(t *testing.T) {
	srv, _ := scriptServer(t, []string{"mirrored reply"})
	dir := t.TempDir()
	cfg := fmt.Sprintf(`{
  "model": {"providers":[{"name":"openai-compatible","base_url":%q,"keys":[{"api_key":"secret:AQ_E2E_KEY"}],"models":[{"name":"m"}]}],"name":"m"},
  "ui": {"kind":"repl"},
  "output": {"notify": false, "tts": false, "file": "notes/replies.md"},
  "limits": {"max_turns": 8, "max_context_tokens": 64000, "tool_output_chars": 20000, "tool_timeout_sec": 60}
}`, srv.URL)
	prof := writeProfileLayout(t, dir, cfg)
	t.Setenv("AQ_E2E_KEY", "test-key")

	var out, errBuf bytes.Buffer
	if code := run([]string{"-data", dir}, strings.NewReader("hi\n/quit\n"), &out, &errBuf); code != 0 {
		t.Fatalf("code = %d, stderr = %q", code, errBuf.String())
	}
	raw, err := os.ReadFile(filepath.Join(prof, "notes", "replies.md"))
	if err != nil {
		t.Fatalf("镜像文件未按 profile 解析或未落盘: %v", err)
	}
	text := string(raw)
	if !strings.Contains(text, "mirrored reply") || !strings.HasPrefix(text, "## ") {
		t.Fatalf("镜像内容 = %q", text)
	}
	if !strings.Contains(out.String(), "mirrored reply") {
		t.Fatalf("主流程输出缺失: %q", out.String())
	}
}
