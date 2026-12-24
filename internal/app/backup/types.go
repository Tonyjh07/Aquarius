// Package backup 实现 profile 级异机备份：选择器、会话附件闭包、内容寻址增量仓库、
// 可选口令加密、保留与 GC，以及整份快照恢复到新 profile。
package backup

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/common/schedule"
)

const (
	// RepoFormat 仓库元数据格式标识。
	RepoFormat = "aquarius-backup"
	// ManifestFormat 快照清单格式标识。
	ManifestFormat = "aquarius-backup-manifest"
	// FormatVersion 当前仓库与清单版本。
	FormatVersion = 1
	// EncryptionAES 口令加密模式。
	EncryptionAES = "aes-256-gcm"
	// EncryptionNone 明文模式。
	EncryptionNone = "none"
	// DefaultKeep 目标保留快照数缺省。
	DefaultKeep = 7
	// DefaultChunkMin / Avg / Max FastCDC 缺省分块参数。
	DefaultChunkMin = 65536
	DefaultChunkAvg = 262144
	DefaultChunkMax = 1048576
)

// TargetConfig 一个备份目标配置（配置中 backup.targets.<name> 的一项）。
type TargetConfig struct {
	Name       string           `json:"-"`
	Kind       string           `json:"kind"`
	Enabled    *bool            `json:"enabled,omitempty"`
	Items      []string         `json:"items"`
	Schedule   *schedule.Config `json:"schedule,omitempty"`
	Keep       int              `json:"keep,omitempty"`
	Passphrase string           `json:"passphrase,omitempty"`
	Options    json.RawMessage  `json:"options"`
}

// IsEnabled 目标是否启用（键缺失 = 启用）。
func (t TargetConfig) IsEnabled() bool { return t.Enabled == nil || *t.Enabled }

// EffectiveKeep 缺省或非正的保留数都归默认 7。
func (t TargetConfig) EffectiveKeep() int {
	if t.Keep <= 0 {
		return DefaultKeep
	}
	return t.Keep
}

// ValidTargetName 目标名校验：非空、无首尾空白、无斜杠/反斜杠/控制字符，长度不超过 64。
func ValidTargetName(name string) bool {
	if name == "" || len(name) > 64 || strings.TrimSpace(name) != name {
		return false
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f || r == '/' || r == '\\' {
			return false
		}
	}
	return true
}

// ParseTarget 严格解码一个目标配置并校验公共字段；options 由调用方按 kind 再校验。
func ParseTarget(name string, raw json.RawMessage) (TargetConfig, error) {
	var t TargetConfig
	t.Name = name
	if !ValidTargetName(name) {
		return t, fmt.Errorf("%s", i18n.Tf("backup.err.target_name", "name", name))
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&t); err != nil {
		return t, fmt.Errorf("%s", i18n.Tf("backup.err.target_decode", "name", name, "err", err))
	}
	if strings.TrimSpace(t.Kind) == "" {
		return t, fmt.Errorf("%s", i18n.Tf("backup.err.target_kind_required", "name", name))
	}
	items, err := validateItems(t.Items)
	if err != nil {
		return t, fmt.Errorf("%s", i18n.Tf("backup.err.target_items", "name", name, "err", err))
	}
	t.Items = items
	if t.Schedule != nil {
		if _, err := schedule.Parse(*t.Schedule); err != nil {
			return t, fmt.Errorf("%s", i18n.Tf("backup.err.target_schedule", "name", name, "err", err))
		}
	}
	if t.Passphrase != "" && !validSecretRef(t.Passphrase) {
		return t, fmt.Errorf("%s", i18n.Tf("backup.err.target_passphrase", "name", name))
	}
	return t, nil
}

func validSecretRef(ref string) bool {
	return strings.HasPrefix(ref, "secret:") && strings.TrimSpace(strings.TrimPrefix(ref, "secret:")) != ""
}

// ParseRestoreTarget 解析恢复入口的目标定义（kind / 可选 passphrase / options）；
// items、schedule、keep 可省，出现时也不参与恢复。
func ParseRestoreTarget(name string, raw json.RawMessage) (TargetConfig, error) {
	var t TargetConfig
	t.Name = name
	if !ValidTargetName(name) {
		return t, fmt.Errorf("%s", i18n.Tf("backup.err.target_name", "name", name))
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&t); err != nil {
		return t, fmt.Errorf("%s", i18n.Tf("backup.err.target_decode", "name", name, "err", err))
	}
	if strings.TrimSpace(t.Kind) == "" {
		return t, fmt.Errorf("%s", i18n.Tf("backup.err.target_kind_required", "name", name))
	}
	if t.Passphrase != "" && !validSecretRef(t.Passphrase) {
		return t, fmt.Errorf("%s", i18n.Tf("backup.err.target_passphrase", "name", name))
	}
	return t, nil
}

// Selector 解析后的备份项选择器。
type Selector struct {
	Raw            string
	Kind           string // all / conversations / conversation / tag / pinned / config / memory / characters / skills / plugins / plugin-data / automation
	ConversationID string
	Tag            string
}

// ParseSelector 解析并校验一条 items 写法。
func ParseSelector(raw string) (Selector, error) {
	s := strings.TrimSpace(raw)
	switch s {
	case "all", "conversations", "conversations:pinned", "config", "memory", "characters", "skills", "plugins", "plugin-data", "automation":
		kind := s
		if s == "conversations:pinned" {
			kind = "pinned"
		}
		return Selector{Raw: s, Kind: kind}, nil
	}
	if rest, ok := strings.CutPrefix(s, "conversations:tag:"); ok {
		if rest == "" {
			return Selector{}, fmt.Errorf("%s", i18n.Tf("backup.err.selector", "item", raw))
		}
		return Selector{Raw: s, Kind: "tag", Tag: rest}, nil
	}
	if rest, ok := strings.CutPrefix(s, "conversations:"); ok {
		if rest == "" || strings.ContainsAny(rest, `/\:`) {
			return Selector{}, fmt.Errorf("%s", i18n.Tf("backup.err.selector", "item", raw))
		}
		return Selector{Raw: s, Kind: "conversation", ConversationID: rest}, nil
	}
	return Selector{}, fmt.Errorf("%s", i18n.Tf("backup.err.selector", "item", raw))
}

func validateItems(items []string) ([]string, error) {
	if len(items) == 0 {
		return nil, fmt.Errorf("%s", i18n.T("backup.err.items_empty"))
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(items))
	for _, it := range items {
		if _, err := ParseSelector(it); err != nil {
			return nil, err
		}
		if !seen[it] {
			seen[it] = true
			out = append(out, it)
		}
	}
	return out, nil
}

// ── 仓库与清单形状 ──

// KDF 参数（Argon2id）。
type KDF struct {
	Name      string `json:"name"`
	Salt      string `json:"salt"`
	Time      uint32 `json:"time"`
	MemoryKiB uint32 `json:"memory_kib"`
	Threads   uint8  `json:"threads"`
	KeyLen    uint32 `json:"key_len"`
}

// WrappedKey 被口令包装的仓库主密钥。
type WrappedKey struct {
	Nonce      string `json:"nonce"`
	Ciphertext string `json:"ciphertext"`
}

// Chunking FastCDC 参数。
type Chunking struct {
	Name string `json:"name"`
	Min  int    `json:"min"`
	Avg  int    `json:"avg"`
	Max  int    `json:"max"`
}

// Repo 仓库元数据 repo.json。
type Repo struct {
	Format     string      `json:"format"`
	Version    int         `json:"version"`
	Profile    string      `json:"profile"`
	CreatedAt  string      `json:"created_at"`
	Encryption string      `json:"encryption"`
	KDF        *KDF        `json:"kdf,omitempty"`
	WrappedKey *WrappedKey `json:"wrapped_key,omitempty"`
	Chunking   Chunking    `json:"chunking"`
}

// Manifest 快照清单。
type Manifest struct {
	Format        string                 `json:"format"`
	Version       int                    `json:"version"`
	SnapshotID    string                 `json:"snapshot_id"`
	CreatedAt     string                 `json:"created_at"`
	AppVersion    string                 `json:"app_version"`
	Selectors     []string               `json:"selectors"`
	Conversations []ManifestConversation `json:"conversations"`
	Files         []ManifestFile         `json:"files"`
}

// ManifestConversation 清单里的会话解析结果。
type ManifestConversation struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Nodes       int      `json:"nodes"`
	HasMemory   bool     `json:"has_memory"`
	Attachments []string `json:"attachments"`
}

// ManifestFile 清单里的一个文件及其分块引用。
type ManifestFile struct {
	Path   string          `json:"path"`
	Size   int64           `json:"size"`
	SHA256 string          `json:"sha256"`
	Chunks []ManifestChunk `json:"chunks"`
}

// ManifestChunk 一个块引用。
type ManifestChunk struct {
	ID   string `json:"id"`
	Size int64  `json:"size"`
}

// SkippedConversation 因缺失或损坏被跳过的会话。
type SkippedConversation struct {
	Conversation string `json:"conversation"`
	Reason       string `json:"reason"`
}

// SnapshotInfo 列表与报告用的快照摘要。
type SnapshotInfo struct {
	ID            string
	Key           string
	CreatedAt     time.Time
	AppVersion    string
	Profile       string
	Encryption    string
	Conversations int
	Files         int
	Bytes         int64
	Size          int64
}

// RestoreReceipt 恢复完成回执。
type RestoreReceipt struct {
	SnapshotID    string
	SnapshotTime  time.Time
	Encryption    string
	Profile       string
	Conversations int
	Files         int
	Bytes         int64
	NewProfile    string
	SecretRefs    []string
}

var (
	hashRe       = regexp.MustCompile(`^[0-9a-f]{64}$`)
	snapshotIDRe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,80}$`)
	controlRe    = regexp.MustCompile(`[\x00-\x1f\x7f]`)
)

func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := io.ReadFull(rand.Reader, b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func nowText(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// StatusText 最近一次运行状态的展示文案（ok / partial / failed；未知值原样返回）。
func StatusText(status string) string {
	switch status {
	case "ok":
		return i18n.T("backup.status.ok")
	case "partial":
		return i18n.T("backup.status.partial")
	case "failed":
		return i18n.T("backup.status.failed")
	default:
		return status
	}
}
