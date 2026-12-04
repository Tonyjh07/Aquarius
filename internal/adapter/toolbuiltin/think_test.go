package toolbuiltin

import (
	"context"
	"testing"
)

// TestThinkRequiresNonEmptyThought schema 的 required 只是模型可见声明，运行时要兜一道：
// 空白内容回失败，不给树里留一个空调用。
func TestThinkRequiresNonEmptyThought(t *testing.T) {
	t.Parallel()
	tl := &thinkTool{}
	cases := []struct {
		name string
		args string
		ok   bool
	}{
		{"正常内容", `{"thought":"先列提纲，再写正文"}`, true},
		{"缺参数", `{}`, false},
		{"空串", `{"thought":""}`, false},
		{"只有空白", `{"thought":" \n\t "}`, false},
	}
	for _, tc := range cases {
		res, err := tl.Execute(context.Background(), call(tc.args))
		if tc.ok {
			if err != nil || !res.OK {
				t.Fatalf("%s：err=%v OK=%v，want 成功", tc.name, err, res.OK)
			}
			continue
		}
		if err == nil && res.OK {
			t.Fatalf("%s：应失败，实际成功（output=%q）", tc.name, res.Output)
		}
	}
}
