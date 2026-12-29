package remoteui

// connect.go 界面端本地连接参数（profile 下的 ui_connect.json）：只存服务器地址与设备名，
// **不存访问令牌**——令牌仍是命令行/环境变量/连接页的一次性输入，不落磁盘（不进配置、不进
// 日志与会话树）。

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/port/wire"
)

// ConnectFileName 界面端连接参数文件名（与 ui_identity.json 同目录，随 profile 走）。
const ConnectFileName = "ui_connect.json"

// ConnectConfig 界面端保存的连接参数。
type ConnectConfig struct {
	URL  string `json:"url"`
	Name string `json:"name,omitempty"`
}

// LoadConnect 读已保存的连接参数。文件不存在时 found=false 且不报错；文件损坏或地址不合法
// 按坏文件报错，由调用方决定回落（启动期回落为打开连接页）。
func LoadConnect(path string) (cfg ConnectConfig, found bool, err error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return ConnectConfig{}, false, nil
	}
	if err != nil {
		return ConnectConfig{}, false, fmt.Errorf("remoteui: read connect file: %w", err)
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return ConnectConfig{}, false, fmt.Errorf("remoteui: parse connect file: %w", err)
	}
	norm, err := wire.NormalizeBaseURL(cfg.URL)
	if err != nil {
		return ConnectConfig{}, false, err
	}
	cfg.URL = norm
	cfg.Name = strings.TrimSpace(cfg.Name)
	return cfg, true, nil
}

// SaveConnect 写连接参数（0600，临时文件 + rename 原子替换）。地址先按同一规则校验与规范化。
func SaveConnect(path string, cfg ConnectConfig) error {
	norm, err := wire.NormalizeBaseURL(cfg.URL)
	if err != nil {
		return err
	}
	cfg.URL = norm
	cfg.Name = strings.TrimSpace(cfg.Name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("remoteui: create connect dir: %w", err)
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return fmt.Errorf("remoteui: write connect file: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("remoteui: commit connect file: %w", err)
	}
	return nil
}
