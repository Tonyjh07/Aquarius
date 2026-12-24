package secretbin

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestPluginSecretsRoundTripAndIsolation(t *testing.T) {
	withCipher(t, func() string { return cipherAESGCM })
	ctx := context.Background()
	dir := t.TempDir()
	s, err := New(dir)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := s.Set(ctx, "KERNEL_KEY", "kernel-value-123"); err != nil {
		t.Fatalf("Set kernel: %v", err)
	}
	if err := s.PluginPut(ctx, "alpha", "token", "alpha-secret"); err != nil {
		t.Fatalf("PluginPut: %v", err)
	}
	if got, err := s.PluginGet(ctx, "alpha", "token"); err != nil || got != "alpha-secret" {
		t.Fatalf("PluginGet = (%q, %v)", got, err)
	}
	// 覆盖不新增条目。
	if err := s.PluginPut(ctx, "alpha", "token", "alpha-secret-v2"); err != nil {
		t.Fatalf("PluginPut overwrite: %v", err)
	}
	if got, _ := s.PluginGet(ctx, "alpha", "token"); got != "alpha-secret-v2" {
		t.Fatalf("覆盖后 = %q", got)
	}
	// 另一个插件看不到同名键。
	if _, err := s.PluginGet(ctx, "beta", "token"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("beta 读 alpha 的键应 ErrNotFound，得 %v", err)
	}
	if err := s.SetModelUsable(ctx, "KERNEL_KEY", true); err != nil {
		t.Fatalf("SetModelUsable: %v", err)
	}
	if err := s.PluginPut(ctx, "beta", "token", "beta-secret"); err != nil {
		t.Fatalf("PluginPut beta: %v", err)
	}

	// 内核面：列举、可用名与直接读取都看不到插件条目。
	ents, err := s.Entries(ctx)
	if err != nil || len(ents) != 1 || ents[0].Name != "KERNEL_KEY" {
		t.Fatalf("Entries 不应含插件条目: %+v (%v)", ents, err)
	}
	names, err := s.UsableNames(ctx)
	if err != nil || len(names) != 1 || names[0] != "KERNEL_KEY" {
		t.Fatalf("UsableNames 不应含插件条目: %v (%v)", names, err)
	}
	internalKey := pluginRecordKey("alpha", "token")
	if _, err := s.Get(ctx, internalKey); !errors.Is(err, ErrNotFound) {
		t.Fatalf("内核 Get 不应读插件条目: %v", err)
	}
	if _, err := s.GetForModel(ctx, internalKey); !errors.Is(err, ErrNotAvailable) {
		t.Fatalf("内核 GetForModel 不应读插件条目: %v", err)
	}
	if err := s.SetModelUsable(ctx, internalKey, true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("SetModelUsable 不应命插件条目: %v", err)
	}
	if err := s.Delete(ctx, internalKey); !errors.Is(err, ErrNotFound) {
		t.Fatalf("内核 Delete 不应删插件条目: %v", err)
	}
	// 插件面读不到内核条目，也删不掉。
	if _, err := s.PluginGet(ctx, "alpha", "KERNEL_KEY"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("插件不应读内核密钥: %v", err)
	}
	if _, err := s.PluginDelete(ctx, "alpha", "KERNEL_KEY"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("插件不应删内核密钥: %v", err)
	}
	if got, err := s.Get(ctx, "KERNEL_KEY"); err != nil || got != "kernel-value-123" {
		t.Fatalf("内核密钥应完好: (%q, %v)", got, err)
	}

	// 删除返回被删值字节数；删后再取是 ErrNotFound。
	n, err := s.PluginDelete(ctx, "alpha", "token")
	if err != nil || n != len("alpha-secret-v2") {
		t.Fatalf("PluginDelete = (%d, %v)，want (%d, nil)", n, err, len("alpha-secret-v2"))
	}
	if _, err := s.PluginGet(ctx, "alpha", "token"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("删除后应 ErrNotFound，得 %v", err)
	}
	if _, err := s.PluginDelete(ctx, "alpha", "token"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("重复删除应 ErrNotFound，得 %v", err)
	}

	// 重开仍可读（随 profile 持久）。
	s2, err := New(dir)
	if err != nil {
		t.Fatalf("New reopen: %v", err)
	}
	if got, err := s2.PluginGet(ctx, "beta", "token"); err != nil || got != "beta-secret" {
		t.Fatalf("重开后 PluginGet = (%q, %v)", got, err)
	}
	// 文件里不落明文。
	data, err := os.ReadFile(filepath.Join(dir, "secrets.bin"))
	if err != nil {
		t.Fatalf("读 secrets.bin: %v", err)
	}
	if strings.Contains(string(data), "beta-secret") || strings.Contains(string(data), "token") {
		t.Fatalf("secrets.bin 不应含插件密钥明文")
	}
}

func TestPluginSecretsValidationAndQuota(t *testing.T) {
	withCipher(t, func() string { return cipherAESGCM })
	ctx := context.Background()
	s := newStore(t)

	badKeys := []string{"", strings.Repeat("a", 65), "a:b", "a/b", "a b", "密钥", "a\x00b"}
	for _, k := range badKeys {
		if err := s.PluginPut(ctx, "alpha", k, "v"); !errors.Is(err, ErrPluginKey) {
			t.Fatalf("PluginPut 键 %q 应 ErrPluginKey，得 %v", k, err)
		}
		if _, err := s.PluginGet(ctx, "alpha", k); !errors.Is(err, ErrPluginKey) {
			t.Fatalf("PluginGet 键 %q 应 ErrPluginKey，得 %v", k, err)
		}
	}
	for _, ns := range []string{"", "a:b", "a\x00b"} {
		if err := s.PluginPut(ctx, ns, "k", "v"); !errors.Is(err, ErrPluginNamespace) {
			t.Fatalf("命名空间 %q 应 ErrPluginNamespace，得 %v", ns, err)
		}
	}
	okKey := strings.Repeat("a", 64)
	if err := s.PluginPut(ctx, "alpha", okKey, "v"); err != nil {
		t.Fatalf("64 字节键应允许: %v", err)
	}
	if err := s.PluginPut(ctx, "alpha", "a.b_c-D9", "v"); err != nil {
		t.Fatalf("合法字符集应允许: %v", err)
	}

	if err := s.PluginPut(ctx, "alpha", "empty", ""); err == nil {
		t.Fatalf("空值应拒绝")
	}
	tooLong := strings.Repeat("x", maxValueLen+1)
	if err := s.PluginPut(ctx, "alpha", "toolong", tooLong); err == nil {
		t.Fatalf("超过 16KiB 应拒绝")
	}
	if err := s.PluginPut(ctx, "alpha", "exact", strings.Repeat("x", maxValueLen)); err != nil {
		t.Fatalf("恰好 16KiB 应允许: %v", err)
	}

	// 清空后测配额：64 条允许，第 65 条新键拒绝；覆盖已有键仍允许；删一条腾出名额。
	if _, err := s.PluginDelete(ctx, "alpha", "exact"); err != nil {
		t.Fatalf("PluginDelete: %v", err)
	}
	// 先删前面写入的两条合法键（可能不在 64 条配额内）。
	_, _ = s.PluginDelete(ctx, "alpha", okKey)
	_, _ = s.PluginDelete(ctx, "alpha", "a.b_c-D9")
	for i := 0; i < maxPluginEntries; i++ {
		if err := s.PluginPut(ctx, "alpha", fmt.Sprintf("k%d", i), "v"); err != nil {
			t.Fatalf("第 %d 条应允许: %v", i+1, err)
		}
	}
	if err := s.PluginPut(ctx, "alpha", "overflow", "v"); !errors.Is(err, ErrPluginFull) {
		t.Fatalf("第 65 条应 ErrPluginFull，得 %v", err)
	}
	if err := s.PluginPut(ctx, "alpha", "k0", "v2"); err != nil {
		t.Fatalf("满额时覆盖已有键应允许: %v", err)
	}
	// 配额按插件隔离：beta 仍可写。
	if err := s.PluginPut(ctx, "beta", "k0", "v"); err != nil {
		t.Fatalf("beta 配额应独立: %v", err)
	}
	if _, err := s.PluginDelete(ctx, "alpha", "k0"); err != nil {
		t.Fatalf("删除腾位: %v", err)
	}
	if err := s.PluginPut(ctx, "alpha", "overflow", "v"); err != nil {
		t.Fatalf("删除后应有新名额: %v", err)
	}
}

func TestPluginSecretsUnreadableNotRecreated(t *testing.T) {
	withCipher(t, func() string { return cipherAESGCM })
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "secrets.bin")
	if err := os.WriteFile(path, []byte("{broken"), 0o600); err != nil {
		t.Fatalf("写坏文件: %v", err)
	}
	s, err := New(dir)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := s.PluginPut(ctx, "alpha", "k", "v"); !errors.Is(err, ErrUnreadable) {
		t.Fatalf("库不可读时 Put 应 ErrUnreadable，得 %v", err)
	}
	if _, err := s.PluginGet(ctx, "alpha", "k"); !errors.Is(err, ErrUnreadable) {
		t.Fatalf("库不可读时 Get 应 ErrUnreadable，得 %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "{broken" {
		t.Fatalf("写失败不应重建空表: %q (%v)", data, err)
	}
	if err := s.PluginPut(nil, "alpha", "k", "v"); err == nil {
		t.Fatalf("nil ctx 应报错")
	}
}

func TestPluginSecretsConcurrent(t *testing.T) {
	withCipher(t, func() string { return cipherAESGCM })
	ctx := context.Background()
	s := newStore(t)
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if err := s.PluginPut(ctx, "alpha", fmt.Sprintf("k%d", i), fmt.Sprintf("v%d", i)); err != nil {
				t.Errorf("并发 Put %d: %v", i, err)
			}
		}(i)
	}
	wg.Wait()
	for i := 0; i < 16; i++ {
		if got, err := s.PluginGet(ctx, "alpha", fmt.Sprintf("k%d", i)); err != nil || got != fmt.Sprintf("v%d", i) {
			t.Fatalf("并发后 Get k%d = (%q, %v)", i, got, err)
		}
	}
}
