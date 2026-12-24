package boot

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/adapter/secretbin"
	v1 "github.com/Tonyjh07/Aquarius/pluginapi"
)

func TestPluginSecretStoreAuditAndIsolation(t *testing.T) {
	dir := t.TempDir()
	bin, err := secretbin.New(dir)
	if err != nil {
		t.Fatalf("secretbin.New: %v", err)
	}
	w := &wiring{profileDir: dir, secretsBin: bin}
	w.openAudit()
	if w.audit == nil {
		t.Fatal("audit 应能打开")
	}
	t.Cleanup(func() { _ = w.audit.Close() })

	alpha := w.pluginSecretStoreFor("alpha").(v1.SecretStore)
	beta := w.pluginSecretStoreFor("beta").(v1.SecretStore)
	ctx := context.Background()
	if err := alpha.Put(ctx, "token", "alpha-secret-value"); err != nil {
		t.Fatalf("Put: %v", err)
	}
	if got, err := alpha.Get(ctx, "token"); err != nil || got != "alpha-secret-value" {
		t.Fatalf("Get = (%q, %v)", got, err)
	}
	if _, err := beta.Get(ctx, "token"); err == nil {
		t.Fatal("beta 不应读到 alpha 的密钥")
	}
	if err := beta.Put(ctx, "token", "beta-secret-value"); err != nil {
		t.Fatalf("beta Put: %v", err)
	}
	// 内核读链（secretChain）与内核条目同样看不到插件命名空间。
	if _, err := (&secretChain{bin: bin}).Get(ctx, "token"); err == nil {
		t.Fatal("内核 secret 读链不应读到插件命名空间")
	}
	if err := bin.Set(ctx, "kernel_only", "kernel-secret"); err != nil {
		t.Fatalf("Set kernel: %v", err)
	}
	if _, err := alpha.Get(ctx, "kernel_only"); err == nil {
		t.Fatal("插件 SecretStore 不应读到内核密钥")
	}
	if err := alpha.Delete(ctx, "token"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	// 环境变量同名也不兜底：插件读链只有自己的命名空间，缺就是错误。
	t.Setenv("AQUARIUS_PLGSEC_PROBE", "from-env")
	if _, err := alpha.Get(ctx, "AQUARIUS_PLGSEC_PROBE"); err == nil {
		t.Fatal("插件密钥读取不应回落环境变量")
	}
	// 失败的写入也记审计，但标记 ok=false。
	if err := alpha.Put(ctx, "bad key", "x"); err == nil {
		t.Fatal("非法键名应报错")
	}

	raw, err := os.ReadFile(filepath.Join(dir, "audit.log"))
	if err != nil {
		t.Fatalf("读 audit.log: %v", err)
	}
	if strings.Contains(string(raw), "alpha-secret-value") || strings.Contains(string(raw), "beta-secret-value") {
		t.Fatalf("审计不能记值: %s", raw)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 4 {
		t.Fatalf("应记 4 条审计（alpha put、beta put、alpha delete、失败 put），得 %d 条: %s", len(lines), raw)
	}
	var records []map[string]any
	for i, ln := range lines {
		var rec map[string]any
		if err := json.Unmarshal([]byte(ln), &rec); err != nil {
			t.Fatalf("第 %d 条审计不是 JSON: %v", i+1, err)
		}
		records = append(records, rec)
	}
	first, second, third, fourth := records[0], records[1], records[2], records[3]
	if first["kind"] != "secret" || first["plugin"] != "alpha" || first["name"] != "token" ||
		first["action"] != "put" || first["bytes"] != float64(len("alpha-secret-value")) || first["ok"] != true {
		t.Fatalf("alpha put 审计字段不对: %v", first)
	}
	if second["plugin"] != "beta" || second["name"] != "token" || second["action"] != "put" ||
		second["bytes"] != float64(len("beta-secret-value")) || second["ok"] != true {
		t.Fatalf("beta put 审计字段不对: %v", second)
	}
	if third["plugin"] != "alpha" || third["action"] != "delete" ||
		third["bytes"] != float64(len("alpha-secret-value")) || third["ok"] != true {
		t.Fatalf("delete 审计字段不对: %v", third)
	}
	if fourth["ok"] != false || fourth["err"] == nil || fourth["name"] != "bad key" {
		t.Fatalf("失败 put 审计字段不对: %v", fourth)
	}
}

func TestPluginSecretStoreUnavailableWithoutBin(t *testing.T) {
	w := &wiring{}
	if got := w.pluginSecretStoreFor("alpha"); got != nil {
		t.Fatalf("没接密钥库时应返回 nil，得 %T", got)
	}
}

func TestPluginSecretStoreErrorsPropagate(t *testing.T) {
	dir := t.TempDir()
	bin, err := secretbin.New(dir)
	if err != nil {
		t.Fatalf("secretbin.New: %v", err)
	}
	store := &pluginSecretStore{plugin: "alpha", bin: bin}
	if _, err := store.Get(context.Background(), "missing"); !errors.Is(err, secretbin.ErrNotFound) {
		t.Fatalf("缺失键应透传 ErrNotFound，得 %v", err)
	}
	if err := store.Delete(context.Background(), "missing"); !errors.Is(err, secretbin.ErrNotFound) {
		t.Fatalf("删除缺失键应透传 ErrNotFound，得 %v", err)
	}
	if err := store.Put(context.Background(), "k", "v"); err != nil {
		t.Fatalf("Put nil audit: %v", err)
	}
}
