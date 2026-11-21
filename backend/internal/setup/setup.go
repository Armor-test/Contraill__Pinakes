// Package setup prepares a container installation before the app starts. It
// runs as root in a one-shot init container, so an installation needs nothing
// prepared on the host.
package setup

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// AppUID is the distroless "nonroot" user the app runs as; MongoUID is the
// mongo image's "mongodb" user, which reads the root password after its
// entrypoint drops privileges.
const (
	AppUID   = 65532
	MongoUID = 999
)

// Prepare gives dataDir to the app user and creates the database passwords in
// secretsDir if they are missing. Existing passwords are never replaced: the
// database was initialized with them.
func Prepare(dataDir, secretsDir string) error {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return err
	}
	if err := os.Chown(dataDir, AppUID, AppUID); err != nil {
		return err
	}
	if err := os.Chmod(dataDir, 0o700); err != nil {
		return err
	}
	if err := os.Lchown(filepath.Join(dataDir, "master.key"), AppUID, AppUID); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(secretsDir, 0o755); err != nil { // traversable; the files themselves are private
		return err
	}
	for _, s := range []struct {
		name string
		uid  int
	}{{"mongo_root_password", MongoUID}, {"mongo_app_password", AppUID}} {
		if err := once(filepath.Join(secretsDir, s.name), s.uid); err != nil {
			return fmt.Errorf("%s: %w", s.name, err)
		}
	}
	return nil
}

// once writes a random password to path unless it exists, owned by uid, 0400.
func once(path string, uid int) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o400)
	if errors.Is(err, os.ErrExist) {
		return os.Lchown(path, uid, uid) // keep the value, fix the owner
	}
	if err != nil {
		return err
	}
	if _, err := f.WriteString(password() + "\n"); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Chown(path, uid, uid)
}

// password is 32 alphanumeric characters (no escaping needed anywhere).
func password() string {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
	b := make([]byte, 32)
	for i := range b {
		b[i] = alphabet[randIndex(len(alphabet))]
	}
	return string(b)
}

func randIndex(n int) int {
	for {
		var x [1]byte
		_, _ = rand.Read(x[:])
		if int(x[0]) < 256-256%n { // no modulo bias
			return int(x[0]) % n
		}
	}
}
