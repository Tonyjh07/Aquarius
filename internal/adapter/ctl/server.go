package ctl

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

// 单行请求上限与长轮询上限：控制台协议只传短命令，事件列表也不会无限长。
const (
	maxRequestLine = 1 << 20
	maxWait        = 30 * time.Second
)

// Server 本地控制台 socket 服务端。同一实例只起一个。
type Server struct {
	path    string
	ln      net.Listener
	backend Backend

	mu     sync.Mutex
	closed bool
	wg     sync.WaitGroup
}

// ListenIn 在指定目录下绑定实例 socket。已有活实例时报 ErrInstanceRunning；
// 残留文件先拨后删。Windows 与 Unix 都走标准库 AF_UNIX。
func ListenIn(dir, instance string, backend Backend) (*Server, error) {
	if backend == nil {
		return nil, errors.New("ctl: nil backend")
	}
	path, err := SocketPathIn(dir, instance)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := CleanStaleSocket(path); err != nil {
		if errors.Is(err, ErrInstanceRunning) {
			return nil, errors.New(i18n.Tf("cmd.ctl.err.already_running", "path", path))
		}
		return nil, err
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	_ = os.Chmod(path, 0o600)
	s := &Server{path: path, ln: ln, backend: backend}
	s.wg.Add(1)
	go s.acceptLoop()
	return s, nil
}

// Listen 在默认 socket 目录下绑定当前实例。
func Listen(instance string, backend Backend) (*Server, error) {
	dir, err := SocketDir()
	if err != nil {
		return nil, err
	}
	return ListenIn(dir, instance, backend)
}

// Path 当前绑定的 socket 路径。
func (s *Server) Path() string { return s.path }

func (s *Server) acceptLoop() {
	defer s.wg.Done()
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			s.mu.Lock()
			closed := s.closed
			s.mu.Unlock()
			if closed || errors.Is(err, net.ErrClosed) {
				return
			}
			continue
		}
		s.wg.Add(1)
		go s.handleConn(conn)
	}
}

func (s *Server) handleConn(conn net.Conn) {
	defer s.wg.Done()
	defer conn.Close()
	r := bufio.NewReaderSize(conn, 64<<10)
	w := bufio.NewWriter(conn)
	for {
		line, err := r.ReadBytes('\n')
		if len(strings.TrimSpace(string(line))) == 0 && err != nil {
			return
		}
		if len(line) > maxRequestLine {
			_ = writeResponse(w, Response{OK: false, Error: i18n.T("cmd.ctl.err.request_too_large")})
			return
		}
		var req Request
		if jerr := json.Unmarshal(line, &req); jerr != nil {
			_ = writeResponse(w, Response{ID: req.ID, OK: false, Error: i18n.Tf("cmd.ctl.err.bad_request", "err", jerr)})
			return
		}
		data, derr := s.dispatch(req)
		resp := Response{ID: req.ID, OK: derr == nil, Data: data}
		if derr != nil {
			resp.Error = derr.Error()
		}
		if werr := writeResponse(w, resp); werr != nil {
			return
		}
		if err != nil {
			return
		}
	}
}

func writeResponse(w *bufio.Writer, resp Response) error {
	raw, err := json.Marshal(resp)
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	if _, err := w.Write(raw); err != nil {
		return err
	}
	return w.Flush()
}

func (s *Server) dispatch(req Request) (any, error) {
	ctx := context.Background()
	cmd := strings.ToLower(strings.TrimSpace(req.Cmd))
	a := req.Args
	switch cmd {
	case "status":
		return s.backend.Status(ctx)
	case "sessions":
		return s.backend.Sessions(ctx)
	case "session":
		return s.backend.Session(ctx, strings.TrimSpace(a.ID))
	case "pending":
		return s.backend.Pending(ctx)
	case "confirm":
		id := strings.TrimSpace(a.ID)
		if id == "" {
			return nil, errors.New(i18n.T("cmd.ctl.err.confirm_id"))
		}
		if err := s.backend.Confirm(ctx, id, a.Persist); err != nil {
			return nil, err
		}
		return map[string]any{"resolved": id, "allow": true}, nil
	case "deny":
		id := strings.TrimSpace(a.ID)
		if id == "" {
			return nil, errors.New(i18n.T("cmd.ctl.err.confirm_id"))
		}
		if err := s.backend.Deny(ctx, id, a.Reason); err != nil {
			return nil, err
		}
		return map[string]any{"resolved": id, "allow": false}, nil
	case "send":
		if strings.TrimSpace(a.Text) == "" {
			return nil, errors.New(i18n.T("cmd.ctl.err.send_text"))
		}
		return s.backend.Send(ctx, a.Text)
	case "cancel":
		return s.backend.Cancel(ctx, strings.TrimSpace(a.Session))
	case "reload":
		return s.backend.Reload(ctx)
	case "stop":
		return s.backend.Stop(ctx)
	case "events", "trace":
		wait := time.Duration(a.WaitMS) * time.Millisecond
		if wait < 0 {
			wait = 0
		}
		if wait > maxWait {
			wait = maxWait
		}
		if cmd == "trace" {
			wait = 0
		}
		return s.backend.Events(ctx, a.Since, wait)
	case "quota":
		return s.backend.Quota(ctx)
	case "env":
		return s.backend.Env(ctx)
	case "goal":
		return s.backend.Goal(ctx, a.Text)
	case "agent":
		return s.backend.Agent(ctx, a.Text)
	case "task":
		return s.backend.Task(ctx, a)
	case "schedules", "deadletter":
		return map[string]any{"items": []any{}}, nil
	case "version":
		return map[string]any{"protocol": 1}, nil
	default:
		return nil, errors.New(i18n.Tf("cmd.ctl.err.unknown_cmd", "cmd", req.Cmd))
	}
}

// Close 关闭监听并删掉 socket 文件；重复调用是空操作。
func (s *Server) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.mu.Unlock()
	err := s.ln.Close()
	_ = os.Remove(s.path)
	s.wg.Wait()
	if errors.Is(err, net.ErrClosed) {
		return nil
	}
	return err
}
