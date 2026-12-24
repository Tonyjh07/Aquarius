package decorate

import (
	"bytes"
	"context"
	"io"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

type flakyBodyStore struct {
	gets int
}

func (s *flakyBodyStore) Get(ctx context.Context, key string) (io.ReadCloser, int64, error) {
	s.gets++
	if s.gets == 1 {
		return &failAfterReader{data: []byte("hello world"), failAt: 5, err: &fakeRetryErr{retry: true}}, 11, nil
	}
	return io.NopCloser(bytes.NewReader([]byte("hello world"))), 11, nil
}
func (s *flakyBodyStore) Put(context.Context, string, io.Reader, int64) error { return nil }
func (s *flakyBodyStore) Stat(context.Context, string) (port.BackupObject, error) {
	return port.BackupObject{}, nil
}
func (s *flakyBodyStore) List(context.Context, string) ([]port.BackupObject, error) { return nil, nil }
func (s *flakyBodyStore) Delete(context.Context, string) error                      { return nil }
func (s *flakyBodyStore) Check(context.Context) error                               { return nil }

type failAfterReader struct {
	data   []byte
	failAt int
	err    error
	failed bool
}

func (r *failAfterReader) Read(p []byte) (int, error) {
	if !r.failed {
		r.failed = true
		n := copy(p, r.data[:r.failAt])
		return n, r.err
	}
	return 0, io.EOF
}

func (r *failAfterReader) Close() error { return nil }

// TestBackupRetryGetRetriesBodyRead 响应体读取中断线也能重试，且已读前缀不重复、不丢失。
func TestBackupRetryGetRetriesBodyRead(t *testing.T) {
	inner := &flakyBodyStore{}
	var slept []time.Duration
	r := NewBackupRetry(inner, BackupRetryOptions{
		MaxAttempts: 3, BaseDelay: 10 * time.Millisecond,
		Sleep: func(ctx context.Context, d time.Duration) error { slept = append(slept, d); return nil },
	})
	rc, size, err := r.Get(context.Background(), "objects/ab/x")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if size != 11 {
		t.Fatalf("size = %d, want 11", size)
	}
	data, err := io.ReadAll(rc)
	if cerr := rc.Close(); cerr != nil {
		t.Fatalf("Close: %v", cerr)
	}
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	if string(data) != "hello world" {
		t.Fatalf("body = %q, want %q", data, "hello world")
	}
	if inner.gets != 2 || len(slept) != 1 {
		t.Fatalf("gets=%d sleeps=%v", inner.gets, slept)
	}
}
