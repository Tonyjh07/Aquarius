package toolbuiltin

// 模型自建密钥工具（SEC-7）：写入/删除/列举、审计行、确认风险位与摘要。

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
)

// fakeSecretAdmin 写面替身：记录调用参数，err 非空时原样返回。
type fakeSecretAdmin struct {
	puts    []string // "name=value"
	forgets []string
	err     error
}

func (f *fakeSecretAdmin) PutByModel(_ context.Context, name, value string) error {
	f.puts = append(f.puts, name+"="+value)
	return f.err
}

func (f *fakeSecretAdmin) ForgetByModel(_ context.Context, name string) error {
	f.forgets = append(f.forgets, name)
	return f.err
}

// fakeSecretAudit 审计替身：记下每次 kind=secret 的关键字段。
type fakeSecretAudit struct {
	names   []string
	sources []string
	oks     []bool
	errs    []string
}

func (a *fakeSecretAudit) Secret(name, source string, ok bool, errMsg string) {
	a.names = append(a.names, name)
	a.sources = append(a.sources, source)
	a.oks = append(a.oks, ok)
	a.errs = append(a.errs, errMsg)
}

// TestSecretPutStoresAndAudits 写入成功：参数原样交给写面、结果带引用名、审计一行。
func TestSecretPutStoresAndAudits(t *testing.T) {
	admin, audit := &fakeSecretAdmin{}, &fakeSecretAudit{}
	sp := &secretPut{admin: admin, audit: audit}
	res, err := sp.Execute(context.Background(), call(`{"name":"m/KEY","value":"sk-123"}`))
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if !res.OK || len(admin.puts) != 1 || admin.puts[0] != "m/KEY=sk-123" {
		t.Fatalf("写入面收到 %v, res=%+v", admin.puts, res)
	}
	if !strings.Contains(res.Output, "m/KEY") || !strings.Contains(res.Output, "@@secret:m/KEY@@") {
		t.Fatalf("结果没点名引用写法: %q", res.Output)
	}
	if len(audit.names) != 1 || audit.names[0] != "m/KEY" || audit.sources[0] != "model" || !audit.oks[0] {
		t.Fatalf("审计行 = %+v", audit)
	}
	if strings.Contains(strings.Join(audit.errs, ""), "sk-123") {
		t.Fatal("审计不该带值")
	}
}

// TestSecretPutFailureAudited 写入失败：错误原样回填，审计记 ok=false 与原因。
func TestSecretPutFailureAudited(t *testing.T) {
	admin, audit := &fakeSecretAdmin{err: errors.New("secretbin: 模型只能写 m/ 前缀的条目")}, &fakeSecretAudit{}
	sp := &secretPut{admin: admin, audit: audit}
	if _, err := sp.Execute(context.Background(), call(`{"name":"USER","value":"v"}`)); err == nil {
		t.Fatal("应报错")
	}
	if len(audit.names) != 1 || audit.oks[0] || audit.sources[0] != "model" {
		t.Fatalf("审计行 = %+v", audit)
	}
	if !strings.Contains(audit.errs[0], "m/") {
		t.Fatalf("审计原因丢了: %q", audit.errs[0])
	}
}

// TestSecretPutDescribe 确认摘要念出名字，并点明值会留在记录里。
func TestSecretPutDescribe(t *testing.T) {
	got := secretPutDescribe([]byte(`{"name":"m/KEY","value":"sk-123"}`))
	if !strings.Contains(got, "m/KEY") {
		t.Fatalf("摘要不含名字: %q", got)
	}
	if strings.Contains(got, "sk-123") {
		t.Fatal("摘要不该带值")
	}
	if secretPutDescribe([]byte(`{"value":"x"}`)) != "" {
		t.Fatal("缺名字应退回默认提示")
	}
}

// TestSecretForgetCallsAdmin 删除走写面、审计记名字。
func TestSecretForgetCallsAdmin(t *testing.T) {
	admin, audit := &fakeSecretAdmin{}, &fakeSecretAudit{}
	sf := &secretForget{admin: admin, audit: audit}
	if _, err := sf.Execute(context.Background(), call(`{"name":"m/KEY"}`)); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if len(admin.forgets) != 1 || admin.forgets[0] != "m/KEY" {
		t.Fatalf("删除面收到 %v", admin.forgets)
	}
	if len(audit.names) != 1 || !audit.oks[0] {
		t.Fatalf("审计行 = %+v", audit)
	}
}

// TestSecretListNamesOnly 列举只回名字；空库给统一空态；未接线明确报因。
func TestSecretListNamesOnly(t *testing.T) {
	sl := &secretList{secrets: fakeSecrets{"A": "a-value", "m/B": "b-value"}}
	res, err := sl.Execute(context.Background(), call(`{}`))
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if strings.Contains(res.Output, "a-value") || strings.Contains(res.Output, "b-value") {
		t.Fatalf("列举漏了值: %q", res.Output)
	}
	if !strings.Contains(res.Output, "A") || !strings.Contains(res.Output, "m/B") {
		t.Fatalf("列举缺名字: %q", res.Output)
	}
	if got, _ := (&secretList{secrets: fakeSecrets{}}).Execute(context.Background(), call(`{}`)); got.Output != emptyEntries {
		t.Fatalf("空库 = %q, want %q", got.Output, emptyEntries)
	}
	if _, err := (&secretList{}).Execute(context.Background(), call(`{}`)); err == nil {
		t.Fatal("未接线应报错")
	}
}

// TestSecretToolRisks 写入/删除走确认矩阵，列举是 Safe（只读）。
func TestSecretToolRisks(t *testing.T) {
	if (&secretPut{}).Spec().Risk != tool.Confirm {
		t.Fatal("secret_put 应是 Confirm")
	}
	if (&secretForget{}).Spec().Risk != tool.Confirm {
		t.Fatal("secret_forget 应是 Confirm")
	}
	if (&secretList{}).Spec().Risk != tool.Safe {
		t.Fatal("secret_list 应是 Safe")
	}
}

// TestSecretPutUnwired 写面未接线：明确报「本构建未提供」，不 panic。
func TestSecretPutUnwired(t *testing.T) {
	if _, err := (&secretPut{}).Execute(context.Background(), call(`{"name":"m/K","value":"v"}`)); err == nil {
		t.Fatal("未接线应报错")
	}
	if _, err := (&secretForget{}).Execute(context.Background(), call(`{"name":"m/K"}`)); err == nil {
		t.Fatal("未接线应报错")
	}
}
