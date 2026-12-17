//go:build windows

package ctl

import (
	"bytes"
	"testing"

	"golang.org/x/text/encoding/simplifiedchinese"
)

func TestCPWriterEncodesGBKAndReplacesUnencodable(t *testing.T) {
	var buf bytes.Buffer
	enc := simplifiedchinese.GBK.NewEncoder()
	w := &cpWriter{w: &buf, enc: enc}
	in := string([]rune{0x4f1a, 0x8bdd})
	n, err := w.Write([]byte(in))
	if err != nil {
		t.Fatalf("write: %v", err)
	}
	if n != len(in) {
		t.Fatalf("wrote %d bytes, want %d", n, len(in))
	}
	want, _ := enc.Bytes([]byte(in))
	if !bytes.Equal(buf.Bytes(), want) {
		t.Fatalf("encoded %x, want %x", buf.Bytes(), want)
	}
	buf.Reset()
	if _, err := w.Write([]byte("a\U0001F600b")); err != nil {
		t.Fatalf("write emoji: %v", err)
	}
	if got := buf.String(); got != "a?b" {
		t.Fatalf("unencodable fallback = %q, want %q", got, "a?b")
	}
}
