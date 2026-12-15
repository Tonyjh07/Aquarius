package update

// update.go 版本检查（UPDATE）：拿发布源的最新版本，和当前构建比一比。
//
// 三件事留在这一层，界面和装配根都不重复实现：
//
//   - **比较**：`IsNewer` 是纯函数，语义版本按 数字段 + 预发布后缀 比，`dev` 与解析不了的
//     版本一律「不比它新」——查不到就别提示，错误地催用户升级比不提示更糟。
//   - **缓存**：一次成功的结果写进 profile 里的小文件，默认 24 小时内不再联网。界面上
//     随时能看「上次检查是什么时候」，但不会因为反复打开设置窗就反复发请求。
//   - **开发构建不联网**：版本号是 `dev`（或空）时直接返回，不发请求。开发机不该因为
//     跑一次程序就去问发布源，也不该被提示「有新版本」。

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

// TTL 两次联网检查之间的最短间隔。
const TTL = 24 * time.Hour

// DevVersion 开发构建的版本号（与 `-ldflags -X main.version` 的缺省一致）。
const DevVersion = "dev"

// State 一次检查的结果。字段都是给人看的，不含内部状态。
type State struct {
	// Current 当前构建的版本号。
	Current string
	// Latest 发布源报的最新版本号；空 = 还没查到过。
	Latest string
	// CheckedAt 这份结果的时间（缓存命中时是上次成功的时间）。
	CheckedAt time.Time
	// Available Latest 比 Current 新。
	Available bool
	// Notes 发布说明（可空）。
	Notes string
	// URL 查看或下载地址（可空）。
	URL string
	// Dev 当前构建是开发构建，不检查、不提示。
	Dev bool
}

// Checker 版本检查器。并发安全：界面点按钮与启动检查可能同时进来。
type Checker struct {
	src  port.ReleaseSource
	path string        // 缓存文件；空 = 不落盘（测试与无 profile 的路径）
	ttl  time.Duration // 缓存有效期
	now  func() time.Time

	mu sync.Mutex
}

// New 造一个检查器。path 为空表示不落盘。
func New(src port.ReleaseSource, path string) *Checker {
	return &Checker{src: src, path: path, ttl: TTL, now: time.Now}
}

// checkFile 缓存文件的形状。current 一并存：换了构建（版本号变了）就该重新查一次，
// 不能拿上一份构建的结论去提示这一份。
type checkFile struct {
	Current string    `json:"current"`
	Latest  string    `json:"latest"`
	CheckAt time.Time `json:"checked_at"`
	Notes   string    `json:"notes,omitempty"`
	URL     string    `json:"url,omitempty"`
}

// Check 查一次。force=false 时命中新鲜缓存就直接返回；force=true 一定联网。
//
// 联网失败时返回上次成功的结果（若有）加错误——界面据此能显示「上次查到的是 x，本次
// 失败」，而不是把已经知道的信息一起抹掉。开发构建与 nil 源都直接返回，不报错。
func (c *Checker) Check(ctx context.Context, current string, force bool) (State, error) {
	cur := strings.TrimSpace(current)
	st := State{Current: cur}
	if cur == "" || cur == DevVersion {
		st.Current, st.Dev = DevVersion, true
		return st, nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	cached := c.load(cur)
	if cached != nil {
		st.Latest, st.CheckedAt, st.Notes, st.URL = cached.Latest, cached.CheckAt, cached.Notes, cached.URL
		st.Available = IsNewer(cur, cached.Latest)
	}
	if c.src == nil {
		return st, errors.New("update: no release source")
	}
	if !force && cached != nil && c.ttl > 0 && c.now().Sub(cached.CheckAt) < c.ttl {
		return st, nil
	}
	rel, err := c.src.Latest(ctx)
	if err != nil {
		return st, err
	}
	st.Latest, st.Notes, st.URL = rel.Version, rel.Notes, rel.URL
	st.CheckedAt = c.now()
	st.Available = IsNewer(cur, rel.Version)
	c.save(checkFile{Current: cur, Latest: rel.Version, CheckAt: st.CheckedAt, Notes: rel.Notes, URL: rel.URL})
	return st, nil
}

// load 读缓存；读不到、解不开、或属于别的构建都当没有缓存（不报错：缓存只是省流量）。
func (c *Checker) load(current string) *checkFile {
	if c.path == "" {
		return nil
	}
	data, err := os.ReadFile(c.path)
	if err != nil {
		return nil
	}
	var f checkFile
	if err := json.Unmarshal(data, &f); err != nil || f.Latest == "" || f.Current != current {
		return nil
	}
	return &f
}

// save 写缓存。写不进去不影响这次的结果——下次重新查一遍就是，不把用户拖进一个错误。
func (c *Checker) save(f checkFile) {
	if c.path == "" {
		return
	}
	data, err := json.Marshal(f)
	if err != nil {
		return
	}
	_ = writeAtomic(c.path, data)
}

// writeAtomic 先写同目录临时文件再换名：进程中途退出时，缓存文件要么是旧的、要么是新的，
// 不会是半份 JSON。（app 层不 import 适配器，所以这几行就地实现。）
func writeAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// IsNewer 判断 latest 是否比 current 新。任一解析不了都返回 false。
func IsNewer(current, latest string) bool {
	cur, ok := parseVersion(current)
	if !ok {
		return false
	}
	lat, ok := parseVersion(latest)
	if !ok {
		return false
	}
	for i := 0; i < 3; i++ {
		if lat.num[i] != cur.num[i] {
			return lat.num[i] > cur.num[i]
		}
	}
	// 数字段相同：正式版比预发布新，两个预发布之间按字典序（`rc.2` > `rc.1`）。同一版本
	// 的两个预发布串不相等时按字典序判——不追求完整 semver 优先级表，够用且不误报。
	switch {
	case lat.pre == "" && cur.pre == "":
		return false
	case lat.pre == "":
		return true
	case cur.pre == "":
		return false
	default:
		return lat.pre > cur.pre
	}
}

// version 解析结果：三段数字 + 预发布后缀。
type version struct {
	num [3]int
	pre string
}

// parseVersion 解析 `v1.6.0`、`1.6`、`1.6.0-rc.1`、`1.6.0+build` 这类写法。
func parseVersion(raw string) (version, bool) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(strings.TrimPrefix(s, "v"), "V")
	if s == "" {
		return version{}, false
	}
	// 构建元数据（+ 之后）不参与比较。
	if i := strings.IndexByte(s, '+'); i >= 0 {
		s = s[:i]
	}
	var v version
	if i := strings.IndexByte(s, '-'); i >= 0 {
		v.pre = s[i+1:]
		s = s[:i]
		if v.pre == "" {
			return version{}, false
		}
	}
	parts := strings.Split(s, ".")
	if len(parts) > 3 {
		return version{}, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return version{}, false
		}
		v.num[i] = n
	}
	return v, true
}
