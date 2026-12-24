package backupwebdav

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

type fakeDAV struct {
	mu    sync.Mutex
	dirs  map[string]bool
	files map[string][]byte
	// failNext injects one error status for the next matching method.
	failMethod string
	failStatus int
	failHeader http.Header
	failCount  *int
}

func newFakeDAV() *fakeDAV {
	return &fakeDAV{dirs: map[string]bool{"/": true}, files: map[string][]byte{}}
}

func (f *fakeDAV) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failMethod == r.Method && f.failStatus != 0 {
		for k, v := range f.failHeader {
			w.Header()[k] = v
		}
		status := f.failStatus
		f.failStatus = 0
		w.WriteHeader(status)
		return
	}
	p := path.Clean("/" + r.URL.Path)
	switch r.Method {
	case "MKCOL":
		parent := path.Dir(p)
		if !f.dirs[parent] {
			w.WriteHeader(http.StatusConflict)
			return
		}
		if f.dirs[p] {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		f.dirs[p] = true
		w.WriteHeader(http.StatusCreated)
	case http.MethodPut:
		body, _ := io.ReadAll(r.Body)
		if !f.dirs[path.Dir(p)] {
			w.WriteHeader(http.StatusConflict)
			return
		}
		f.files[p] = body
		w.WriteHeader(http.StatusCreated)
	case http.MethodGet:
		body, ok := f.files[p]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Length", fmt.Sprint(len(body)))
		_, _ = w.Write(body)
	case http.MethodDelete:
		if _, ok := f.files[p]; !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		delete(f.files, p)
		w.WriteHeader(http.StatusNoContent)
	case "PROPFIND":
		depth := r.Header.Get("Depth")
		children := map[string]bool{}
		if f.dirs[p] {
			for d := range f.dirs {
				if d != p && path.Dir(d) == p {
					children[d] = true
				}
			}
			for file := range f.files {
				if path.Dir(file) == p {
					children[file] = true
				}
			}
		} else if _, ok := f.files[p]; !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var entries []string
		if _, ok := f.files[p]; ok || f.dirs[p] {
			entries = append(entries, p)
		}
		if depth == "1" {
			for c := range children {
				entries = append(entries, c)
			}
		}
		sort.Strings(entries)
		var b strings.Builder
		b.WriteString(`<?xml version="1.0" encoding="utf-8"?><D:multistatus xmlns:D="DAV:">`)
		for _, e := range entries {
			href := (&url.URL{Path: e}).EscapedPath()
			isDir := f.dirs[e]
			b.WriteString("<D:response><D:href>" + href + "</D:href><D:propstat><D:prop>")
			if isDir {
				b.WriteString("<D:resourcetype><D:collection/></D:resourcetype>")
			} else {
				b.WriteString("<D:resourcetype/>")
				fmt.Fprintf(&b, "<D:getcontentlength>%d</D:getcontentlength>", len(f.files[e]))
				fmt.Fprintf(&b, "<D:getlastmodified>%s</D:getlastmodified>", time.Now().UTC().Format(http.TimeFormat))
			}
			b.WriteString("</D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>")
		}
		b.WriteString(`</D:multistatus>`)
		w.Header().Set("Content-Type", "application/xml; charset=utf-8")
		w.WriteHeader(http.StatusMultiStatus)
		_, _ = io.WriteString(w, b.String())
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func TestParseOptions(t *testing.T) {
	cases := map[string]bool{
		`{}`:                     false,
		`{"url":"http://h/dav"}`: false,
		`{"url":"http://h/dav","allow_http":true}`:                    true,
		`{"url":"https://u:p@h/dav"}`:                                 false,
		`{"url":"https://h/dav?q=1"}`:                                 false,
		`{"url":"https://h/dav","password":"secret:x"}`:               false,
		`{"url":"https://h/dav","username":"u","password":"plain"}`:   false,
		`{"url":"https://h/dav","username":"u","password":"secret:"}`: false,
		`{"url":"https://h/dav","prefix":"../x"}`:                     false,
		`{"url":"https://h/dav","prefix":"backups/a"}`:                true,
		`{"url":"https://h/dav","bogus":1}`:                           false,
	}
	for raw, ok := range cases {
		_, err := ParseOptions(json.RawMessage(raw))
		if ok && err != nil {
			t.Errorf("%s: unexpected err %v", raw, err)
		}
		if !ok && err == nil {
			t.Errorf("%s: expected error", raw)
		}
	}
	o, _ := ParseOptions(json.RawMessage(`{"url":"http://h/dav","allow_http":true}`))
	if !PrefersPlainHTTP(o) {
		t.Fatal("PrefersPlainHTTP = false")
	}
}

func TestWebDAVStoreContract(t *testing.T) {
	fake := newFakeDAV()
	srv := httptest.NewServer(fake)
	defer srv.Close()
	base := srv.URL + "/dav/root"
	raw, _ := json.Marshal(map[string]any{"url": base, "allow_http": true, "username": "u", "password": "secret:pw", "prefix": "repo one"})
	o, err := ParseOptions(raw)
	if err != nil {
		t.Fatal(err)
	}
	st, err := New(o, "pw")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := st.Check(ctx); err != nil {
		t.Fatalf("Check: %v", err)
	}
	body := []byte("payload")
	if err := st.Put(ctx, "objects/ab/cd", bytes.NewReader(body), int64(len(body))); err != nil {
		t.Fatalf("Put: %v", err)
	}
	obj, err := st.Stat(ctx, "objects/ab/cd")
	if err != nil || obj.Size != int64(len(body)) || obj.ModTime.IsZero() {
		t.Fatalf("Stat = %+v, %v", obj, err)
	}
	list, err := st.List(ctx, "objects/")
	if err != nil || len(list) != 1 || list[0].Key != "objects/ab/cd" {
		t.Fatalf("List objects = %+v, %v", list, err)
	}
	all, err := st.List(ctx, "")
	if err != nil || len(all) != 1 || all[0].Key != "objects/ab/cd" {
		t.Fatalf("List all = %+v, %v", all, err)
	}
	rc, n, err := st.Get(ctx, "objects/ab/cd")
	if err != nil || n != int64(len(body)) {
		t.Fatalf("Get n=%d err=%v", n, err)
	}
	got, _ := io.ReadAll(rc)
	_ = rc.Close()
	if !bytes.Equal(got, body) {
		t.Fatalf("got %q", got)
	}
	if _, err := st.Stat(ctx, "objects/missing"); !errors.Is(err, port.ErrBackupNotFound) {
		t.Fatalf("Stat missing err = %v", err)
	}
	// 429 carries retryable/Retry-After.
	fake.failMethod, fake.failStatus, fake.failHeader = http.MethodGet, http.StatusTooManyRequests, http.Header{"Retry-After": {"2"}}
	_, _, err = st.Get(ctx, "objects/ab/cd")
	var de *Error
	if !errors.As(err, &de) || !de.Retryable() || de.RetryAfter() != 2*time.Second {
		t.Fatalf("429 err = %#v", err)
	}
	if err := st.Delete(ctx, "objects/ab/cd"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Stat(ctx, "objects/ab/cd"); !errors.Is(err, port.ErrBackupNotFound) {
		t.Fatalf("after delete err = %v", err)
	}
}
