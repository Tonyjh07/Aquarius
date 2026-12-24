package boot

import (
	"context"

	v1 "github.com/Tonyjh07/Aquarius/pluginapi"

	"github.com/Tonyjh07/Aquarius/internal/adapter/secretbin"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// pluginsecrets.go 插件命名空间密钥的实现（PLGSEC）：把密钥库里本插件前缀的读写删
// 包成 pluginapi.SecretStore，并在写入/删除时落一条审计（只记键名与字节数，不记值）。
// 命名空间在这里按插件名绑定死，插件拿到的句柄改不了别人的命名空间；内核 secret:<name>
// 读链与 SecretResolver 不经过这里，插件命名空间也与环境变量、SecretProvider 不互通。

type pluginSecretStore struct {
	plugin string
	bin    *secretbin.Store
	audit  port.PluginSecretAudit
}

var _ v1.SecretStore = (*pluginSecretStore)(nil)

// pluginSecretStoreFor 为单个插件绑定命名空间。密钥库没接上时返回 nil，由插件宿主
// 决定扩展是否可见；不因此拒载插件。
func (w *wiring) pluginSecretStoreFor(plugin string) v1.SecretStore {
	if w.secretsBin == nil {
		return nil
	}
	var audit port.PluginSecretAudit
	if w.audit != nil {
		audit = w.audit
	}
	return &pluginSecretStore{plugin: plugin, bin: w.secretsBin, audit: audit}
}

func (s *pluginSecretStore) Get(ctx context.Context, key string) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	return s.bin.PluginGet(ctx, s.plugin, key)
}

func (s *pluginSecretStore) Put(ctx context.Context, key, value string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	err := s.bin.PluginPut(ctx, s.plugin, key, value)
	s.auditWrite(key, "put", len(value), err)
	return err
}

func (s *pluginSecretStore) Delete(ctx context.Context, key string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	n, err := s.bin.PluginDelete(ctx, s.plugin, key)
	s.auditWrite(key, "delete", n, err)
	return err
}

func (s *pluginSecretStore) auditWrite(key, action string, bytes int, err error) {
	if s.audit == nil {
		return
	}
	errMsg := ""
	if err != nil {
		errMsg = err.Error()
	}
	s.audit.PluginSecret(s.plugin, key, action, bytes, err == nil, errMsg)
}
