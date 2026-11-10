package keys

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestLoadOrCreatePersistsKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "master.key")
	m1, created, err := LoadOrCreate(path)
	if err != nil || !created {
		t.Fatalf("create: %v created=%v", err, created)
	}
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o600 {
		t.Fatalf("key file mode %v", st.Mode().Perm())
	}
	m2, created, err := LoadOrCreate(path)
	if err != nil || created {
		t.Fatalf("reload: %v created=%v", err, created)
	}
	if m1.Check() != m2.Check() || m1.Export() != m2.Export() {
		t.Fatal("reloaded key differs")
	}
	if _, err := Parse("dG9vIHNob3J0"); err == nil {
		t.Fatal("short key accepted")
	}
}

func TestSealBindsPurposeAndID(t *testing.T) {
	m, _, _ := LoadOrCreate(filepath.Join(t.TempDir(), "k"))
	other, _, _ := LoadOrCreate(filepath.Join(t.TempDir(), "k"))
	sealed := m.Seal(PurposeDEK, "file-1", []byte("secret dek"))

	if got, err := m.Open(PurposeDEK, "file-1", sealed); err != nil || !bytes.Equal(got, []byte("secret dek")) {
		t.Fatalf("open: %q %v", got, err)
	}
	for name, open := range map[string]func() ([]byte, error){
		"other id":      func() ([]byte, error) { return m.Open(PurposeDEK, "file-2", sealed) },
		"other purpose": func() ([]byte, error) { return m.Open(PurposeToken, "file-1", sealed) },
		"other master":  func() ([]byte, error) { return other.Open(PurposeDEK, "file-1", sealed) },
		"truncated":     func() ([]byte, error) { return m.Open(PurposeDEK, "file-1", sealed[:5]) },
	} {
		if _, err := open(); !errors.Is(err, ErrDecrypt) {
			t.Errorf("%s: want ErrDecrypt, got %v", name, err)
		}
	}
	if m.Check() == other.Check() {
		t.Fatal("different keys share a check value")
	}
}

func TestPassphraseEnvelope(t *testing.T) {
	env, err := SealPassphrase("correct horse battery", []byte(`{"masterKey":"secret"}`))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(env.Data, []byte("secret")) {
		t.Fatal("plaintext visible in envelope")
	}
	got, err := OpenPassphrase("correct horse battery", env)
	if err != nil || string(got) != `{"masterKey":"secret"}` {
		t.Fatalf("open: %q %v", got, err)
	}
	if _, err := OpenPassphrase("wrong horse battery", env); !errors.Is(err, ErrPassphrase) {
		t.Fatalf("wrong passphrase: %v", err)
	}
	env.Data[0] ^= 1
	if _, err := OpenPassphrase("correct horse battery", env); !errors.Is(err, ErrPassphrase) {
		t.Fatalf("tampered data: %v", err)
	}
	env.Data[0] ^= 1
	env.KDF.Memory = 1 << 30 // absurd cost from a crafted file
	if _, err := OpenPassphrase("correct horse battery", env); !errors.Is(err, ErrPassphrase) {
		t.Fatalf("unbounded KDF accepted: %v", err)
	}
}
