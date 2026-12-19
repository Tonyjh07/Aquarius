package uiweb

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHandlerServesPageAndECharts(t *testing.T) {
	h := Handler()

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Fatalf("page content-type = %q", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("page cache-control = %q", cc)
	}
	if !bytes.Equal(rec.Body.Bytes(), pageHTML) {
		t.Fatal("page body does not match embedded page.html")
	}
	if !bytes.Contains(pageHTML, []byte(`src="/assets/echarts.min.js"`)) {
		t.Fatal("page.html no longer references /assets/echarts.min.js")
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/assets/echarts.min.js", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /assets/echarts.min.js = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/javascript; charset=utf-8" {
		t.Fatalf("echarts content-type = %q", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "public, max-age=86400" {
		t.Fatalf("echarts cache-control = %q", cc)
	}
	if !bytes.Equal(rec.Body.Bytes(), echartsJS) || len(echartsJS) == 0 {
		t.Fatal("echarts body does not match embedded assets/echarts.min.js")
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/missing", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET /missing = %d, want 404", rec.Code)
	}
}
