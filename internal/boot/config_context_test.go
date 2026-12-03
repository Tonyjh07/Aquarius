package boot

// config_context_test.go `context.disabled` 的校验锁定：键缺失 = 全开（请求体与从前逐字节
// 相同）、名字大小写与空白不敏感、词表外**启动报错**。最后一条与别的清单不同：拼错等于
// 「以为关了其实开着」，而这一位管的是数据与指令的边界，不能靠运气。
import "testing"

func TestContextOff(t *testing.T) {
	cases := []struct {
		name string
		in   []string
		note bool
		date bool
		bad  bool
	}{
		{"键缺失", nil, false, false, false},
		{"两个都关", []string{"note", "date_note"}, true, true, false},
		{"大小写与空白", []string{" NOTE ", "Date_Note"}, true, true, false},
		{"重复只算一次", []string{"note", "note"}, true, false, false},
		{"空串忽略", []string{"", "   "}, false, false, false},
		{"单个 note", []string{"note"}, true, false, false},
		{"词表外", []string{"notes"}, false, false, true},
		{"单数写成复数", []string{"date_notes"}, false, false, true},
	}
	for _, tc := range cases {
		cfg := fileConfig{Context: contextConfig{Disabled: tc.in}}
		got, err := cfg.contextOff()
		if tc.bad {
			if err == nil {
				t.Fatalf("%s: err = nil, want 报错", tc.name)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got.Note != tc.note || got.DateNote != tc.date {
			t.Fatalf("%s: got = %+v, want note=%v date=%v", tc.name, got, tc.note, tc.date)
		}
	}
}
