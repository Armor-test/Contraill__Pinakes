package storage

import (
	"cmp"
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"time"

	"github.com/Contraill/Pinakes/backend/internal/drive"
	"github.com/Contraill/Pinakes/backend/internal/store"
	"go.mongodb.org/mongo-driver/v2/bson"
)

var (
	ErrNoSpace     = errors.New("the other accounts don't have room for this data")
	ErrBalanced    = errors.New("the pool is already balanced")
	errMoveSkipped = errors.New("chunk changed while it was being moved")
)

// moveChunk copies one encrypted chunk to another account without decrypting
// it (its AAD binds the file and index, not the account), checks the copy
// against Google's MD5 of what it stored, then switches the file to the copy
// in one transaction and queues the old object for deletion. A crash at any
// point leaves the file readable: before the switch the old chunk is in use
// and the copy is an orphan that reconciliation finds.
func (e *Engine) moveChunk(ctx context.Context, f *store.Entry, c store.ChunkRef) error {
	src, err := e.provider(ctx, c.DriveID)
	if err != nil {
		return err
	}
	dstID, dst, release, err := e.placeExcept(ctx, c.EncSize, c.DriveID)
	if err != nil {
		return err
	}
	stored := false
	defer func() { release(stored) }()

	rc, err := src.Download(ctx, c.ObjectID)
	e.noteResult(ctx, c.DriveID, err)
	if err != nil {
		return err
	}
	h := md5.New()
	newID, upErr := dst.Upload(ctx, fmt.Sprintf("%s-%06d.pnk", f.ID.Hex(), c.Index), io.TeeReader(rc, h), c.EncSize)
	rc.Close()
	e.noteResult(ctx, dstID, upErr)
	if upErr != nil {
		return upErr
	}
	got, err := dst.MD5(ctx, newID)
	if err != nil || got != hex.EncodeToString(h.Sum(nil)) {
		e.discard(ctx, dstID, dst, newID)
		if err == nil {
			err = fmt.Errorf("copy of %s chunk %d does not match the original", f.Name, c.Index)
		}
		return err
	}
	to := c
	to.DriveID, to.ObjectID = dstID, newID
	switched, err := e.Store.SwitchChunk(ctx, f.ID, c, to)
	stored = err == nil && switched
	if !stored {
		e.discard(ctx, dstID, dst, newID)
		if err == nil {
			err = errMoveSkipped
		}
		return err
	}
	return nil
}

// --- Plans --------------------------------------------------------------------

// DrainPlan describes moving everything off an account.
type DrainPlan struct {
	Files            int64 `json:"files"`
	Chunks           int64 `json:"chunks"`
	Bytes            int64 `json:"bytes"`
	UnfinishedUpload int64 `json:"unfinishedUploads"` // drain waits for these
	FreeElsewhere    int64 `json:"freeElsewhere"`     // -1: an account without a limit
	Enough           bool  `json:"enough"`
}

func (e *Engine) PlanDrain(ctx context.Context, id bson.ObjectID) (*DrainPlan, error) {
	d, err := e.Store.Drive(ctx, id)
	if err != nil {
		return nil, err
	}
	files, uploads, err := e.Store.OnDrive(ctx, id)
	if err != nil {
		return nil, err
	}
	p := &DrainPlan{Files: files, Chunks: d.Objects, Bytes: d.StoredBytes, UnfinishedUpload: uploads}
	cands, err := e.Store.PlacementCandidates(ctx, time.Now())
	if err != nil {
		return nil, err
	}
	for _, c := range cands {
		if c.ID == id {
			continue
		}
		if c.QuotaLimit == 0 {
			p.FreeElsewhere = -1
			break
		}
		p.FreeElsewhere += max(0, c.QuotaLimit-c.Used()-store.DriveHeadroom)
	}
	p.Enough = p.FreeElsewhere < 0 || p.FreeElsewhere >= p.Bytes
	return p, nil
}

// StartDrain stops new chunks on the account and starts moving its data off.
func (e *Engine) StartDrain(ctx context.Context, id bson.ObjectID) (*store.Job, error) {
	p, err := e.PlanDrain(ctx, id)
	if err != nil {
		return nil, err
	}
	if !p.Enough {
		return nil, ErrNoSpace
	}
	j := &store.Job{Kind: store.JobDrain, DriveID: &id, Total: p.Chunks, PassStartUploads: p.UnfinishedUpload}
	if err := e.Store.CreateJob(ctx, j); err != nil {
		return nil, err
	}
	if err := e.Store.SetDriveStorage(ctx, id, store.StorageDraining); err != nil {
		return nil, err
	}
	e.Wake()
	return j, nil
}

// BalanceTolerance is how far (in fill fraction) an account may sit above the
// pool average before a rebalance moves data off it.
const BalanceTolerance = 0.05

// BalancePlan lists the bytes to move off each over-filled account so every
// account ends near the pool's average fill.
type BalancePlan struct {
	AverageFill float64            `json:"averageFill"`
	Fills       map[string]float64 `json:"fills"`
	Move        map[string]int64   `json:"move"` // account ID → bytes to move off
	Bytes       int64              `json:"bytes"`
}

func (e *Engine) PlanRebalance(ctx context.Context) (*BalancePlan, error) {
	cands, err := e.Store.PlacementCandidates(ctx, time.Now())
	if err != nil {
		return nil, err
	}
	var used, limit int64
	p := &BalancePlan{Fills: map[string]float64{}, Move: map[string]int64{}}
	cands = slices.DeleteFunc(cands, func(d store.DriveAccount) bool { return d.QuotaLimit <= 0 })
	for _, c := range cands {
		used += c.Used()
		limit += c.QuotaLimit
		p.Fills[c.ID.Hex()] = float64(c.Used()) / float64(c.QuotaLimit)
	}
	if len(cands) < 2 || limit == 0 {
		return p, nil
	}
	p.AverageFill = float64(used) / float64(limit)
	for _, c := range cands {
		over := p.Fills[c.ID.Hex()] - p.AverageFill
		// Only Pinakes' own chunks can move.
		if n := min(int64(over*float64(c.QuotaLimit)), c.StoredBytes); over > BalanceTolerance && n > 0 {
			p.Move[c.ID.Hex()] = n
			p.Bytes += n
		}
	}
	return p, nil
}

func (e *Engine) StartRebalance(ctx context.Context) (*store.Job, error) {
	p, err := e.PlanRebalance(ctx)
	if err != nil {
		return nil, err
	}
	if p.Bytes == 0 {
		return nil, ErrBalanced
	}
	j := &store.Job{Kind: store.JobRebalance, Plan: p.Move, Done: map[string]int64{}}
	if err := e.Store.CreateJob(ctx, j); err != nil {
		return nil, err
	}
	e.Wake()
	return j, nil
}

// --- Worker -------------------------------------------------------------------

// Wake makes RunJobs look for work now.
func (e *Engine) Wake() {
	select {
	case e.g().wake <- struct{}{}:
	default:
	}
}

// RunJobs works on the active job until ctx ends. It is safe to stop at any
// moment: progress is stored after each chunk.
func (e *Engine) RunJobs(ctx context.Context, idle time.Duration) {
	g := e.g()
	for {
		wait := idle
		j, err := e.Store.ActiveJob(ctx)
		if err == nil && j.State == store.JobRunning {
			if worked, err := e.jobStep(ctx, j); err != nil {
				slog.WarnContext(ctx, "storage job", "kind", j.Kind, "error", err)
			} else if worked {
				wait = 0
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-g.wake:
		case <-time.After(wait):
		}
	}
}

// jobStep handles one file (its chunks on the source account). It reports
// whether it made progress, so the worker continues without waiting.
func (e *Engine) jobStep(ctx context.Context, j *store.Job) (bool, error) {
	source, ok := e.jobSource(ctx, j)
	if !ok {
		return false, e.Store.SetJobState(ctx, j.ID, store.JobDone)
	}
	if j.Kind == store.JobDrain {
		d, err := e.Store.Drive(ctx, source)
		if err != nil {
			return false, err
		}
		if d.Storage != store.StorageDraining { // the Owner put the account back to use
			return false, e.Store.SetJobState(ctx, j.ID, store.JobCancelled)
		}
	}
	f, err := e.Store.NextFileOnDrive(ctx, source, j.Cursors[source.Hex()])
	if errors.Is(err, store.ErrNotFound) {
		return e.endOfPass(ctx, j, source)
	}
	if err != nil {
		return false, err
	}
	budget := int64(-1) // a drain moves everything
	if j.Kind == store.JobRebalance {
		budget = j.Plan[source.Hex()] - j.Done[source.Hex()]
	}
	for _, c := range f.Manifest.Chunks {
		if c.DriveID != source || failedBefore(j, f.ID, c.Index) {
			continue
		}
		if budget == 0 {
			return true, nil // this account gave enough; the file is revisited only if it's chosen again
		}
		err := e.moveChunk(ctx, f, c)
		switch {
		case err == nil:
			if err := e.Store.JobProgress(ctx, j.ID, source, c.EncSize); err != nil {
				return false, err
			}
			if budget > 0 {
				budget = max(0, budget-c.EncSize)
			}
		case errors.Is(err, errMoveSkipped):
		case errors.Is(err, ErrPoolFull), errors.Is(err, ErrNoDrive), errors.Is(err, drive.ErrQuotaExceeded):
			return false, e.Store.JobWaiting(ctx, j.ID, "no_space")
		case errors.Is(err, ErrEgressLimit):
			return false, e.Store.JobWaiting(ctx, j.ID, "egress_limit")
		case errors.Is(err, drive.ErrAuth), errors.Is(err, drive.ErrUnavailable), errors.Is(err, drive.ErrRateLimited), ctx.Err() != nil:
			return false, e.Store.JobWaiting(ctx, j.ID, drive.Class(err))
		default: // this chunk can't be moved (e.g. missing at Google); record it and go on
			if err := e.Store.JobFailed(ctx, j.ID, store.JobFailure{FileID: f.ID, Name: f.Name, Index: c.Index, Error: drive.Class(err)}); err != nil {
				return false, err
			}
		}
	}
	return true, e.Store.JobCursor(ctx, j.ID, source, f.ID)
}

// jobSource picks the account to move data off: the drain source, or the
// rebalance account with the most left to move.
func (e *Engine) jobSource(ctx context.Context, j *store.Job) (bson.ObjectID, bool) {
	if j.Kind == store.JobDrain {
		return *j.DriveID, true
	}
	type left struct {
		id bson.ObjectID
		n  int64
	}
	var ls []left
	for hexID, n := range j.Plan {
		id, err := bson.ObjectIDFromHex(hexID)
		if rest := n - j.Done[hexID]; err == nil && rest > 0 {
			ls = append(ls, left{id, rest})
		}
	}
	if len(ls) == 0 {
		return bson.ObjectID{}, false
	}
	return slices.MaxFunc(ls, func(a, b left) int { return cmp.Compare(a.n, b.n) }).id, true
}

// endOfPass rewinds the scan. A drain is done after a pass that moved
// nothing and began with no unfinished upload on the account: the account
// takes no new chunks, so no file can have gained one there during the pass.
// What is left then are chunks that failed to move (listed in the job).
func (e *Engine) endOfPass(ctx context.Context, j *store.Job, source bson.ObjectID) (bool, error) {
	_, uploads, err := e.Store.OnDrive(ctx, source)
	if err != nil {
		return false, err
	}
	if j.Kind == store.JobRebalance {
		// Every chunk of this account was visited: it can't give more.
		j.Plan[source.Hex()] = j.Done[source.Hex()]
		if err := e.Store.SetJobPlan(ctx, j.ID, j.Plan); err != nil {
			return false, err
		}
		return true, e.Store.JobNewPass(ctx, j.ID, source, uploads)
	}
	if j.PassMoved == 0 && j.PassStartUploads == 0 && uploads == 0 {
		if len(j.Failures) > 0 {
			_ = e.Store.RaiseNotice(ctx, "job_failures", "warn", source.Hex())
		}
		return false, e.Store.SetJobState(ctx, j.ID, store.JobDone)
	}
	if err := e.Store.JobNewPass(ctx, j.ID, source, uploads); err != nil {
		return false, err
	}
	if uploads > 0 {
		return false, e.Store.JobWaiting(ctx, j.ID, "unfinished_uploads")
	}
	return true, nil
}

func failedBefore(j *store.Job, file bson.ObjectID, index int) bool {
	return slices.ContainsFunc(j.Failures, func(f store.JobFailure) bool { return f.FileID == file && f.Index == index })
}
