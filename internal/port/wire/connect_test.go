package wire

import "testing"

func TestNormalizeBaseURL(t *testing.T) {
	cases := []struct {
		in   string
		want string
		bad  bool
	}{
		{in: "http://192.168.1.10:8765", want: "http://192.168.1.10:8765"},
		{in: "  https://example.com/aq/  ", want: "https://example.com/aq"},
		{in: "192.168.1.10:8765", want: "http://192.168.1.10:8765"},
		{in: "", bad: true},
		{in: "   ", bad: true},
		{in: "ftp://example.com", bad: true},
		{in: "http://", bad: true},
		{in: "http://user:pass@example.com", bad: true},
		{in: "http://example.com/?x=1", bad: true},
		{in: "http://example.com/#frag", bad: true},
	}
	for _, c := range cases {
		got, err := NormalizeBaseURL(c.in)
		if c.bad {
			if err == nil {
				t.Errorf("NormalizeBaseURL(%q) = %q, want error", c.in, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("NormalizeBaseURL(%q) error: %v", c.in, err)
			continue
		}
		if got != c.want {
			t.Errorf("NormalizeBaseURL(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
