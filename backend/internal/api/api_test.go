package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Contraill/Pinakes/backend/internal/config"
	"github.com/Contraill/Pinakes/backend/internal/drive"
	"github.com/Contraill/Pinakes/backend/internal/keys"
	"github.com/Contraill/Pinakes/backend/internal/storage"
	"github.com/Contraill/Pinakes/backend/internal/store"
	"github.com/Contraill/Pinakes/backend/internal/store/storetest"
	"go.mongodb.org/mongo-driver/v2/bson"
)

type env struct {
	t   *testing.T
	srv *httptest.Server
	api *Server
}

func newEnv(t *testing.T) *env {
	st := storetest.New(t)
	s := New(config.Config{DefaultQuota: 1 << 30}, st)
	master, _, err := keys.LoadOrCreate(filepath.Join(t.TempDir(), "master.key"))
	if err != nil {
		t.Fatal(err)
	}
	acc := &store.DriveAccount{ID: bson.NewObjectID(), Email: "fake@example.com"}
	if err := st.CreateDrive(context.Background(), acc); err != nil {
		t.Fatal(err)
	}
	s.Keys = master
	s.Engine = &storage.Engine{Store: st, Keys: master, Drives: &storage.StaticPool{
		Providers: map[bson.ObjectID]drive.Provider{acc.ID: drive.NewFakeDrive(0)},
	}}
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
	return map[string]string{"username": user, "email": user + "@example.com", "password": "long enough password"}
}

// owner registers the first account, which becomes the Owner.
func (e *env) owner() *client {
	c := e.client()
	if u := c.must(201, "POST", "/api/v1/auth/register", creds("owner")); u["role"] != "OWNER" {
		e.t.Fatalf("first account role = %v", u["role"])
	}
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

func TestFirstRegistrationBecomesOwner(t *testing.T) {
	e := newEnv(t)
	if inst := e.client().must(200, "GET", "/api/v1/instance", nil); inst["firstRun"] != true {
		t.Fatalf("fresh install: %v", inst)
	}
	e.client().must(400, "POST", "/api/v1/auth/register", map[string]string{"username": "owner", "email": "not-an-email", "password": "long enough password"})
	owner := e.owner()
	me := owner.must(200, "GET", "/api/v1/auth/me", nil)
	if me["email"] != "owner@example.com" || me["quotaBytes"] != float64(-1) {
		t.Fatalf("owner = %v (want email and unlimited quota)", me)
	}
	if inst := e.client().must(200, "GET", "/api/v1/instance", nil); inst["firstRun"] != false || inst["registrationOpen"] != false {
		t.Fatalf("after owner: %v", inst)
	}
	e.client().must(403, "POST", "/api/v1/auth/register", creds("second")) // closed by default
	// Sign in with the email address as well as the username.
	e.client().must(200, "POST", "/api/v1/auth/login", map[string]string{"username": "OWNER@example.com", "password": "long enough password"})
	owner.must(200, "PATCH", "/api/v1/admin/settings", map[string]bool{"registrationOpen": true})
	dup := creds("someoneelse")
	dup["email"] = "owner@example.com"
	e.client().must(409, "POST", "/api/v1/auth/register", dup)
}

func TestConcurrentFirstRegistrationsCreateOneOwner(t *testing.T) {
	e := newEnv(t)
	codes := make(chan int, 10)
	var wg sync.WaitGroup
	for i := range 10 {
		wg.Go(func() {
			code, _ := e.client().do("POST", "/api/v1/auth/register", creds(fmt.Sprintf("owner%d", i)))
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
		case 403: // lost the race; ordinary registration is closed
		default:
			t.Fatalf("unexpected status %d", c)
		}
	}
	if created != 1 {
		t.Fatalf("%d accounts created, want exactly one owner", created)
	}
	n, _ := e.api.Store.DB.Collection("users").CountDocuments(context.Background(), bson.M{"role": "OWNER"})
	if n != 1 {
		t.Fatalf("%d owners", n)
	}
}

func TestExistingAccountsWithoutOwnerAreNotClaimable(t *testing.T) {
	e := newEnv(t)
	// e.g. a restored or hand-edited database: accounts exist, none is Owner.
	if _, err := e.api.Store.CreateUser(context.Background(), "someone", "", "h", store.RoleUser, 0); err != nil {
		t.Fatal(err)
	}
	if inst := e.client().must(200, "GET", "/api/v1/instance", nil); inst["firstRun"] != false {
		t.Fatalf("instance with accounts reported as fresh: %v", inst)
	}
	e.client().must(403, "POST", "/api/v1/auth/register", creds("intruder"))
}

func TestUnavailableDatabaseIsNotAFreshInstall(t *testing.T) {
	s := New(config.Config{}, unreachableStore(t))
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	for _, req := range []struct{ method, path, body string }{
		{"GET", "/api/v1/instance", ""},
		{"POST", "/api/v1/auth/register", `{"username":"owner","email":"o@example.com","password":"long enough password"}`},
	} {
		r, _ := http.NewRequest(req.method, srv.URL+req.path, strings.NewReader(req.body))
		r.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != 503 || !bytes.Contains(b, []byte("db_unavailable")) {
			t.Fatalf("%s %s with DB down: %d %s", req.method, req.path, res.StatusCode, b)
		}
	}
}

func TestRegistrationClosedByDefault(t *testing.T) {
	e := newEnv(t)
	owner := e.owner()
	e.client().must(403, "POST", "/api/v1/auth/register", creds("alice"))
	owner.must(200, "PATCH", "/api/v1/admin/settings", map[string]bool{"registrationOpen": true})
	u := e.client().must(201, "POST", "/api/v1/auth/register", creds("alice"))
	if u["role"] != "USER" || u["quotaBytes"] != float64(1<<30) || u["passwordHash"] != nil {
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
	if me := alice.must(200, "GET", "/api/v1/auth/me", nil); me["quotaBytes"] != float64(1<<30) {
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

// raw sends a request with a raw body and headers, returning status and body.
func (c *client) raw(method, path string, body []byte, hdr map[string]string) (int, []byte) {
	c.e.t.Helper()
	req, _ := http.NewRequest(method, c.e.srv.URL+path, bytes.NewReader(body))
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	res, err := c.http.Do(req)
	if err != nil {
		c.e.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, b
}

func sha(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func TestUploadDownloadDeleteOverHTTP(t *testing.T) {
	e := newEnv(t)
	owner := e.owner()
	alice, _ := e.user(owner, "alice")
	bob, _ := e.user(owner, "bob")
	data := []byte(strings.Repeat("pinakes ", 5000))

	up := alice.must(201, "POST", "/api/v1/uploads", map[string]any{"name": "notes.txt", "size": len(data)})
	id := up["id"].(string)
	chunkPath := "/api/v1/uploads/" + id + "/chunks/0"

	if code, _ := alice.raw("PUT", chunkPath, data, nil); code != 400 {
		t.Fatalf("missing checksum: %d", code)
	}
	if code, _ := bob.raw("PUT", chunkPath, data, map[string]string{"X-Chunk-SHA256": sha(data)}); code != 404 {
		t.Fatalf("bob wrote into alice's upload: %d", code)
	}
	if code, b := alice.raw("PUT", chunkPath, data, map[string]string{"X-Chunk-SHA256": sha(data)}); code != 204 {
		t.Fatalf("put chunk: %d %s", code, b)
	}
	if st := alice.must(200, "GET", "/api/v1/uploads/"+id, nil); len(st["receivedChunks"].([]any)) != 1 {
		t.Fatalf("upload state = %v", st)
	}
	f := alice.must(200, "POST", "/api/v1/uploads/"+id+"/complete", nil)
	if f["kind"] != "file" || f["manifest"] != nil {
		t.Fatalf("completed entry = %v (manifest must not leak)", f)
	}

	code, got := alice.raw("GET", "/api/v1/files/"+id+"/content", nil, nil)
	if code != 200 || !bytes.Equal(got, data) {
		t.Fatalf("download: %d, %d bytes", code, len(got))
	}
	if code, _ := bob.raw("GET", "/api/v1/files/"+id+"/content", nil, nil); code != 404 {
		t.Fatalf("bob downloaded alice's file: %d", code)
	}
	if me := alice.must(200, "GET", "/api/v1/auth/me", nil); me["usedBytes"] != float64(len(data)) {
		t.Fatalf("used = %v", me["usedBytes"])
	}

	alice.must(204, "DELETE", "/api/v1/files/"+id, nil)
	if code, _ := alice.raw("GET", "/api/v1/files/"+id+"/content", nil, nil); code != 404 {
		t.Fatalf("deleted file still downloadable: %d", code)
	}
	if me := alice.must(200, "GET", "/api/v1/auth/me", nil); me["usedBytes"] != float64(0) {
		t.Fatalf("quota not freed: %v", me["usedBytes"])
	}
	// The name is free again after deletion.
	alice.must(201, "POST", "/api/v1/uploads", map[string]any{"name": "notes.txt", "size": 0})
}

func TestEmptyFileAndAbort(t *testing.T) {
	e := newEnv(t)
	owner := e.owner()
	up := owner.must(201, "POST", "/api/v1/uploads", map[string]any{"name": "empty", "size": 0})
	owner.must(200, "POST", "/api/v1/uploads/"+up["id"].(string)+"/complete", nil)
	if code, b := owner.raw("GET", "/api/v1/files/"+up["id"].(string)+"/content", nil, nil); code != 200 || len(b) != 0 {
		t.Fatalf("empty download: %d %d", code, len(b))
	}

	big := owner.must(201, "POST", "/api/v1/uploads", map[string]any{"name": "big", "size": 1 << 20})
	if me := owner.must(200, "GET", "/api/v1/auth/me", nil); me["reservedBytes"] != float64(1<<20) {
		t.Fatalf("not reserved: %v", me)
	}
	owner.must(409, "POST", "/api/v1/uploads/"+big["id"].(string)+"/complete", nil)
	owner.must(204, "DELETE", "/api/v1/uploads/"+big["id"].(string), nil)
	if me := owner.must(200, "GET", "/api/v1/auth/me", nil); me["reservedBytes"] != float64(0) {
		t.Fatalf("reservation not released: %v", me)
	}
}

func TestRecoveryExport(t *testing.T) {
	e := newEnv(t)
	owner := e.owner()
	alice, _ := e.user(owner, "alice")
	pass := "correct horse battery staple"
	alice.must(403, "POST", "/api/v1/admin/recovery-export", map[string]string{"passphrase": pass})
	owner.must(403, "POST", "/api/v1/admin/recovery-export", map[string]string{"passphrase": pass}) // not confirmed
	owner.must(204, "POST", "/api/v1/auth/confirm", map[string]string{"password": "long enough password"})
	owner.must(400, "POST", "/api/v1/admin/recovery-export", map[string]string{"passphrase": "short"})
	code, b := owner.raw("POST", "/api/v1/admin/recovery-export",
		[]byte(fmt.Sprintf(`{"passphrase":%q}`, pass)), map[string]string{"Content-Type": "application/json"})
	if code != 200 || bytes.Contains(b, []byte(e.api.Keys.Export())) || bytes.Contains(b, []byte("masterKey")) {
		t.Fatalf("bundle must be encrypted: %d %.200s", code, b)
	}
	var env keys.Envelope
	if err := json.Unmarshal(b, &env); err != nil {
		t.Fatal(err)
	}
	plain, err := keys.OpenPassphrase(pass, &env)
	if err != nil {
		t.Fatal(err)
	}
	var bundle map[string]any
	if err := json.Unmarshal(plain, &bundle); err != nil {
		t.Fatal(err)
	}
	if bundle["masterKey"] != e.api.Keys.Export() || bundle["format"] != "pinakes-recovery/v1" || len(bundle["drives"].([]any)) != 1 {
		t.Fatalf("decrypted bundle = %.300v", bundle)
	}
	if _, ok := bundle["drive_credentials"]; !ok {
		t.Fatal("the sealed vault belongs in the bundle")
	}
}

func TestDriveConnectNeedsOAuthConfig(t *testing.T) {
	e := newEnv(t)
	owner := e.owner()
	owner.must(501, "POST", "/api/v1/admin/drives/connect", nil)
	if code, _ := owner.raw("GET", "/api/v1/admin/drives", nil, nil); code != 200 {
		t.Fatalf("list drives: %d", code)
	}
}

func TestSessionsListAndRevoke(t *testing.T) {
	e := newEnv(t)
	laptop := e.owner()
	phone := e.client()
	phone.must(200, "POST", "/api/v1/auth/login", map[string]string{"username": "owner", "password": "long enough password"})
	tablet := e.client()
	tablet.must(200, "POST", "/api/v1/auth/login", map[string]string{"username": "owner@example.com", "password": "long enough password"})
	alice, _ := e.user(laptop, "alice")

	var list []map[string]any
	_, b := laptop.raw("GET", "/api/v1/auth/sessions", nil, nil)
	if err := json.Unmarshal(b, &list); err != nil || len(list) != 3 {
		t.Fatalf("sessions: %s", b)
	}
	var phoneID string
	current := 0
	for _, s := range list {
		if s["current"] == true {
			current++
		}
		if s["ip"] == "" || s["createdAt"] == nil {
			t.Fatalf("session without details: %v", s)
		}
	}
	_, b = phone.raw("GET", "/api/v1/auth/sessions", nil, nil)
	var fromPhone []map[string]any
	_ = json.Unmarshal(b, &fromPhone)
	for _, s := range fromPhone {
		if s["current"] == true {
			phoneID = s["id"].(string)
		}
	}
	if current != 1 || phoneID == "" {
		t.Fatalf("current flag: %d %q", current, phoneID)
	}

	alice.must(404, "DELETE", "/api/v1/auth/sessions/"+phoneID, nil) // not hers
	phone.must(200, "GET", "/api/v1/auth/me", nil)
	laptop.must(204, "DELETE", "/api/v1/auth/sessions/"+phoneID, nil)
	phone.must(401, "GET", "/api/v1/auth/me", nil)

	laptop.must(204, "DELETE", "/api/v1/auth/sessions", nil)
	tablet.must(401, "GET", "/api/v1/auth/me", nil)
	laptop.must(200, "GET", "/api/v1/auth/me", nil)
	alice.must(200, "GET", "/api/v1/auth/me", nil) // other users untouched
}

func TestSecurityHeaders(t *testing.T) {
	e := newEnv(t)
	res, err := http.Get(e.srv.URL + "/api/v1/health")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	csp := res.Header.Get("Content-Security-Policy")
	for _, want := range []string{"default-src 'self'", "script-src 'self'", "frame-ancestors 'none'", "object-src 'none'"} {
		if !strings.Contains(csp, want) {
			t.Fatalf("CSP %q lacks %q", csp, want)
		}
	}
	if res.Header.Get("X-Frame-Options") != "DENY" || res.Header.Get("Cross-Origin-Opener-Policy") != "same-origin" {
		t.Fatalf("headers: %v", res.Header)
	}
}
