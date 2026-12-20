package envclient

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Identity 运行端的稳定环境身份：env_id 跨进程重启沿用，绑定关系因此指向同一环境。
type Identity struct {
	EnvID    string `json:"env_id"`
	Name     string `json:"name"`
	Platform string `json:"platform"`
}

// EnsureIdentity 读取或生成 <profile>/runtime_identity.json；name 非空时覆盖名称并写回。
func EnsureIdentity(path, name, platform string) (Identity, error) {
	if strings.TrimSpace(path) == "" {
		return Identity{}, errors.New("envclient: identity path is empty")
	}
	if platform == "" {
		platform = runtime.GOOS
	}
	var id Identity
	raw, err := os.ReadFile(path)
	switch {
	case err == nil:
		if err := json.Unmarshal(raw, &id); err != nil {
			return Identity{}, fmt.Errorf("envclient: parse identity %s: %w", path, err)
		}
	case errors.Is(err, os.ErrNotExist):
		id = Identity{EnvID: newEnvID(), Name: defaultName(), Platform: platform}
	default:
		return Identity{}, fmt.Errorf("envclient: read identity %s: %w", path, err)
	}
	changed := false
	if id.EnvID == "" {
		id.EnvID = newEnvID()
		changed = true
	}
	if strings.TrimSpace(name) != "" && name != id.Name {
		id.Name = strings.TrimSpace(name)
		changed = true
	}
	if id.Name == "" {
		id.Name = defaultName()
		changed = true
	}
	if id.Platform == "" {
		id.Platform = platform
		changed = true
	}
	if changed || err != nil {
		if err := writeIdentity(path, id); err != nil {
			return Identity{}, err
		}
	}
	return id, nil
}

func defaultName() string {
	host, _ := os.Hostname()
	if host == "" {
		return "runtime"
	}
	return host
}

func newEnvID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("env-%d", os.Getpid())
	}
	return "env-" + hex.EncodeToString(b[:])
}

func writeIdentity(path string, id Identity) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("envclient: create identity dir: %w", err)
	}
	raw, err := json.MarshalIndent(id, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return fmt.Errorf("envclient: write identity: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("envclient: commit identity: %w", err)
	}
	return nil
}
