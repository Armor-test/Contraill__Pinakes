package recovery

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Contraill/Pinakes/backend/internal/drive"
	"github.com/Contraill/Pinakes/backend/internal/format"
	"github.com/Contraill/Pinakes/backend/internal/keys"
	"github.com/Contraill/Pinakes/backend/internal/storage"
	"github.com/Contraill/Pinakes/backend/internal/store"
	"github.com/Contraill/Pinakes/backend/internal/store/storetest"
	"go.mongodb.org/mongo-driver/v2/bson"
)

var ctx = context.Background()

func sum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func put(t *testing.T, e *storage.Engine, owner bson.ObjectID, name string, data []byte) *store.Entry {
	t.Helper()
	f, err := putErr(e, owner, name, data)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func putErr(e *storage.Engine, owner bson.ObjectID, name string, data []byte) (*store.Entry, error) {
	u, err := e.CreateUpload(ctx, owner, nil, name, int64(len(data)))
	if err != nil {
		return nil, err
	}
	for i := range u.ChunkCount {
		part := data[i*format.ChunkSize : min(len(data), (i+1)*format.ChunkSize)]
		if err := e.PutChunk(ctx, owner, u.ID, i, bytes.NewReader(part), int64(len(part)), sum(part)); err != nil {
			return nil, err
		}
	}
	return e.Complete(ctx, owner, u.ID)
}

// The DB and the data directory are lost; only the Drive objects and the
// encrypted bundle survive. Restoring must bring every file back byte-exact.
func TestRestoreAfterTotalDatabaseLoss(t *testing.T) {
	oldDir := t.TempDir()
	master, _, err := keys.LoadOrCreate(filepath.Join(oldDir, "master.key"))
	if err != nil {
		t.Fatal(err)
	}
	oldDB := storetest.New(t)
	acc := &store.DriveAccount{ID: bson.NewObjectID(), Email: "pool@example.com"}
	if err := oldDB.CreateDrive(ctx, acc); err != nil {
		t.Fatal(err)
	}
	survivingDrive := drive.NewFakeDrive(0) // Google keeps the objects
	pool := &storage.StaticPool{Providers: map[bson.ObjectID]drive.Provider{acc.ID: survivingDrive}}
	old := &storage.Engine{Store: oldDB, Keys: master, Drives: pool}
	owner, _ := oldDB.CreateUser(ctx, "owner", "", "hash", store.RoleOwner, 1<<40)

	big := make([]byte, format.ChunkSize+12345)
	_, _ = rand.Read(big)
	small := []byte("small but important")
	bigFile := put(t, old, owner.ID, "big.bin", big)
	smallFile := put(t, old, owner.ID, "small.txt", small)
	gone := put(t, old, owner.ID, "deleted.txt", []byte("deleted before the backup"))
	if err := oldDB.DeleteEntry(ctx, owner.ID, gone.ID); err != nil {
		t.Fatal(err)
	}

	plain, err := Export(ctx, oldDB, master)
	if err != nil {
		t.Fatal(err)
	}
	env, err := keys.SealPassphrase("bundle passphrase!", plain)
	if err != nil {
		t.Fatal(err)
	}
	// --- disaster: oldDB and oldDir are gone ---

	newDB := storetest.New(t)
	newDir := t.TempDir()
	opened, err := keys.OpenPassphrase("bundle passphrase!", env)
	if err != nil {
		t.Fatal(err)
	}
	counts, err := Restore(ctx, newDB, opened, newDir)
	if err != nil {
		t.Fatal(err)
	}
	if counts["entries"] != 2 || counts["users"] != 1 || counts["drives"] != 1 || counts["tombstones"] != 1 {
		t.Fatalf("restored counts = %v", counts)
	}

	newMaster, created, err := keys.LoadOrCreate(filepath.Join(newDir, "master.key"))
	if err != nil || created || newMaster.Check() != master.Check() {
		t.Fatalf("master key not recovered: created=%v err=%v", created, err)
	}
	if err := newDB.EnsureKeyCheck(ctx, newMaster.Check()); err != nil {
		t.Fatal(err)
	}
	fresh := &storage.Engine{Store: newDB, Keys: newMaster, Drives: pool}
	for _, tc := range []struct {
		f    *store.Entry
		want []byte
	}{{bigFile, big}, {smallFile, small}} {
		restored, err := newDB.Entry(ctx, owner.ID, tc.f.ID)
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if err := fresh.Download(ctx, restored, &out); err != nil {
			t.Fatalf("%s: %v", tc.f.Name, err)
		}
		if sum(out.Bytes()) != sum(tc.want) {
			t.Fatalf("%s: restored content differs", tc.f.Name)
		}
	}
	if _, err := newDB.Entry(ctx, owner.ID, gone.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("a file deleted before the backup came back: %v", err)
	}
	u, _ := newDB.UserByID(ctx, owner.ID)
	if u.UsedBytes != int64(len(big)+len(small)) || u.ReservedBytes != 0 {
		t.Fatalf("quota after restore: used=%d reserved=%d", u.UsedBytes, u.ReservedBytes)
	}

	// Restoring twice, or over a different key, is refused.
	if _, err := Restore(ctx, newDB, opened, newDir); !errors.Is(err, ErrNotEmpty) {
		t.Fatalf("restore into a used database: %v", err)
	}
	// A fresh install has already created its own key and key check: the
	// unused key is moved aside, and the restored key and check take over.
	freshDir := t.TempDir()
	freshKey, _, err := keys.LoadOrCreate(filepath.Join(freshDir, "master.key"))
	if err != nil {
		t.Fatal(err)
	}
	freshDB := storetest.New(t)
	if err := freshDB.EnsureKeyCheck(ctx, freshKey.Check()); err != nil {
		t.Fatal(err)
	}
	if _, err := Restore(ctx, freshDB, opened, freshDir); err != nil {
		t.Fatalf("restore into a fresh install: %v", err)
	}
	if err := freshDB.EnsureKeyCheck(ctx, master.Check()); err != nil {
		t.Fatalf("restored key check: %v", err)
	}
	if m, _ := filepath.Glob(filepath.Join(freshDir, "master.key.unused-*")); len(m) != 1 {
		t.Fatalf("unused fresh key must be kept aside, found %v", m)
	}
	if _, err := Restore(ctx, storetest.New(t), []byte(`{"format":"something else"}`), t.TempDir()); !errors.Is(err, ErrBadBundle) {
		t.Fatalf("foreign bundle: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(newDir, "master.key")); bytes.Contains(b, []byte(" ")) {
		t.Fatal("unexpected key file content")
	}
}

// source builds an installation with a few files and returns its bundle.
func source(t *testing.T) (*store.Store, *keys.Master, *storage.Engine, *store.User, []byte) {
	t.Helper()
	master, _, err := keys.LoadOrCreate(filepath.Join(t.TempDir(), "master.key"))
	if err != nil {
		t.Fatal(err)
	}
	db := storetest.New(t)
	acc := &store.DriveAccount{ID: bson.NewObjectID(), Email: "pool@example.com"}
	if err := db.CreateDrive(ctx, acc); err != nil {
		t.Fatal(err)
	}
	e := &storage.Engine{Store: db, Keys: master, Drives: &storage.StaticPool{Providers: map[bson.ObjectID]drive.Provider{acc.ID: drive.NewFakeDrive(0)}}}
	owner, _ := db.CreateUser(ctx, "owner", "", "hash", store.RoleOwner, store.UnlimitedQuota)
	for i := range 3 {
		put(t, e, owner.ID, "f"+string(rune('a'+i)), []byte("content"))
	}
	plain, err := Export(ctx, db, master)
	if err != nil {
		t.Fatal(err)
	}
	return db, master, e, owner, plain
}

func TestInterruptedRestoreIsDetectedAndRetryable(t *testing.T) {
	_, _, _, _, plain := source(t)
	target, dir := storetest.New(t), t.TempDir()

	afterCollection = func(coll string) error {
		if coll == "entries" {
			return errors.New("power cut")
		}
		return nil
	}
	t.Cleanup(func() { afterCollection = func(string) error { return nil } })
	if _, err := Restore(ctx, target, plain, dir); err == nil {
		t.Fatal("injected failure did not stop the restore")
	}
	if err := CheckStartup(ctx, target); !errors.Is(err, ErrInterrupted) {
		t.Fatalf("the app must not start on a half-restored database: %v", err)
	}
	if _, err := Restore(ctx, target, []byte(`{"format":"pinakes-recovery/v1","masterKey":"x"}`), dir); !errors.Is(err, ErrBadBundle) {
		t.Fatalf("bad bundle: %v", err)
	}
	_, _, _, _, other := source(t)
	if _, err := Restore(ctx, target, other, dir); !errors.Is(err, ErrOtherBundle) {
		t.Fatalf("a different bundle must not mix with the interrupted one: %v", err)
	}

	afterCollection = func(string) error { return nil }
	p, err := Check(ctx, target, plain)
	if err != nil || !p.Resume || p.Counts["entries"] != 3 {
		t.Fatalf("dry run: %+v %v", p, err)
	}
	counts, err := Restore(ctx, target, plain, dir)
	if err != nil || counts["entries"] != 3 || counts["users"] != 1 {
		t.Fatalf("retry: %v %v", counts, err)
	}
	if err := CheckStartup(ctx, target); err != nil {
		t.Fatal(err)
	}
	if n, _ := target.DB.Collection("entries").CountDocuments(ctx, bson.M{}); n != 3 {
		t.Fatalf("entries duplicated or lost: %d", n)
	}
}

func TestBundleChecksumsAndCompatibility(t *testing.T) {
	_, _, _, _, plain := source(t)
	var b map[string]any
	_ = json.Unmarshal(plain, &b)
	if b["version"] != float64(Version) || b["checksums"] == nil || len(b["migrations"].([]any)) == 0 {
		t.Fatalf("bundle header: version=%v migrations=%v", b["version"], b["migrations"])
	}

	tampered := bytes.Replace(plain, []byte(`"name":"fa"`), []byte(`"name":"fz"`), 1)
	if bytes.Equal(tampered, plain) {
		t.Fatal("test setup: nothing replaced")
	}
	if _, err := Check(ctx, storetest.New(t), tampered); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("tampered bundle: %v", err)
	}

	b["migrations"] = append(b["migrations"].([]any), "2099-01-01-from-the-future")
	newer, _ := json.Marshal(b)
	if _, err := Check(ctx, storetest.New(t), newer); !errors.Is(err, ErrNewer) {
		t.Fatalf("bundle from a newer version: %v", err)
	}
}

// Files completed while the export runs are either fully in the bundle
// (entry and the owner's used bytes) or not at all.
func TestExportIsSnapshotConsistent(t *testing.T) {
	db, master, e, owner, _ := source(t)
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
			}
			if _, err := putErr(e, owner.ID, "busy-"+bson.NewObjectID().Hex(), []byte("written during export")); err != nil {
				t.Error(err)
				return
			}
		}
	}()
	for range 10 {
		plain, err := Export(ctx, db, master)
		if err != nil {
			t.Fatal(err)
		}
		var b struct {
			Users   []json.RawMessage `json:"users"`
			Entries []json.RawMessage `json:"entries"`
		}
		_ = json.Unmarshal(plain, &b)
		var sum int64
		for _, raw := range b.Entries {
			var en struct {
				Kind string `json:"kind"`
				Size int64  `json:"size"`
			}
			_ = json.Unmarshal(raw, &en)
			if en.Kind == string(store.KindFile) {
				sum += en.Size
			}
		}
		var u struct {
			UsedBytes int64 `json:"usedBytes"`
		}
		_ = json.Unmarshal(b.Users[0], &u)
		if u.UsedBytes != sum {
			close(stop)
			<-done
			t.Fatalf("bundle is not a snapshot: usedBytes %d, files total %d", u.UsedBytes, sum)
		}
	}
	close(stop)
	<-done
}

// Restoring an older bundle: files uploaded after it are unknown to the
// restored database (their chunks show up as orphans), and files deleted
// after it point at chunks the GC already removed (reported as missing).
// Nothing is deleted without the Owner, and every other file reads back.
func TestRestoringAnOlderBundleIsReconciled(t *testing.T) {
	master, _, err := keys.LoadOrCreate(filepath.Join(t.TempDir(), "master.key"))
	if err != nil {
		t.Fatal(err)
	}
	oldDB := storetest.New(t)
	acc := &store.DriveAccount{ID: bson.NewObjectID(), Email: "pool@example.com"}
	if err := oldDB.CreateDrive(ctx, acc); err != nil {
		t.Fatal(err)
	}
	google := drive.NewFakeDrive(0)
	pool := &storage.StaticPool{Providers: map[bson.ObjectID]drive.Provider{acc.ID: google}}
	old := &storage.Engine{Store: oldDB, Keys: master, Drives: pool}
	owner, _ := oldDB.CreateUser(ctx, "owner", "", "hash", store.RoleOwner, store.UnlimitedQuota)
	kept := put(t, old, owner.ID, "kept.txt", []byte("in the backup and still there"))
	deletedLater := put(t, old, owner.ID, "deleted-later.txt", []byte("in the backup, deleted afterwards"))
	plain, err := Export(ctx, oldDB, master)
	if err != nil {
		t.Fatal(err)
	}
	put(t, old, owner.ID, "after-backup.txt", []byte("uploaded after the backup"))
	if err := oldDB.DeleteEntry(ctx, owner.ID, deletedLater.ID); err != nil {
		t.Fatal(err)
	}
	if err := old.Collect(ctx); err != nil {
		t.Fatal(err)
	}
	// --- the database is lost; the older bundle is all there is ---

	newDB, dir := storetest.New(t), t.TempDir()
	if _, err := Restore(ctx, newDB, plain, dir); err != nil {
		t.Fatal(err)
	}
	restored := &storage.Engine{Store: newDB, Keys: master, Drives: pool}
	r, err := restored.Reconcile(ctx, acc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if r.Referenced != 1 || r.MissingCount != 1 || r.Missing[0].Name != "deleted-later.txt" || r.OrphanCount != 1 || r.Deletable != 0 {
		t.Fatalf("reconciliation after restoring an older bundle: %+v", r)
	}
	f, _ := newDB.Entry(ctx, owner.ID, kept.ID)
	var out bytes.Buffer
	if err := restored.Download(ctx, f, &out); err != nil || out.String() != "in the backup and still there" {
		t.Fatalf("kept file: %q %v", out.String(), err)
	}
	gone, _ := newDB.Entry(ctx, owner.ID, deletedLater.ID)
	if err := restored.Download(ctx, gone, &bytes.Buffer{}); !errors.Is(err, drive.ErrNotFound) {
		t.Fatalf("a file whose chunks are gone must fail clearly, not return partial data: %v", err)
	}
}
