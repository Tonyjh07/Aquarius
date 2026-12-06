package secretbin

// 模型可用位与 v1 迁移（SEC-1/D380）：v2 记录多一个「模型可用」位；v1 仍可读，
// 全部按不可用理解。

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"testing"
)

// writeLegacyStore 写入一份 v1 文件（密文内是 map[string]string）。只走 AES 档：
// 外壳形状与平台无关，DPAPI 的加解密另有平台测试覆盖。
func writeLegacyStore(t *testing.T, s *Store, m map[string]string) {
	t.Helper()
	withCipher(t, func() string { return cipherAESGCM })
	plain, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal legacy: %v", err)
	}
	blob, err := encrypt(context.Background(), cipherAESGCM, s.keyPath, plain)
	if err != nil {
		t.Fatalf("encrypt legacy: %v", err)
	}
	env := envelope{Version: legacyVersion, Cipher: cipherAESGCM, Payload: base64.StdEncoding.EncodeToString(blob)}
	data, err := json.Marshal(env)
	if err != nil {
		t.Fatalf("marshal envelope: %v", err)
	}
	if err := os.WriteFile(s.path, data, 0o600); err != nil {
		t.Fatalf("write legacy: %v", err)
	}
}

// storedVersion 读文件头的版本号（明文外壳，不含密钥材料）。
func storedVersion(t *testing.T, s *Store) int {
	t.Helper()
	data, err := os.ReadFile(s.path)
	if err != nil {
		t.Fatalf("read store: %v", err)
	}
	var env envelope
	if err := json.Unmarshal(data, &env); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	return env.Version
}

// TestModelUsable 模型可用位：新条目默认关；同一句错覆盖「不存在」与「未开放」；
// 覆盖值保留原授权；切换幂等。
func TestModelUsable(t *testing.T) {
	withCipher(t, func() string { return cipherAESGCM })
	ctx := context.Background()
	s := newStore(t)

	if err := s.Set(ctx, "A", "value-a"); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if _, err := s.GetForModel(ctx, "A"); !errors.Is(err, ErrNotAvailable) {
		t.Fatalf("默认不可用应 ErrNotAvailable，得 %v", err)
	}
	if _, err := s.GetForModel(ctx, "MISSING"); !errors.Is(err, ErrNotAvailable) {
		t.Fatalf("不存在应 ErrNotAvailable，得 %v", err)
	}
	// 同一句错误：不只是同一类型，文案也一致（否则可按文案枚举名字）。
	_, e1 := s.GetForModel(ctx, "A")
	_, e2 := s.GetForModel(ctx, "MISSING")
	if e1.Error() != e2.Error() {
		t.Fatalf("两种「取不到」文案不同：%q / %q", e1, e2)
	}

	if err := s.SetModelUsable(ctx, "A", true); err != nil {
		t.Fatalf("SetModelUsable: %v", err)
	}
	if err := s.SetModelUsable(ctx, "A", true); err != nil {
		t.Fatalf("重复设同一值应幂等: %v", err)
	}
	if v, err := s.GetForModel(ctx, "A"); err != nil || v != "value-a" {
		t.Fatalf("GetForModel = (%q, %v)", v, err)
	}
	names, err := s.UsableNames(ctx)
	if err != nil || len(names) != 1 || names[0] != "A" {
		t.Fatalf("UsableNames = %v err=%v", names, err)
	}

	// 覆盖值不改授权。
	if err := s.Set(ctx, "A", "value-a2"); err != nil {
		t.Fatalf("overwrite: %v", err)
	}
	if v, err := s.GetForModel(ctx, "A"); err != nil || v != "value-a2" {
		t.Fatalf("覆盖后应仍可用且取新值: (%q, %v)", v, err)
	}

	// 第二条默认关，不进 UsableNames。
	if err := s.Set(ctx, "B", "value-b"); err != nil {
		t.Fatalf("Set B: %v", err)
	}
	if names, _ := s.UsableNames(ctx); len(names) != 1 {
		t.Fatalf("新条目不该默认可用: %v", names)
	}

	// 收回授权。
	if err := s.SetModelUsable(ctx, "A", false); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if _, err := s.GetForModel(ctx, "A"); !errors.Is(err, ErrNotAvailable) {
		t.Fatalf("收回后应 ErrNotAvailable，得 %v", err)
	}
	if err := s.SetModelUsable(ctx, "NOPE", true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("切换不存在的条目应 ErrNotFound，得 %v", err)
	}
}

// TestLegacyV1ReadsUnusable v1 迁移：读得到值、全部不可用；读不改文件，下一次写才升 v2。
func TestLegacyV1ReadsUnusable(t *testing.T) {
	withCipher(t, func() string { return cipherAESGCM })
	ctx := context.Background()
	s := newStore(t)
	writeLegacyStore(t, s, map[string]string{"OLD_A": "value-a", "OLD_B": "value-b"})

	if v, err := s.Get(ctx, "OLD_A"); err != nil || v != "value-a" {
		t.Fatalf("v1 读取 = (%q, %v)", v, err)
	}
	ents, err := s.Entries(ctx)
	if err != nil || len(ents) != 2 {
		t.Fatalf("v1 Entries = %+v err=%v", ents, err)
	}
	for _, e := range ents {
		if e.ModelUsable {
			t.Fatalf("v1 条目应全部不可用: %+v", e)
		}
	}
	if _, err := s.GetForModel(ctx, "OLD_A"); !errors.Is(err, ErrNotAvailable) {
		t.Fatalf("v1 模型侧应不可用，得 %v", err)
	}
	// 只读不改文件。
	if got := storedVersion(t, s); got != legacyVersion {
		t.Fatalf("只读之后文件版本 = %d, want %d（启动不该改写文件）", got, legacyVersion)
	}

	// 下一次写入自然升到 v2，旧条目保留且仍不可用。
	if err := s.Set(ctx, "NEW_C", "value-c"); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if got := storedVersion(t, s); got != fileVersion {
		t.Fatalf("写入后文件版本 = %d, want %d", got, fileVersion)
	}
	if v, err := s.Get(ctx, "OLD_B"); err != nil || v != "value-b" {
		t.Fatalf("迁移后旧条目值丢了: (%q, %v)", v, err)
	}
	if _, err := s.GetForModel(ctx, "OLD_B"); !errors.Is(err, ErrNotAvailable) {
		t.Fatalf("迁移后旧条目仍应不可用，得 %v", err)
	}
}
