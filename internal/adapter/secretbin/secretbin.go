// Package secretbin 实现本机加密密钥库（D151/D161）：把一张 JSON 键值表整段加密后
// 落在 <profile>/secrets.bin。
//
// 密文档按平台选：Windows 走 DPAPI（绑定当前用户账户，无口令、无额外密钥文件）；
// 其它平台回落 AES-256-GCM + 同目录 secrets.key（0600，首次写入才生成）。两档都只
// 是「整段加密」，文件头（版本 + 档名）明文，**键名与值全在密文内**——文件字节里
// 搜不到任何一条键名或值（测试据此断言）。
//
// 写盘经 atomicfile 原子换入，换入前把旧文件留一代 .bak（密钥库固定单代，不随
// `backup.keep` 轮转）；
// 读失败（解不开 / 结构坏）先试 .bak，两代都解不开才报错——调用方（装配根）据此
// **警告 + 回落同名环境变量**继续启动，而不是把「profile 拷到新机」变成硬故障
// （D161 落点②）。
//
// 明文不落日志、不进会话树：本包的错误串只带名字与路径，绝不回显值（§9）。
package secretbin

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/Tonyjh07/Aquarius/internal/adapter/atomicfile"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/secretref"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// Store 同时实现模型侧读面（SEC-1/D380）：库是唯一实现方，换别的库也要过同一套授权。
var _ port.ModelSecrets = (*Store)(nil)

// 密文档名（写进文件头，读时按密文档名分派；跨平台文件只在同档可读）。
const (
	cipherDPAPI  = "dpapi"
	cipherAESGCM = "aesgcm"
)

// fileVersion 文件格式版本（换代时旧版本显式报错，不静默当零值解析）。
// v2（SEC-1/D380）在密文里多存一条「模型是否可用」；v1 仍可读，按全部不可用理解。
const (
	fileVersion   = 2
	legacyVersion = 1
)

// 键名/值约束（写入规则：名字要能被 `secret:<名>` 引用，空值没有意义——清掉一条
// 用 Delete，不是写个空串）。名字规则与引用解析同源，在 domain/secretref 里。
const maxValueLen = 16 << 10

// ErrNotFound 库里没有这个名字（**不是**错误态：调用方继续查同名环境变量）。
// 零宽结构体：errors.Is 与 == 照旧成立，而 Error() 每次取词（§7.2）。
type secretNotFoundError struct{}

func (secretNotFoundError) Error() string { return i18n.T("secret.err.not_found") }

var ErrNotFound error = secretNotFoundError{}

// ErrUnreadable 库解不开或结构坏（换机拷了 profile、DPAPI 绑了别的账户、文件损坏、
// 密文被篡改）。调用方据此警告 + 回落环境变量；写路径据此从空表起步（旧文件留 .bak）。
// 同上：零宽结构体，比较语义不变。
type secretUnreadableError struct{}

func (secretUnreadableError) Error() string { return i18n.T("secret.err.unreadable") }

var ErrUnreadable error = secretUnreadableError{}

// ErrNotAvailable 模型侧取不到这个名字：不存在，或存在但未开放给模型。两者刻意用
// **同一句**错误——分开报会让模型能枚举库里有哪些名字（SEC-1/D380）。
type secretNotAvailableError struct{}

func (secretNotAvailableError) Error() string { return i18n.T("secret.err.not_available") }

var ErrNotAvailable error = secretNotAvailableError{}

// ErrModelName 模型写入的名字不在 `m/` 命名空间（SEC-7）：模型只能碰自己建的条目，
// 这条与权限等级无关，任何档位都生效。
type secretModelNameError struct{}

func (secretModelNameError) Error() string { return i18n.T("secret.err.model_name") }

var ErrModelName error = secretModelNameError{}

// ErrExists 同名条目已存在（SEC-7）：模型写入不覆盖，避免静默改掉用户正在用的值。
type secretExistsError struct{}

func (secretExistsError) Error() string { return i18n.T("secret.err.exists") }

var ErrExists error = secretExistsError{}

// ErrModelFull `m/` 条目已达上限（SEC-7）：上限是能力边界，不是错误配置。
type secretModelFullError struct{}

func (secretModelFullError) Error() string {
	return i18n.Tf("secret.err.model_full", "n", maxModelEntries)
}

var ErrModelFull error = secretModelFullError{}

// ErrPluginKey 插件命名空间键名不合规：只允许 [A-Za-z0-9._-]{1,64}。
type pluginKeyError struct{}

func (pluginKeyError) Error() string { return i18n.T("secret.err.plugin_key") }

var ErrPluginKey error = pluginKeyError{}

// ErrPluginFull 某个插件命名空间已达 64 条上限。
type pluginFullError struct{}

func (pluginFullError) Error() string {
	return i18n.Tf("secret.err.plugin_full", "max", maxPluginEntries)
}

var ErrPluginFull error = pluginFullError{}

// ErrPluginNamespace 插件名为空或含内部保留字符（调用方应按已校验的插件名传）。
type pluginNamespaceError struct{}

func (pluginNamespaceError) Error() string { return i18n.T("secret.err.plugin_namespace") }

var ErrPluginNamespace error = pluginNamespaceError{}

// 插件命名空间的内部键前缀与上限（PLGSEC / D423）：条目与内核密钥存在同一份加密
// 表里，靠控制字符开头的内部前缀隔离——secretref 的名字规则禁止控制字符，内核侧
// 引用永远拼不出这个前缀。所有内核面方法必须跳过或拒绝内部条目。
const (
	pluginRecordPrefix = "\x00plugin:"
	pluginKeyMaxLen    = 64
	maxPluginEntries   = 64
)

// 模型自建条目的命名空间与上限（SEC-7）：`m/` 与用户条目分开，删/清都能按前缀批量做。
const (
	modelPrefix     = "m/"
	maxModelEntries = 32
)

// record 一条库记录（密文内的形状）：值 + 模型可用位。
type record struct {
	Value string `json:"value"` // 真值
	Model bool   `json:"model,omitempty"`
}

// table 整表：名字 → 记录。v1 只有值，读到后 Model 全为 false。
type table map[string]record

// Entry 一条密钥的展示项（名字 + 掩码 + 模型可用位）：值永不回显（D161 落点④）。
type Entry struct {
	Name        string // 键名（`secret:<名>` 里的 <名>）
	Mask        string // 掩码：•••••• + 尾 4 位（值短于 8 位则整条打码）
	ModelUsable bool   // 模型可引用（SEC-1）
}

// cipherFor 写盘时用的密文档（默认为平台档）。**可覆盖**——AES 档因此在 Windows 上
// 也能被测试直接跑到，不至于成为「只在 Linux 编过、本机从未执行」的死代码（D161）。
var cipherFor = platformCipher

// Store 本机加密密钥库（<dir>/secrets.bin + <dir>/secrets.key）。
// 方法只做本地文件 IO，不做进程内缓存：每次现读，永远新鲜（文件很小，代价可忽略）。
type Store struct {
	path    string // secrets.bin
	keyPath string // secrets.key（仅 AES 档用）
	mu      sync.Mutex
}

// New 绑定密钥库文件路径（父目录须已存在，由调用方 MkdirAll——同 atomicfile 规则）。
// 文件本身**不在此创建**：没有密钥时不落任何文件，首次 Set 才出现。
func New(dir string) (*Store, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, errors.New(i18n.T("secret.err.dir_empty"))
	}
	if _, err := os.Stat(dir); err != nil {
		return nil, fmt.Errorf("%s: %w", i18n.Tf("secret.err.dir_unusable", "dir", dir), err)
	}
	return &Store{
		path:    filepath.Join(dir, "secrets.bin"),
		keyPath: filepath.Join(dir, "secrets.key"),
	}, nil
}

// Path 密钥库文件路径（报错文案与设置页展示用；不含任何值）。
func (s *Store) Path() string { return s.path }

// Get 按名取值。名字不在库里返回 ErrNotFound（调用方继续查环境变量）；
// 库解不开返回 ErrUnreadable（调用方警告 + 回落）。
func (s *Store) Get(ctx context.Context, name string) (string, error) {
	if err := ctxErr(ctx); err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if isPluginRecord(name) {
		return "", ErrNotFound
	}
	m, err := s.load(ctx)
	if err != nil {
		return "", err
	}
	r, ok := m[name]
	if !ok {
		return "", fmt.Errorf("%w: %s", ErrNotFound, name)
	}
	return r.Value, nil
}

// GetForModel 模型侧读取（SEC-1/D380）：只回「存在且开放给模型」的值。不存在与未开放
// 报同一句 ErrNotAvailable，不泄露库里有没有这个名字；也**不回落环境变量**——回落等于
// 绕过可用位（用户放在环境变量里、库里没开的那条会被读走）。
func (s *Store) GetForModel(ctx context.Context, name string) (string, error) {
	if err := ctxErr(ctx); err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if isPluginRecord(name) {
		return "", ErrNotAvailable
	}
	m, err := s.load(ctx)
	if err != nil {
		return "", err
	}
	r, ok := m[name]
	if !ok || !r.Model {
		return "", ErrNotAvailable
	}
	return r.Value, nil
}

// UsableNames 开放给模型的条目名（按名排序，不含值）。secret_list 的唯一数据源。
func (s *Store) UsableNames(ctx context.Context) ([]string, error) {
	if err := ctxErr(ctx); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m, err := s.load(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(m))
	for n, r := range m {
		if r.Model && !isPluginRecord(n) {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out, nil
}

// PutByModel 模型自建一条（SEC-7）：只接受 `m/` 前缀，同名即拒，条目默认可用。
//
// 与 Set 的关键差别是**库解不开时不从空表起步**：Set 的单条语义是「向导窗首次填密钥
// 必须能写入」，而模型写入若遇到解不开的库还整份覆盖，会把用户所有条目丢进 .bak。
// 这里宁可报错，让模型知道这次没写成。
func (s *Store) PutByModel(ctx context.Context, name, value string) error {
	if err := ctxErr(ctx); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !strings.HasPrefix(name, modelPrefix) || len(name) == len(modelPrefix) {
		return ErrModelName
	}
	if err := validName(name); err != nil {
		return err
	}
	if strings.TrimSpace(value) == "" {
		return errors.New(i18n.Tf("secret.err.value_empty", "name", name))
	}
	if len(value) > maxValueLen {
		return errors.New(i18n.Tf("secret.err.value_too_long", "name", name, "max", maxValueLen))
	}
	m, err := s.load(ctx)
	if err != nil {
		return err // 解不开就报因，不覆盖
	}
	if _, ok := m[name]; ok {
		return fmt.Errorf("%w: %s", ErrExists, name)
	}
	n := 0
	for k := range m {
		if strings.HasPrefix(k, modelPrefix) {
			n++
		}
	}
	if n >= maxModelEntries {
		return ErrModelFull
	}
	m[name] = record{Value: value, Model: true}
	return s.save(ctx, m)
}

// ForgetByModel 删除一条模型自建（SEC-7）：只接受 `m/` 前缀——模型不能删用户的条目。
// 名字不存在报 ErrNotFound（不静默成功）。
func (s *Store) ForgetByModel(ctx context.Context, name string) error {
	if err := ctxErr(ctx); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !strings.HasPrefix(name, modelPrefix) || len(name) == len(modelPrefix) {
		return ErrModelName
	}
	m, err := s.load(ctx)
	if err != nil {
		return err
	}
	if _, ok := m[name]; !ok {
		return fmt.Errorf("%w: %s", ErrNotFound, name)
	}
	delete(m, name)
	return s.save(ctx, m)
}

// ClearModelCreated 删除全部 `m/` 条目（SEC-7 设置页的「清除全部模型创建」）。
// 返回删除条数；没有可删的就不动文件（避免无意义的重写与备份轮转）。
func (s *Store) ClearModelCreated(ctx context.Context) (int, error) {
	if err := ctxErr(ctx); err != nil {
		return 0, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m, err := s.load(ctx)
	if err != nil {
		return 0, err // 解不开时也删不了（不知道有什么），报因不动文件
	}
	n := 0
	for k := range m {
		if strings.HasPrefix(k, modelPrefix) {
			delete(m, k)
			n++
		}
	}
	if n == 0 {
		return 0, nil
	}
	if err := s.save(ctx, m); err != nil {
		return 0, err
	}
	return n, nil
}

// SetModelUsable 切换一条的模型可用位。名字不存在报 ErrNotFound；值不动。
func (s *Store) SetModelUsable(ctx context.Context, name string, usable bool) error {
	if err := ctxErr(ctx); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if isPluginRecord(name) {
		return ErrNotFound
	}
	m, err := s.load(ctx)
	if err != nil {
		return err
	}
	r, ok := m[name]
	if !ok {
		return fmt.Errorf("%w: %s", ErrNotFound, name)
	}
	if r.Model == usable {
		return nil
	}
	r.Model = usable
	m[name] = r
	return s.save(ctx, m)
}

// Set 写入/覆盖一条密钥。库解不开时**从空表起步**（旧文件留一代 .bak）——换机后
// 首次填密钥必须能写入磁盘，否则向导窗无路可走（D161 落点②）。
func (s *Store) Set(ctx context.Context, name, value string) error {
	if err := ctxErr(ctx); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := validName(name); err != nil {
		return err
	}
	if strings.TrimSpace(value) == "" {
		return errors.New(i18n.Tf("secret.err.value_empty", "name", name))
	}
	if len(value) > maxValueLen {
		return errors.New(i18n.Tf("secret.err.value_too_long", "name", name, "max", maxValueLen))
	}
	m, err := s.load(ctx)
	if err != nil && !errors.Is(err, ErrUnreadable) {
		return err // 真 IO 错（权限等）：不动文件，报因
	}
	if errors.Is(err, ErrUnreadable) {
		m = table{} // 解不开：从空表起步，旧密文整份留给 .bak
	}
	// 覆盖已有条目时保留它原来的模型可用位：改值不等于改授权。
	r := m[name]
	r.Value = value
	m[name] = r
	return s.save(ctx, m)
}

// Delete 删除一条。名字不存在返回 ErrNotFound（不静默成功——UI 据此报「已不在」）。
func (s *Store) Delete(ctx context.Context, name string) error {
	if err := ctxErr(ctx); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if isPluginRecord(name) {
		return ErrNotFound
	}
	m, err := s.load(ctx)
	if err != nil && !errors.Is(err, ErrUnreadable) {
		return err
	}
	if errors.Is(err, ErrUnreadable) {
		return err // 解不开时删不了（也不知道有什么可删）——报因，不动文件
	}
	if _, ok := m[name]; !ok {
		return fmt.Errorf("%w: %s", ErrNotFound, name)
	}
	delete(m, name)
	return s.save(ctx, m)
}

// Entries 列出全部条目（按名字排序，只给名字 + 掩码）。
func (s *Store) Entries(ctx context.Context) ([]Entry, error) {
	if err := ctxErr(ctx); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m, err := s.load(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Entry, 0, len(m))
	for n, r := range m {
		if isPluginRecord(n) {
			continue
		}
		out = append(out, Entry{Name: n, Mask: maskOf(r.Value), ModelUsable: r.Model})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// load 读并解密整表。文件不存在 = 空表（不是错误）；解不开/结构坏/旧版本 = ErrUnreadable，
// 此时先试一代 .bak——两代都救不回来才报 ErrUnreadable（同 storejson 的主/备规则）。
func (s *Store) load(ctx context.Context) (table, error) {
	m, err := s.decodeFile(ctx, s.path)
	if err == nil {
		return m, nil
	}
	if !errors.Is(err, ErrUnreadable) {
		return nil, err
	}
	// 注意：.bak 不存在时**不能**把「空表」当成回退成功（decodeFile 对缺失文件返回空表）
	// ——那会让「密文坏 + 无备份」静默读成「库里没有这条」，把真错误吞掉。
	if _, serr := os.Stat(s.path + ".bak"); serr == nil {
		if bak, berr := s.decodeFile(ctx, s.path+".bak"); berr == nil {
			return bak, nil
		}
	}
	return nil, err
}

// decodeFile 单个文件的读取路径。v2 是本版形状；v1 读进来后全部按「模型不可用」，
// 只在内存里转换、不主动写回（启动不该改文件；下一次写入自然落成 v2）。
func (s *Store) decodeFile(ctx context.Context, path string) (table, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return table{}, nil // 还没存过任何密钥：空表
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", i18n.Tf("secret.err.read", "path", path), err)
	}
	var env envelope
	if err := json.Unmarshal(data, &env); err != nil {
		return nil, fmt.Errorf("%w: %s", ErrUnreadable, i18n.Tf("secret.err.bad_structure", "path", path, "detail", err))
	}
	if env.Version != fileVersion && env.Version != legacyVersion {
		return nil, fmt.Errorf("%w: %s", ErrUnreadable, i18n.Tf("secret.err.bad_version", "path", path, "version", env.Version, "want", fileVersion))
	}
	blob, err := base64.StdEncoding.DecodeString(env.Payload)
	if err != nil {
		return nil, fmt.Errorf("%w: %s", ErrUnreadable, i18n.Tf("secret.err.bad_base64", "path", path, "detail", err))
	}
	plain, err := decrypt(ctx, env.Cipher, s.keyPath, blob)
	if err != nil {
		return nil, fmt.Errorf("%w: %s", ErrUnreadable, i18n.Tf("secret.err.decrypt_failed", "path", path, "detail", err))
	}
	m := table{}
	if env.Version == legacyVersion {
		var legacy map[string]string
		if err := json.Unmarshal(plain, &legacy); err != nil {
			return nil, fmt.Errorf("%w: %s", ErrUnreadable, i18n.Tf("secret.err.bad_plain", "path", path, "detail", err))
		}
		for n, v := range legacy {
			m[n] = record{Value: v} // 不可用：用户得在设置窗逐条勾
		}
		return m, nil
	}
	if err := json.Unmarshal(plain, &m); err != nil {
		return nil, fmt.Errorf("%w: %s", ErrUnreadable, i18n.Tf("secret.err.bad_plain", "path", path, "detail", err))
	}
	if m == nil {
		m = table{}
	}
	return m, nil
}

// save 加密整表写入磁盘：旧文件先留一代 .bak，再经 atomicfile 原子换入（0600）。
func (s *Store) save(ctx context.Context, m table) error {
	plain, err := json.Marshal(m)
	if err != nil {
		return fmt.Errorf("%s: %w", i18n.T("secret.err.marshal"), err)
	}
	cipher := cipherFor()
	blob, err := encrypt(ctx, cipher, s.keyPath, plain)
	if err != nil {
		return err
	}
	env := envelope{Version: fileVersion, Cipher: cipher, Payload: base64.StdEncoding.EncodeToString(blob)}
	data, err := json.Marshal(env)
	if err != nil {
		return fmt.Errorf("%s: %w", i18n.T("secret.err.marshal_envelope"), err)
	}
	// 旧文件留一代 .bak：先原样搬走，再换入新文件（两处都是整份密文，不留明文退路）。
	if old, rerr := os.ReadFile(s.path); rerr == nil {
		if werr := atomicfile.WriteFile(s.path+".bak", old, 0o600); werr != nil {
			return fmt.Errorf("%s: %w", i18n.Tf("secret.err.backup", "path", s.path+".bak"), werr)
		}
	}
	if err := atomicfile.WriteFile(s.path, data, 0o600); err != nil {
		return fmt.Errorf("%s: %w", i18n.Tf("secret.err.write", "path", s.path), err)
	}
	return nil
}

// envelope 文件外壳：只有版本与档名是明文（键名与值都在密文里）。
type envelope struct {
	Version int    `json:"version"`
	Cipher  string `json:"cipher"`
	Payload string `json:"payload"` // base64(密文)
}

// encrypt 按档加密（keyPath 仅 AES 档用）。
func encrypt(ctx context.Context, cipher, keyPath string, plain []byte) ([]byte, error) {
	if err := ctxErr(ctx); err != nil {
		return nil, err
	}
	switch cipher {
	case cipherDPAPI:
		return protLocal(plain)
	case cipherAESGCM:
		return sealAES(keyPath, plain)
	}
	return nil, errors.New(i18n.Tf("secret.err.unknown_cipher", "cipher", cipher))
}

// decrypt 按档解密（keyPath 仅 AES 档用）。
func decrypt(ctx context.Context, cipher, keyPath string, blob []byte) ([]byte, error) {
	if err := ctxErr(ctx); err != nil {
		return nil, err
	}
	switch cipher {
	case cipherDPAPI:
		return unprotLocal(blob)
	case cipherAESGCM:
		return openAES(keyPath, blob)
	}
	return nil, errors.New(i18n.Tf("secret.err.unknown_cipher", "cipher", cipher))
}

// maskOf 掩码：值短于 8 位整条打码（尾 4 位对短值等于全暴露）；够长才留尾 4 位，
// 让用户认出「这条是不是我要的那把」而不泄出可用密钥。
func maskOf(v string) string {
	r := []rune(v)
	if len(r) < 8 {
		return strings.Repeat("•", 6)
	}
	return strings.Repeat("•", 6) + string(r[len(r)-4:])
}

// validName 键名约束：规则在 domain/secretref 里只有一份（引用解析与写入必须同源——
// 写进去的名字得能在命令里当引用用），这里只把原因翻成面向用户的文案。
func validName(name string) error {
	e := secretref.CheckName(name)
	if e == nil {
		return nil
	}
	switch e.Reason {
	case secretref.NameEmpty:
		return errors.New(i18n.T("secret.err.name_empty"))
	case secretref.NameSpace:
		return errors.New(i18n.Tf("secret.err.name_space", "name", name))
	case secretref.NameTooLong:
		return errors.New(i18n.Tf("secret.err.name_too_long", "max", e.Limit))
	case secretref.NameChars:
		return errors.New(i18n.Tf("secret.err.name_chars", "name", name))
	}
	return errors.New(i18n.Tf("secret.err.name_control", "name", name))
}

// PluginGet 读插件命名空间下的一条值；只查自己的前缀，找不到返回 ErrNotFound。
func (s *Store) PluginGet(ctx context.Context, plugin, key string) (string, error) {
	if err := ctxErr(ctx); err != nil {
		return "", err
	}
	if !validPluginNamespace(plugin) {
		return "", ErrPluginNamespace
	}
	if !validPluginKey(key) {
		return "", ErrPluginKey
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m, err := s.load(ctx)
	if err != nil {
		return "", err
	}
	r, ok := m[pluginRecordKey(plugin, key)]
	if !ok {
		return "", ErrNotFound
	}
	return r.Value, nil
}

// PluginPut 写或覆盖插件命名空间下的一条值。空值、超长与超键名上限直接拒绝；
// 新增条目在达到每插件 64 条上限时拒绝（覆盖已有键不占新名额）。库不可读时返回
// 错误，不重建空表。
func (s *Store) PluginPut(ctx context.Context, plugin, key, value string) error {
	if err := ctxErr(ctx); err != nil {
		return err
	}
	if !validPluginNamespace(plugin) {
		return ErrPluginNamespace
	}
	if !validPluginKey(key) {
		return ErrPluginKey
	}
	if value == "" {
		return errors.New(i18n.T("secret.err.plugin_value_empty"))
	}
	if len(value) > maxValueLen {
		return errors.New(i18n.Tf("secret.err.plugin_value_too_long", "max", maxValueLen))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m, err := s.load(ctx)
	if err != nil {
		return err
	}
	recKey := pluginRecordKey(plugin, key)
	if _, exists := m[recKey]; !exists {
		prefix := pluginRecordPrefix + plugin + ":"
		n := 0
		for k := range m {
			if strings.HasPrefix(k, prefix) {
				n++
			}
		}
		if n >= maxPluginEntries {
			return ErrPluginFull
		}
	}
	m[recKey] = record{Value: value}
	return s.save(ctx, m)
}

// PluginDelete 删除插件命名空间下的一条值，返回被删值的字节数；找不到返回 ErrNotFound。
func (s *Store) PluginDelete(ctx context.Context, plugin, key string) (int, error) {
	if err := ctxErr(ctx); err != nil {
		return 0, err
	}
	if !validPluginNamespace(plugin) {
		return 0, ErrPluginNamespace
	}
	if !validPluginKey(key) {
		return 0, ErrPluginKey
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m, err := s.load(ctx)
	if err != nil {
		return 0, err
	}
	recKey := pluginRecordKey(plugin, key)
	r, ok := m[recKey]
	if !ok {
		return 0, ErrNotFound
	}
	delete(m, recKey)
	if err := s.save(ctx, m); err != nil {
		return 0, err
	}
	return len(r.Value), nil
}

func pluginRecordKey(plugin, key string) string {
	return pluginRecordPrefix + plugin + ":" + key
}

func isPluginRecord(name string) bool {
	return strings.HasPrefix(name, pluginRecordPrefix)
}

func validPluginNamespace(plugin string) bool {
	return plugin != "" && !strings.ContainsAny(plugin, ":\x00")
}

func validPluginKey(key string) bool {
	if len(key) == 0 || len(key) > pluginKeyMaxLen {
		return false
	}
	for i := 0; i < len(key); i++ {
		c := key[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '.' || c == '_' || c == '-' {
			continue
		}
		return false
	}
	return true
}

// ctxErr 取消传播（本地小文件 IO 很快，但契约上仍尊重调用方 ctx）。
func ctxErr(ctx context.Context) error {
	if ctx == nil {
		return errors.New("secretbin: nil context")
	}
	return ctx.Err()
}

// randBytes 随机字节（AES 密钥与 nonce 共用；错误不吞）。
func randBytes(n int) ([]byte, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return nil, fmt.Errorf("%s: %w", i18n.T("secret.err.rand"), err)
	}
	return b, nil
}
