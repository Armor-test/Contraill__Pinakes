package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Contraill/Pinakes/backend/internal/config"
	"github.com/Contraill/Pinakes/backend/internal/drive"
	"github.com/Contraill/Pinakes/backend/internal/keys"
	"github.com/Contraill/Pinakes/backend/internal/storage"
	"github.com/Contraill/Pinakes/backend/internal/store"
	"github.com/Contraill/Pinakes/backend/internal/store/storetest"
)

// newOAuthEnv is a server with the simulated Google connector and no drives.
func newOAuthEnv(t *testing.T) (*env, *drive.FakeConnector) {
	st := storetest.New(t)
	s := New(config.Config{DefaultQuota: 1 << 30}, st)
	master, _, err := keys.LoadOrCreate(filepath.Join(t.TempDir(), "master.key"))
	if err != nil {
		t.Fatal(err)
	}
	fc := drive.NewFakeConnector("/api/v1/dev/fake-google")
	s.Keys, s.Connector = master, fc
	s.Pool = &storage.Pool{Store: st, Keys: master, Connector: fc}
	s.Engine = &storage.Engine{Store: st, Keys: master, Drives: s.Pool}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	return &env{t: t, srv: srv, api: s}, fc
}

// consent starts a (re)connect and answers the consent page as account email,
// returning the redirect target the browser would land on.
func consent(t *testing.T, c *client, driveID, email string) url.Values {
	t.Helper()
	body := map[string]string{}
	if driveID != "" {
		body["driveId"] = driveID
	}
	start, err := url.Parse(c.must(200, "POST", "/api/v1/admin/drives/connect", body)["url"].(string))
	if err != nil {
		t.Fatal(err)
	}
	q := url.Values{"state": {start.Query().Get("state")}, "code": {email}}
	noFollow := *c.http
	noFollow.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := noFollow.Get(c.e.srv.URL + "/api/v1/drive/callback?" + q.Encode())
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	loc, _ := url.Parse(res.Header.Get("Location"))
	if res.StatusCode != http.StatusSeeOther {
		t.Fatalf("callback status %d", res.StatusCode)
	}
	if driveID != "" && start.Query().Get("login_hint") == "" {
		t.Fatal("reconnect must preselect the account (login_hint)")
	}
	return loc.Query()
}

func drives(t *testing.T, c *client) []store.DriveAccount {
	t.Helper()
	code, b := c.raw("GET", "/api/v1/admin/drives", nil, nil)
	if code != 200 {
		t.Fatalf("list drives: %d", code)
	}
	var out []store.DriveAccount
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestConnectReconnectAndWrongAccount(t *testing.T) {
	e, fc := newOAuthEnv(t)
	owner := e.owner()

	if got := consent(t, owner, "", "alice@gmail.com").Get("drive"); got != "connected" {
		t.Fatalf("connect result %q", got)
	}
	ds := drives(t, owner)
	if len(ds) != 1 || ds[0].GoogleID == "" || ds[0].DisplayName != "alice" || ds[0].Status != store.StatusHealthy || ds[0].LastTokenRefreshAt.IsZero() {
		t.Fatalf("after connect: %+v", ds)
	}
	alice := ds[0]

	// Reconnect, but the Owner picks a different Google account.
	got := consent(t, owner, alice.ID.Hex(), "mallory@gmail.com")
	if got.Get("drive") != "wrong_account" || got.Get("expected") != "alice@gmail.com" || got.Get("got") != "mallory@gmail.com" {
		t.Fatalf("wrong account result: %v", got)
	}
	if _, err := fc.Drive("mallory@gmail.com").Quota(context.Background()); err == nil {
		t.Fatal("the grant from the wrong account must be revoked")
	}
	if ds := drives(t, owner); len(ds) != 1 || ds[0].GoogleID != alice.GoogleID {
		t.Fatalf("wrong-account consent changed the pool: %+v", ds)
	}

	// The right account: same record, nothing duplicated.
	if got := consent(t, owner, alice.ID.Hex(), "alice@gmail.com").Get("drive"); got != "reconnected" {
		t.Fatalf("reconnect result %q", got)
	}
	// Connecting the same Google account again without a target reattaches too.
	if got := consent(t, owner, "", "alice@gmail.com").Get("drive"); got != "reconnected" {
		t.Fatalf("re-adding an existing account: %q", got)
	}
	if ds := drives(t, owner); len(ds) != 1 || ds[0].ID != alice.ID {
		t.Fatalf("duplicate account entry: %+v", ds)
	}
}

func TestRevokedGrantNeedsReconnectAndKeepsData(t *testing.T) {
	e, fc := newOAuthEnv(t)
	owner := e.owner()
	consent(t, owner, "", "store1@gmail.com")
	data := []byte(strings.Repeat("kept across reauthorization ", 100))
	fileID := uploadSmall(t, owner, "kept.txt", data)

	fc.RevokeEmail("store1@gmail.com") // the user removed Pinakes in their Google account
	up := owner.must(201, "POST", "/api/v1/uploads", map[string]any{"name": "after.txt", "size": 3})
	if code, _ := owner.raw("PUT", "/api/v1/uploads/"+up["id"].(string)+"/chunks/0", []byte("abc"),
		map[string]string{"X-Chunk-SHA256": sha([]byte("abc"))}); code != 503 {
		t.Fatalf("upload to a revoked account: %d", code)
	}
	ds := drives(t, owner)
	if ds[0].Auth != store.AuthRequired || ds[0].Status != store.StatusAuthRequired {
		t.Fatalf("revoked grant not detected: auth=%s status=%s", ds[0].Auth, ds[0].Status)
	}
	var listing []map[string]any
	_, b := owner.raw("GET", "/api/v1/files", nil, nil)
	_ = json.Unmarshal(b, &listing)
	if len(listing) != 1 || listing[0]["available"] != false {
		t.Fatalf("file on an account needing reauthorization must be listed as unavailable: %s", b)
	}

	if got := consent(t, owner, ds[0].ID.Hex(), "store1@gmail.com").Get("drive"); got != "reconnected" {
		t.Fatalf("reconnect: %q", got)
	}
	code, got := owner.raw("GET", "/api/v1/files/"+fileID+"/content", nil, nil)
	if code != 200 || string(got) != string(data) {
		t.Fatalf("data after reauthorization: %d", code)
	}
	if ds := drives(t, owner); ds[0].Status != store.StatusHealthy || ds[0].Objects != 1 {
		t.Fatalf("after reconnect: %+v", ds[0])
	}
}

func TestOAuthStateIsSingleUseAndBoundToBrowser(t *testing.T) {
	e, _ := newOAuthEnv(t)
	owner := e.owner()
	start, _ := url.Parse(owner.must(200, "POST", "/api/v1/admin/drives/connect", map[string]string{})["url"].(string))
	state := start.Query().Get("state")
	if !strings.Contains(start.String(), "/api/v1/dev/fake-google") {
		t.Fatalf("consent url %s", start)
	}
	// Another browser (no state cookie) cannot complete the flow, even signed in.
	jar, _ := cookiejar.New(nil) // same signed-in session, but not the browser that started consent
	sessionOnly := &http.Client{Jar: jar}
	u, _ := url.Parse(e.srv.URL)
	for _, c := range owner.http.Jar.Cookies(u) {
		if c.Name == "pinakes_session" {
			jar.SetCookies(u, []*http.Cookie{c})
		}
	}
	res, err := sessionOnly.Get(e.srv.URL + "/api/v1/drive/callback?state=" + state + "&code=a@gmail.com")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 400 {
		t.Fatalf("callback without the state cookie: %d", res.StatusCode)
	}
	consent(t, owner, "", "a@gmail.com") // a fresh flow works
}

func TestNotificationsAndAffectedFiles(t *testing.T) {
	e, fc := newOAuthEnv(t)
	owner := e.owner()
	alice, _ := e.user(owner, "alice")
	consent(t, owner, "", "store@gmail.com")
	uploadSmall(t, alice, "alice-report.pdf", []byte("hello"))
	ds := drives(t, owner)

	var items []map[string]any
	_, b := owner.raw("GET", "/api/v1/admin/notifications", nil, nil)
	_ = json.Unmarshal(b, &items)
	if len(items) != 0 {
		t.Fatalf("healthy pool should be quiet: %s", b)
	}
	alice.must(403, "GET", "/api/v1/admin/notifications", nil)

	fc.RevokeEmail("store@gmail.com")
	up := alice.must(201, "POST", "/api/v1/uploads", map[string]any{"name": "n.txt", "size": 3})
	alice.raw("PUT", "/api/v1/uploads/"+up["id"].(string)+"/chunks/0", []byte("abc"), map[string]string{"X-Chunk-SHA256": sha([]byte("abc"))})
	alice.raw("PUT", "/api/v1/uploads/"+up["id"].(string)+"/chunks/0", []byte("abc"), map[string]string{"X-Chunk-SHA256": sha([]byte("abc"))})

	_, b = owner.raw("GET", "/api/v1/admin/notifications", nil, nil)
	items = nil
	_ = json.Unmarshal(b, &items)
	kinds := map[string]map[string]any{}
	for _, it := range items {
		kinds[it["kind"].(string)] = it
	}
	if kinds["reauth"] == nil || kinds["reauth"]["subject"] != "store@gmail.com" || kinds["pool_blocked"] == nil || kinds["upload_blocked"] == nil {
		t.Fatalf("notifications: %s", b)
	}
	owner.must(204, "POST", "/api/v1/admin/notifications/"+kinds["upload_blocked"]["id"].(string)+"/dismiss", nil)

	code, b := owner.raw("GET", "/api/v1/admin/drives/"+ds[0].ID.Hex()+"/files", nil, nil)
	if code != 200 || !strings.Contains(string(b), `"alice-report.pdf"`) || !strings.Contains(string(b), `"owner":"alice"`) || !strings.Contains(string(b), `"total":1`) {
		t.Fatalf("affected files: %d %s", code, b)
	}
}
