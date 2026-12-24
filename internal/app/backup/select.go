package backup

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

type inputFile struct {
	Path   string
	Source string
	Size   int64
	// Data 非 nil 时作为上传内容（扫描时一次读到的会话树/会话记忆），
	// 避免扫描与上传之间文件被改写导致清单与内容/附件闭包不一致。
	Data []byte
	// WantSHA 非空时上传后核对整文件 SHA-256（附件按内容寻址，必须与文件名一致）。
	WantSHA string
}

type scanResult struct {
	files         map[string]*inputFile
	conversations []ManifestConversation
	skipped       []SkippedConversation
	symlinks      int
}

type rawPart struct {
	Kind   string   `json:"kind"`
	Ref    *blobRef `json:"ref"`
	Inject *struct {
		Parts []rawPart `json:"parts"`
	} `json:"inject"`
}

type blobRef struct {
	Hash string `json:"hash"`
}

type rawTree struct {
	ID     string                     `json:"id"`
	Title  string                     `json:"title"`
	Tags   []string                   `json:"tags"`
	Pinned bool                       `json:"pinned"`
	Nodes  map[string]json.RawMessage `json:"nodes"`
}

type rawNode struct {
	Content []rawPart `json:"content"`
}

type treeMeta struct {
	id     string
	title  string
	tags   []string
	pinned bool
	nodes  int
	hashes []string
}

type selectorFlags struct {
	wantConvs  bool
	wantPinned bool
	wantTags   map[string]bool
	explicit   map[string]bool
	groups     map[string]bool
}

func parseSelectorFlags(selectors []Selector) selectorFlags {
	f := selectorFlags{wantTags: map[string]bool{}, explicit: map[string]bool{}, groups: map[string]bool{}}
	for _, s := range selectors {
		switch s.Kind {
		case "all":
			f.wantConvs = true
			for _, g := range []string{"config", "memory", "characters", "skills", "plugins", "plugin-data", "automation"} {
				f.groups[g] = true
			}
		case "conversations":
			f.wantConvs = true
		case "pinned":
			f.wantPinned = true
		case "tag":
			f.wantTags[s.Tag] = true
		case "conversation":
			f.explicit[s.ConversationID] = true
		default:
			f.groups[s.Kind] = true
		}
	}
	return f
}

func scanProfile(dir string, selectors []Selector) (*scanResult, error) {
	res := &scanResult{files: map[string]*inputFile{}}
	flags := parseSelectorFlags(selectors)
	if err := res.scanConversations(dir, flags); err != nil {
		return nil, err
	}
	groups := flags.groups
	if groups["config"] {
		if err := res.addOptionalFile(dir, "config.json", "config.json"); err != nil {
			return nil, err
		}
	}
	if groups["memory"] {
		if err := res.addOptionalFile(dir, "memories.md", "memories.md"); err != nil {
			return nil, err
		}
	}
	if groups["characters"] {
		if err := res.addTree(dir, "characters", func(rel string) bool { return true }); err != nil {
			return nil, err
		}
	}
	if groups["skills"] {
		if err := res.addOptionalFile(dir, "skill-installs.json", "skill-installs.json"); err != nil {
			return nil, err
		}
		if err := res.addTree(dir, "skills", func(rel string) bool {
			return !strings.HasPrefix(rel, "skill-cache/")
		}); err != nil {
			return nil, err
		}
	}
	if groups["plugins"] {
		if err := res.addTree(dir, "plugins", func(rel string) bool {
			return !strings.HasPrefix(rel, "plugin-tmp/")
		}); err != nil {
			return nil, err
		}
	}
	if groups["plugin-data"] {
		if err := res.addTree(dir, "plugin-data", func(string) bool { return true }); err != nil {
			return nil, err
		}
	}
	if groups["automation"] {
		if err := res.addTree(dir, "tasks", func(rel string) bool {
			if rel == "state.json" || strings.HasPrefix(rel, "runs/") || strings.Contains(rel, "/runs/") {
				return false
			}
			if strings.HasPrefix(rel, "data/") {
				return true
			}
			return strings.HasSuffix(rel, ".aqt")
		}); err != nil {
			return nil, err
		}
		if err := res.addTree(dir, "scripts", func(rel string) bool {
			return !strings.HasPrefix(rel, "runs/") && strings.HasSuffix(rel, ".aqs")
		}); err != nil {
			return nil, err
		}
	}
	sort.Slice(res.conversations, func(i, j int) bool { return res.conversations[i].ID < res.conversations[j].ID })
	sort.Slice(res.skipped, func(i, j int) bool { return res.skipped[i].Conversation < res.skipped[j].Conversation })
	return res, nil
}

func (r *scanResult) scanConversations(dir string, flags selectorFlags) error {
	filesByID, symlinks, err := listConversationFiles(dir)
	if err != nil {
		return err
	}
	r.symlinks += symlinks
	parsed := map[string]*treeMeta{}
	parseErrs := map[string]string{}
	if flags.wantConvs || flags.wantPinned || len(flags.wantTags) > 0 {
		r.parseConversationTrees(filesByID, parsed, parseErrs)
	}
	selected := map[string]bool{}
	if flags.wantConvs {
		for id := range filesByID {
			selected[id] = true
		}
	}
	if flags.wantPinned {
		for id, m := range parsed {
			if m.pinned {
				selected[id] = true
			}
		}
	}
	for tag := range flags.wantTags {
		for id, m := range parsed {
			for _, t := range m.tags {
				if t == tag {
					selected[id] = true
					break
				}
			}
		}
	}
	// 显式点名但不存在的会话：跳过并记录，不算配置错。
	explicitIDs := sortedKeys(flags.explicit)
	for _, id := range explicitIDs {
		if _, ok := filesByID[id]; !ok {
			r.skipped = append(r.skipped, SkippedConversation{Conversation: id, Reason: "missing"})
			continue
		}
		selected[id] = true
	}
	for _, id := range sortedKeys(selected) {
		if _, bad := parseErrs[id]; bad {
			r.skipped = append(r.skipped, SkippedConversation{Conversation: id, Reason: "parse"})
			continue
		}
		meta := parsed[id]
		if meta == nil {
			var perr error
			meta, perr = parseTreeFile(filesByID[id])
			if perr != nil {
				r.skipped = append(r.skipped, SkippedConversation{Conversation: id, Reason: "parse"})
				continue
			}
		}
		if reason, ok := r.addSession(dir, id, meta); !ok {
			r.skipped = append(r.skipped, SkippedConversation{Conversation: id, Reason: reason})
		}
	}
	return nil
}

func listConversationFiles(dir string) (map[string]string, int, error) {
	convDir := filepath.Join(dir, "conversations")
	entries, err := os.ReadDir(convDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, 0, fmt.Errorf("%s", i18n.Tf("backup.err.scan_dir", "path", convDir, "err", err))
	}
	filesByID := map[string]string{}
	symlinks := 0
	for _, ent := range entries {
		name := ent.Name()
		if ent.IsDir() || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "quota-") {
			continue
		}
		if !strings.HasSuffix(name, ".json") {
			continue
		}
		id := strings.TrimSuffix(name, ".json")
		if id == "" || strings.Contains(id, ".memory") {
			continue
		}
		if ent.Type()&os.ModeSymlink != 0 {
			symlinks++
			continue
		}
		filesByID[id] = filepath.Join(convDir, name)
	}
	return filesByID, symlinks, nil
}

func (r *scanResult) parseConversationTrees(filesByID map[string]string, parsed map[string]*treeMeta, parseErrs map[string]string) {
	for _, id := range sortedKeys(filesByID) {
		meta, perr := parseTreeFile(filesByID[id])
		if perr != nil {
			parseErrs[id] = perr.Error()
			continue
		}
		parsed[id] = meta
	}
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func parseTreeFile(path string) (*treeMeta, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return parseTreeBytes(data)
}

func parseTreeBytes(data []byte) (*treeMeta, error) {
	var tree rawTree
	if err := json.Unmarshal(data, &tree); err != nil {
		return nil, err
	}
	if tree.Nodes == nil {
		return nil, fmt.Errorf("%s", i18n.T("backup.err.tree_nodes"))
	}
	m := &treeMeta{id: tree.ID, title: tree.Title, tags: tree.Tags, pinned: tree.Pinned, nodes: len(tree.Nodes)}
	seen := map[string]bool{}
	var walkParts func(parts []rawPart) error
	walkParts = func(parts []rawPart) error {
		for _, p := range parts {
			if p.Ref != nil {
				if !hashRe.MatchString(p.Ref.Hash) {
					return fmt.Errorf("%s", i18n.Tf("backup.err.bad_attachment_hash", "hash", p.Ref.Hash))
				}
				if !seen[p.Ref.Hash] {
					seen[p.Ref.Hash] = true
					m.hashes = append(m.hashes, p.Ref.Hash)
				}
			}
			if p.Inject != nil && len(p.Inject.Parts) > 0 {
				if err := walkParts(p.Inject.Parts); err != nil {
					return err
				}
			}
		}
		return nil
	}
	ids := make([]string, 0, len(tree.Nodes))
	for id := range tree.Nodes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		var n rawNode
		if err := json.Unmarshal(tree.Nodes[id], &n); err != nil {
			return nil, err
		}
		if err := walkParts(n.Content); err != nil {
			return nil, err
		}
	}
	sort.Strings(m.hashes)
	return m, nil
}

// addSession 把选中会话的树、会话记忆与全部引用附件加入文件集；任何一部分失败都跳过整会话。
// 会话树与记忆在这一步一次读入并解析：上传使用同一份字节，清单元数据与附件闭包来自同一版本。
func (r *scanResult) addSession(dir, id string, _ *treeMeta) (string, bool) {
	treeRel := "conversations/" + id + ".json"
	treeSrc := filepath.Join(dir, "conversations", id+".json")
	info, err := os.Lstat(treeSrc)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "missing", false
		}
		return "tree_read", false
	}
	if !info.Mode().IsRegular() {
		return "missing", false
	}
	treeData, rerr := os.ReadFile(treeSrc)
	if rerr != nil {
		if errors.Is(rerr, os.ErrNotExist) {
			return "missing", false
		}
		return "tree_read", false
	}
	meta, perr := parseTreeBytes(treeData)
	if perr != nil {
		return "parse", false
	}
	attachments := make([]string, 0, len(meta.hashes))
	for _, h := range meta.hashes {
		src := filepath.Join(dir, "attachments", h)
		st, serr := os.Lstat(src)
		if serr != nil || !st.Mode().IsRegular() {
			return "attachment_missing", false
		}
		if ok, cerr := verifyFileHash(src, h); cerr != nil || !ok {
			if cerr != nil {
				return "attachment_read", false
			}
			return "attachment_corrupt", false
		}
		r.files["attachments/"+h] = &inputFile{Path: "attachments/" + h, Source: src, Size: st.Size(), WantSHA: h}
		attachments = append(attachments, h)
	}
	memRel := "conversations/" + id + ".memory.md"
	memSrc := filepath.Join(dir, "conversations", id+".memory.md")
	hasMemory := false
	if st, serr := os.Lstat(memSrc); serr == nil {
		if !st.Mode().IsRegular() {
			return "memory_read", false
		}
		memData, merr := os.ReadFile(memSrc)
		if merr != nil {
			return "memory_read", false
		}
		r.files[memRel] = &inputFile{Path: memRel, Source: memSrc, Size: int64(len(memData)), Data: memData}
		hasMemory = true
	} else if !errors.Is(serr, os.ErrNotExist) {
		return "memory_read", false
	}
	r.files[treeRel] = &inputFile{Path: treeRel, Source: treeSrc, Size: int64(len(treeData)), Data: treeData}
	r.conversations = append(r.conversations, ManifestConversation{
		ID: id, Title: meta.title, Nodes: meta.nodes, HasMemory: hasMemory, Attachments: attachments,
	})
	return "", true
}

func verifyFileHash(path, want string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return false, err
	}
	return hex.EncodeToString(h.Sum(nil)) == want, nil
}

func (r *scanResult) addOptionalFile(dir, rel, key string) error {
	p := filepath.Join(dir, filepath.FromSlash(rel))
	info, err := os.Lstat(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("%s", i18n.Tf("backup.err.scan_file", "path", p, "err", err))
	}
	if info.Mode()&os.ModeSymlink != 0 {
		r.symlinks++
		return nil
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s", i18n.Tf("backup.err.not_regular", "path", p))
	}
	r.files[key] = &inputFile{Path: key, Source: p, Size: info.Size()}
	return nil
}

func (r *scanResult) addTree(dir, sub string, include func(rel string) bool) error {
	root := filepath.Join(dir, sub)
	if _, err := os.Lstat(root); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == root {
			return nil
		}
		rel, rerr := filepath.Rel(root, p)
		if rerr != nil {
			return rerr
		}
		rel = filepath.ToSlash(rel)
		if d.Type()&os.ModeSymlink != 0 {
			r.symlinks++
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if isBackupTempRel(rel) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			// tasks/runs、scripts/runs 整棵跳过：运行产物不属于 backup 范围。
			if rel == "runs" && (sub == "tasks" || sub == "scripts") {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || !include(rel) {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil {
			return ierr
		}
		key := sub + "/" + rel
		r.files[key] = &inputFile{Path: key, Source: p, Size: info.Size()}
		return nil
	})
	if err != nil {
		return fmt.Errorf("%s", i18n.Tf("backup.err.scan_dir", "path", root, "err", err))
	}
	return nil
}

// isBackupTempRel 任何 .bak / .bak.N / .tmp 都不进备份（崩溃残片与轮转历史属于本机回退）。
func isBackupTempRel(rel string) bool {
	for _, seg := range strings.Split(rel, "/") {
		if strings.HasSuffix(seg, ".tmp") || strings.HasSuffix(seg, ".bak") || strings.Contains(seg, ".bak.") {
			return true
		}
	}
	return false
}
