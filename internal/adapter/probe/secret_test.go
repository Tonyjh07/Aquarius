package probe

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

// fakeSecrets 可改值的模型侧密钥读面：轮换测试直接改 map。
type fakeSecrets struct{ values map[string]string }

func (f *fakeSecrets) GetForModel(_ context.Context, name string) (string, error) {
	v, ok := f.values[name]
	if !ok {
		return "", errors.New("secret not usable")
	}
	return v, nil
}

func (f *fakeSecrets) UsableNames(context.Context) ([]string, error) {
	names := make([]string, 0, len(f.values))
	for n := range f.values {
		names = append(names, n)
	}
	return names, nil
}

// TestCommandProbeSecret 命令行里的引用在取样时展开，占位符不留在输出里。
//
// 引用写在双引号内：这是两个平台都成立的唯一写法（Windows 只认双引号内的引用）。
func TestCommandProbeSecret(t *testing.T) {
	p := New()
	p.Secrets = &fakeSecrets{values: map[string]string{"TOKEN": "sk-1"}}
	res, err := p.Probe(context.Background(), port.WatchProbe{
		Kind: port.WatchCommand, Target: `echo "@@secret:TOKEN@@"`,
	})
	if err != nil {
		t.Fatalf("probe: %v", err)
	}
	if !strings.Contains(res.Output, "sk-1") {
		t.Fatalf("output = %q, want 真值", res.Output)
	}
	if strings.Contains(res.Output, "@@secret:") {
		t.Fatalf("output = %q, 占位符没被展开", res.Output)
	}
}

// TestCommandProbeSecretRotation 每次取样都重新解析：轮换后下一次就用新值。
//
// 观察器可能跑几小时，把值缓存到声明那一刻等于让轮换失效。
func TestCommandProbeSecretRotation(t *testing.T) {
	s := &fakeSecrets{values: map[string]string{"TOKEN": "one"}}
	p := New()
	p.Secrets = s
	spec := port.WatchProbe{Kind: port.WatchCommand, Target: `echo "@@secret:TOKEN@@"`}
	first, err := p.Probe(context.Background(), spec)
	if err != nil || !strings.Contains(first.Output, "one") {
		t.Fatalf("第一轮 = %q, err = %v", first.Output, err)
	}
	s.values["TOKEN"] = "two"
	second, err := p.Probe(context.Background(), spec)
	if err != nil || !strings.Contains(second.Output, "two") {
		t.Fatalf("轮换后 = %q, err = %v（取样没重新解析）", second.Output, err)
	}
	if strings.Contains(second.Output, "one") {
		t.Fatalf("轮换后仍用旧值：%q", second.Output)
	}
}

// TestCommandProbeSecretErrors 取不到、没装库、值含禁区字符：整条取样失败，报因点名。
func TestCommandProbeSecretErrors(t *testing.T) {
	spec := port.WatchProbe{Kind: port.WatchCommand, Target: `echo "@@secret:TOKEN@@"`}
	cases := []struct {
		name string
		p    *Prober
		want string
	}{
		{"取不到", &Prober{Secrets: &fakeSecrets{}}, "TOKEN"},
		{"没装库", New(), "not usable"},
		{"值含换行", &Prober{Secrets: &fakeSecrets{values: map[string]string{"TOKEN": "a\nb"}}}, "line break"},
	}
	for _, c := range cases {
		_, err := c.p.Probe(context.Background(), spec)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%s: err = %v, want 含 %q", c.name, err, c.want)
		}
	}
	// 报错串里不能带值：模型能从错误里读到的只有名字。
	leaky := &Prober{Secrets: &fakeSecrets{values: map[string]string{"TOKEN": "a\nb"}}}
	if _, err := leaky.Probe(context.Background(), spec); strings.Contains(err.Error(), "a\nb") {
		t.Fatalf("错误串泄漏了值：%v", err)
	}
}

// TestNonCommandProbeIgnoresRefs 文件与 HTTP 的 target 不是 shell 行，@@ 只是普通文本。
func TestNonCommandProbeIgnoresRefs(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/@@secret:TOKEN@@.txt"
	if err := os.WriteFile(path, []byte("plain"), 0o644); err != nil {
		t.Fatal(err)
	}
	// 没装密钥库：若文件取样也走解析，这里会报「用不了」而不是读到内容。
	res, err := New().Probe(context.Background(), port.WatchProbe{Kind: port.WatchFile, Target: path})
	if err != nil || !strings.Contains(res.Output, "plain") {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
}
