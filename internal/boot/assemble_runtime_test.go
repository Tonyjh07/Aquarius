package boot

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/adapter/secretbin"
	"github.com/Tonyjh07/Aquarius/internal/port/envwire"
)

// TestRuntimeRequiresConnect 运行端没有 -connect 时明确拒绝启动。
func TestRuntimeRequiresConnect(t *testing.T) {
	var out, errOut bytes.Buffer
	w := &wiring{stdout: &out, stderr: &errOut, profileDir: t.TempDir(), cfg: &fileConfig{}}
	if code := w.runRuntime(context.Background()); code == 0 {
		t.Fatal("runRuntime without -connect must fail")
	}
	if errOut.Len() == 0 {
		t.Fatal("missing error message")
	}
}

// TestRuntimeDoesNotReadLocalSecretStore 运行端收到未解析的密钥引用时必须失败，
// 不能读取运行端本地的密钥库；服务器已经解析好的调用负责把值送过来。
func TestRuntimeDoesNotReadLocalSecretStore(t *testing.T) {
	dir := t.TempDir()
	store, err := secretbin.New(dir)
	if err != nil {
		t.Fatalf("secretbin.New: %v", err)
	}
	ctx := context.Background()
	if err := store.Set(ctx, "K", "runtime-local"); err != nil {
		t.Fatalf("seed secret: %v", err)
	}
	if err := store.SetModelUsable(ctx, "K", true); err != nil {
		t.Fatalf("mark secret usable: %v", err)
	}

	results := make(chan envwire.Result, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("POST /runtime/register", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(envwire.RegisterResponse{ConnID: "conn-1", HeartbeatMS: 1000})
	})
	mux.HandleFunc("POST /runtime/heartbeat", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"ok":true}`)
	})
	mux.HandleFunc("POST /runtime/result", func(w http.ResponseWriter, r *http.Request) {
		var res envwire.Result
		if err := json.NewDecoder(r.Body).Decode(&res); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		select {
		case results <- res:
		default:
		}
		_, _ = io.WriteString(w, `{"ok":true}`)
	})
	mux.HandleFunc("GET /runtime/events", func(w http.ResponseWriter, r *http.Request) {
		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "streaming unsupported", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, ": connected\n\n")
		flusher.Flush()
		payload, _ := json.Marshal(envwire.Call{
			CallID:    "call-1",
			Tool:      "job_run",
			Args:      json.RawMessage(`{"command":"echo @@secret:K@@"}`),
			TimeoutMS: 5000,
		})
		frame, _ := json.Marshal(envwire.Envelope{Type: envwire.EventCall, Payload: payload})
		_, _ = io.WriteString(w, "data: "+string(frame)+"\n\n")
		flusher.Flush()
		<-r.Context().Done()
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	profileDir := filepath.Join(dir, "profile")
	w := &wiring{
		stdout: io.Discard, stderr: io.Discard,
		profileDir: profileDir, sandboxDir: filepath.Join(profileDir, "sandbox"),
		cfg: &fileConfig{}, connect: srv.URL, secretsBin: store,
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan int, 1)
	go func() { done <- w.runRuntime(runCtx) }()

	var res envwire.Result
	select {
	case res = <-results:
	case <-time.After(5 * time.Second):
		cancel()
		t.Fatal("timed out waiting for runtime result")
	}
	cancel()
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("runRuntime exit = %d, want 0", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("runRuntime did not stop after cancel")
	}
	if res.OK {
		t.Fatalf("unresolved local secret must fail, got %+v", res)
	}
	if strings.Contains(res.Output, "runtime-local") || strings.Contains(res.Err, "runtime-local") {
		t.Fatalf("runtime read its local secret store: %+v", res)
	}
	if !strings.Contains(res.Err, "K") {
		t.Fatalf("error should name missing secret K, got %q", res.Err)
	}
}
