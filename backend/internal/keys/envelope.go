package keys

import (
	"crypto/rand"
	"errors"

	"golang.org/x/crypto/argon2"
)

// Envelope is a self-describing, passphrase-encrypted blob for data that
// leaves the server (recovery bundles). Argon2id stretches the passphrase;
// AES-256-GCM encrypts, with the format string as associated data.
type Envelope struct {
	Format string `json:"format"`
	KDF    KDF    `json:"kdf"`
	Cipher string `json:"cipher"`
	Nonce  []byte `json:"nonce"`
	Data   []byte `json:"data"`
}

type KDF struct {
	Alg     string `json:"alg"`
	Memory  uint32 `json:"memoryKiB"`
	Time    uint32 `json:"time"`
	Threads uint8  `json:"threads"`
	Salt    []byte `json:"salt"`
}

var ErrPassphrase = errors.New("keys: wrong passphrase or damaged envelope")

const envelopeFormat = "pinakes-envelope/v1"

func SealPassphrase(passphrase string, plaintext []byte) (*Envelope, error) {
	kdf := KDF{Alg: "argon2id", Memory: 64 * 1024, Time: 3, Threads: 4, Salt: make([]byte, 16)}
	if _, err := rand.Read(kdf.Salt); err != nil {
		return nil, err
	}
	gcm := newGCM(argon2.IDKey([]byte(passphrase), kdf.Salt, kdf.Time, kdf.Memory, kdf.Threads, 32))
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return &Envelope{Format: envelopeFormat, KDF: kdf, Cipher: "aes-256-gcm", Nonce: nonce,
		Data: gcm.Seal(nil, nonce, plaintext, []byte(envelopeFormat))}, nil
}

func OpenPassphrase(passphrase string, e *Envelope) ([]byte, error) {
	k := e.KDF
	// Bound attacker-controlled cost parameters before running the KDF.
	if e.Format != envelopeFormat || e.Cipher != "aes-256-gcm" || k.Alg != "argon2id" ||
		k.Memory < 8*1024 || k.Memory > 1024*1024 || k.Time < 1 || k.Time > 20 || k.Threads < 1 || len(k.Salt) < 16 {
		return nil, ErrPassphrase
	}
	gcm := newGCM(argon2.IDKey([]byte(passphrase), k.Salt, k.Time, k.Memory, k.Threads, 32))
	if len(e.Nonce) != gcm.NonceSize() {
		return nil, ErrPassphrase
	}
	pt, err := gcm.Open(nil, e.Nonce, e.Data, []byte(envelopeFormat))
	if err != nil {
		return nil, ErrPassphrase
	}
	return pt, nil
}
