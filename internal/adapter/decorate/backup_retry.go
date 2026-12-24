package decorate

import (
	"context"
	"errors"
	"io"
	"os"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

// BackupRetryOptions 传输重试参数（零值用默认值）。
type BackupRetryOptions struct {
	MaxAttempts int
	BaseDelay   time.Duration
	Sleep       func(context.Context, time.Duration) error
}

// BackupRetry 给备份对象存储套有限次重试：只重试适配器声明可重试的错误（瞬时网络、
// 429、5xx），尊重 Retry-After；其余错误立即返回。
type BackupRetry struct {
	inner port.BackupStore
	opts  BackupRetryOptions
}

var _ port.BackupStore = (*BackupRetry)(nil)

// NewBackupRetry 包装备份存储。
func NewBackupRetry(inner port.BackupStore, opts BackupRetryOptions) *BackupRetry {
	if opts.MaxAttempts <= 0 {
		opts.MaxAttempts = 4
	}
	if opts.BaseDelay <= 0 {
		opts.BaseDelay = 200 * time.Millisecond
	}
	if opts.Sleep == nil {
		opts.Sleep = backupSleepCtx
	}
	return &BackupRetry{inner: inner, opts: opts}
}

func backupSleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func retryable(err error) (bool, time.Duration) {
	var r port.BackupRetryable
	if errors.As(err, &r) && r.Retryable() {
		return true, r.RetryAfter()
	}
	return false, 0
}

func (b *BackupRetry) delay(attempt int, after time.Duration) time.Duration {
	delay := b.opts.BaseDelay << attempt
	if after > delay {
		delay = after
	}
	if delay > 5*time.Minute {
		delay = 5 * time.Minute
	}
	return delay
}

func (b *BackupRetry) call(ctx context.Context, fn func() error) error {
	var last error
	for attempt := 0; attempt < b.opts.MaxAttempts; attempt++ {
		err := fn()
		if err == nil {
			return nil
		}
		last = err
		ok, after := retryable(err)
		if !ok || attempt == b.opts.MaxAttempts-1 {
			return err
		}
		if serr := b.opts.Sleep(ctx, b.delay(attempt, after)); serr != nil {
			return serr
		}
	}
	return last
}

func (b *BackupRetry) Put(ctx context.Context, key string, r io.Reader, size int64) error {
	// Put 需要可重放的请求体：把入参落到临时文件，每次尝试从头读。
	tmp, err := os.CreateTemp("", "aq-backup-put-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := io.Copy(tmp, r); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return b.call(ctx, func() error {
		f, err := os.Open(name)
		if err != nil {
			return err
		}
		defer f.Close()
		return b.inner.Put(ctx, key, f, size)
	})
}

func (b *BackupRetry) Get(ctx context.Context, key string) (io.ReadCloser, int64, error) {
	var rc io.ReadCloser
	var size int64
	err := b.call(ctx, func() error {
		var err error
		rc, size, err = b.inner.Get(ctx, key)
		return err
	})
	if err != nil {
		return nil, 0, err
	}
	return &retryGetReader{b: b, key: key, ctx: ctx, rc: rc}, size, nil
}

// retryGetReader 让响应体读取阶段的瞬时断连也能重试：重新 Get 并丢弃已读前缀，
// 调用方看到的仍是同一份字节流。已读偏移与尝试次数在 Close 前持续累计。
type retryGetReader struct {
	b        *BackupRetry
	key      string
	ctx      context.Context
	rc       io.ReadCloser
	off      int64
	attempts int
}

func (r *retryGetReader) Close() error {
	if r.rc == nil {
		return nil
	}
	err := r.rc.Close()
	r.rc = nil
	return err
}

// wait 判断读取阶段的错误是否还能退避重试；次数上限与 call 共用同一份配置。
func (r *retryGetReader) wait(err error) bool {
	if r.ctx.Err() != nil {
		return false
	}
	ok, after := retryable(err)
	if !ok || r.attempts >= r.b.opts.MaxAttempts-1 {
		return false
	}
	delay := r.b.delay(r.attempts, after)
	r.attempts++
	return r.b.opts.Sleep(r.ctx, delay) == nil
}

func (r *retryGetReader) Read(p []byte) (int, error) {
	for {
		if r.rc == nil {
			rc, _, err := r.b.inner.Get(r.ctx, r.key)
			if err == nil && r.off > 0 {
				if _, serr := io.CopyN(io.Discard, rc, r.off); serr != nil {
					_ = rc.Close()
					rc = nil
					err = serr
				}
			}
			if err != nil {
				if !r.wait(err) {
					return 0, err
				}
				continue
			}
			r.rc = rc
		}
		n, err := r.rc.Read(p)
		r.off += int64(n)
		if err == nil || err == io.EOF {
			return n, err
		}
		_ = r.rc.Close()
		r.rc = nil
		if !r.wait(err) {
			return n, err
		}
		if n > 0 {
			return n, nil
		}
	}
}

func (b *BackupRetry) Stat(ctx context.Context, key string) (port.BackupObject, error) {
	var obj port.BackupObject
	err := b.call(ctx, func() error {
		var err error
		obj, err = b.inner.Stat(ctx, key)
		return err
	})
	return obj, err
}

func (b *BackupRetry) List(ctx context.Context, prefix string) ([]port.BackupObject, error) {
	var out []port.BackupObject
	err := b.call(ctx, func() error {
		var err error
		out, err = b.inner.List(ctx, prefix)
		return err
	})
	return out, err
}

func (b *BackupRetry) Delete(ctx context.Context, key string) error {
	return b.call(ctx, func() error { return b.inner.Delete(ctx, key) })
}

func (b *BackupRetry) Check(ctx context.Context) error {
	return b.call(ctx, func() error { return b.inner.Check(ctx) })
}
