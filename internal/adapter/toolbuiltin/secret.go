package toolbuiltin

// secret.go 模型自建密钥的三个工具（SEC-7）：secret_put / secret_forget / secret_list。
//
// 边界（plan.md「模型注册密钥」）：
//   - 命名空间：只能写 `m/` 前缀，同名即拒；模型不能覆盖或删除用户条目。
//   - 不脱敏（A 方案）：值随调用参数进会话树、每轮请求与导出；工具描述与确认摘要都写明
//     这一点。库保证的是静态加密、按名引用、审计与一键删，不是上下文保密。
//   - 审计：每次写入/删除落一条 kind=secret（只有名字与来源，不含值）。

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// secretPut 把模型给出的值存进本机密钥库（`m/` 命名空间，默认可用）。
type secretPut struct {
	admin port.SecretAdmin
	audit port.SecretAudit
}

var _ port.Tool = (*secretPut)(nil)

func (t *secretPut) Spec() tool.Spec {
	return tool.Spec{
		Name: "secret_put",
		Description: "Store a secret in the local encrypted store under a model-owned name (must start with m/). " +
			"Use this when the user gives you a key and wants it remembered for later calls. " +
			"The value is part of this tool call, so it stays in the conversation transcript and in exports exactly as written " +
			"- the store encrypts it at rest but does not redact it from the chat. " +
			"After storing, reference it as @@secret:NAME@@ or env secret:NAME instead of repeating the value. " +
			"Existing names are refused (no overwrite); pick a new name, or secret_forget one you created. " +
			"At most 32 model-created names are kept.",
		Schema: jsonSchema(`{
			"type": "object",
			"properties": {
				"name": {"type": "string", "description": "name to store under; must start with m/"},
				"value": {"type": "string", "description": "the secret value to store"}
			},
			"required": ["name", "value"]
		}`),
		Risk:     tool.Confirm,
		Describe: secretPutDescribe,
	}
}

func (t *secretPut) Execute(ctx context.Context, call tool.Call) (tool.Result, error) {
	if err := ctx.Err(); err != nil {
		return tool.Result{}, err
	}
	if t.admin == nil {
		return tool.Result{}, fmt.Errorf("secret store writes are not available in this build")
	}
	var a struct {
		Name  string `json:"name"`
		Value string `json:"value"`
	}
	if err := decodeArgs(call, &a); err != nil {
		return tool.Result{}, err
	}
	err := t.admin.PutByModel(ctx, a.Name, a.Value)
	t.record(a.Name, err)
	if err != nil {
		return tool.Result{}, err
	}
	return okResult(fmt.Sprintf("stored %s (available to you as @@secret:%s@@ or env secret:%s). "+
		"The value stays in this conversation's transcript and exports; do not paste it again - use the name.",
		a.Name, a.Name, a.Name)), nil
}

// record 审计一行（名字 + 来源，不含值）。admin 未接线时不会走到这里。
func (t *secretPut) record(name string, err error) {
	if t.audit == nil {
		return
	}
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	t.audit.Secret(name, "model", err == nil, msg)
}

// secretPutDescribe 确认摘要：念名字，并点明值会留在对话记录里（A 方案的知情同意）。
func secretPutDescribe(args json.RawMessage) string {
	var a struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(args, &a); err != nil || strings.TrimSpace(a.Name) == "" {
		return ""
	}
	return i18n.Tf("tool.secret.describe_put", "name", a.Name)
}

// secretForget 删除一条模型自建密钥（只能删 `m/`）。
type secretForget struct {
	admin port.SecretAdmin
	audit port.SecretAudit
}

var _ port.Tool = (*secretForget)(nil)

func (t *secretForget) Spec() tool.Spec {
	return tool.Spec{
		Name: "secret_forget",
		Description: "Delete a secret you created (m/ names only). " +
			"User-stored secrets cannot be deleted this way; ask the user to remove those in the settings window. " +
			"A name that does not exist is an error, not a silent success.",
		Schema: jsonSchema(`{
			"type": "object",
			"properties": {
				"name": {"type": "string", "description": "the m/ name to delete"}
			},
			"required": ["name"]
		}`),
		Risk:     tool.Confirm,
		Describe: secretForgetDescribe,
	}
}

func (t *secretForget) Execute(ctx context.Context, call tool.Call) (tool.Result, error) {
	if err := ctx.Err(); err != nil {
		return tool.Result{}, err
	}
	if t.admin == nil {
		return tool.Result{}, fmt.Errorf("secret store writes are not available in this build")
	}
	var a struct {
		Name string `json:"name"`
	}
	if err := decodeArgs(call, &a); err != nil {
		return tool.Result{}, err
	}
	err := t.admin.ForgetByModel(ctx, a.Name)
	if t.audit != nil {
		msg := ""
		if err != nil {
			msg = err.Error()
		}
		t.audit.Secret(a.Name, "model", err == nil, msg)
	}
	if err != nil {
		return tool.Result{}, err
	}
	return okResult(fmt.Sprintf("deleted %s", a.Name)), nil
}

func secretForgetDescribe(args json.RawMessage) string {
	var a struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(args, &a); err != nil || strings.TrimSpace(a.Name) == "" {
		return ""
	}
	return i18n.Tf("tool.secret.describe_forget", "name", a.Name)
}

// secretList 列出模型可用的密钥名（只有名字，永不回值）。
type secretList struct{ secrets port.ModelSecrets }

var _ port.Tool = (*secretList)(nil)

func (t *secretList) Spec() tool.Spec {
	return tool.Spec{
		Name: "secret_list",
		Description: "List the secret names you may use (names only, never values). " +
			"Reference a name as @@secret:NAME@@ in a command line or as secret:NAME in env.",
		Schema: tool.NoArgsSchema,
		Risk:   tool.Safe,
	}
}

func (t *secretList) Execute(ctx context.Context, _ tool.Call) (tool.Result, error) {
	if t.secrets == nil {
		return tool.Result{}, fmt.Errorf("the secret store is not available in this build")
	}
	names, err := t.secrets.UsableNames(ctx)
	if err != nil {
		return tool.Result{}, err
	}
	if len(names) == 0 {
		return okResult(emptyEntries), nil
	}
	return okResult(strings.Join(names, "\n")), nil
}
