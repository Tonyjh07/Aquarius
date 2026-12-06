package secretbin

// 模型自建条目（SEC-7）：m/ 命名空间、同名拒、上限、批量清除，以及「库解不开时不写」。

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
)

// TestPutByModel 模型自建：只写 m/、同名拒、默认可用、删除只碰 m/。
func TestPutByModel(t *testing.T) {
	withCipher(t, func() string { return cipherAESGCM })
	ctx := context.Background()
	s := newStore(t)

	if err := s.PutByModel(ctx, "PLAIN", "v"); !errors.Is(err, ErrModelName) {
		t.Fatalf("非 m/ 应 ErrModelName，得 %v", err)
	}
	if err := s.PutByModel(ctx, "m/", "v"); !errors.Is(err, ErrModelName) {
		t.Fatalf("裸 m/ 应 ErrModelName，得 %v", err)
	}
	if err := s.PutByModel(ctx, "m/A", "secret-a"); err != nil {
		t.Fatalf("PutByModel: %v", err)
	}
	if v, err := s.GetForModel(ctx, "m/A"); err != nil || v != "secret-a" {
		t.Fatalf("GetForModel = (%q, %v)", v, err)
	}
	if names, _ := s.UsableNames(ctx); len(names) != 1 || names[0] != "m/A" {
		t.Fatalf("UsableNames = %v", names)
	}
	if err := s.PutByModel(ctx, "m/A", "other"); !errors.Is(err, ErrExists) {
		t.Fatalf("同名应 ErrExists，得 %v", err)
	}
	if v, _ := s.Get(ctx, "m/A"); v != "secret-a" {
		t.Fatalf("同名写入不该改值，得 %q", v)
	}

	if err := s.Set(ctx, "USER", "u"); err != nil {
		t.Fatalf("Set USER: %v", err)
	}
	if err := s.ForgetByModel(ctx, "USER"); !errors.Is(err, ErrModelName) {
		t.Fatalf("删用户条目应 ErrModelName，得 %v", err)
	}
	if err := s.ForgetByModel(ctx, "m/A"); err != nil {
		t.Fatalf("ForgetByModel: %v", err)
	}
	if _, err := s.GetForModel(ctx, "m/A"); !errors.Is(err, ErrNotAvailable) {
		t.Fatalf("删除后应取不到，得 %v", err)
	}
	if err := s.ForgetByModel(ctx, "m/A"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("再删应 ErrNotFound，得 %v", err)
	}
}

// TestPutByModelQuota m/* 上限：第 33 条拒，删掉一条后可再写。
func TestPutByModelQuota(t *testing.T) {
	withCipher(t, func() string { return cipherAESGCM })
	ctx := context.Background()
	s := newStore(t)
	for i := 0; i < maxModelEntries; i++ {
		if err := s.PutByModel(ctx, fmt.Sprintf("m/k%d", i), "v"); err != nil {
			t.Fatalf("第 %d 条: %v", i+1, err)
		}
	}
	if err := s.PutByModel(ctx, "m/overflow", "v"); !errors.Is(err, ErrModelFull) {
		t.Fatalf("超限应 ErrModelFull，得 %v", err)
	}
	if err := s.ForgetByModel(ctx, "m/k0"); err != nil {
		t.Fatalf("腾一条: %v", err)
	}
	if err := s.PutByModel(ctx, "m/overflow", "v"); err != nil {
		t.Fatalf("腾出后应能写: %v", err)
	}
}

// TestClearModelCreated 只清 m/：用户条目保留，没有可删时返回 0。
func TestClearModelCreated(t *testing.T) {
	withCipher(t, func() string { return cipherAESGCM })
	ctx := context.Background()
	s := newStore(t)
	if err := s.Set(ctx, "USER", "u"); err != nil {
		t.Fatalf("Set USER: %v", err)
	}
	if n, err := s.ClearModelCreated(ctx); err != nil || n != 0 {
		t.Fatalf("空库清除 = (%d, %v)", n, err)
	}
	if err := s.PutByModel(ctx, "m/X", "x"); err != nil {
		t.Fatalf("PutByModel: %v", err)
	}
	n, err := s.ClearModelCreated(ctx)
	if err != nil || n != 1 {
		t.Fatalf("ClearModelCreated = (%d, %v)", n, err)
	}
	if _, err := s.Get(ctx, "m/X"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("m/X 应已删除，得 %v", err)
	}
	if v, err := s.Get(ctx, "USER"); err != nil || v != "u" {
		t.Fatalf("用户条目不该被清: (%q, %v)", v, err)
	}
}

// TestPutByModelRefusesUnreadable 库解不开时拒绝写入：Set 会从空表起步，模型写入若照做
// 等于把全库丢进 .bak。锁住「报错、不动文件」。
func TestPutByModelRefusesUnreadable(t *testing.T) {
	withCipher(t, func() string { return cipherAESGCM })
	ctx := context.Background()
	s := newStore(t)
	if err := s.Set(ctx, "USER", "u"); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if err := os.WriteFile(s.path, []byte("not a store"), 0o600); err != nil {
		t.Fatalf("corrupt: %v", err)
	}
	if err := s.PutByModel(ctx, "m/NEW", "v"); !errors.Is(err, ErrUnreadable) {
		t.Fatalf("解不开时应 ErrUnreadable，得 %v", err)
	}
	data, _ := os.ReadFile(s.path)
	if string(data) != "not a store" {
		t.Fatalf("坏库被改写了: %q", data)
	}
}
