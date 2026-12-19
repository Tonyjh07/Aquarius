package app

import (
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/common/modeltext"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
)

// TestToolResultTextBranches 工具回填各分支的文案取自 modeltext（防手写漂移）。
func TestToolResultTextBranches(t *testing.T) {
	if got := toolResultText(nil); got != modeltext.ToolNoOutput {
		t.Fatalf("nil result = %q, want %q", got, modeltext.ToolNoOutput)
	}
	if got := toolResultText(&tool.Result{CallID: "c", OK: true}); got != modeltext.ToolNoOutput {
		t.Fatalf("empty ok = %q, want %q", got, modeltext.ToolNoOutput)
	}
	if got := toolResultText(&tool.Result{CallID: "c"}); got != modeltext.ToolFailedPrefix+modeltext.ToolFailedNoReason {
		t.Fatalf("empty failure = %q", got)
	}
	if got := toolResultText(&tool.Result{CallID: "c", OK: false, Err: "boom", Output: "tail"}); got != modeltext.ToolFailedPrefix+"boom\ntail" {
		t.Fatalf("failure with output = %q", got)
	}
}
