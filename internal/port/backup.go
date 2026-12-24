package port

import (
	"context"
	"errors"
	"io"
	"time"
)

// BackupObject 备份仓库里的一个对象（块、清单或仓库元数据）。
type BackupObject struct {
	Key     string // 逻辑 key，POSIX 分隔，如 objects/ab/<id>
	Size    int64
	ModTime time.Time
}

// BackupStore 备份对象存储端口。适配器只做对象原语，分块、加密、清单、保留与恢复全在引擎。
type BackupStore interface {
	Put(ctx context.Context, key string, r io.Reader, size int64) error
	Get(ctx context.Context, key string) (io.ReadCloser, int64, error)
	Stat(ctx context.Context, key string) (BackupObject, error)
	List(ctx context.Context, prefix string) ([]BackupObject, error)
	Delete(ctx context.Context, key string) error
	Check(ctx context.Context) error
}

// ErrBackupNotFound 对象不存在（用于区分缺失与内容损坏）。
var ErrBackupNotFound = errors.New("backup: object not found")

// BackupRetryable 适配器错误可选实现的接口：告诉传输装饰层是否可重试与等待多久。
type BackupRetryable interface {
	Retryable() bool
	RetryAfter() time.Duration
}
