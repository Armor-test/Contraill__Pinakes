package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Contraill/Pinakes/backend/internal/drive"
	"github.com/Contraill/Pinakes/backend/internal/storage"
	"github.com/Contraill/Pinakes/backend/internal/store"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestParseRange(t *testing.T) {
	for _, tc := range []struct {
		h           string
		off, n      int64
		partial, ok bool
	}{
		{"", 0, 100, false, true},
		{"bytes=0-9", 0, 10, true, true},
		{"bytes=90-", 90, 10, true, true},
		{"bytes=-5", 95, 5, true, true},
		{"bytes=-500", 0, 100, true, true},
		{"bytes=50-1000", 50, 50, true, true},
		{"bytes=100-", 0, 0, false, false},
		{"bytes=9-3", 0, 0, false, false},
		{"bytes=0-1,5-6", 0, 100, false, true}, // multi-range: ignored
		{"items=0-1", 0, 100, false, true},
	} {
		off, n, partial, ok := parseRange(tc.h, 100)
		if off != tc.off || n != tc.n || partial != tc.partial || ok != tc.ok {
			t.Errorf("parseRange(%q) = %d,%d,%v,%v want %d,%d,%v,%v", tc.h, off, n, partial, ok, tc.off, tc.n, tc.partial, tc.ok)
		}
	}
}

// uploadSmall stores data as a one-chunk file for c and returns its ID.
func uploadSmall(t *testing.T, c *client, name string, data []byte) string {
	t.Helper()
	up := c.must(201, "POST", "/api/v1/uploads", map[string]any{"name": name, "size": len(data)})
	id := up["id"].(string)
	if code, b := c.raw("PUT", "/api/v1/uploads/"+id+"/chunks/0", data, map[string]string{"X-Chunk-SHA256": sha(data)}); code != 204 {
		t.Fatalf("put chunk: %d %s", code, b)
	}
	c.must(200, "POST", "/api/v1/uploads/"+id+"/complete", nil)
	return id
}

func TestOwnerDownloadSupportsRange(t *testing.T) {
	e := newEnv(t)
	owner := e.owner()
	data := []byte(strings.Repeat("0123456789", 300))
	id := uploadSmall(t, owner, "a.bin", data)
	code, got := owner.raw("GET", "/api/v1/files/"+id+"/content", nil, map[string]string{"Range": "bytes=1000-1099"})
	if code != 206 || !bytes.Equal(got, data[1000:1100]) {
		t.Fatalf("range: %d %q", code, got)
	}
	if code, _ := owner.raw("GET", "/api/v1/files/"+id+"/content", nil, map[string]string{"Range": "bytes=5000-"}); code != 416 {
		t.Fatalf("unsatisfiable range: %d", code)
	}
}

func TestPublicSharing(t *testing.T) {
	e := newEnv(t)
	owner := e.owner()
	alice, _ := e.user(owner, "alice")
	bob, _ := e.user(owner, "bob")
	data := []byte(strings.Repeat("shared ", 400))
	fileID := uploadSmall(t, alice, "report.pdf", data)
	share := func(c *client, body map[string]any) map[string]any {
		return c.must(201, "POST", "/api/v1/shares", body)
	}

	alice.must(403, "POST", "/api/v1/shares", map[string]any{"fileId": fileID}) // sharing is off by default
	owner.must(200, "PATCH", "/api/v1/admin/settings", map[string]bool{"publicSharing": true})
	if st := owner.must(200, "GET", "/api/v1/admin/settings", nil); st["registrationOpen"] != true {
		t.Fatalf("partial settings update dropped registrationOpen: %v", st)
	}
	bob.must(404, "POST", "/api/v1/shares", map[string]any{"fileId": fileID})

	sh := share(alice, map[string]any{"fileId": fileID, "password": "open sesame", "maxDownloads": 2})
	slug := sh["slug"].(string)
	if sh["passwordHash"] != nil || len(slug) != 10 {
		t.Fatalf("share = %v", sh)
	}
	pub := e.client() // anonymous visitor
	info := pub.must(200, "GET", "/api/v1/public/shares/"+slug, nil)
	if info["name"] != nil || info["hasPassword"] != true {
		t.Fatalf("locked share leaked details: %v", info)
	}
	if code, _ := pub.raw("GET", "/api/v1/public/shares/"+slug+"/content", nil, nil); code != 401 {
		t.Fatalf("locked content: %d", code)
	}
	pub.must(401, "POST", "/api/v1/public/shares/"+slug+"/unlock", map[string]string{"password": "wrong"})
	pub.raw("POST", "/api/v1/public/shares/"+slug+"/unlock", []byte(`{"password":"open sesame"}`), map[string]string{"Content-Type": "application/json"})
	if info := pub.must(200, "GET", "/api/v1/public/shares/"+slug, nil); info["name"] != "report.pdf" {
		t.Fatalf("unlocked info = %v", info)
	}
	code, got := pub.raw("GET", "/api/v1/public/shares/"+slug+"/content", nil, nil)
	if code != 200 || !bytes.Equal(got, data) {
		t.Fatalf("download: %d", code)
	}
	code, got = pub.raw("GET", "/api/v1/public/shares/"+slug+"/content", nil, map[string]string{"Range": "bytes=7-13"})
	if code != 206 || string(got) != string(data[7:14]) {
		t.Fatalf("range continuation: %d %q", code, got)
	}
	pub.raw("GET", "/api/v1/public/shares/"+slug+"/content", nil, nil) // second (last) download
	if code, _ := pub.raw("GET", "/api/v1/public/shares/"+slug+"/content", nil, nil); code != 410 {
		t.Fatalf("over limit: %d", code)
	}

	// Ranges that skip byte 0 cannot dodge the limit: without a download
	// session every request consumes a download.
	limited := "/api/v1/public/shares/" + share(alice, map[string]any{"fileId": fileID, "maxDownloads": 2})["slug"].(string) + "/content"
	sessionless := func() int {
		req, _ := http.NewRequest("GET", e.srv.URL+limited, nil)
		req.Header.Set("Range", "bytes=5-9")
		res, err := http.DefaultClient.Do(req) // no cookie jar
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	visitor := e.client()
	if code, _ := visitor.raw("GET", limited, nil, nil); code != 200 {
		t.Fatalf("download 1/2: %d", code)
	}
	if code := sessionless(); code != 206 {
		t.Fatalf("sessionless range must consume download 2/2: %d", code)
	}
	if code := sessionless(); code != 410 {
		t.Fatalf("sessionless range past the limit: %d", code)
	}
	if code, _ := visitor.raw("GET", limited, nil, map[string]string{"Range": "bytes=100-199"}); code != 206 {
		t.Fatalf("seek inside an existing download session must stay free: %d", code)
	}
	if code, _ := visitor.raw("GET", limited, nil, nil); code != 410 {
		t.Fatalf("a session must not grant another full download: %d", code)
	}

	open := share(alice, map[string]any{"fileId": fileID})
	bob.must(404, "DELETE", "/api/v1/shares/"+open["id"].(string), nil)
	alice.must(204, "DELETE", "/api/v1/shares/"+open["id"].(string), nil)
	pub.must(404, "GET", "/api/v1/public/shares/"+open["slug"].(string), nil)

	soon := share(alice, map[string]any{"fileId": fileID, "expiresAt": time.Now().Add(time.Hour)})
	if _, err := e.api.Store.DB.Collection("shares").UpdateOne(context.Background(), bson.M{"slug": soon["slug"]},
		bson.M{"$set": bson.M{"expiresAt": time.Now().Add(-time.Second)}}); err != nil {
		t.Fatal(err)
	}
	pub.must(404, "GET", "/api/v1/public/shares/"+soon["slug"].(string), nil)

	live := share(alice, map[string]any{"fileId": fileID})
	owner.must(200, "PATCH", "/api/v1/admin/settings", map[string]bool{"publicSharing": false})
	pub.must(404, "GET", "/api/v1/public/shares/"+live["slug"].(string), nil)
	owner.must(200, "PATCH", "/api/v1/admin/settings", map[string]bool{"publicSharing": true})
	alice.must(204, "DELETE", "/api/v1/files/"+fileID, nil) // deleting the file kills its links
	pub.must(404, "GET", "/api/v1/public/shares/"+live["slug"].(string), nil)
}

func TestShareDownloadLimitUnderConcurrency(t *testing.T) {
	e := newEnv(t)
	owner := e.owner()
	owner.must(200, "PATCH", "/api/v1/admin/settings", map[string]bool{"publicSharing": true})
	fileID := uploadSmall(t, owner, "hot.bin", []byte("popular file"))
	slug := owner.must(201, "POST", "/api/v1/shares", map[string]any{"fileId": fileID, "maxDownloads": 3})["slug"].(string)

	var wg sync.WaitGroup
	codes := make(chan int, 12)
	for range 12 {
		wg.Go(func() {
			res, err := http.Get(e.srv.URL + "/api/v1/public/shares/" + slug + "/content")
			if err != nil {
				t.Error(err)
				return
			}
			res.Body.Close()
			codes <- res.StatusCode
		})
	}
	wg.Wait()
	close(codes)
	got := map[int]int{}
	for c := range codes {
		got[c]++
	}
	if got[200] != 3 || got[410] != 9 {
		t.Fatalf("status counts = %v, want 3×200 and 9×410", got)
	}
}

func TestCredentialVault(t *testing.T) {
	e := newEnv(t)
	owner := e.owner()
	alice, _ := e.user(owner, "alice")
	var list []map[string]any
	code, b := owner.raw("GET", "/api/v1/admin/drives", nil, nil)
	if code != 200 {
		t.Fatal(code)
	}
	if err := json.Unmarshal(b, &list); err != nil || len(list) != 1 {
		t.Fatalf("drives: %s", b)
	}
	id := list[0]["id"].(string)
	path := "/api/v1/admin/drives/" + id + "/credentials"
	secret := "hunter2-google-password"

	save := func() int {
		code, _ := owner.raw("PUT", path, []byte(fmt.Sprintf(`{"email":"me@gmail.com","password":%q,"note":"2FA on phone"}`, secret)),
			map[string]string{"Content-Type": "application/json"})
		return code
	}
	if code := save(); code != 403 {
		t.Fatalf("saving needs a fresh password confirmation: %d", code)
	}
	owner.must(401, "POST", "/api/v1/auth/confirm", map[string]string{"password": "wrong password!"})
	owner.must(204, "POST", "/api/v1/auth/confirm", map[string]string{"password": "long enough password"})
	if code := save(); code != 403 {
		t.Fatalf("the vault is off by default: %d", code)
	}
	owner.must(200, "PATCH", "/api/v1/admin/settings", map[string]bool{"credentialVault": true})
	if code := save(); code != 204 {
		t.Fatalf("save: %d", code)
	}
	if _, b := owner.raw("GET", "/api/v1/admin/drives", nil, nil); !bytes.Contains(b, []byte(`"hasCredentials":true`)) || bytes.Contains(b, []byte(secret)) {
		t.Fatalf("list must flag credentials without revealing them: %s", b)
	}
	raw, err := e.api.Store.DB.Collection("drive_credentials").Find(context.Background(), bson.M{})
	if err != nil {
		t.Fatal(err)
	}
	for raw.Next(context.Background()) {
		if bytes.Contains(raw.Current, []byte(secret)) || bytes.Contains(raw.Current, []byte("me@gmail.com")) {
			t.Fatal("plaintext credentials stored in the database")
		}
	}
	alice.must(204, "POST", "/api/v1/auth/confirm", map[string]string{"password": "long enough password"})
	alice.must(403, "POST", path+"/reveal", nil) // a fresh session is not enough without the Owner role
	got := owner.must(200, "POST", path+"/reveal", nil)
	if got["password"] != secret || got["note"] != "2FA on phone" {
		t.Fatalf("revealed = %v", got)
	}
	if _, b := owner.raw("GET", "/api/v1/admin/audit", nil, nil); !bytes.Contains(b, []byte(`"vault.reveal"`)) || !bytes.Contains(b, []byte(`"auth.confirm_failed"`)) {
		t.Fatalf("audit log missing vault events: %s", b)
	}
	owner.must(204, "DELETE", path, nil)
	owner.must(404, "POST", path+"/reveal", nil)
}

func TestDisableDriveStopsNewUploads(t *testing.T) {
	e := newEnv(t)
	owner := e.owner()
	keep := uploadSmall(t, owner, "before.txt", []byte("written before disabling"))
	var list []map[string]any
	_, b := owner.raw("GET", "/api/v1/admin/drives", nil, nil)
	_ = json.Unmarshal(b, &list)
	id := list[0]["id"].(string)
	if d := owner.must(200, "PATCH", "/api/v1/admin/drives/"+id, map[string]bool{"disabled": true}); d["status"] != "DISABLED" {
		t.Fatalf("status = %v", d["status"])
	}
	up := owner.must(201, "POST", "/api/v1/uploads", map[string]any{"name": "after.txt", "size": 3})
	if code, b := owner.raw("PUT", "/api/v1/uploads/"+up["id"].(string)+"/chunks/0", []byte("abc"),
		map[string]string{"X-Chunk-SHA256": sha([]byte("abc"))}); code != 503 || !bytes.Contains(b, []byte("no_drive")) {
		t.Fatalf("upload to disabled pool: %d %s", code, b)
	}
	if code, _ := owner.raw("GET", "/api/v1/files/"+keep+"/content", nil, nil); code != 200 {
		t.Fatalf("existing file on a disabled drive must stay readable: %d", code)
	}
}

func TestPasswordLengthChangeAndReset(t *testing.T) {
	e := newEnv(t)
	owner := e.owner()
	owner.must(200, "PATCH", "/api/v1/admin/settings", map[string]bool{"registrationOpen": true})
	e.client().must(400, "POST", "/api/v1/auth/register", map[string]string{"username": "shorty", "email": "shorty@example.com", "password": "12345"})
	alice := e.client()
	aliceID := alice.must(201, "POST", "/api/v1/auth/register", map[string]string{"username": "alice", "email": "alice@example.com", "password": "123456"})["id"].(string)

	// Changing your own password ends your other sessions but keeps this one.
	otherDevice := e.client()
	otherDevice.must(200, "POST", "/api/v1/auth/login", map[string]string{"username": "alice", "password": "123456"})
	alice.must(401, "POST", "/api/v1/auth/password", map[string]string{"currentPassword": "wrong!", "newPassword": "abcdef"})
	alice.must(400, "POST", "/api/v1/auth/password", map[string]string{"currentPassword": "123456", "newPassword": "abc"})
	alice.must(204, "POST", "/api/v1/auth/password", map[string]string{"currentPassword": "123456", "newPassword": "abcdef"})
	alice.must(200, "GET", "/api/v1/auth/me", nil)
	otherDevice.must(401, "GET", "/api/v1/auth/me", nil)
	e.client().must(401, "POST", "/api/v1/auth/login", map[string]string{"username": "alice", "password": "123456"})

	// The owner resets a forgotten password to a one-time temporary one.
	bob, _ := e.user(owner, "bob")
	bob.must(403, "POST", "/api/v1/admin/users/"+aliceID+"/reset-password", nil)
	temp := owner.must(200, "POST", "/api/v1/admin/users/"+aliceID+"/reset-password", nil)["temporaryPassword"].(string)
	if len(temp) != 12 {
		t.Fatalf("temporary password %q", temp)
	}
	alice.must(401, "GET", "/api/v1/auth/me", nil) // reset ends the user's sessions
	e.client().must(401, "POST", "/api/v1/auth/login", map[string]string{"username": "alice", "password": "abcdef"})
	e.client().must(200, "POST", "/api/v1/auth/login", map[string]string{"username": "alice", "password": temp})
	owner.must(404, "POST", "/api/v1/admin/users/"+bson.NewObjectID().Hex()+"/reset-password", nil)
	if _, b := owner.raw("GET", "/api/v1/admin/audit", nil, nil); !bytes.Contains(b, []byte(`"password.reset"`)) || bytes.Contains(b, []byte(temp)) {
		t.Fatal("reset must be audited without recording the password")
	}
}

func TestDrainAndJobControl(t *testing.T) {
	e := newEnv(t)
	owner := e.owner()
	alice, _ := e.user(owner, "alice")
	id := uploadSmall(t, owner, "a.txt", []byte("moved, still readable"))
	src := drives(t, owner)[0].ID.Hex()
	owner.must(409, "POST", "/api/v1/admin/drives/"+src+"/drain", nil) // nowhere to move the data

	acc := &store.DriveAccount{ID: bson.NewObjectID(), Email: "second@example.com"}
	if err := e.api.Store.CreateDrive(context.Background(), acc); err != nil {
		t.Fatal(err)
	}
	e.api.Engine.Drives.(*storage.StaticPool).Providers[acc.ID] = drive.NewFakeDrive(0)
	if p := owner.must(200, "GET", "/api/v1/admin/drives/"+src+"/drain", nil); p["enough"] != true || p["files"] != float64(1) {
		t.Fatalf("plan: %v", p)
	}
	alice.must(403, "POST", "/api/v1/admin/drives/"+src+"/drain", nil)
	j := owner.must(201, "POST", "/api/v1/admin/drives/"+src+"/drain", nil)
	jobPath := "/api/v1/admin/jobs/" + j["id"].(string)
	owner.must(409, "POST", "/api/v1/admin/drives/"+acc.ID.Hex()+"/drain", nil) // one job at a time
	if got := owner.must(200, "POST", jobPath+"/pause", nil); got["state"] != "PAUSED" {
		t.Fatalf("pause: %v", got)
	}
	owner.must(404, "POST", jobPath+"/explode", nil)
	owner.must(200, "POST", jobPath+"/resume", nil)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go e.api.Engine.RunJobs(ctx, 20*time.Millisecond)
	deadline := time.Now().Add(15 * time.Second)
	for {
		var jobs []map[string]any
		_, b := owner.raw("GET", "/api/v1/admin/jobs", nil, nil)
		_ = json.Unmarshal(b, &jobs)
		if len(jobs) > 0 && jobs[0]["state"] == "DONE" {
			if jobs[0]["moved"] != float64(1) {
				t.Fatalf("job: %v", jobs[0])
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("drain did not finish: %s", b)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if code, b := owner.raw("GET", "/api/v1/files/"+id+"/content", nil, nil); code != 200 || string(b) != "moved, still readable" {
		t.Fatalf("download after drain: %d %q", code, b)
	}
	if ds := drives(t, owner); ds[0].Status != store.StatusDraining && ds[1].Status != store.StatusDraining {
		t.Fatalf("source must stay draining: %+v", ds)
	}
}
