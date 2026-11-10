package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Contraill/Pinakes/backend/internal/config"
	"github.com/Contraill/Pinakes/backend/internal/store"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// unreachableStore points at a closed port so Ping fails fast without Mongo.
func unreachableStore(t *testing.T) *store.Store {
	c, err := mongo.Connect(options.Client().ApplyURI("mongodb://127.0.0.1:1/?directConnection=true&serverSelectionTimeoutMS=100"))
	if err != nil {
		t.Fatal(err)
	}
	return &store.Store{Client: c, DB: c.Database("x")}
}

func TestHealthReportsDBDown(t *testing.T) {
	s := New(config.Config{}, unreachableStore(t), "")
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/health", nil))
	if rec.Code != 503 || !strings.Contains(rec.Body.String(), `"db":"down"`) {
		t.Fatalf("got %d %s", rec.Code, rec.Body)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("security headers missing")
	}
}

func TestUnknownAPIRouteIsJSON404EvenWithSPA(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<html>app</html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := New(config.Config{WebDir: dir}, unreachableStore(t), "").Handler()

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/nope", nil))
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "not_found") {
		t.Fatalf("api 404: got %d %s", rec.Code, rec.Body)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/files/some/client/route", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "app") {
		t.Fatalf("spa fallback: got %d %s", rec.Code, rec.Body)
	}
}

func TestCrossSiteWritesRejected(t *testing.T) {
	h := New(config.Config{}, unreachableStore(t), "tok").Handler()
	req := httptest.NewRequest("POST", "/api/v1/auth/login", strings.NewReader(`{}`))
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-site POST got %d", rec.Code)
	}
}

func TestValidName(t *testing.T) {
	for in, ok := range map[string]bool{
		"Belgeler": true, " tatil 2026 ": true, "": false, "..": false,
		"a/b": false, `a\b`: false, "a\x00b": false, strings.Repeat("x", 256): false,
	} {
		if _, got := validName(in); got != ok {
			t.Errorf("validName(%q) = %v, want %v", in, got, ok)
		}
	}
}

func TestClientIPTrustsOnlyConfiguredProxies(t *testing.T) {
	proxies, err := config.ParsePrefixes("10.0.0.0/8, 192.168.1.5")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := config.ParsePrefixes("10.0.0.0/8,nonsense"); err == nil {
		t.Fatal("malformed proxy list accepted")
	}
	s := &Server{Config: config.Config{ClientIPHeader: "X-Forwarded-For", TrustedProxies: proxies}}
	for _, tc := range []struct{ peer, header, want string }{
		{"203.0.113.7:5000", "1.2.3.4", "203.0.113.7"},             // untrusted peer: header ignored
		{"192.168.1.5:5000", "1.2.3.4", "1.2.3.4"},                 // trusted proxy
		{"10.0.0.1:5000", "6.6.6.6, 1.2.3.4, 10.0.0.2", "1.2.3.4"}, // rightmost untrusted hop
		{"10.0.0.1:5000", "not-an-ip", "10.0.0.1"},                 // malformed: fall back to peer
		{"10.0.0.1:5000", "", "10.0.0.1"},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = tc.peer
		if tc.header != "" {
			r.Header.Set("X-Forwarded-For", tc.header)
		}
		if got := s.clientIP(r); got != tc.want {
			t.Errorf("peer %s header %q: got %s want %s", tc.peer, tc.header, got, tc.want)
		}
	}
	s.Config.TrustedProxies = nil // header configured but no proxies: never trusted
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "192.168.1.5:5000"
	r.Header.Set("X-Forwarded-For", "1.2.3.4")
	if got := s.clientIP(r); got != "192.168.1.5" {
		t.Fatalf("header trusted without a proxy list: %s", got)
	}
}
