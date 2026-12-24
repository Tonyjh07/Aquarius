//go:build !windows

package boot

import (
	"context"
	"os"
	"os/signal"
	"syscall"
	"testing"
	"time"
)

// TestRuntimeStopSignalsCancelContext SIGTERM 必须能取消运行端循环，服务管理器停止时才能收尾退出。
func TestRuntimeStopSignalsCancelContext(t *testing.T) {
	ctx, stop := signal.NotifyContext(context.Background(), stopSignals()...)
	defer stop()
	if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatalf("send SIGTERM: %v", err)
	}
	select {
	case <-ctx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("SIGTERM did not cancel runtime context")
	}
}
