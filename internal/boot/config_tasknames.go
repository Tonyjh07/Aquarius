package boot

// 旧任务工具名的配置迁移（TASK）：term_exec / job_start 并入 job_run，job_status 并入
// job_list。旧名在 permissions.overrides、tools.disabled 与 tools.defer 里若原样留着，
// 用户设过的权限与折叠策略会静默失效；加载时改名并写回，只动这三个位置。

import (
	"bytes"
	"encoding/json"
	"sort"
	"strings"
)

// legacyTaskToolNames 旧任务工具名 → 现行 job_* 名。
var legacyTaskToolNames = map[string]string{
	"term_exec":  "job_run",
	"job_start":  "job_run",
	"job_status": "job_list",
}

// legacyTaskName 返回旧名映射后的现行名；不是旧名时 ok=false。
func legacyTaskName(name string) (string, bool) {
	n, ok := legacyTaskToolNames[strings.TrimSpace(name)]
	return n, ok
}

// migrateLegacyToolNamesJSON 在 loadConfig 解析前迁移旧工具名并写回磁盘。
// 只含旧名时才解析泛型 map，普通配置多付一次字节扫描。
func migrateLegacyToolNamesJSON(path string, data []byte) []byte {
	if !bytes.Contains(data, []byte("term_exec")) &&
		!bytes.Contains(data, []byte("job_start")) &&
		!bytes.Contains(data, []byte("job_status")) {
		return data
	}
	var generic map[string]any
	if err := json.Unmarshal(data, &generic); err != nil {
		return data // 非法 JSON 交由后续解析报因
	}
	if !normalizeLegacyToolConfig(generic) {
		return data
	}
	// 尽力写回：写失败时本次仍按迁移后的内存配置运行，下次加载会再试。
	_ = persistConfig(path, func(g map[string]any) { normalizeLegacyToolConfig(g) })
	if out, err := json.Marshal(generic); err == nil {
		return out
	}
	return data
}

// normalizeLegacyToolConfig 在泛型配置上把旧任务工具名改为现行名，返回是否有改动。
// 重复映射（如 term_exec 与 job_start 都并入 job_run）合并：禁用列表去重保序；
// defer 保留显式新名优先；权限例外按同 (来源, 工具, 目录) 取更严的档位。
func normalizeLegacyToolConfig(generic map[string]any) bool {
	changed := false
	if tools, ok := generic["tools"].(map[string]any); ok {
		if arr, ok := tools["disabled"].([]any); ok {
			if out, ch := renameLegacyNameList(arr); ch {
				tools["disabled"] = out
				changed = true
			}
		}
		if dm, ok := tools["defer"].(map[string]any); ok {
			if out, ch := renameLegacyDefer(dm); ch {
				tools["defer"] = out
				changed = true
			}
		}
	}
	if perms, ok := generic["permissions"].(map[string]any); ok {
		if arr, ok := perms["overrides"].([]any); ok {
			if out, ch := renameLegacyOverrides(arr); ch {
				perms["overrides"] = out
				changed = true
			}
		}
	}
	return changed
}

// renameLegacyNameList 改名并去重（保首次出现顺序）。
func renameLegacyNameList(arr []any) ([]any, bool) {
	out := make([]any, 0, len(arr))
	seen := make(map[string]bool, len(arr))
	changed := false
	for _, raw := range arr {
		s, ok := raw.(string)
		if !ok {
			out = append(out, raw)
			continue
		}
		name := s
		if n, legacy := legacyTaskName(s); legacy {
			name = n
			changed = true
		}
		if seen[name] {
			changed = true
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out, changed
}

// renameLegacyDefer 改名并合并冲突键：显式新名优先，其余按排序后的旧名首个保留。
func renameLegacyDefer(dm map[string]any) (map[string]any, bool) {
	keys := make([]string, 0, len(dm))
	for k := range dm {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make(map[string]any, len(dm))
	changed := false
	// 先放非旧名键，保证显式写的 job_run / job_list 不被旧名覆盖。
	for _, k := range keys {
		if _, legacy := legacyTaskName(k); !legacy {
			out[k] = dm[k]
		}
	}
	for _, k := range keys {
		n, legacy := legacyTaskName(k)
		if !legacy {
			continue
		}
		changed = true
		if _, exists := out[n]; exists {
			continue
		}
		out[n] = dm[k]
	}
	return out, changed
}

// renameLegacyOverrides 改权限例外里的工具名；同一条规则映射后重复时取更严的档位。
func renameLegacyOverrides(arr []any) ([]any, bool) {
	changed := false
	mapped := make([]map[string]any, 0, len(arr))
	for _, raw := range arr {
		item, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if tool, ok := item["tool"].(string); ok {
			if n, legacy := legacyTaskName(tool); legacy {
				item["tool"] = n
				changed = true
			}
		}
		mapped = append(mapped, item)
	}
	outMaps := make([]map[string]any, 0, len(mapped))
	idx := make(map[string]int, len(mapped))
	for _, item := range mapped {
		key := overrideKey(item)
		if i, dup := idx[key]; dup {
			changed = true
			if overrideRank(item) < overrideRank(outMaps[i]) {
				outMaps[i] = item
			}
			continue
		}
		idx[key] = len(outMaps)
		outMaps = append(outMaps, item)
	}
	out := make([]any, len(outMaps))
	for i, item := range outMaps {
		out[i] = item
	}
	return out, changed
}

func overrideKey(item map[string]any) string {
	origin, _ := item["origin"].(string)
	tool, _ := item["tool"].(string)
	dir, _ := item["dir"].(string)
	return origin + "\x00" + tool + "\x00" + dir
}

func overrideRank(item map[string]any) int {
	mode, _ := item["mode"].(string)
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "ask":
		return 0
	case "assist":
		return 1
	case "allow":
		return 2
	}
	return 0
}
