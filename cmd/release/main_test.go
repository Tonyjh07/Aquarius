package main

import "testing"

func TestNormalizeNotes(t *testing.T) {
	a := "# Aquarius v1.6.0\n<!-- docs-sync: 2026-12-15 @ 35f2ad2 -->\n\n正文  \r\n\r\n\r\n"
	b := "# Aquarius v1.6.0\r\n\r\n正文\n"
	if normalizeNotes(a) != normalizeNotes(b) {
		t.Fatalf("expected equal after normalize: %q vs %q", normalizeNotes(a), normalizeNotes(b))
	}
	c := "# Aquarius v1.6.0\n\n正文改了\n"
	if normalizeNotes(a) == normalizeNotes(c) {
		t.Fatal("normalize must keep wording differences")
	}
}
