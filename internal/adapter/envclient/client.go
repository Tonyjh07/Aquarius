// Package envclient 运行端到服务器的反向连接客户端（SRV4b）。
//
// 只做三件事：登记环境声明、维持 SSE 长连接与上行心跳、把 runtime.call 交给本机环境
// 工具执行并回传结果。确认、权限与工具面都在服务器；运行端只申报工具名并执行。
package envclient

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
	"github.com/Tonyjh07/Aquarius/internal/port/envwire"
)

// ConnectTiming 重连退避的界：单次稳定连接超过 stableConn 重置退避；短命失败逐次翻倍封顶。
const (
	stableConn = 10 * time.Second
	maxBackoff = 30 * time.Second
	postBound  = 10 * time.Second
)

// Options 运行端客户端参数。
type Options struct {
	BaseURL string // 服务器地址，如 http://127.0.0.1:8765
	Token   string
	Info    envwire.RegisterRequest
	// Tools 运行端本地环境工具（按名字查）；执行时不做权限判定与确认（服务器已完成）。
	Tools   []port.Tool
	Log     func(format string, args ...any)
	Backoff time.Duration // 首次重连等待；短命失败逐次翻倍，封顶 30s
}

// Client 运行端反向连接客户端；Run 阻塞到 ctx 取消，断线自动重连。
type Client struct {
	base    string
	token   string
	info    envwire.RegisterRequest
	tools   map[string]port.Tool
	logf    func(format string, args ...any)
	backoff time.Duration
	post    *http.Client
	stream  *http.Client
}

// New 创建客户端。
func New(opts Options) *Client {
	base := strings.TrimRight(opts.BaseURL, "/")
	if base == "" {
		base = "http://127.0.0.1:8765"
	}
	backoff := opts.Backoff
	if backoff <= 0 {
		backoff = time.Second
	}
	c := &Client{
		base: base, token: opts.Token, info: opts.Info,
		tools: map[string]port.Tool{}, logf: opts.Log, backoff: backoff,
		post:   &http.Client{Timeout: postBound},
		stream: &http.Client{},
	}
	for _, t := range opts.Tools {
		if t != nil {
			c.tools[t.Spec().Name] = t
		}
	}
	c.info.Protocol = envwire.Version
	if len(c.info.Tools) == 0 {
		names := make([]string, 0, len(c.tools))
		for n := range c.tools {
			names = append(names, n)
		}
		sort.Strings(names)
		c.info.Tools = names
	}
	return c
}

func (c *Client) log(format string, args ...any) {
	if c.logf != nil {
		c.logf(format, args...)
	}
}

func (c *Client) auth(req *http.Request) {
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
}

// Run 循环连接服务器；ctx 取消后返回 nil。
func (c *Client) Run(ctx context.Context) error {
	wait := c.backoff
	for {
		if ctx.Err() != nil {
			return nil
		}
		start := time.Now()
		err := c.session(ctx)
		if ctx.Err() != nil {
			return nil
		}
		if err != nil {
			c.log("envclient: %v; reconnecting", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(wait):
		}
		if time.Since(start) >= stableConn {
			wait = c.backoff
		} else {
			wait = nextBackoff(wait)
		}
	}
}

// nextBackoff 短命失败逐次翻倍，封顶 maxBackoff。
func nextBackoff(wait time.Duration) time.Duration {
	if wait <= 0 {
		wait = time.Second
	}
	next := wait * 2
	if next > maxBackoff {
		return maxBackoff
	}
	return next
}

func (c *Client) session(ctx context.Context) error {
	reg, err := c.register(ctx)
	if err != nil {
		return err
	}
	hb := time.Duration(reg.HeartbeatMS) * time.Millisecond
	if hb <= 0 {
		hb = 5 * time.Second
	}
	sctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		t := time.NewTicker(hb)
		defer t.Stop()
		for {
			select {
			case <-sctx.Done():
				return
			case <-t.C:
				if err := c.heartbeat(sctx, reg.ConnID); err != nil {
					if sctx.Err() == nil {
						c.log("envclient: heartbeat: %v", err)
					}
					cancel()
					return
				}
			}
		}
	}()
	return c.events(sctx, reg.ConnID)
}

func (c *Client) register(ctx context.Context) (envwire.RegisterResponse, error) {
	body, _ := json.Marshal(c.info)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/runtime/register", bytes.NewReader(body))
	if err != nil {
		return envwire.RegisterResponse{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	c.auth(req)
	resp, err := c.post.Do(req)
	if err != nil {
		return envwire.RegisterResponse{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return envwire.RegisterResponse{}, fmt.Errorf("register: %s: %s", resp.Status, strings.TrimSpace(string(msg)))
	}
	var out envwire.RegisterResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return envwire.RegisterResponse{}, err
	}
	if out.ConnID == "" {
		return envwire.RegisterResponse{}, errors.New("register: empty conn_id")
	}
	return out, nil
}

func (c *Client) heartbeat(ctx context.Context, connID string) error {
	body, _ := json.Marshal(envwire.Heartbeat{ConnID: connID})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/runtime/heartbeat", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	c.auth(req)
	resp, err := c.post.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Errorf("heartbeat: %s: %s", resp.Status, strings.TrimSpace(string(msg)))
	}
	return nil
}

func (c *Client) events(ctx context.Context, connID string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/runtime/events?conn="+connID, nil)
	if err != nil {
		return err
	}
	c.auth(req)
	resp, err := c.stream.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("events: %s: %s", resp.Status, strings.TrimSpace(string(msg)))
	}
	cancelMu := sync.Mutex{}
	cancels := map[string]context.CancelFunc{}
	defer func() {
		cancelMu.Lock()
		for _, f := range cancels {
			f()
		}
		cancelMu.Unlock()
	}()
	rd := bufio.NewReaderSize(resp.Body, 64<<10)
	for {
		line, err := rd.ReadString('\n')
		if err != nil {
			return err
		}
		line = strings.TrimRight(line, "\r\n")
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var env envwire.Envelope
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &env); err != nil {
			c.log("envclient: bad frame: %v", err)
			continue
		}
		switch env.Type {
		case envwire.EventCall:
			var call envwire.Call
			if err := json.Unmarshal(env.Payload, &call); err != nil {
				c.log("envclient: bad call: %v", err)
				continue
			}
			var cctx context.Context
			var cancel context.CancelFunc
			if call.TimeoutMS > 0 {
				cctx, cancel = context.WithTimeout(ctx, time.Duration(call.TimeoutMS)*time.Millisecond)
			} else {
				cctx, cancel = context.WithCancel(ctx)
			}
			cancelMu.Lock()
			cancels[call.CallID] = cancel
			cancelMu.Unlock()
			go func() {
				res := c.execute(cctx, call)
				cancelMu.Lock()
				delete(cancels, call.CallID)
				cancelMu.Unlock()
				cancel()
				// 结果上报不跟流生命期走：流刚断开时仍要尝试把已完成的结果送回（旧连接会 404）。
				postCtx, postCancel := context.WithTimeout(context.WithoutCancel(ctx), postBound)
				defer postCancel()
				if err := c.postResult(postCtx, connID, res); err != nil {
					c.log("envclient: result %s: %v", call.CallID, err)
				}
			}()
		case envwire.EventCancel:
			var ca envwire.Cancel
			if json.Unmarshal(env.Payload, &ca) == nil {
				cancelMu.Lock()
				if f := cancels[ca.CallID]; f != nil {
					f()
				}
				cancelMu.Unlock()
			}
		case envwire.EventPing:
			// 流还活着；上行心跳另行上报。
		}
	}
}

func (c *Client) execute(ctx context.Context, call envwire.Call) envwire.Result {
	if call.WaitMS > 0 || call.AutoBackground != nil {
		ctx = port.WithEnvJobPolicy(ctx, port.EnvJobPolicy{
			WaitLimit:      time.Duration(call.WaitMS) * time.Millisecond,
			AutoBackground: call.AutoBackground,
		})
	}
	res := envwire.Result{CallID: call.CallID, OK: false}
	t, ok := c.tools[call.Tool]
	if !ok {
		res.ErrCode = "unknown_tool"
		res.Err = fmt.Sprintf("tool %q is not provided by this runtime", call.Tool)
		return res
	}
	r, err := t.Execute(ctx, tool.Call{ID: tool.CallID(call.CallID), Name: call.Tool, Args: call.Args})
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			res.ErrCode = "timeout"
		} else if errors.Is(err, context.Canceled) {
			res.ErrCode = "cancelled"
		} else {
			res.ErrCode = "tool_error"
		}
		res.Err = err.Error()
		return res
	}
	res.OK = r.OK
	res.Output = r.Output
	res.Err = r.Err
	res.JobID = r.JobID
	if len(r.Images) > 0 {
		res.Images = make([]envwire.Image, 0, len(r.Images))
		for _, im := range r.Images {
			res.Images = append(res.Images, envwire.Image{Hash: im.Hash, MIME: im.MIME, Name: im.Name, Size: im.Size})
		}
	}
	return res
}

func (c *Client) postResult(ctx context.Context, connID string, res envwire.Result) error {
	res.ConnID = connID
	body, err := json.Marshal(res)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/runtime/result", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	c.auth(req)
	resp, err := c.post.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNotFound {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Errorf("result: %s: %s", resp.Status, strings.TrimSpace(string(msg)))
	}
	return nil
}
