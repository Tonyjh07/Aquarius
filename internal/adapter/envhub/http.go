package envhub

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/port/envwire"
)

const (
	registerLimit = 1 << 20
	resultLimit   = 16 << 20
)

// Handler 返回挂在 /runtime/ 下的 HTTP 处理器（路径已由外层 StripPrefix 去掉前缀）。
// 认证由外层 httplink 的令牌校验负责。
func (h *Hub) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /register", h.handleRegister)
	mux.HandleFunc("GET /events", h.handleEvents)
	mux.HandleFunc("POST /result", h.handleResult)
	mux.HandleFunc("POST /heartbeat", h.handleHeartbeat)
	return mux
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func (h *Hub) handleRegister(w http.ResponseWriter, r *http.Request) {
	var req envwire.RegisterRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, registerLimit)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "bad json")
		return
	}
	res, err := h.Register(req)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (h *Hub) handleHeartbeat(w http.ResponseWriter, r *http.Request) {
	var hb envwire.Heartbeat
	if err := json.NewDecoder(io.LimitReader(r.Body, registerLimit)).Decode(&hb); err != nil {
		writeErr(w, http.StatusBadRequest, "bad json")
		return
	}
	if !h.Heartbeat(hb.ConnID) {
		writeErr(w, http.StatusNotFound, "unknown connection")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *Hub) handleResult(w http.ResponseWriter, r *http.Request) {
	var res envwire.Result
	if err := json.NewDecoder(io.LimitReader(r.Body, resultLimit)).Decode(&res); err != nil {
		writeErr(w, http.StatusBadRequest, "bad json")
		return
	}
	if !h.Deliver(res) {
		writeErr(w, http.StatusNotFound, "unknown call")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *Hub) handleEvents(w http.ResponseWriter, r *http.Request) {
	connID := r.URL.Query().Get("conn")
	events, done, detach, ok := h.Attach(connID)
	if !ok {
		writeErr(w, http.StatusNotFound, "unknown connection")
		return
	}
	defer detach()
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, ": connected\n\n")
	flusher.Flush()

	ping := time.NewTicker(h.hb)
	defer ping.Stop()
	send := func(ev envwire.Envelope) error {
		raw, err := json.Marshal(ev)
		if err != nil {
			return err
		}
		if _, err := io.WriteString(w, "data: "+string(raw)+"\n\n"); err != nil {
			return err
		}
		flusher.Flush()
		return nil
	}
	for {
		select {
		case <-r.Context().Done():
			return
		case <-done:
			return
		case ev := <-events:
			if err := send(ev); err != nil {
				return
			}
		case now := <-ping.C:
			payload, _ := json.Marshal(envwire.Ping{At: now.Unix()})
			if err := send(envwire.Envelope{Type: envwire.EventPing, Payload: payload}); err != nil {
				return
			}
		}
	}
}

// IsOffline 判断错误链是否属于环境离线/未知环境（代理工具据此转 OK=false）。
func IsOffline(err error) bool {
	return errors.Is(err, ErrEnvOffline) || errors.Is(err, ErrUnknownEnv)
}
