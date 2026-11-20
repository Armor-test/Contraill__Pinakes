package storage

import (
	"bytes"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Contraill/Pinakes/backend/internal/drive"
	"github.com/Contraill/Pinakes/backend/internal/format"
	"github.com/Contraill/Pinakes/backend/internal/store"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// second adds another account to the pool.
func (v *env) second(t *testing.T, limit int64) (bson.ObjectID, *drive.FakeDrive) {
	t.Helper()
	acc := &store.DriveAccount{ID: bson.NewObjectID(), Email: "second@example.com"}
	if err := v.e.Store.CreateDrive(ctx, acc); err != nil {
		t.Fatal(err)
	}
	fake := drive.NewFakeDrive(limit)
	v.e.Drives.(*StaticPool).Providers[acc.ID] = fake
	if limit > 0 {
		if err := v.e.RefreshQuota(ctx, acc.ID); err != nil {
			t.Fatal(err)
		}
	}
	return acc.ID, fake
}

// runUntilIdle steps the active job until it stops making progress.
func (v *env) runUntilIdle(t *testing.T) *store.Job {
	t.Helper()
	for range 1000 {
		j, err := v.e.Store.ActiveJob(ctx)
		if errors.Is(err, store.ErrNotFound) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		worked, err := v.e.jobStep(ctx, j)
		if err != nil {
			t.Fatal(err)
		}
		if !worked {
			if j, err := v.e.Store.ActiveJob(ctx); err == nil && j.PassMoved == 0 && j.Waiting != "" {
				return j
			}
		}
	}
	jobs, _ := v.e.Store.ListJobs(ctx)
	return &jobs[0]
}

func TestDrainMovesEveryChunkAndKeepsFilesReadable(t *testing.T) {
	v := newEnv(t)
	big := randomBytes(format.ChunkSize + 777) // two chunks
	small := randomBytes(1000)
	fBig, fSmall := v.upload(t, "big", big), v.upload(t, "small", small)
	dst, dstFake := v.second(t, 0)

	if _, err := v.e.StartDrain(ctx, v.drive); err != nil {
		t.Fatal(err)
	}
	if _, err := v.e.StartRebalance(ctx); !errors.Is(err, store.ErrJobActive) && !errors.Is(err, ErrBalanced) {
		t.Fatalf("one job at a time: %v", err)
	}
	if err := v.putOne(t, "new", randomBytes(10)); err != nil {
		t.Fatal(err)
	}
	j := v.runUntilIdle(t)
	if j.State != store.JobDone || j.Moved != 3 || len(j.Failures) != 0 {
		t.Fatalf("job: %+v", j)
	}
	if err := v.e.Collect(ctx); err != nil {
		t.Fatal(err)
	}
	src, _ := v.e.Store.Drive(ctx, v.drive)
	if src.Objects != 0 || src.StoredBytes != 0 || src.Storage != store.StorageDraining || v.fake.Len() != 0 {
		t.Fatalf("source after drain: objects=%d bytes=%d storage=%s left=%d", src.Objects, src.StoredBytes, src.Storage, v.fake.Len())
	}
	d, _ := v.e.Store.Drive(ctx, dst)
	if d.Objects != 4 || dstFake.Len() != 4 { // 3 moved + the file uploaded during the drain
		t.Fatalf("destination: %d objects, %d on Drive", d.Objects, dstFake.Len())
	}
	for _, tc := range []struct {
		f    *store.Entry
		want []byte
	}{{fBig, big}, {fSmall, small}} {
		f, _ := v.e.Store.Entry(ctx, v.owner.ID, tc.f.ID)
		got, err := v.download(f)
		if err != nil || !bytes.Equal(got, tc.want) {
			t.Fatalf("%s after drain: %v", tc.f.Name, err)
		}
	}
}

func TestDrainSurvivesRestartAndRecordsMissingChunks(t *testing.T) {
	v := newEnv(t)
	files := make([]*store.Entry, 4)
	for i := range files {
		files[i] = v.upload(t, "f"+string(rune('a'+i)), randomBytes(500))
	}
	v.fake.Remove(files[2].Manifest.Chunks[0].ObjectID) // already lost at Google
	v.second(t, 0)
	if _, err := v.e.StartDrain(ctx, v.drive); err != nil {
		t.Fatal(err)
	}
	j, _ := v.e.Store.ActiveJob(ctx)
	if _, err := v.e.jobStep(ctx, j); err != nil { // one file, then the process "restarts"
		t.Fatal(err)
	}
	v.e = &Engine{Store: v.e.Store, Keys: v.e.Keys, Drives: v.e.Drives}
	j = v.runUntilIdle(t)
	if j.State != store.JobDone || j.Moved != 3 || len(j.Failures) != 1 || j.Failures[0].Name != "fc" || j.Failures[0].Error != "not_found" {
		t.Fatalf("job: %+v", j)
	}
	if ns, _ := v.e.Store.OpenNotices(ctx); len(ns) != 1 || ns[0].Kind != "job_failures" {
		t.Fatalf("the Owner must be told that chunks were left behind: %+v", ns)
	}
}

func TestDrainWaitsForSpaceAndUnfinishedUploads(t *testing.T) {
	v := newEnv(t)
	v.upload(t, "x", randomBytes(500))
	if _, err := v.e.StartDrain(ctx, v.drive); !errors.Is(err, ErrNoSpace) {
		t.Fatalf("no other account: %v", err)
	}
	_, other := v.second(t, 0)
	u, _ := v.e.CreateUpload(ctx, v.owner.ID, nil, "half", 2000)
	part := randomBytes(2000)
	if err := v.e.PutChunk(ctx, v.owner.ID, u.ID, 0, bytes.NewReader(part), 2000, sum(part)); err != nil {
		t.Fatal(err)
	}
	// The unfinished upload's chunk may be on either account; make sure one is on the source.
	if got, _ := v.e.Store.Upload(ctx, v.owner.ID, u.ID); got.Chunks[0].DriveID != v.drive {
		t.Skip("placement chose the other account")
	}
	if _, err := v.e.StartDrain(ctx, v.drive); err != nil {
		t.Fatal(err)
	}
	other.Fault = func(op drive.Op, _, _ string) error {
		if op == drive.OpUpload {
			return drive.ErrQuotaExceeded
		}
		return nil
	}
	j := v.runUntilIdle(t)
	if j.State != store.JobRunning || j.Waiting != "no_space" {
		t.Fatalf("full destination: %+v", j)
	}
	other.Fault = nil // space was freed; the destination was marked full meanwhile
	accs, _ := v.e.Store.ListDrives(ctx)
	for _, a := range accs {
		if a.ID != v.drive {
			_ = v.e.Store.SetDriveStorage(ctx, a.ID, store.StorageActive)
		}
	}
	j = v.runUntilIdle(t)
	if j.State != store.JobRunning || j.Waiting != "unfinished_uploads" {
		t.Fatalf("an unfinished upload still writes to the source: %+v", j)
	}
	if err := v.e.Abort(ctx, v.owner.ID, u.ID); err != nil {
		t.Fatal(err)
	}
	if j = v.runUntilIdle(t); j.State != store.JobDone {
		t.Fatalf("after the upload ended: %+v", j)
	}
}

func TestRebalancePlanAndRun(t *testing.T) {
	// 300 MiB accounts leave 44 MiB above the 256 MiB safety headroom.
	v := newEnv(t)
	full := drive.NewFakeDrive(300 << 20)
	v.e.Drives.(*StaticPool).Providers[v.drive] = full
	v.fake = full
	if err := v.e.RefreshQuota(ctx, v.drive); err != nil {
		t.Fatal(err)
	}
	for i := range 9 { // 36 MiB: 12% full against 0% → move about 18 MiB
		v.upload(t, "f"+string(rune('a'+i)), randomBytes(4<<20))
	}
	empty, emptyFake := v.second(t, 300<<20)
	if p, err := v.e.PlanRebalance(ctx); err != nil || p.Move[v.drive.Hex()] == 0 || p.Move[empty.Hex()] != 0 {
		t.Fatalf("plan: %+v %v", p, err)
	}
	if _, err := v.e.StartRebalance(ctx); err != nil {
		t.Fatal(err)
	}
	j := v.runUntilIdle(t)
	if j.State != store.JobDone || j.Moved < 4 || j.Moved > 6 {
		t.Fatalf("rebalance moved %d of 9 chunks: %+v", j.Moved, j)
	}
	if emptyFake.Len() != int(j.Moved) {
		t.Fatalf("destination holds %d", emptyFake.Len())
	}
}

// waitingWriter blocks its first write until the fake Drive has been asked
// for the second chunk, proving it is fetched while the first one streams.
type waitingWriter struct {
	bytes.Buffer
	downloads *atomic.Int32
	waited    bool
	sawNext   bool
}

func (w *waitingWriter) Write(p []byte) (int, error) {
	if !w.waited {
		w.waited = true
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
			if w.downloads.Load() >= 2 {
				w.sawNext = true
				break
			}
		}
	}
	return w.Buffer.Write(p)
}

func TestDownloadPrefetchesTheNextChunk(t *testing.T) {
	v := newEnv(t)
	data := randomBytes(format.ChunkSize + 4321)
	f := v.upload(t, "two-chunks", data)
	var downloads atomic.Int32
	v.fake.Fault = func(op drive.Op, _, _ string) error {
		if op == drive.OpDownload {
			downloads.Add(1)
		}
		return nil
	}
	w := &waitingWriter{downloads: &downloads}
	if err := v.e.Download(ctx, f, w); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(w.Bytes(), data) || !w.sawNext {
		t.Fatalf("content ok=%v, next chunk requested while the first streamed=%v", bytes.Equal(w.Bytes(), data), w.sawNext)
	}
	v.fake.Remove(f.Manifest.Chunks[1].ObjectID)
	if err := v.e.Download(ctx, f, &bytes.Buffer{}); !errors.Is(err, drive.ErrNotFound) {
		t.Fatalf("a missing prefetched chunk must fail the download: %v", err)
	}
}
