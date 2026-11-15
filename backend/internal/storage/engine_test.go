package storage

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Contraill/Pinakes/backend/internal/drive"
	"github.com/Contraill/Pinakes/backend/internal/format"
	"github.com/Contraill/Pinakes/backend/internal/keys"
	"github.com/Contraill/Pinakes/backend/internal/store"
	"github.com/Contraill/Pinakes/backend/internal/store/storetest"
	"go.mongodb.org/mongo-driver/v2/bson"
)

var ctx = context.Background()

type env struct {
	e     *Engine
	fake  *drive.FakeDrive
	drive bson.ObjectID
	owner *store.User
}

func newEnv(t *testing.T) *env {
	st := storetest.New(t)
	master, _, err := keys.LoadOrCreate(filepath.Join(t.TempDir(), "master.key"))
	if err != nil {
		t.Fatal(err)
	}
	acc := &store.DriveAccount{ID: bson.NewObjectID(), Email: "test@example.com"}
	if err := st.CreateDrive(ctx, acc); err != nil {
		t.Fatal(err)
	}
	fake := drive.NewFakeDrive(0)
	owner, err := st.CreateUser(ctx, "alice", "", "h", store.RoleUser, 1<<40)
	if err != nil {
		t.Fatal(err)
	}
	pool := &StaticPool{Providers: map[bson.ObjectID]drive.Provider{acc.ID: fake}}
	return &env{e: &Engine{Store: st, Keys: master, Drives: pool}, fake: fake, drive: acc.ID, owner: owner}
}

func sum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func randomBytes(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return b
}

// upload sends every chunk of data and completes the upload.
func (v *env) upload(t *testing.T, name string, data []byte) *store.Entry {
	t.Helper()
	u, err := v.e.CreateUpload(ctx, v.owner.ID, nil, name, int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	for i := range u.ChunkCount {
		part := data[i*format.ChunkSize : min(len(data), (i+1)*format.ChunkSize)]
		if err := v.e.PutChunk(ctx, v.owner.ID, u.ID, i, bytes.NewReader(part), int64(len(part)), sum(part)); err != nil {
			t.Fatalf("chunk %d: %v", i, err)
		}
	}
	f, err := v.e.Complete(ctx, v.owner.ID, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func (v *env) download(f *store.Entry) ([]byte, error) {
	var out bytes.Buffer
	err := v.e.Download(ctx, f, &out)
	return out.Bytes(), err
}

func TestRoundTripSizes(t *testing.T) {
	v := newEnv(t)
	for _, n := range []int{0, 1, 1 << 20, format.ChunkSize, format.ChunkSize + 1<<20} {
		data := randomBytes(n)
		f := v.upload(t, "f"+string(rune('a'+n%26))+time.Now().Format("150405.000000"), data)
		got, err := v.download(f)
		if err != nil {
			t.Fatalf("n=%d: %v", n, err)
		}
		if sum(got) != sum(data) {
			t.Fatalf("n=%d: SHA-256 mismatch", n)
		}
		if want := chunkCount(int64(n)); len(f.Manifest.Chunks) != want {
			t.Fatalf("n=%d: %d chunks, want %d", n, len(f.Manifest.Chunks), want)
		}
	}
	u, _ := v.e.Store.UserByID(ctx, v.owner.ID)
	if u.ReservedBytes != 0 || u.UsedBytes != int64(1+1<<20+format.ChunkSize+format.ChunkSize+1<<20) {
		t.Fatalf("quota after uploads: used=%d reserved=%d", u.UsedBytes, u.ReservedBytes)
	}
}

func TestCorruptionIsDetected(t *testing.T) {
	v := newEnv(t)
	f := v.upload(t, "x", randomBytes(3<<20))
	v.fake.Corrupt(f.Manifest.Chunks[0].ObjectID, format.HeaderSize+(1<<20)+100) // inside segment 1
	if _, err := v.download(f); !errors.Is(err, format.ErrCorrupt) {
		t.Fatalf("want ErrCorrupt, got %v", err)
	}
}

func TestDroppedConnectionThenRetry(t *testing.T) {
	v := newEnv(t)
	data := randomBytes(2 << 20)
	u, _ := v.e.CreateUpload(ctx, v.owner.ID, nil, "x", int64(len(data)))

	v.fake.FailUploadAfter = 1 << 20
	if err := v.e.PutChunk(ctx, v.owner.ID, u.ID, 0, bytes.NewReader(data), int64(len(data)), sum(data)); err == nil {
		t.Fatal("interrupted upload reported success")
	}
	if v.fake.Len() != 0 {
		t.Fatal("interrupted upload left an object")
	}
	if err := v.e.PutChunk(ctx, v.owner.ID, u.ID, 0, bytes.NewReader(data), int64(len(data)), sum(data)); err != nil {
		t.Fatalf("retry: %v", err)
	}
	f, err := v.e.Complete(ctx, v.owner.ID, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := v.download(f); err != nil || sum(got) != sum(data) {
		t.Fatalf("download after retry: %v", err)
	}
}

func TestClientBodyErrors(t *testing.T) {
	v := newEnv(t)
	data := randomBytes(1000)
	u, _ := v.e.CreateUpload(ctx, v.owner.ID, nil, "x", int64(len(data)))

	if err := v.e.PutChunk(ctx, v.owner.ID, u.ID, 0, bytes.NewReader(data[:999]), 1000, sum(data)); !errors.Is(err, ErrChunkSize) {
		t.Fatalf("short body: %v", err)
	}
	if err := v.e.PutChunk(ctx, v.owner.ID, u.ID, 0, bytes.NewReader(append(data, 1)), 1000, sum(data)); !errors.Is(err, ErrChunkSize) {
		t.Fatalf("long body: %v", err)
	}
	if err := v.e.PutChunk(ctx, v.owner.ID, u.ID, 0, bytes.NewReader(data), 999, sum(data)); !errors.Is(err, ErrChunkSize) {
		t.Fatalf("wrong declared length: %v", err)
	}
	if err := v.e.PutChunk(ctx, v.owner.ID, u.ID, 1, bytes.NewReader(data), 1000, sum(data)); !errors.Is(err, ErrChunkSize) {
		t.Fatalf("index out of range: %v", err)
	}
	if err := v.e.PutChunk(ctx, v.owner.ID, u.ID, 0, bytes.NewReader(data), 1000, sum([]byte("other"))); !errors.Is(err, ErrChecksum) {
		t.Fatalf("checksum mismatch: %v", err)
	}
	if err := v.e.PutChunk(ctx, v.owner.ID, u.ID, 0, bytes.NewReader(data), 1000, "nothex"); !errors.Is(err, ErrBadChecksum) {
		t.Fatalf("malformed checksum: %v", err)
	}
	if v.fake.Len() != 0 {
		t.Fatalf("rejected chunks left %d objects on Drive", v.fake.Len())
	}
}

func TestSameChunkTwice(t *testing.T) {
	v := newEnv(t)
	data := randomBytes(1000)
	u, _ := v.e.CreateUpload(ctx, v.owner.ID, nil, "x", 1000)
	for range 2 {
		if err := v.e.PutChunk(ctx, v.owner.ID, u.ID, 0, bytes.NewReader(data), 1000, sum(data)); err != nil {
			t.Fatal(err)
		}
	}
	if v.fake.Len() != 1 {
		t.Fatalf("duplicate chunk stored %d objects", v.fake.Len())
	}
	other := randomBytes(1000)
	if err := v.e.PutChunk(ctx, v.owner.ID, u.ID, 0, bytes.NewReader(other), 1000, sum(other)); !errors.Is(err, store.ErrChunkConflict) {
		t.Fatalf("conflicting chunk: %v", err)
	}
}

func TestIncompleteUploadCannotComplete(t *testing.T) {
	v := newEnv(t)
	data := randomBytes(format.ChunkSize + 10)
	u, _ := v.e.CreateUpload(ctx, v.owner.ID, nil, "x", int64(len(data)))
	if err := v.e.PutChunk(ctx, v.owner.ID, u.ID, 1, bytes.NewReader(data[format.ChunkSize:]), 10, sum(data[format.ChunkSize:])); err != nil {
		t.Fatal(err)
	}
	if _, err := v.e.Complete(ctx, v.owner.ID, u.ID); !errors.Is(err, store.ErrUploadIncomplete) {
		t.Fatalf("want ErrUploadIncomplete, got %v", err)
	}
	got, _ := v.e.Store.Upload(ctx, v.owner.ID, u.ID)
	if r := got.Received(); len(r) != 1 || r[0] != 1 {
		t.Fatalf("received = %v", r)
	}
}

func TestRestartBeforeComplete(t *testing.T) {
	v := newEnv(t)
	data := randomBytes(5000)
	u, _ := v.e.CreateUpload(ctx, v.owner.ID, nil, "x", 5000)
	if err := v.e.PutChunk(ctx, v.owner.ID, u.ID, 0, bytes.NewReader(data), 5000, sum(data)); err != nil {
		t.Fatal(err)
	}
	// A fresh engine (as after a process restart) sees the persisted session.
	restarted := &Engine{Store: v.e.Store, Keys: v.e.Keys, Drives: v.e.Drives}
	f, err := restarted.Complete(ctx, v.owner.ID, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := v.download(f); err != nil || sum(got) != sum(data) {
		t.Fatalf("download after restart: %v", err)
	}
}

func TestWrongMasterKeyCannotDecrypt(t *testing.T) {
	v := newEnv(t)
	f := v.upload(t, "x", randomBytes(100))
	other, _, _ := keys.LoadOrCreate(filepath.Join(t.TempDir(), "other.key"))
	stranger := &Engine{Store: v.e.Store, Keys: other, Drives: v.e.Drives}
	if err := stranger.Download(ctx, f, &bytes.Buffer{}); !errors.Is(err, keys.ErrDecrypt) {
		t.Fatalf("want ErrDecrypt, got %v", err)
	}
}

func TestOwnerIsolationAndQuota(t *testing.T) {
	v := newEnv(t)
	bob, _ := v.e.Store.CreateUser(ctx, "bob", "", "h", store.RoleUser, 10)
	if _, err := v.e.CreateUpload(ctx, bob.ID, nil, "big", 11); !errors.Is(err, store.ErrQuotaExceeded) {
		t.Fatalf("over-quota upload: %v", err)
	}
	u, _ := v.e.CreateUpload(ctx, v.owner.ID, nil, "x", 10)
	if err := v.e.PutChunk(ctx, bob.ID, u.ID, 0, strings.NewReader("0123456789"), 10, sum([]byte("0123456789"))); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("bob wrote into alice's upload: %v", err)
	}
}

func TestAbortDeleteAndGC(t *testing.T) {
	v := newEnv(t)
	f := v.upload(t, "keep-then-delete", randomBytes(2000))

	data := randomBytes(3000)
	u, _ := v.e.CreateUpload(ctx, v.owner.ID, nil, "aborted", 3000)
	_ = v.e.PutChunk(ctx, v.owner.ID, u.ID, 0, bytes.NewReader(data), 3000, sum(data))
	if err := v.e.Abort(ctx, v.owner.ID, u.ID); err != nil {
		t.Fatal(err)
	}
	if err := v.e.Store.DeleteEntry(ctx, v.owner.ID, f.ID); err != nil {
		t.Fatal(err)
	}
	expired, _ := v.e.CreateUpload(ctx, v.owner.ID, nil, "expired", 4000)
	d4 := randomBytes(4000)
	_ = v.e.PutChunk(ctx, v.owner.ID, expired.ID, 0, bytes.NewReader(d4), 4000, sum(d4))
	if _, err := v.e.Store.DB.Collection("uploads").UpdateByID(ctx, expired.ID,
		bson.M{"$set": bson.M{"expiresAt": time.Now().Add(-time.Minute)}}); err != nil {
		t.Fatal(err)
	}
	if v.fake.Len() != 3 {
		t.Fatalf("setup: %d objects", v.fake.Len())
	}

	v.fake.Fault = func(op drive.Op, _, _ string) error { // first GC run: Drive is down
		if op == drive.OpDelete {
			return drive.ErrRateLimited
		}
		return nil
	}
	if err := v.e.Collect(ctx); err != nil {
		t.Fatal(err)
	}
	if v.fake.Len() != 3 {
		t.Fatal("objects deleted while Drive was failing")
	}
	v.fake.Fault = nil
	if err := v.e.Collect(ctx); err != nil {
		t.Fatal(err)
	}
	if v.fake.Len() != 0 {
		t.Fatalf("GC left %d objects", v.fake.Len())
	}
	acc, _ := v.e.Store.Drive(ctx, v.drive)
	owner, _ := v.e.Store.UserByID(ctx, v.owner.ID)
	if acc.Objects != 0 || acc.StoredBytes != 0 || owner.UsedBytes != 0 || owner.ReservedBytes != 0 {
		t.Fatalf("counters: drive objects=%d bytes=%d; user used=%d reserved=%d",
			acc.Objects, acc.StoredBytes, owner.UsedBytes, owner.ReservedBytes)
	}
	if err := v.e.Store.DeleteDrive(ctx, v.drive); err != nil {
		t.Fatalf("empty drive should be removable: %v", err)
	}
}

// addDrive registers another fake account with the given Google figures.
func (v *env) addDrive(t *testing.T, email string, limit, usage int64) (bson.ObjectID, *drive.FakeDrive) {
	t.Helper()
	acc := &store.DriveAccount{ID: bson.NewObjectID(), Email: email}
	if err := v.e.Store.CreateDrive(ctx, acc); err != nil {
		t.Fatal(err)
	}
	if err := v.e.Store.SetDriveQuota(ctx, acc.ID, limit, usage); err != nil {
		t.Fatal(err)
	}
	fake := drive.NewFakeDrive(0)
	v.e.Drives.(*StaticPool).Providers[acc.ID] = fake
	return acc.ID, fake
}

// onlyPool removes the default unlimited account so placement sees just the added ones.
func (v *env) onlyPool(t *testing.T) {
	t.Helper()
	if err := v.e.Store.SetDriveStorage(ctx, v.drive, store.StorageDisabled); err != nil {
		t.Fatal(err)
	}
}

func (v *env) putOne(t *testing.T, name string, data []byte) error {
	t.Helper()
	u, err := v.e.CreateUpload(ctx, v.owner.ID, nil, name, int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	return v.e.PutChunk(ctx, v.owner.ID, u.ID, 0, bytes.NewReader(data), int64(len(data)), sum(data))
}

const GiB = 1 << 30

func TestPlacementFollowsProjectedFillRatio(t *testing.T) {
	v := newEnv(t)
	v.onlyPool(t)
	small, smallFake := v.addDrive(t, "small@example.com", 15*GiB, 3*GiB) // 20 % full
	big, bigFake := v.addDrive(t, "big@example.com", 100*GiB, 50*GiB)     // 50 % full

	if err := v.putOne(t, "a", randomBytes(1000)); err != nil {
		t.Fatal(err)
	}
	if smallFake.Len() != 1 || bigFake.Len() != 0 {
		t.Fatalf("emptier (by ratio) 15 GB account should win: small=%d big=%d", smallFake.Len(), bigFake.Len())
	}
	_ = v.e.Store.SetDriveQuota(ctx, small, 15*GiB, 12*GiB) // now 80 % full
	if err := v.putOne(t, "b", randomBytes(1000)); err != nil {
		t.Fatal(err)
	}
	if bigFake.Len() != 1 {
		t.Fatal("chunk should move to the 100 GB account once it is relatively emptier")
	}
	_ = v.e.Store.SetDriveQuota(ctx, big, 100*GiB, 100*GiB-store.DriveHeadroom/2) // inside headroom
	_ = v.e.Store.SetDriveQuota(ctx, small, 15*GiB, 15*GiB-store.DriveHeadroom/2)
	if err := v.putOne(t, "c", randomBytes(1000)); !errors.Is(err, ErrPoolFull) {
		t.Fatalf("no account has room beyond its headroom: want ErrPoolFull, got %v", err)
	}
	for _, id := range []bson.ObjectID{small, big} {
		d, _ := v.e.Store.Drive(ctx, id)
		if d.Storage != store.StorageFull || d.ReservedBytes != 0 {
			t.Fatalf("%s: storage=%s reserved=%d", d.Email, d.Storage, d.ReservedBytes)
		}
	}
}

func TestConcurrentReservationsNeverOverbook(t *testing.T) {
	v := newEnv(t)
	v.onlyPool(t)
	chunk := int64(10 << 20)
	id, _ := v.addDrive(t, "tight@example.com", 10*GiB, 10*GiB-store.DriveHeadroom-chunk-chunk/2) // room for 1.5 chunks
	results := make(chan bool, 8)
	for range 8 {
		go func() {
			ok, err := v.e.Store.ReserveOnDrive(ctx, id, chunk, time.Now())
			if err != nil {
				t.Error(err)
			}
			results <- ok
		}()
	}
	granted := 0
	for range 8 {
		if <-results {
			granted++
		}
	}
	if granted != 1 {
		t.Fatalf("%d reservations granted for room of one", granted)
	}
}

func TestFullDriveFallsThroughToAnother(t *testing.T) {
	v := newEnv(t)
	v.onlyPool(t)
	first, firstFake := v.addDrive(t, "first@example.com", 100*GiB, 0)
	_, secondFake := v.addDrive(t, "second@example.com", 100*GiB, 10*GiB)
	firstFake.Fault = func(op drive.Op, _, _ string) error { // Google says full although our figures disagree
		if op == drive.OpUpload {
			return drive.ErrQuotaExceeded
		}
		return nil
	}
	data := randomBytes(2000)
	u, _ := v.e.CreateUpload(ctx, v.owner.ID, nil, "x", 2000)
	if err := v.e.PutChunk(ctx, v.owner.ID, u.ID, 0, bytes.NewReader(data), 2000, sum(data)); !errors.Is(err, drive.ErrQuotaExceeded) {
		t.Fatalf("first attempt: %v", err)
	}
	if d, _ := v.e.Store.Drive(ctx, first); d.Storage != store.StorageFull {
		t.Fatalf("full account storage = %s", d.Storage)
	}
	if err := v.e.PutChunk(ctx, v.owner.ID, u.ID, 0, bytes.NewReader(data), 2000, sum(data)); err != nil {
		t.Fatalf("retry should land on the second account: %v", err)
	}
	if secondFake.Len() != 1 {
		t.Fatal("chunk not on the second account")
	}
}

func TestThrottledDriveIsSkippedButReadable(t *testing.T) {
	v := newEnv(t)
	v.onlyPool(t)
	a, aFake := v.addDrive(t, "a@example.com", 100*GiB, 0)
	_, bFake := v.addDrive(t, "b@example.com", 100*GiB, 50*GiB)
	f := v.upload(t, "early", randomBytes(500)) // lands on a (emptier)
	if aFake.Len() != 1 {
		t.Fatal("setup: expected chunk on a")
	}
	aFake.Fault = func(op drive.Op, _, _ string) error {
		if op == drive.OpUpload {
			return drive.ErrRateLimited
		}
		return nil
	}
	if err := v.putOne(t, "x", randomBytes(100)); !errors.Is(err, drive.ErrRateLimited) {
		t.Fatalf("want rate limit, got %v", err)
	}
	if d, _ := v.e.Store.Drive(ctx, a); !d.ThrottledUntil.After(time.Now()) {
		t.Fatal("account not throttled")
	}
	if err := v.putOne(t, "y", randomBytes(100)); err != nil || bFake.Len() != 1 {
		t.Fatalf("new upload should go to b while a is throttled: %v", err)
	}
	if _, err := v.download(f); err != nil {
		t.Fatalf("existing data on a throttled account must stay readable: %v", err)
	}
}

func TestRangeDownloadMatchesOriginal(t *testing.T) {
	v := newEnv(t)
	data := randomBytes(format.ChunkSize + 3<<20 + 123) // two chunks, short last one
	f := v.upload(t, "video.mp4", data)
	size := int64(len(data))
	for _, r := range [][2]int64{
		{0, 10}, {1<<20 - 5, 10}, {format.ChunkSize - 100, 200}, // segment and chunk boundaries
		{format.ChunkSize + 5, 1 << 20}, {size - 1, 1}, {0, size}, {7, size - 7},
	} {
		var out bytes.Buffer
		if err := v.e.DownloadRange(ctx, f, &out, r[0], r[1]); err != nil {
			t.Fatalf("range %v: %v", r, err)
		}
		if !bytes.Equal(out.Bytes(), data[r[0]:r[0]+r[1]]) {
			t.Fatalf("range %v differs from the original bytes", r)
		}
	}
	if err := v.e.DownloadRange(ctx, f, &bytes.Buffer{}, size-1, 2); !errors.Is(err, ErrChunkSize) {
		t.Fatalf("out-of-bounds range: %v", err)
	}
}

func TestTransientAuthAndOutagesDoNotRequireReauthorization(t *testing.T) {
	st := storetest.New(t)
	master, _, _ := keys.LoadOrCreate(filepath.Join(t.TempDir(), "master.key"))
	fc := drive.NewFakeConnector("/consent")
	pool := &Pool{Store: st, Keys: master, Connector: fc}
	tok, _ := fc.Exchange(ctx, "store@gmail.com", "")
	acc := &store.DriveAccount{ID: bson.NewObjectID(), Email: "store@gmail.com", FolderID: "f"}
	acc.Token = pool.SealToken(acc.ID, tok)
	if err := st.CreateDrive(ctx, acc); err != nil {
		t.Fatal(err)
	}
	owner, _ := st.CreateUser(ctx, "o", "", "h", store.RoleOwner, store.UnlimitedQuota)
	e := &Engine{Store: st, Keys: master, Drives: pool}
	put := func() error {
		data := randomBytes(64)
		u, _ := e.CreateUpload(ctx, owner.ID, nil, "x"+bson.NewObjectID().Hex(), 64)
		return e.PutChunk(ctx, owner.ID, u.ID, 0, bytes.NewReader(data), 64, sum(data))
	}

	fd := fc.Drive("store@gmail.com")
	fd.Fault = func(op drive.Op, _, _ string) error { // the access token went stale, the grant is fine
		if op == drive.OpUpload {
			return drive.ErrAuth
		}
		return nil
	}
	if err := put(); !errors.Is(err, drive.ErrAuth) {
		t.Fatalf("stale token: %v", err)
	}
	if d, _ := st.Drive(ctx, acc.ID); d.Auth != store.AuthOK || d.LastError != "auth_transient" {
		t.Fatalf("a refreshable token must not ask for reauthorization: auth=%s lastError=%s", d.Auth, d.LastError)
	}

	fd.Fault = func(drive.Op, string, string) error { return drive.ErrUnavailable } // network or Google outage
	if err := put(); !errors.Is(err, drive.ErrUnavailable) {
		t.Fatalf("outage: %v", err)
	}
	if d, _ := st.Drive(ctx, acc.ID); d.Auth != store.AuthOK || d.LastError != "unavailable" {
		t.Fatalf("an outage must not ask for reauthorization: auth=%s lastError=%s", d.Auth, d.LastError)
	}

	fd.Fault = nil
	fc.RevokeEmail("store@gmail.com") // Drive() fault was replaced above; revoke affects Refresh
	fd.Fault = func(drive.Op, string, string) error { return drive.ErrAuth }
	if err := put(); !errors.Is(err, drive.ErrAuth) {
		t.Fatalf("revoked: %v", err)
	}
	if d, _ := st.Drive(ctx, acc.ID); d.Auth != store.AuthRequired {
		t.Fatalf("a revoked grant must require reauthorization: auth=%s", d.Auth)
	}
}
