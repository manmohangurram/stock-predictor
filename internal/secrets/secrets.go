// Package secrets encrypts what must not sit in the clear — provider keys, the ntfy token, the
// proxy password — as `enc:v1:` values that only this package can read back.
package secrets

import (
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"stock-predictor/internal/db/repo"

	"golang.org/x/crypto/chacha20poly1305"
)

// Secrets at rest: provider keys, the ntfy token and the proxy password.
//
// The key lives in <db dir>/secret.key, created on first boot. That defends against the
// database file escaping, not against someone who has the whole data directory, and it is
// nothing like authentication.
//
// Values are stored as enc:v1:<base64 nonce || ciphertext>. Anything without that prefix
// is plaintext from an older database and is encrypted in place on boot.

const Prefix = "enc:v1:"

// Settings rows that hold a secret, and must never be stored in the clear.
var SecretKeys = []string{
	"deepseek_key",
	"openai_key",
	"gemini_key",
	"custom_key",
	"ntfy_token",
	"pushgo_password",
	"pushgo_token",
	"proxy_url",
	"proxy_pass",
}

var (
	mu  sync.Mutex
	key []byte
)

// Called once at boot with SECRET_KEY or the key file's contents.
func Init(k []byte) {
	mu.Lock()
	defer mu.Unlock()
	key = k
}

func processKey() []byte {
	mu.Lock()
	defer mu.Unlock()
	if key == nil {
		k := make([]byte, 32)
		rand.Read(k)
		key = k
	}
	return key
}

func KeyPath(dbPath string) string {
	dir := filepath.Dir(dbPath)
	if dir == "" {
		dir = "."
	}
	return filepath.Join(dir, "secret.key")
}

// Read the key, or create it. 32 random bytes, mode 0600 on unix.
func LoadOrCreateKey(dbPath string) ([]byte, error) {
	path := KeyPath(dbPath)
	if b, err := os.ReadFile(path); err == nil && len(b) >= 32 {
		return b[:32], nil
	}
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		return nil, fmt.Errorf("no system randomness: %w", err)
	}
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		os.MkdirAll(dir, 0o755)
	}
	if err := os.WriteFile(path, k, 0o600); err != nil {
		return nil, fmt.Errorf("write %s: %w", path, err)
	}
	return k, nil
}

func EncryptWith(key []byte, plaintext string) (string, error) {
	if len(key) < 32 {
		return "", fmt.Errorf("secret key is too short")
	}
	aead, err := chacha20poly1305.NewX(key[:32])
	if err != nil {
		return "", err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	ct := aead.Seal(nil, nonce, []byte(plaintext), nil)
	blob := append(append([]byte{}, nonce...), ct...)
	return Prefix + base64.StdEncoding.EncodeToString(blob), nil
}

// Nil when the value cannot be opened — a wrong key must not stop the app from running.
func DecryptWith(key []byte, stored string) (string, bool) {
	body, ok := bytes_CutPrefix(stored, Prefix)
	if !ok {
		return "", false
	}
	blob, err := base64.StdEncoding.DecodeString(body)
	if err != nil || len(blob) <= 24 || len(key) < 32 {
		return "", false
	}
	aead, err := chacha20poly1305.NewX(key[:32])
	if err != nil {
		return "", false
	}
	plain, err := aead.Open(nil, blob[:24], blob[24:], nil)
	if err != nil {
		return "", false
	}
	return string(plain), true
}

func Encrypt(plaintext string) (string, error) {
	return EncryptWith(processKey(), plaintext)
}

func Decrypt(stored string) (string, bool) {
	return DecryptWith(processKey(), stored)
}

func IsEncrypted(value string) bool {
	return len(value) >= len(Prefix) && value[:len(Prefix)] == Prefix
}

// Encrypt any secret still sitting in the clear. Idempotent; runs on every boot.
func Migrate(db *sql.DB) (int, error) {
	stored, err := repo.For(db).Settings.All()
	if err != nil {
		return 0, err
	}
	changed := 0
	for k, v := range stored {
		secret := contains(SecretKeys, k)
		if !secret || v == "" || IsEncrypted(v) {
			continue
		}
		sealed, err := Encrypt(v)
		if err != nil {
			return changed, err
		}
		if err := repo.For(db).Settings.Update(k, sealed); err != nil {
			return changed, err
		}
		changed++
	}
	return changed, nil
}

// Read a secret, decrypting when needed. Old plaintext rows still work.
func GetSecret(db *sql.DB, name string) (string, error) {
	stored, err := repo.For(db).Settings.Get(name)
	if err != nil {
		return "", err
	}
	if stored == nil || *stored == "" {
		return "", nil
	}
	value := *stored
	if !IsEncrypted(value) {
		return value, nil
	}
	plain, ok := Decrypt(value)
	if !ok || plain == "" {
		slog.Warn("cannot be opened with the current secret key", "key", name)
		return "", nil
	}
	return plain, nil
}

func PutSecret(db *sql.DB, name, plaintext string) error {
	sealed, err := Encrypt(plaintext)
	if err != nil {
		return err
	}
	return repo.For(db).Settings.Put(name, sealed, time.Now())
}

// True when a value is stored for this key but cannot be opened — the SECRET_KEY changed.
func Unreadable(db *sql.DB, name string) (bool, error) {
	stored, err := repo.For(db).Settings.Get(name)
	if err != nil {
		return false, err
	}
	if stored == nil {
		return false, nil
	}
	value := *stored
	return IsEncrypted(value) && func() bool { _, ok := Decrypt(value); return !ok }(), nil
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func bytes_CutPrefix(s, prefix string) (string, bool) {
	if len(s) >= len(prefix) && s[:len(prefix)] == prefix {
		return s[len(prefix):], true
	}
	return "", false
}
