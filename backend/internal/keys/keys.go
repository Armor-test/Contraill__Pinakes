// Package keys manages the instance master key and the keys derived from it.
//
// The master key never encrypts data directly. HKDF-SHA256 derives one key per
// purpose; Seal/Open bind every ciphertext to its purpose and an object ID via
// AAD, so a wrapped DEK cannot be swapped for another file's or replayed as an
// OAuth token.
package keys

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type Purpose string

const (
	PurposeDEK   Purpose = "pinakes/dek-wrap/v1"
	PurposeToken Purpose = "pinakes/oauth-token/v1"
	PurposeVault Purpose = "pinakes/credential-vault/v1"
	PurposeShare Purpose = "pinakes/share-unlock/v1" // HMAC for share unlock cookies
)

var ErrDecrypt = errors.New("keys: decryption failed (wrong master key or tampered data)")

type Master struct {
	raw []byte
}

// LoadOrCreate reads a base64 master key from path, creating it (0600) on
// first start. created tells the caller to warn the operator to back it up.
func LoadOrCreate(path string) (m *Master, created bool, err error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		raw := make([]byte, 32)
		if _, err := rand.Read(raw); err != nil {
			return nil, false, err
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, false, err
		}
		// O_EXCL: never overwrite a key another process just created.
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return nil, false, err
		}
		if _, err := f.WriteString(base64.StdEncoding.EncodeToString(raw) + "\n"); err != nil {
			f.Close()
			return nil, false, err
		}
		if err := f.Close(); err != nil {
			return nil, false, err
		}
		return &Master{raw: raw}, true, nil
	}
	if err != nil {
		return nil, false, err
	}
	m, err = Parse(strings.TrimSpace(string(b)))
	return m, false, err
}

func Parse(b64 string) (*Master, error) {
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil || len(raw) != 32 {
		return nil, errors.New("keys: master key must be 32 bytes, base64-encoded")
	}
	return &Master{raw: raw}, nil
}

// Export returns the base64 key for the recovery bundle.
func (m *Master) Export() string { return base64.StdEncoding.EncodeToString(m.raw) }

// Check is a fingerprint stored in the DB so the server refuses to start with
// a different master key than the one existing data was written with.
func (m *Master) Check() string {
	mac := hmac.New(sha256.New, m.raw)
	mac.Write([]byte("pinakes/key-check/v1"))
	return hex.EncodeToString(mac.Sum(nil))
}

func (m *Master) derive(p Purpose) []byte {
	k, err := hkdf.Key(sha256.New, m.raw, nil, string(p), 32)
	if err != nil {
		panic(err) // only fails for absurd lengths
	}
	return k
}

// MAC authenticates msg with the purpose's derived key (hex HMAC-SHA256).
func (m *Master) MAC(p Purpose, msg string) string {
	mac := hmac.New(sha256.New, m.derive(p))
	mac.Write([]byte(msg))
	return hex.EncodeToString(mac.Sum(nil))
}

// Seal encrypts plaintext for purpose p, bound to id. Output: nonce || ciphertext.
func (m *Master) Seal(p Purpose, id string, plaintext []byte) []byte {
	gcm := newGCM(m.derive(p))
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		panic(err)
	}
	return gcm.Seal(nonce, nonce, plaintext, []byte(id))
}

func (m *Master) Open(p Purpose, id string, sealed []byte) ([]byte, error) {
	gcm := newGCM(m.derive(p))
	if len(sealed) < gcm.NonceSize() {
		return nil, ErrDecrypt
	}
	pt, err := gcm.Open(nil, sealed[:gcm.NonceSize()], sealed[gcm.NonceSize():], []byte(id))
	if err != nil {
		return nil, ErrDecrypt
	}
	return pt, nil
}

func newGCM(key []byte) cipher.AEAD {
	block, err := aes.NewCipher(key)
	if err != nil {
		panic(fmt.Sprintf("keys: %v", err))
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		panic(fmt.Sprintf("keys: %v", err))
	}
	return gcm
}
