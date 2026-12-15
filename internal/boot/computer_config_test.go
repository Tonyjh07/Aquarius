package boot

import (
	"encoding/json"
	"testing"
)

// 桌面操作开关：键缺失 = 关（打开它等于允许模型读写整台机器的桌面，不能靠默认发生）。
func TestComputerEnabled(t *testing.T) {
	cases := []struct {
		name string
		json string
		want bool
	}{
		{"absent", `{}`, false},
		{"explicit on", `{"computer":{"enabled":true}}`, true},
		{"explicit off", `{"computer":{"enabled":false}}`, false},
	}
	for _, tc := range cases {
		var c fileConfig
		if err := json.Unmarshal([]byte(tc.json), &c); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got := c.computerEnabled(); got != tc.want {
			t.Fatalf("%s: computerEnabled = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// 开关关时装配给 nil：工具层据此一个都不注册。
func TestComputerAdapterOff(t *testing.T) {
	if c := computerAdapter(false); c != nil {
		t.Fatalf("disabled switch must yield a nil port, got %T", c)
	}
}

// 开关开时给出一份端口，且能协商出平台名；可用与否交给 Capabilities 判。
func TestComputerAdapterOn(t *testing.T) {
	c := computerAdapter(true)
	if c == nil {
		t.Fatal("enabled switch must yield a port")
	}
	if caps := c.Capabilities(); caps.Platform == "" {
		t.Fatal("capabilities must report a platform")
	}
}
