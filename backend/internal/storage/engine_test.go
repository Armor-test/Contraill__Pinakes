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
	acc := &store.DriveAccount{ID: bson.NewObjectID(), Email: "test@example.com", Status: store.DriveActive}
	if err := st.CreateDrive(ctx, acc); err != nil {
		t.Fatal(err)
	}
	fake := drive.NewFakeDrive(0)
	owner, err := st.CreateUser(ctx, "alice", "h", store.RoleUser, 1<<40)
	if err != nil {
		t.Fatal(err)
	}
	pool := &StaticPool{IDs: []bson.ObjectID{acc.ID}, Providers: map[bson.ObjectID]drive.Provider{acc.ID: fake}}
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
	bob, _ := v.e.Store.CreateUser(ctx, "bob", "h", store.RoleUser, 10)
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
