package auth

import (
	"strings"
	"testing"
	"time"
)

func TestPasswordHashRoundTrip(t *testing.T) {
	h, err := HashPassword("correct horse")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Fatalf("unexpected hash format %q", h)
	}
	if ok, err := VerifyPassword("correct horse", h); !ok || err != nil {
		t.Fatalf("valid password rejected: %v", err)
	}
	if ok, _ := VerifyPassword("wrong", h); ok {
		t.Fatal("wrong password accepted")
	}
	h2, _ := HashPassword("correct horse")
	if h == h2 {
		t.Fatal("salt not random")
	}
	if _, err := VerifyPassword("x", "$2a$10$bcrypt"); err == nil {
		t.Fatal("foreign hash format accepted")
	}
}

func TestLimiter(t *testing.T) {
	now := time.Unix(0, 0)
	l := NewLimiter(2, time.Minute)
	l.now = func() time.Time { return now }

	if !l.Allow("ip", "alice") || !l.Allow("ip", "alice") {
		t.Fatal("first two attempts must pass")
	}
	if l.Allow("ip", "bob") {
		t.Fatal("third attempt from same ip must be blocked")
	}
	l.Reset("ip")
	if !l.Allow("ip", "bob") {
		t.Fatal("reset key must allow again")
	}
	now = now.Add(time.Minute)
	if !l.Allow("ip", "alice") {
		t.Fatal("new window must allow again")
	}
}
