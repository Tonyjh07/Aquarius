package remoteui

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

// Identity 桌面界面端的稳定设备身份：client_id 重连沿用，设备名与平台随握手和上行请求上报。
type Identity struct {
	ClientID string `json:"client_id"`
	Name     string `json:"name"`
	Platform string `json:"platform"`
}

// EnsureIdentity 读界面标识文件；不存在则生成并写入。name 非空时覆盖设备名并写回。
// platform 为空时保留原值或回落 "desktop"。
func EnsureIdentity(path, name, platform string) (Identity, error) {
	if strings.TrimSpace(path) == "" {
		return Identity{}, errors.New("remoteui: identity path is empty")
	}
	if platform == "" {
		platform = "desktop"
	}
	var id Identity
	raw, err := os.ReadFile(path)
	switch {
	case err == nil:
		if err := json.Unmarshal(raw, &id); err != nil {
			return Identity{}, fmt.Errorf("remoteui: parse identity %s: %w", path, err)
		}
	case errors.Is(err, os.ErrNotExist):
		id = Identity{ClientID: newDeviceID(), Name: defaultName(), Platform: platform}
	default:
		return Identity{}, fmt.Errorf("remoteui: read identity %s: %w", path, err)
	}
	changed := false
	if id.ClientID == "" {
		id.ClientID = newDeviceID()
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
		return i18n.T("remote.default_name")
	}
	return host
}

func newDeviceID() string {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "ui-" + hex.EncodeToString([]byte(fmt.Sprintf("%d", os.Getpid())))
	}
	return "ui-" + hex.EncodeToString(b[:])
}

func writeIdentity(path string, id Identity) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("remoteui: create identity dir: %w", err)
	}
	raw, err := json.MarshalIndent(id, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return fmt.Errorf("remoteui: write identity: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("remoteui: commit identity: %w", err)
	}
	return nil
}
