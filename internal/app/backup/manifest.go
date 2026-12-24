package backup

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/common/backupkey"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

var emptySHA256 = func() string {
	h := sha256.Sum256(nil)
	return hex.EncodeToString(h[:])
}()

func decodeManifestJSON(data []byte) (*Manifest, error) {
	var m Manifest
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("%s", i18n.Tf("backup.err.manifest_decode", "err", err))
	}
	if err := validateManifest(&m); err != nil {
		return nil, err
	}
	return &m, nil
}

func validConversationID(id string) bool {
	if id == "" || id == "." || id == ".." || len(id) > 128 || strings.HasPrefix(id, "quota-") {
		return false
	}
	if strings.ContainsAny(id, `/\:`) || controlRe.MatchString(id) {
		return false
	}
	return true
}

func validManifestPath(p string) bool {
	if !backupkey.Valid(p) {
		return false
	}
	if p == "config.json" || p == "memories.md" || p == "skill-installs.json" {
		return true
	}
	switch {
	case strings.HasPrefix(p, "conversations/"):
		rest := strings.TrimPrefix(p, "conversations/")
		if strings.Contains(rest, "/") {
			return false
		}
		if strings.HasSuffix(rest, ".json") {
			return validConversationID(strings.TrimSuffix(rest, ".json"))
		}
		if strings.HasSuffix(rest, ".memory.md") {
			return validConversationID(strings.TrimSuffix(rest, ".memory.md"))
		}
		return false
	case strings.HasPrefix(p, "attachments/"):
		return hashRe.MatchString(strings.TrimPrefix(p, "attachments/"))
	case strings.HasPrefix(p, "characters/"), strings.HasPrefix(p, "skills/"),
		strings.HasPrefix(p, "plugins/"), strings.HasPrefix(p, "plugin-data/"),
		strings.HasPrefix(p, "tasks/"), strings.HasPrefix(p, "scripts/"):
		return true
	}
	return false
}

func validateManifest(m *Manifest) error {
	if err := validateManifestHeader(m); err != nil {
		return err
	}
	files, attachFiles, dirs, err := validateManifestFiles(m.Files)
	if err != nil {
		return err
	}
	for d := range dirs {
		if files[d] != nil {
			return fmt.Errorf("%s", i18n.Tf("backup.err.manifest_conflict", "path", d))
		}
	}
	if err := validateManifestConversations(m.Conversations, files, attachFiles); err != nil {
		return err
	}
	if !sort.SliceIsSorted(m.Files, func(i, j int) bool { return m.Files[i].Path < m.Files[j].Path }) {
		return fmt.Errorf("%s", i18n.T("backup.err.manifest_files_unsorted"))
	}
	return nil
}

func validateManifestHeader(m *Manifest) error {
	if m.Format != ManifestFormat {
		return fmt.Errorf("%s", i18n.Tf("backup.err.manifest_format", "got", m.Format))
	}
	if m.Version != FormatVersion {
		return fmt.Errorf("%s", i18n.Tf("backup.err.manifest_version", "got", m.Version))
	}
	if !snapshotIDRe.MatchString(m.SnapshotID) {
		return fmt.Errorf("%s", i18n.Tf("backup.err.manifest_snapshot_id", "id", m.SnapshotID))
	}
	if _, err := time.Parse(time.RFC3339, m.CreatedAt); err != nil {
		return fmt.Errorf("%s", i18n.T("backup.err.manifest_created"))
	}
	return nil
}

func validateManifestFiles(list []ManifestFile) (map[string]*ManifestFile, map[string]bool, map[string]bool, error) {
	files := map[string]*ManifestFile{}
	dirs := map[string]bool{}
	attachFiles := map[string]bool{}
	for i := range list {
		f := &list[i]
		if !validManifestPath(f.Path) {
			return nil, nil, nil, fmt.Errorf("%s", i18n.Tf("backup.err.manifest_path", "path", f.Path))
		}
		if files[f.Path] != nil {
			return nil, nil, nil, fmt.Errorf("%s", i18n.Tf("backup.err.manifest_duplicate", "path", f.Path))
		}
		// 登记所有父目录，再检查文件与目录是否互占同一路径。
		parts := strings.Split(f.Path, "/")
		for n := 1; n < len(parts); n++ {
			dirs[strings.Join(parts[:n], "/")] = true
		}
		if f.Size < 0 || !hashRe.MatchString(f.SHA256) {
			return nil, nil, nil, fmt.Errorf("%s", i18n.Tf("backup.err.manifest_file", "path", f.Path))
		}
		var sum int64
		ids := map[string]bool{}
		for _, ch := range f.Chunks {
			if !hashRe.MatchString(ch.ID) || ch.Size <= 0 {
				return nil, nil, nil, fmt.Errorf("%s", i18n.Tf("backup.err.manifest_chunk", "path", f.Path))
			}
			if ids[ch.ID] {
				return nil, nil, nil, fmt.Errorf("%s", i18n.Tf("backup.err.manifest_chunk_dup", "path", f.Path))
			}
			ids[ch.ID] = true
			sum += ch.Size
		}
		if sum != f.Size {
			return nil, nil, nil, fmt.Errorf("%s", i18n.Tf("backup.err.manifest_size", "path", f.Path))
		}
		if f.Size == 0 && (len(f.Chunks) != 0 || f.SHA256 != emptySHA256) {
			return nil, nil, nil, fmt.Errorf("%s", i18n.Tf("backup.err.manifest_empty", "path", f.Path))
		}
		files[f.Path] = f
		if strings.HasPrefix(f.Path, "attachments/") {
			attachFiles[strings.TrimPrefix(f.Path, "attachments/")] = true
		}
	}
	return files, attachFiles, dirs, nil
}

func validateManifestConversations(convs []ManifestConversation, files map[string]*ManifestFile, attachFiles map[string]bool) error {
	convSeen := map[string]bool{}
	refAttach := map[string]bool{}
	var prev string
	for i, c := range convs {
		if !validConversationID(c.ID) || convSeen[c.ID] {
			return fmt.Errorf("%s", i18n.Tf("backup.err.manifest_conv", "id", c.ID))
		}
		if i > 0 && c.ID < prev {
			return fmt.Errorf("%s", i18n.T("backup.err.manifest_unsorted"))
		}
		prev = c.ID
		convSeen[c.ID] = true
		if files["conversations/"+c.ID+".json"] == nil {
			return fmt.Errorf("%s", i18n.Tf("backup.err.manifest_conv_missing", "id", c.ID))
		}
		hasMem := files["conversations/"+c.ID+".memory.md"] != nil
		if c.HasMemory != hasMem {
			return fmt.Errorf("%s", i18n.Tf("backup.err.manifest_memory", "id", c.ID))
		}
		seen := map[string]bool{}
		for _, h := range c.Attachments {
			if !hashRe.MatchString(h) || seen[h] {
				return fmt.Errorf("%s", i18n.Tf("backup.err.manifest_attach", "hash", h))
			}
			seen[h] = true
			if files["attachments/"+h] == nil {
				return fmt.Errorf("%s", i18n.Tf("backup.err.manifest_attach_missing", "hash", h))
			}
			refAttach[h] = true
		}
	}
	for h := range attachFiles {
		if !refAttach[h] {
			return fmt.Errorf("%s", i18n.Tf("backup.err.manifest_attach_orphan", "hash", h))
		}
	}
	return nil
}
