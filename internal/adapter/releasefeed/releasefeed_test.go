package releasefeed

// releasefeed_test.go 只验适配器边界的四种结局：正常、非 200、无版本号、超大响应。

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestLatestOK(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Accept"); !strings.Contains(got, "application/json") {
			t.Errorf("Accept = %q", got)
		}
		_, _ = w.Write([]byte(`{"version":" v1.6.0 ","published":"2026-12-15T10:00:00Z","notes":"n","url":"u"}`))
	}))
	defer srv.Close()
	rel, err := New(srv.URL, nil).Latest(context.Background())
	if err != nil {
		t.Fatalf("latest: %v", err)
	}
	if rel.Version != "v1.6.0" || rel.Notes != "n" || rel.URL != "u" {
		t.Fatalf("rel = %+v", rel)
	}
	if !rel.Published.Equal(time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("published = %v", rel.Published)
	}
}

func TestLatestFailures(t *testing.T) {
	cases := []struct {
		name  string
		code  int
		body  string
		match string
	}{
		{"状态码", http.StatusNotFound, `{}`, "status"},
		{"无版本号", http.StatusOK, `{"notes":"n"}`, "no version"},
		{"不是 json", http.StatusOK, `<html>`, "invalid"},
	}
	for _, c := range cases {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(c.code)
			_, _ = w.Write([]byte(c.body))
		}))
		_, err := New(srv.URL, nil).Latest(context.Background())
		srv.Close()
		if err == nil || !strings.Contains(err.Error(), c.match) {
			t.Errorf("%s: err = %v, want 含 %q", c.name, err, c.match)
		}
	}
}

func TestLatestTruncates(t *testing.T) {
	big := `{"version":"v1.0.0","notes":"` + strings.Repeat("x", maxBody) + `"}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(big))
	}))
	defer srv.Close()
	if _, err := New(srv.URL, nil).Latest(context.Background()); err == nil {
		t.Fatal("超限响应应解法失败而不是读出半个版本号")
	}
}
