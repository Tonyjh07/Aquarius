package backup

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/hkdf"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

const (
	chunkMagic    = "AQBC"
	manifestMagic = "AQBM"
	wrapAAD       = "aquarius-backup/repo-key/v1"
	chunkAAD      = "aquarius-backup/chunk/v1"
	manifestAAD   = "aquarius-backup/manifest/v1"
)

type keyMaterial struct {
	idKey       []byte
	encKey      []byte
	manifestKey []byte
}

func deriveKeys(master []byte) (*keyMaterial, error) {
	read := func(info string) ([]byte, error) {
		out := make([]byte, 32)
		if _, err := io.ReadFull(hkdf.New(sha256.New, master, nil, []byte(info)), out); err != nil {
			return nil, err
		}
		return out, nil
	}
	id, err := read("aquarius-backup/chunk-id/v1")
	if err != nil {
		return nil, err
	}
	enc, err := read("aquarius-backup/chunk-enc/v1")
	if err != nil {
		return nil, err
	}
	man, err := read("aquarius-backup/manifest/v1")
	if err != nil {
		return nil, err
	}
	return &keyMaterial{idKey: id, encKey: enc, manifestKey: man}, nil
}

func decodeRepo(data []byte) (*Repo, error) {
	var r Repo
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		return nil, fmt.Errorf("%s", i18n.Tf("backup.repo.err.decode", "err", err))
	}
	if err := validateRepo(&r); err != nil {
		return nil, err
	}
	return &r, nil
}

func validateRepo(r *Repo) error {
	if r.Format != RepoFormat {
		return fmt.Errorf("%s", i18n.Tf("backup.repo.err.format", "got", r.Format))
	}
	if r.Version != FormatVersion {
		return fmt.Errorf("%s", i18n.Tf("backup.repo.err.version", "got", r.Version))
	}
	if strings.TrimSpace(r.Profile) == "" {
		return fmt.Errorf("%s", i18n.T("backup.repo.err.profile"))
	}
	switch r.Encryption {
	case EncryptionAES:
		if r.KDF == nil || r.WrappedKey == nil {
			return fmt.Errorf("%s", i18n.T("backup.repo.err.key_missing"))
		}
		k := r.KDF
		if k.Name != "argon2id" {
			return fmt.Errorf("%s", i18n.Tf("backup.repo.err.kdf", "name", k.Name))
		}
		salt, err := base64.StdEncoding.DecodeString(k.Salt)
		if err != nil || len(salt) != 16 {
			return fmt.Errorf("%s", i18n.T("backup.repo.err.kdf_salt"))
		}
		if k.Time == 0 || k.Time > 10 || k.MemoryKiB == 0 || k.MemoryKiB > 1024*1024 || k.Threads == 0 || k.Threads > 16 || k.KeyLen != 32 {
			return fmt.Errorf("%s", i18n.T("backup.repo.err.kdf_bounds"))
		}
		n, e1 := base64.StdEncoding.DecodeString(r.WrappedKey.Nonce)
		ct, e2 := base64.StdEncoding.DecodeString(r.WrappedKey.Ciphertext)
		if e1 != nil || e2 != nil || len(n) != 12 || len(ct) != 48 {
			return fmt.Errorf("%s", i18n.T("backup.repo.err.wrapped"))
		}
	case EncryptionNone:
		if r.KDF != nil || r.WrappedKey != nil {
			return fmt.Errorf("%s", i18n.T("backup.repo.err.plain_has_key"))
		}
	default:
		return fmt.Errorf("%s", i18n.Tf("backup.repo.err.encryption", "got", r.Encryption))
	}
	c := r.Chunking
	if c.Name != "fastcdc" || c.Min <= 0 || c.Avg < c.Min || c.Max < c.Avg || c.Max > 64*1024*1024 {
		return fmt.Errorf("%s", i18n.T("backup.repo.err.chunking"))
	}
	return nil
}

func wrapMasterKey(pass string, master []byte) (*KDF, *WrappedKey, error) {
	salt := make([]byte, 16)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return nil, nil, err
	}
	kdf := &KDF{Name: "argon2id", Salt: base64.StdEncoding.EncodeToString(salt),
		Time: 3, MemoryKiB: 65536, Threads: 4, KeyLen: 32}
	kek := argon2.IDKey([]byte(pass), salt, kdf.Time, kdf.MemoryKiB, kdf.Threads, kdf.KeyLen)
	block, err := aes.NewCipher(kek)
	if err != nil {
		return nil, nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, nil, err
	}
	ct := gcm.Seal(nil, nonce, master, []byte(wrapAAD))
	return kdf, &WrappedKey{
		Nonce:      base64.StdEncoding.EncodeToString(nonce),
		Ciphertext: base64.StdEncoding.EncodeToString(ct),
	}, nil
}

func unwrapMasterKey(r *Repo, pass string) ([]byte, error) {
	salt, err := base64.StdEncoding.DecodeString(r.KDF.Salt)
	if err != nil {
		return nil, fmt.Errorf("%s", i18n.T("backup.err.wrong_passphrase"))
	}
	kek := argon2.IDKey([]byte(pass), salt, r.KDF.Time, r.KDF.MemoryKiB, r.KDF.Threads, r.KDF.KeyLen)
	block, err := aes.NewCipher(kek)
	if err != nil {
		return nil, fmt.Errorf("%s", i18n.T("backup.err.wrong_passphrase"))
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("%s", i18n.T("backup.err.wrong_passphrase"))
	}
	nonce, err := base64.StdEncoding.DecodeString(r.WrappedKey.Nonce)
	if err != nil {
		return nil, fmt.Errorf("%s", i18n.T("backup.err.wrong_passphrase"))
	}
	ct, err := base64.StdEncoding.DecodeString(r.WrappedKey.Ciphertext)
	if err != nil {
		return nil, fmt.Errorf("%s", i18n.T("backup.err.wrong_passphrase"))
	}
	master, err := gcm.Open(nil, nonce, ct, []byte(wrapAAD))
	if err != nil || len(master) != 32 {
		return nil, fmt.Errorf("%s", i18n.T("backup.err.wrong_passphrase"))
	}
	return master, nil
}

func chunkID(enc string, keys *keyMaterial, plain []byte) string {
	if enc == EncryptionAES {
		m := hmac.New(sha256.New, keys.idKey)
		_, _ = m.Write(plain)
		return hex.EncodeToString(m.Sum(nil))
	}
	h := sha256.Sum256(plain)
	return hex.EncodeToString(h[:])
}

func encodeChunk(enc string, keys *keyMaterial, id string, plain []byte) ([]byte, error) {
	if enc != EncryptionAES {
		return plain, nil
	}
	block, err := aes.NewCipher(keys.encKey)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	aad := append([]byte(chunkAAD), []byte(id)...)
	ct := gcm.Seal(nil, nonce, plain, aad)
	out := make([]byte, 0, 4+1+len(nonce)+len(ct))
	out = append(out, chunkMagic...)
	out = append(out, byte(FormatVersion))
	out = append(out, nonce...)
	out = append(out, ct...)
	return out, nil
}

func decodeChunk(enc string, keys *keyMaterial, id string, blob []byte, wantSize int64) ([]byte, error) {
	if enc != EncryptionAES {
		h := sha256.Sum256(blob)
		if hex.EncodeToString(h[:]) != id {
			return nil, fmt.Errorf("%s", i18n.Tf("backup.err.chunk_corrupt", "id", id))
		}
		if int64(len(blob)) != wantSize {
			return nil, fmt.Errorf("%s", i18n.Tf("backup.err.chunk_size", "id", id))
		}
		return blob, nil
	}
	if len(blob) < 4+1+12+16 || string(blob[:4]) != chunkMagic || blob[4] != byte(FormatVersion) {
		return nil, fmt.Errorf("%s", i18n.Tf("backup.err.chunk_corrupt", "id", id))
	}
	nonce := blob[5:17]
	ct := blob[17:]
	block, err := aes.NewCipher(keys.encKey)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	aad := append([]byte(chunkAAD), []byte(id)...)
	plain, err := gcm.Open(nil, nonce, ct, aad)
	if err != nil {
		return nil, fmt.Errorf("%s", i18n.Tf("backup.err.chunk_corrupt", "id", id))
	}
	if chunkID(enc, keys, plain) != id {
		return nil, fmt.Errorf("%s", i18n.Tf("backup.err.chunk_corrupt", "id", id))
	}
	if int64(len(plain)) != wantSize {
		return nil, fmt.Errorf("%s", i18n.Tf("backup.err.chunk_size", "id", id))
	}
	return plain, nil
}

func encodeManifest(enc string, keys *keyMaterial, snapshotID string, plain []byte) ([]byte, error) {
	if enc != EncryptionAES {
		return plain, nil
	}
	block, err := aes.NewCipher(keys.manifestKey)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	aad := append([]byte(manifestAAD), []byte(snapshotID)...)
	ct := gcm.Seal(nil, nonce, plain, aad)
	out := make([]byte, 0, 4+1+len(nonce)+len(ct))
	out = append(out, manifestMagic...)
	out = append(out, byte(FormatVersion))
	out = append(out, nonce...)
	out = append(out, ct...)
	return out, nil
}

func decodeManifest(enc string, keys *keyMaterial, snapshotID string, blob []byte) ([]byte, error) {
	if enc != EncryptionAES {
		return blob, nil
	}
	if len(blob) < 4+1+12+16 || string(blob[:4]) != manifestMagic || blob[4] != byte(FormatVersion) {
		return nil, fmt.Errorf("%s", i18n.T("backup.err.manifest_corrupt"))
	}
	nonce := blob[5:17]
	ct := blob[17:]
	block, err := aes.NewCipher(keys.manifestKey)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	aad := append([]byte(manifestAAD), []byte(snapshotID)...)
	plain, err := gcm.Open(nil, nonce, ct, aad)
	if err != nil {
		return nil, fmt.Errorf("%s", i18n.T("backup.err.manifest_corrupt"))
	}
	return plain, nil
}

func readAll(ctx context.Context, store port.BackupStore, key string, limit int64) ([]byte, error) {
	rc, _, err := store.Get(ctx, key)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	if limit <= 0 {
		limit = 256 << 20
	}
	if limit > 256<<20 {
		limit = 256 << 20
	}
	data, err := io.ReadAll(io.LimitReader(rc, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s", i18n.Tf("backup.err.too_large", "key", key))
	}
	return data, nil
}

type repoSession struct {
	repo *Repo
	keys *keyMaterial
}

// openRepo 只读打开已有仓库：repo.json 缺失返回 found=false，绝不写入远端。
func openRepo(ctx context.Context, store port.BackupStore, profile, passphraseRef string, resolveSecret func(context.Context, string) (string, error), checkProfile bool) (*repoSession, bool, error) {
	data, err := readAll(ctx, store, "repo.json", 1<<20)
	if err != nil {
		if errors.Is(err, port.ErrBackupNotFound) {
			return nil, false, nil
		}
		return nil, false, err
	}
	repo, derr := decodeRepo(data)
	if derr != nil {
		return nil, true, derr
	}
	s := &repoSession{repo: repo}
	if repo.Encryption == EncryptionAES {
		if passphraseRef == "" {
			return nil, true, fmt.Errorf("%s", i18n.T("backup.err.repo_encrypted_no_passphrase"))
		}
		if resolveSecret == nil {
			return nil, true, fmt.Errorf("%s", i18n.T("backup.err.secret_unresolved"))
		}
		pass, perr := resolveSecret(ctx, passphraseRef)
		if perr != nil || pass == "" {
			return nil, true, fmt.Errorf("%s", i18n.T("backup.err.passphrase_unavailable"))
		}
		master, uerr := unwrapMasterKey(repo, pass)
		if uerr != nil {
			return nil, true, uerr
		}
		keys, kerr := deriveKeys(master)
		if kerr != nil {
			return nil, true, kerr
		}
		s.keys = keys
	} else if passphraseRef != "" {
		return nil, true, fmt.Errorf("%s", i18n.T("backup.err.repo_plain_with_passphrase"))
	}
	if checkProfile && repo.Profile != profile {
		return nil, true, fmt.Errorf("%s", i18n.Tf("backup.err.repo_profile_mismatch", "want", profile, "got", repo.Profile))
	}
	return s, true, nil
}

// createRepo 首次初始化仓库：仅在备份运行且已确认有可备份内容时调用。
func createRepo(ctx context.Context, store port.BackupStore, profile, passphraseRef string, resolveSecret func(context.Context, string) (string, error)) (*repoSession, error) {
	// 首次初始化前确认根下没有看起来像既有备份的目录，避免覆盖别人的仓库。
	for _, prefix := range []string{"snapshots/", "objects/"} {
		objs, lerr := store.List(ctx, prefix)
		if lerr != nil {
			return nil, lerr
		}
		if len(objs) > 0 {
			return nil, fmt.Errorf("%s", i18n.T("backup.err.repo_uninitialized"))
		}
	}
	repo := &Repo{
		Format: RepoFormat, Version: FormatVersion, Profile: profile,
		CreatedAt:  nowText(time.Now().UTC()),
		Encryption: EncryptionNone,
		Chunking:   Chunking{Name: "fastcdc", Min: DefaultChunkMin, Avg: DefaultChunkAvg, Max: DefaultChunkMax},
	}
	s := &repoSession{repo: repo}
	if passphraseRef != "" {
		if resolveSecret == nil {
			return nil, fmt.Errorf("%s", i18n.T("backup.err.secret_unresolved"))
		}
		pass, perr := resolveSecret(ctx, passphraseRef)
		if perr != nil || pass == "" {
			return nil, fmt.Errorf("%s", i18n.T("backup.err.passphrase_unavailable"))
		}
		master := make([]byte, 32)
		if _, err := io.ReadFull(rand.Reader, master); err != nil {
			return nil, err
		}
		kdf, wrapped, werr := wrapMasterKey(pass, master)
		if werr != nil {
			return nil, werr
		}
		repo.Encryption = EncryptionAES
		repo.KDF = kdf
		repo.WrappedKey = wrapped
		keys, kerr := deriveKeys(master)
		if kerr != nil {
			return nil, kerr
		}
		s.keys = keys
	}
	raw, err := json.MarshalIndent(repo, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := store.Put(ctx, "repo.json", bytes.NewReader(raw), int64(len(raw))); err != nil {
		return nil, fmt.Errorf("%s", i18n.Tf("backup.err.repo_create", "err", err))
	}
	return s, nil
}
