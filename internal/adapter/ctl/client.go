package ctl

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

// CallTimeout 单次控制台调用的默认超时（长轮询在调用里另加 wait）。
const CallTimeout = 10 * time.Second

// Client 控制台客户端；每次调用各拨一条连接，长轮询不挡住同一 CLI 的其他命令。
type Client struct {
	Dir      string
	Instance string
	Path     string
	Timeout  time.Duration
}

// NewClientIn 在指定目录下建客户端。
func NewClientIn(dir, instance string) (*Client, error) {
	if strings.TrimSpace(instance) == "" {
		instance = DefaultInstance
	}
	path, err := SocketPathIn(dir, instance)
	if err != nil {
		return nil, err
	}
	return &Client{Dir: dir, Instance: instance, Path: path, Timeout: CallTimeout}, nil
}

// NewClient 在默认目录下建客户端。
func NewClient(instance string) (*Client, error) {
	dir, err := SocketDir()
	if err != nil {
		return nil, err
	}
	return NewClientIn(dir, instance)
}

type rawResponse struct {
	ID    int64           `json:"id"`
	OK    bool            `json:"ok"`
	Data  json.RawMessage `json:"data"`
	Error string          `json:"error"`
}

// Call 发一条请求并把响应负载解到 out（out 为 nil 时忽略负载）。
func (c *Client) Call(ctx context.Context, cmd string, args Args) (json.RawMessage, error) {
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = CallTimeout
	}
	wait := time.Duration(args.WaitMS) * time.Millisecond
	if wait > 0 {
		timeout += wait
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	req := Request{ID: 1, Cmd: cmd, Args: args}
	raw, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	raw = append(raw, '\n')
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", c.Path)
	if err != nil {
		return nil, c.noInstanceErr(err)
	}
	defer conn.Close()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	if _, err := conn.Write(raw); err != nil {
		return nil, c.noInstanceErr(err)
	}
	line, err := bufio.NewReaderSize(conn, 256<<10).ReadBytes('\n')
	if err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return nil, cerr
		}
		// conn 的 deadline 与 ctx 的 deadline 是两个定时器：可能 conn 先醒一步，
		// 此时 ctx.Err() 尚未置位；按截止时刻判定，避免把正常到期误报成 IO 错。
		if dl, ok := ctx.Deadline(); ok && !time.Now().Before(dl) {
			return nil, context.DeadlineExceeded
		}
		return nil, fmt.Errorf("%s: %w", i18n.T("cmd.ctl.err.io"), err)
	}
	var resp rawResponse
	if err := json.Unmarshal(bytes.TrimSpace(line), &resp); err != nil {
		return nil, fmt.Errorf("%s: %w", i18n.T("cmd.ctl.err.bad_response"), err)
	}
	if !resp.OK {
		if resp.Error == "" {
			return nil, errors.New(i18n.T("cmd.ctl.err.failed"))
		}
		return nil, errors.New(resp.Error)
	}
	return resp.Data, nil
}

// Do 发一条请求并把负载解码进 out。
func (c *Client) Do(ctx context.Context, cmd string, args Args, out any) error {
	data, err := c.Call(ctx, cmd, args)
	if err != nil {
		return err
	}
	if out == nil || len(data) == 0 || string(data) == "null" {
		return nil
	}
	return json.Unmarshal(data, out)
}

func (c *Client) noInstanceErr(err error) error {
	avail := ListSockets(c.Dir)
	joined := strings.Join(avail, ", ")
	if joined == "" {
		joined = i18n.T("cmd.ctl.err.no_sockets")
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return errors.New(i18n.Tf("cmd.ctl.err.no_instance", "instance", c.Instance, "path", c.Path, "available", joined))
}
