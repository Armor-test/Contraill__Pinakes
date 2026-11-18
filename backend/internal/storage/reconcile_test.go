package storage

import (
	"bytes"
	"errors"
	"testing"
	"time"

	"github.com/Contraill/Pinakes/backend/internal/store"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestReconcileFindsOrphansMissingAndForeign(t *testing.T) {
	v := newEnv(t)
	kept := v.upload(t, "kept", randomBytes(500))
	lost := v.upload(t, "lost", randomBytes(500))
	v.fake.Remove(lost.Manifest.Chunks[0].ObjectID) // gone at Google

	crashName := bson.NewObjectID().Hex() + "-000000.pnk"
	oldOrphan := v.fake.Put(crashName, []byte("left by a crash"), time.Now().Add(-48*time.Hour))
	youngOrphan := v.fake.Put(bson.NewObjectID().Hex()+"-000001.pnk", []byte("upload in flight"), time.Now())
	foreign := v.fake.Put("holiday.jpg", []byte("not ours"), time.Now().Add(-90*24*time.Hour))

	r, err := v.e.Reconcile(ctx, v.drive)
	if err != nil {
		t.Fatal(err)
	}
	if r.Referenced != 1 || r.MissingCount != 1 || r.Missing[0].Name != "lost" || r.OrphanCount != 2 || r.Deletable != 1 || r.ForeignCount != 1 {
		t.Fatalf("report: %+v", r)
	}

	n, err := v.e.QueueOrphans(ctx, v.drive)
	if err != nil || n != 1 {
		t.Fatalf("queued %d, %v", n, err)
	}
	if err := v.e.Collect(ctx); err != nil {
		t.Fatal(err)
	}
	if v.fake.Has(oldOrphan) || !v.fake.Has(youngOrphan) || !v.fake.Has(foreign) || !v.fake.Has(kept.Manifest.Chunks[0].ObjectID) {
		t.Fatal("only the old orphan may be deleted")
	}
	if d, _ := v.e.Store.Drive(ctx, v.drive); d.Objects != 2 {
		t.Fatalf("orphans were never counted, so counters must not change: %d objects", d.Objects)
	}
}

func TestUploadResumeKeyAndEarlyNameConflict(t *testing.T) {
	v := newEnv(t)
	data := randomBytes(300)
	u, err := v.e.OpenUpload(ctx, v.owner.ID, nil, "report.pdf", 300, "key-1")
	if err != nil {
		t.Fatal(err)
	}
	if err := v.e.PutChunk(ctx, v.owner.ID, u.ID, 0, bytes.NewReader(data), 300, sum(data)); err != nil {
		t.Fatal(err)
	}
	again, err := v.e.OpenUpload(ctx, v.owner.ID, nil, "report.pdf", 300, "key-1") // page reloaded
	if err != nil || again.ID != u.ID || len(again.Received()) != 1 {
		t.Fatalf("resume: %v %+v", err, again)
	}
	if _, err := v.e.OpenUpload(ctx, v.owner.ID, nil, "other.pdf", 300, "key-1"); !errors.Is(err, store.ErrChunkConflict) {
		t.Fatalf("a key names one file: %v", err)
	}
	if me, _ := v.e.Store.UserByID(ctx, v.owner.ID); me.ReservedBytes != 300 {
		t.Fatalf("resuming must not reserve twice: %d", me.ReservedBytes)
	}
	if _, err := v.e.Complete(ctx, v.owner.ID, u.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := v.e.OpenUpload(ctx, v.owner.ID, nil, "report.pdf", 10, "key-2"); !errors.Is(err, store.ErrNameTaken) {
		t.Fatalf("the name is taken before any byte is sent: %v", err)
	}
}

func TestStartupReleasesLeakedReservations(t *testing.T) {
	v := newEnv(t)
	if ok, err := v.e.Store.ReserveOnDrive(ctx, v.drive, 1<<20, time.Now()); !ok || err != nil {
		t.Fatal(ok, err)
	}
	// The process dies here; the next start clears what it held.
	n, err := v.e.Store.ResetDriveReservations(ctx)
	if d, _ := v.e.Store.Drive(ctx, v.drive); err != nil || n != 1 || d.ReservedBytes != 0 {
		t.Fatalf("reset: %d %v %d", n, err, d.ReservedBytes)
	}
}
