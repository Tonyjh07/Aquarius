package httplink

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/port/wire"
)

// ClientOptions 连接层客户端参数（桌面界面端 remoteui 复用同一套协议）。
type ClientOptions struct {
	// BaseURL 服务器根地址（如 http://192.168.1.10:8765）。
	BaseURL string
	// Token 访问令牌（服务器配了 -token 时必填）；走 Authorization 头，SSE 走 ?token=。
	Token string
	// HTTP 自定义客户端（测试或代理）；nil 使用带超时的默认客户端。
	HTTP *http.Client
}

// APIClient 协议 v1 的 HTTP 客户端。
//
// 端点（根地址与令牌）可在运行期切换（界面端「更换服务器」）：字段由 mu 保护，每个请求
// 开头取一份快照，换端点不会让在途请求读到半新半旧的组合。
type APIClient struct {
	mu    sync.RWMutex
	base  string
	token string
	hc    *http.Client
}

// NewClient 建客户端：去掉 BaseURL 末尾斜杠。
func NewClient(opts ClientOptions) *APIClient {
	return &APIClient{
		base:  strings.TrimRight(strings.TrimSpace(opts.BaseURL), "/"),
		token: opts.Token,
		hc:    clientHTTP(opts.HTTP),
	}
}

func clientHTTP(hc *http.Client) *http.Client {
	if hc == nil {
		return &http.Client{Timeout: 30 * time.Second}
	}
	return hc
}

// BaseURL 规范化后的服务器根地址。
func (c *APIClient) BaseURL() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.base
}

// TokenSet 当前是否配置了访问令牌。
func (c *APIClient) TokenSet() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.token != ""
}

// SetEndpoint 切换服务器根地址与访问令牌（后续请求立即生效）。
func (c *APIClient) SetEndpoint(baseURL, token string) {
	c.mu.Lock()
	c.base = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	c.token = token
	c.mu.Unlock()
}

// endpoint 取当前根地址与令牌的快照。
func (c *APIClient) endpoint() (base, token string) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.base, c.token
}

// HTTPError 非 2xx 响应：Status 给调用方区分 404/401/409/503，Body 是原始响应。
type HTTPError struct {
	Status int
	Body   string
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("httplink: HTTP %d: %s", e.Status, strings.TrimSpace(e.Body))
}

// Do 发一次 JSON 请求，成功时把响应解进 out（out 可为 nil）。非 2xx 返回 *HTTPError。
func (c *APIClient) Do(ctx context.Context, method, path string, q url.Values, body, out any) error {
	base, token := c.endpoint()
	u := base + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	var rd io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := c.hc.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		return err
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return &HTTPError{Status: res.StatusCode, Body: string(raw)}
	}
	if out != nil && len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("httplink: decode %s: %w", path, err)
		}
	}
	return nil
}

// Events 打开 SSE 下行流；q 至少带 session 与 client_id。调用方负责 Close。
func (c *APIClient) Events(ctx context.Context, q url.Values) (*EventStream, error) {
	base, token := c.endpoint()
	u := base + "/events"
	qq := url.Values{}
	for k, vs := range q {
		for _, v := range vs {
			qq.Set(k, v)
		}
	}
	if token != "" {
		qq.Set("token", token)
	}
	if enc := qq.Encode(); enc != "" {
		u += "?" + enc
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "text/event-stream")
	// SSE 长连接不能用带总超时的客户端：复制一份只保留连接/响应头超时。
	hc := &http.Client{Transport: c.hc.Transport}
	res, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		_ = res.Body.Close()
		return nil, &HTTPError{Status: res.StatusCode, Body: string(raw)}
	}
	sc := bufio.NewScanner(res.Body)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	return &EventStream{res: res, sc: sc, pending: map[string][]wire.Chunk{}}, nil
}

// EventStream 一条 SSE 下行流：按「事件名 + data」逐条读出，大帧自动拼回。
type EventStream struct {
	res     *http.Response
	sc      *bufio.Scanner
	pending map[string][]wire.Chunk
}

// Close 关闭下行连接。
func (es *EventStream) Close() error { return es.res.Body.Close() }

// Next 读下一条完整事件；chunk 帧在内部攒齐后用原事件名（ev）返回拼回的 JSON。
func (es *EventStream) Next() (string, []byte, error) {
	name, data := "", ""
	for es.sc.Scan() {
		line := es.sc.Text()
		switch {
		case strings.HasPrefix(line, "event: "):
			name = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			data = strings.TrimPrefix(line, "data: ")
		case line == "":
			if data == "" {
				name = ""
				continue
			}
			evName, body := name, []byte(data)
			name, data = "", ""
			if evName != "chunk" {
				if evName == "" {
					evName = "message"
				}
				return evName, body, nil
			}
			var c wire.Chunk
			if err := json.Unmarshal(body, &c); err != nil {
				return "", nil, fmt.Errorf("httplink: bad chunk: %w", err)
			}
			es.pending[c.ID] = append(es.pending[c.ID], c)
			if c.Of > 0 && len(es.pending[c.ID]) == c.Of {
				parts := es.pending[c.ID]
				delete(es.pending, c.ID)
				joined, err := wire.Join(parts)
				if err != nil {
					return "", nil, err
				}
				return "ev", joined, nil
			}
		}
	}
	if err := es.sc.Err(); err != nil {
		return "", nil, err
	}
	return "", nil, errors.New("httplink: event stream closed")
}
