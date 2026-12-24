package decorate

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

type fakeRetryErr struct {
	retry bool
	after time.Duration
}

func (e *fakeRetryErr) Error() string             { return "fake store error" }
func (e *fakeRetryErr) Retryable() bool           { return e.retry }
func (e *fakeRetryErr) RetryAfter() time.Duration { return e.after }

type fakeBackupStore struct {
	failPut   int
	failGet   int
	failCheck int
	putBodies []string
	putCalls  int
	err       error
}

func (f *fakeBackupStore) Put(ctx context.Context, key string, r io.Reader, size int64) error {
	f.putCalls++
	b, _ := io.ReadAll(r)
	f.putBodies = append(f.putBodies, string(b))
	if f.failPut > 0 {
		f.failPut--
		return f.err
	}
	return nil
}
func (f *fakeBackupStore) Get(ctx context.Context, key string) (io.ReadCloser, int64, error) {
	if f.failGet > 0 {
		f.failGet--
		return nil, 0, f.err
	}
	return io.NopCloser(bytes.NewReader([]byte("ok"))), 2, nil
}
func (f *fakeBackupStore) Stat(ctx context.Context, key string) (port.BackupObject, error) {
	return port.BackupObject{Key: key}, nil
}
func (f *fakeBackupStore) List(ctx context.Context, prefix string) ([]port.BackupObject, error) {
	return nil, nil
}
func (f *fakeBackupStore) Delete(ctx context.Context, key string) error { return nil }
func (f *fakeBackupStore) Check(ctx context.Context) error {
	if f.failCheck > 0 {
		f.failCheck--
		return f.err
	}
	return nil
}

func TestBackupRetryReplaysBodyAndHonorsRetryAfter(t *testing.T) {
	inner := &fakeBackupStore{failPut: 2, err: &fakeRetryErr{retry: true, after: 3 * time.Second}}
	var slept []time.Duration
	r := NewBackupRetry(inner, BackupRetryOptions{
		MaxAttempts: 4, BaseDelay: 100 * time.Millisecond,
		Sleep: func(ctx context.Context, d time.Duration) error { slept = append(slept, d); return nil },
	})
	if err := r.Put(context.Background(), "k", bytes.NewReader([]byte("payload")), 7); err != nil {
		t.Fatalf("Put: %v", err)
	}
	if inner.putCalls != 3 || len(inner.putBodies) != 3 {
		t.Fatalf("calls=%d bodies=%d", inner.putCalls, len(inner.putBodies))
	}
	for i, b := range inner.putBodies {
		if b != "payload" {
			t.Errorf("attempt %d body = %q", i, b)
		}
	}
	if len(slept) != 2 || slept[0] != 3*time.Second || slept[1] != 3*time.Second {
		t.Fatalf("delays = %v", slept)
	}

	// Non-retryable fails immediately.
	inner2 := &fakeBackupStore{failGet: 5, err: errors.New("bad request")}
	r2 := NewBackupRetry(inner2, BackupRetryOptions{Sleep: func(context.Context, time.Duration) error { t.Fatal("must not sleep"); return nil }})
	if _, _, err := r2.Get(context.Background(), "k"); err == nil {
		t.Fatal("expected error")
	}
	if inner2.failGet != 4 {
		t.Fatalf("non-retryable retried")
	}

	// Exhausted attempts return last error.
	inner3 := &fakeBackupStore{failCheck: 10, err: &fakeRetryErr{retry: true}}
	count := 0
	r3 := NewBackupRetry(inner3, BackupRetryOptions{MaxAttempts: 3, BaseDelay: time.Millisecond, Sleep: func(context.Context, time.Duration) error { count++; return nil }})
	if err := r3.Check(context.Background()); err == nil {
		t.Fatal("expected exhausted error")
	}
	if count != 2 || inner3.failCheck != 7 {
		t.Fatalf("sleeps=%d remaining=%d", count, inner3.failCheck)
	}

	// Context cancellation during backoff aborts.
	inner4 := &fakeBackupStore{failGet: 5, err: &fakeRetryErr{retry: true}}
	r4 := NewBackupRetry(inner4, BackupRetryOptions{BaseDelay: time.Hour})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := r4.Get(ctx, "k"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel err = %v", err)
	}
}
