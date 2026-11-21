package setup

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

func TestPrepareCreatesPasswordsOnce(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("chown needs root (the init container runs as root)")
	}
	dir := t.TempDir()
	data, secrets := filepath.Join(dir, "data"), filepath.Join(dir, "secrets")
	if err := Prepare(data, secrets); err != nil {
		t.Fatal(err)
	}
	first, _ := os.ReadFile(filepath.Join(secrets, "mongo_app_password"))
	if !regexp.MustCompile(`^[A-Za-z0-9]{32}\n$`).Match(first) {
		t.Fatalf("password %q", first)
	}
	if err := Prepare(data, secrets); err != nil {
		t.Fatal(err)
	}
	if again, _ := os.ReadFile(filepath.Join(secrets, "mongo_app_password")); string(again) != string(first) {
		t.Fatal("an existing password was replaced")
	}
}

func TestPasswordAlphabet(t *testing.T) {
	seen := map[string]bool{}
	for range 100 {
		p := password()
		if !regexp.MustCompile(`^[A-Za-z0-9]{32}$`).MatchString(p) || seen[p] {
			t.Fatalf("bad or repeated password %q", p)
		}
		seen[p] = true
	}
}
