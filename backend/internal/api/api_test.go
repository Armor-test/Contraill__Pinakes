package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/Contraill/Pinakes/backend/internal/config"
	"github.com/Contraill/Pinakes/backend/internal/store"
	"github.com/Contraill/Pinakes/backend/internal/store/storetest"
)

const setupToken = "test-setup-token"

type env struct {
	t   *testing.T
	srv *httptest.Server
	api *Server
}

func newEnv(t *testing.T) *env {
	s := New(config.Config{DefaultQuota: 1000}, storetest.New(t), setupToken)
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	return &env{t: t, srv: srv, api: s}
}

// client is a browser-like session with its own cookie jar.
type client struct {
	e    *env
	http *http.Client
}

func (e *env) client() *client {
	jar, _ := cookiejar.New(nil)
	return &client{e: e, http: &http.Client{Jar: jar}}
}

func (c *client) do(method, path string, body any) (int, map[string]any) {
	c.e.t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req, _ := http.NewRequest(method, c.e.srv.URL+path, &buf)
	req.Header.Set("Content-Type", "application/json")
	res, err := c.http.Do(req)
	if err != nil {
		c.e.t.Fatal(err)
	}
	defer res.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out
}

func (c *client) must(want int, method, path string, body any) map[string]any {
	c.e.t.Helper()
	got, out := c.do(method, path, body)
	if got != want {
		c.e.t.Fatalf("%s %s: got %d %v, want %d", method, path, got, out, want)
	}
	return out
}

func creds(user string) map[string]string {
	return map[string]string{"username": user, "password": "long enough password"}
}

func (e *env) owner() *client {
	c := e.client()
	body := creds("owner")
	body["setupToken"] = setupToken
	c.must(201, "POST", "/api/v1/setup", body)
	return c
}

func (e *env) user(owner *client, name string) (*client, string) {
	owner.must(200, "PATCH", "/api/v1/admin/settings", map[string]bool{"registrationOpen": true})
	c := e.client()
	u := c.must(201, "POST", "/api/v1/auth/register", creds(name))
	return c, u["id"].(string)
}

func TestHealthOK(t *testing.T) {
	e := newEnv(t)
	e.client().must(200, "GET", "/api/v1/health", nil)
}

func TestConcurrentSetupCreatesOneOwner(t *testing.T) {
	e := newEnv(t)
	codes := make(chan int, 10)
	var wg sync.WaitGroup
	for i := range 10 {
		wg.Go(func() {
			body := creds(fmt.Sprintf("owner%d", i))
			body["setupToken"] = setupToken
			code, _ := e.client().do("POST", "/api/v1/setup", body)
			codes <- code
		})
	}
	wg.Wait()
	close(codes)
	created := 0
	for c := range codes {
		switch c {
		case 201:
			created++
		case 403, 409: // lost the race: token already consumed or owner index hit
		default:
			t.Fatalf("unexpected status %d", c)
		}
	}
	if created != 1 {
		t.Fatalf("%d owners created", created)
	}
	inst := e.client().must(200, "GET", "/api/v1/instance", nil)
	if inst["setupRequired"] != false {
		t.Fatalf("instance = %v", inst)
	}
}

func TestSetupRejectsBadToken(t *testing.T) {
	e := newEnv(t)
	body := creds("owner")
	body["setupToken"] = "wrong"
	e.client().must(403, "POST", "/api/v1/setup", body)
}

func TestRegistrationClosedByDefault(t *testing.T) {
	e := newEnv(t)
	owner := e.owner()
	e.client().must(403, "POST", "/api/v1/auth/register", creds("alice"))
	owner.must(200, "PATCH", "/api/v1/admin/settings", map[string]bool{"registrationOpen": true})
	u := e.client().must(201, "POST", "/api/v1/auth/register", creds("alice"))
	if u["role"] != "USER" || u["quotaBytes"] != float64(1000) || u["passwordHash"] != nil {
		t.Fatalf("registered user = %v", u)
	}
	owner.must(200, "PATCH", "/api/v1/admin/settings", map[string]bool{"registrationOpen": false})
	e.client().must(403, "POST", "/api/v1/auth/register", creds("bob"))
}

func TestLoginLogout(t *testing.T) {
	e := newEnv(t)
	e.owner()
	c := e.client()
	c.must(401, "POST", "/api/v1/auth/login", map[string]string{"username": "owner", "password": "wrong password!"})
	c.must(401, "POST", "/api/v1/auth/login", creds("nobody"))
	c.must(200, "POST", "/api/v1/auth/login", creds(" OWNER "))
	c.must(200, "GET", "/api/v1/auth/me", nil)
	c.must(204, "POST", "/api/v1/auth/logout", nil)
	c.must(401, "GET", "/api/v1/auth/me", nil)
}

func TestLoginRateLimited(t *testing.T) {
	e := newEnv(t)
	e.owner()
	c := e.client()
	bad := map[string]string{"username": "owner", "password": "wrong password!"}
	for range 10 {
		c.must(401, "POST", "/api/v1/auth/login", bad)
	}
	c.must(429, "POST", "/api/v1/auth/login", creds("owner"))
}

func TestUserCannotUseAdminAPIs(t *testing.T) {
	e := newEnv(t)
	owner := e.owner()
	alice, aliceID := e.user(owner, "alice")
	alice.must(403, "PATCH", "/api/v1/admin/users/"+aliceID, map[string]int64{"quotaBytes": 1 << 40})
	alice.must(403, "GET", "/api/v1/admin/users", nil)
	alice.must(403, "PATCH", "/api/v1/admin/settings", map[string]bool{"registrationOpen": true})
	if me := alice.must(200, "GET", "/api/v1/auth/me", nil); me["quotaBytes"] != float64(1000) {
		t.Fatalf("quota changed: %v", me)
	}
	owner.must(200, "PATCH", "/api/v1/admin/users/"+aliceID, map[string]int64{"quotaBytes": 5000})
	if me := alice.must(200, "GET", "/api/v1/auth/me", nil); me["quotaBytes"] != float64(5000) {
		t.Fatalf("owner quota change not applied: %v", me)
	}
}

func TestDisablingUserKillsSessions(t *testing.T) {
	e := newEnv(t)
	owner := e.owner()
	alice, aliceID := e.user(owner, "alice")
	alice.must(200, "GET", "/api/v1/auth/me", nil)

	owner.must(200, "PATCH", "/api/v1/admin/users/"+aliceID, map[string]bool{"disabled": true})
	alice.must(401, "GET", "/api/v1/auth/me", nil)
	e.client().must(403, "POST", "/api/v1/auth/login", creds("alice"))

	me := owner.must(200, "GET", "/api/v1/auth/me", nil)
	owner.must(400, "PATCH", "/api/v1/admin/users/"+me["id"].(string), map[string]bool{"disabled": true})
}

func TestUsersCannotSeeEachOthersFiles(t *testing.T) {
	e := newEnv(t)
	owner := e.owner()
	alice, _ := e.user(owner, "alice")
	bob, _ := e.user(owner, "bob")

	f := bob.must(201, "POST", "/api/v1/folders", map[string]string{"name": "bob-private"})
	id := f["id"].(string)

	alice.must(404, "GET", "/api/v1/files?folderId="+id, nil)
	alice.must(404, "POST", "/api/v1/folders", map[string]string{"name": "x", "parentId": id})
	alice.must(404, "DELETE", "/api/v1/files/"+id, nil)
	owner.must(404, "GET", "/api/v1/files?folderId="+id, nil) // Owner role grants no file access

	bob.must(201, "POST", "/api/v1/folders", map[string]string{"name": "sub", "parentId": id})
	bob.must(409, "DELETE", "/api/v1/files/"+id, nil)
	bob.must(409, "POST", "/api/v1/folders", map[string]string{"name": "bob-private"})
	bob.must(400, "POST", "/api/v1/folders", map[string]string{"name": "../etc"})
}

func TestStoreUserNeverLeaksHash(t *testing.T) {
	b, _ := json.Marshal(store.User{PasswordHash: "secret-hash"})
	if bytes.Contains(b, []byte("secret-hash")) {
		t.Fatal("password hash serialized")
	}
}
