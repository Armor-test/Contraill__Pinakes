// Package storage turns plaintext uploads into verified, encrypted chunk
// objects on Drive accounts and back. It owns upload sessions, manifests and
// garbage collection; HTTP, auth and account selection live elsewhere.
package storage

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"regexp"
	"slices"
	"sync"
	"time"

	"github.com/Contraill/Pinakes/backend/internal/drive"
	"github.com/Contraill/Pinakes/backend/internal/format"
	"github.com/Contraill/Pinakes/backend/internal/keys"
	"github.com/Contraill/Pinakes/backend/internal/store"
	"go.mongodb.org/mongo-driver/v2/bson"
)

var (
	ErrNoDrive     = errors.New("no active drive account")
	ErrPoolFull    = errors.New("no drive account has room for this chunk")
	ErrChunkSize   = errors.New("chunk length does not match the upload layout")
	ErrChecksum    = errors.New("chunk checksum mismatch")
	ErrBadChecksum = errors.New("X-Chunk-SHA256 must be 64 lowercase hex characters")
)

const UploadTTL = 24 * time.Hour

var errUploadStopped = errors.New("drive upload stopped reading")

// Providers resolves Drive accounts to clients.
type Providers interface {
	Get(ctx context.Context, driveID bson.ObjectID) (drive.Provider, error)
}

type Engine struct {
	Store  *store.Store
	Keys   *keys.Master
	Drives Providers
	// PerDriveUploads caps concurrent chunk uploads per account (default 2).
	PerDriveUploads int
	// Limits bounds Drive API use (quota units, egress, retries, breaker).
	Limits Limits
	guard  guards

	mu        sync.Mutex
	slots     map[bson.ObjectID]chan struct{}
	backoff   map[bson.ObjectID]time.Duration
	lastNoted map[bson.ObjectID]time.Time
}

func (e *Engine) slot(id bson.ObjectID) chan struct{} {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.slots == nil {
		e.slots = map[bson.ObjectID]chan struct{}{}
	}
	if e.slots[id] == nil {
		e.slots[id] = make(chan struct{}, max(1, cmp.Or(e.PerDriveUploads, 2)))
	}
	return e.slots[id]
}

// fill is the account's fill ratio after storing n more bytes; accounts that
// report no limit count as empty.
func fill(d *store.DriveAccount, n int64) float64 {
	if d.QuotaLimit <= 0 {
		return 0
	}
	return float64(d.Used()+n) / float64(d.QuotaLimit)
}

// place picks the account with the lowest projected fill ratio that has a free
// upload slot and room for encSize bytes, and reserves that space atomically.
// release must be called with whether the chunk was kept.
func (e *Engine) place(ctx context.Context, encSize int64) (bson.ObjectID, drive.Provider, func(stored bool), error) {
	return e.placeExcept(ctx, encSize, bson.ObjectID{})
}

// placeExcept is place without one account (the source of a move).
func (e *Engine) placeExcept(ctx context.Context, encSize int64, except bson.ObjectID) (bson.ObjectID, drive.Provider, func(stored bool), error) {
	now := time.Now()
	cands, err := e.Store.PlacementCandidates(ctx, now)
	if err != nil {
		return bson.ObjectID{}, nil, nil, err
	}
	cands = slices.DeleteFunc(cands, func(d store.DriveAccount) bool { return d.ID == except })
	if len(cands) == 0 {
		return bson.ObjectID{}, nil, nil, e.whyNoCandidates(ctx)
	}
	slices.SortStableFunc(cands, func(a, b store.DriveAccount) int { return cmp.Compare(fill(&a, encSize), fill(&b, encSize)) })
	for pass := 0; pass < 2; pass++ { // pass 0: only idle accounts; pass 1: wait for a slot
		for _, c := range cands {
			slot := e.slot(c.ID)
			if pass == 0 {
				select {
				case slot <- struct{}{}:
				default:
					continue
				}
			} else {
				select {
				case slot <- struct{}{}:
				case <-ctx.Done():
					return bson.ObjectID{}, nil, nil, ctx.Err()
				}
			}
			ok, err := e.Store.ReserveOnDrive(ctx, c.ID, encSize, now)
			if err == nil && ok {
				var prov drive.Provider
				if prov, err = e.provider(ctx, c.ID); err == nil {
					id := c.ID
					return id, prov, func(stored bool) {
						_ = e.Store.ReleaseOnDrive(context.WithoutCancel(ctx), id, encSize, stored)
						<-slot
					}, nil
				}
				_ = e.Store.ReleaseOnDrive(context.WithoutCancel(ctx), c.ID, encSize, false)
			}
			<-slot
			if err != nil {
				return bson.ObjectID{}, nil, nil, err
			}
		}
	}
	return bson.ObjectID{}, nil, nil, ErrPoolFull
}

// whyNoCandidates distinguishes "connect a Drive" from "the pool is full or busy".
func (e *Engine) whyNoCandidates(ctx context.Context) error {
	accs, err := e.Store.ListDrives(ctx)
	if err != nil {
		return err
	}
	for _, a := range accs {
		if a.Auth == store.AuthOK && (a.Storage == store.StorageActive || a.Storage == store.StorageFull) {
			return ErrPoolFull // full, or every usable account is throttled or unavailable right now
		}
	}
	return ErrNoDrive
}

// AuthChecker can tell a stale access token from a revoked grant by forcing
// a token refresh (the Google pool implements it).
type AuthChecker interface {
	CheckAuth(ctx context.Context, id bson.ObjectID) error
}

// noteResult turns provider errors into account states so placement routes
// around the problem: FULL, rate limited (exponential backoff), or
// AUTH_REQUIRED — but only after a forced refresh confirms Google rejects the
// grant; transient failures never ask the Owner to reauthorize.
func (e *Engine) noteResult(ctx context.Context, id bson.ObjectID, err error) {
	ctx = context.WithoutCancel(ctx)
	switch {
	case err == nil:
		e.mu.Lock()
		delete(e.backoff, id)
		due := time.Since(e.lastNoted[id]) > time.Minute // one DB write per account per minute
		if due {
			if e.lastNoted == nil {
				e.lastNoted = map[bson.ObjectID]time.Time{}
			}
			e.lastNoted[id] = time.Now()
		}
		e.mu.Unlock()
		if due {
			_ = e.Store.NoteDriveSuccess(ctx, id, time.Now().UTC())
		}
	case errors.Is(err, drive.ErrRateLimited):
		e.mu.Lock()
		if e.backoff == nil {
			e.backoff = map[bson.ObjectID]time.Duration{}
		}
		d := min(max(2*e.backoff[id], 30*time.Second), 15*time.Minute)
		e.backoff[id] = d
		e.mu.Unlock()
		_ = e.Store.ThrottleDrive(ctx, id, time.Now().Add(d))
	case errors.Is(err, drive.ErrQuotaExceeded):
		_ = e.Store.MarkDriveFull(ctx, id)
		_ = e.Store.NoteDriveError(ctx, id, "storage_full")
	case errors.Is(err, drive.ErrAuth):
		if c, ok := e.Drives.(AuthChecker); ok {
			cerr := c.CheckAuth(ctx, id)
			if cerr == nil { // the refresh worked: the access token was just stale
				_ = e.Store.NoteDriveError(ctx, id, "auth_transient")
				return
			}
			if !errors.Is(cerr, drive.ErrAuth) { // could not reach Google to find out
				_ = e.Store.NoteDriveError(ctx, id, drive.Class(cerr))
				return
			}
		}
		_ = e.Store.SetDriveAuthRequired(ctx, id)
	case errors.Is(err, drive.ErrUnavailable):
		_ = e.Store.NoteDriveError(ctx, id, "unavailable")
	}
}

// RefreshQuotas reads usage from Google for every usable account.
func (e *Engine) RefreshQuotas(ctx context.Context) {
	ctx = WithoutRetries(ctx) // runs again in a few minutes anyway
	accs, err := e.Store.ListDrives(ctx)
	if err != nil {
		return
	}
	for _, a := range accs {
		if a.Auth != store.AuthOK || a.Storage == store.StorageDisabled {
			continue
		}
		if err := e.RefreshQuota(ctx, a.ID); err != nil {
			slog.WarnContext(ctx, "quota refresh failed", "drive", a.ID.Hex(), "error", err)
		}
	}
}

func (e *Engine) RefreshQuota(ctx context.Context, id bson.ObjectID) error {
	prov, err := e.provider(ctx, id)
	if err != nil {
		return err
	}
	q, err := prov.Quota(ctx)
	if err != nil {
		e.noteResult(ctx, id, err)
		return err
	}
	return e.Store.SetDriveQuota(ctx, id, q.Limit, q.Usage)
}

func chunkCount(size int64) int {
	return int((size + format.ChunkSize - 1) / format.ChunkSize)
}

func chunkLen(size int64, index int) int64 {
	return min(format.ChunkSize, size-int64(index)*format.ChunkSize)
}

func (e *Engine) CreateUpload(ctx context.Context, owner bson.ObjectID, parent *bson.ObjectID, name string, size int64) (*store.Upload, error) {
	return e.OpenUpload(ctx, owner, parent, name, size, "")
}

// OpenUpload creates an upload session. A non-empty key that matches an open
// session of this owner returns that session (with its received chunks), so a
// client can resume after a retry or page reload; the key must then describe
// the same file.
func (e *Engine) OpenUpload(ctx context.Context, owner bson.ObjectID, parent *bson.ObjectID, name string, size int64, key string) (*store.Upload, error) {
	if size < 0 {
		return nil, ErrChunkSize
	}
	if parent != nil {
		p, err := e.Store.Entry(ctx, owner, *parent)
		if err != nil {
			return nil, err
		}
		if p.Kind != store.KindFolder {
			return nil, store.ErrNotFound
		}
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	id := bson.NewObjectID()
	u := &store.Upload{
		ID: id, OwnerID: owner, ParentID: parent, Name: name, Size: size,
		ChunkCount: chunkCount(size), Format: format.Version,
		DEK:    e.Keys.Seal(keys.PurposeDEK, id.Hex(), format.NewKey()),
		Chunks: []store.ChunkRef{}, Status: store.UploadOpen, CreatedAt: now, ExpiresAt: now.Add(UploadTTL), IdemKey: key,
	}
	prev, err := e.Store.CreateUpload(ctx, u)
	if err != nil || prev == nil {
		return u, err
	}
	if prev.Name != name || prev.Size != size || !sameParent(prev.ParentID, parent) {
		return nil, store.ErrChunkConflict
	}
	return prev, nil
}

func sameParent(a, b *bson.ObjectID) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}

var sha256Hex = regexp.MustCompile(`^[0-9a-f]{64}$`)

// PutChunk streams one plaintext chunk (exactly the layout's length) through
// SHA-256 and encryption straight into a Drive upload; memory use is bounded
// by one segment plus the provider's upload buffer. Re-sending an already
// stored chunk with the same checksum is a no-op.
func (e *Engine) PutChunk(ctx context.Context, owner, uploadID bson.ObjectID, index int, body io.Reader, length int64, wantSHA string) error {
	if !sha256Hex.MatchString(wantSHA) {
		return ErrBadChecksum
	}
	u, err := e.Store.Upload(ctx, owner, uploadID)
	if err != nil {
		return err
	}
	if index < 0 || index >= u.ChunkCount || length != chunkLen(u.Size, index) {
		return ErrChunkSize
	}
	if c := u.Chunk(index); c != nil {
		if c.SHA256 == wantSHA {
			return nil
		}
		return store.ErrChunkConflict
	}
	dek, err := e.Keys.Open(keys.PurposeDEK, uploadID.Hex(), u.DEK)
	if err != nil {
		return err
	}
	encSize := format.EncryptedSize(length)
	driveID, prov, release, err := e.place(ctx, encSize)
	if err != nil {
		if errors.Is(err, ErrPoolFull) || errors.Is(err, ErrNoDrive) {
			kind := map[bool]string{true: "pool_full", false: "no_drive"}[errors.Is(err, ErrPoolFull)]
			_ = e.Store.RaiseNotice(context.WithoutCancel(ctx), "upload_blocked", "danger", kind)
		}
		return err
	}
	stored := false
	defer func() { release(stored) }()

	h := sha256.New()
	pr, pw := io.Pipe()
	encErr := make(chan error, 1)
	go func() {
		err := format.EncryptChunk(pw, io.TeeReader(body, h), length, dek, uploadID, uint32(index))
		if err == nil { // the body must end exactly at the declared length
			if n, _ := io.CopyN(io.Discard, body, 1); n > 0 {
				err = ErrChunkSize
			}
		}
		pw.CloseWithError(err)
		encErr <- err
	}()
	objID, upErr := prov.Upload(ctx, fmt.Sprintf("%s-%06d.pnk", uploadID.Hex(), index), pr, encSize)
	pr.CloseWithError(errUploadStopped) // unblocks the encryptor if Drive stopped reading early
	switch err := <-encErr; {
	case err != nil && !errors.Is(err, errUploadStopped):
		// The request body was the problem (too short/long, client went away).
		if upErr == nil {
			e.discard(ctx, driveID, prov, objID)
		}
		if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
			return ErrChunkSize
		}
		return err
	case upErr != nil:
		e.noteResult(ctx, driveID, upErr)
		return upErr
	}
	e.noteResult(ctx, driveID, nil)
	if got := hex.EncodeToString(h.Sum(nil)); got != wantSHA {
		e.discard(ctx, driveID, prov, objID)
		return ErrChecksum
	}

	added, err := e.Store.AddChunk(ctx, uploadID, store.ChunkRef{
		Index: index, DriveID: driveID, ObjectID: objID, Size: length, EncSize: encSize, SHA256: wantSHA,
	})
	stored = err == nil && added
	if !stored {
		e.discard(ctx, driveID, prov, objID)
		if err != nil {
			return err
		}
		// Lost a race with a concurrent identical request, or the upload ended.
		u, err := e.Store.Upload(ctx, owner, uploadID)
		if err != nil {
			return err
		}
		if c := u.Chunk(index); c != nil && c.SHA256 == wantSHA {
			return nil
		}
		return store.ErrChunkConflict
	}
	return nil
}

// discard deletes an unreferenced object now, or queues it for the GC.
func (e *Engine) discard(ctx context.Context, driveID bson.ObjectID, prov drive.Provider, objID string) {
	ctx = context.WithoutCancel(ctx)
	if err := prov.Delete(ctx, objID); err != nil && !errors.Is(err, drive.ErrNotFound) {
		if err := e.Store.QueueOrphan(ctx, driveID, objID, -1); err != nil {
			slog.ErrorContext(ctx, "orphaned drive object", "drive", driveID.Hex(), "object", objID, "error", err)
		}
	}
}

func (e *Engine) Complete(ctx context.Context, owner, uploadID bson.ObjectID) (*store.Entry, error) {
	return e.Store.CompleteUpload(ctx, owner, uploadID)
}

func (e *Engine) Abort(ctx context.Context, owner, uploadID bson.ObjectID) error {
	return e.Store.AbortUpload(ctx, owner, uploadID)
}

// Download writes the whole file's plaintext to w (see DownloadRange).
func (e *Engine) Download(ctx context.Context, f *store.Entry, w io.Writer) error {
	return e.DownloadRange(ctx, f, w, 0, f.Size)
}

// DownloadRange writes plaintext bytes [off, off+n) of f to w. Whole chunks
// are fetched in one request and checked against their SHA-256; partial
// chunks fetch only the covering segments, each authenticated by AES-GCM.
// On error, already verified bytes may have been written; callers must abort
// the response.
func (e *Engine) DownloadRange(ctx context.Context, f *store.Entry, w io.Writer, off, n int64) error {
	if f.Kind != store.KindFile || f.Manifest == nil {
		return store.ErrNotFound
	}
	if off < 0 || n < 0 || off+n > f.Size {
		return ErrChunkSize
	}
	if n == 0 {
		return nil
	}
	dek, err := e.Keys.Open(keys.PurposeDEK, f.ID.Hex(), f.Manifest.DEK)
	if err != nil {
		return err
	}
	type part struct {
		c      store.ChunkRef
		lo, hi int64 // plaintext range within the file
	}
	var parts []part
	for _, c := range f.Manifest.Chunks {
		start := int64(c.Index) * format.ChunkSize
		if lo, hi := max(off, start), min(off+n, start+c.Size); lo < hi {
			parts = append(parts, part{c, lo, hi})
		}
	}
	whole := func(p part) bool {
		start := int64(p.c.Index) * format.ChunkSize
		return p.lo == start && p.hi == start+p.c.Size
	}
	// While a whole chunk streams to the client, the next one is already
	// requested, hiding Google's time to first byte between chunks.
	var next <-chan openedChunk
	defer func() {
		if next != nil {
			go func(ch <-chan openedChunk) { closeOpened(<-ch) }(next)
		}
	}()
	for i, p := range parts {
		var err error
		if whole(p) {
			cur := next
			if cur == nil {
				cur = e.openChunk(ctx, p.c)
			}
			next = nil
			if i+1 < len(parts) && whole(parts[i+1]) {
				next = e.openChunk(ctx, parts[i+1].c)
			}
			o := <-cur
			if err = o.err; err == nil {
				err = decryptWhole(o.rc, p.c, dek, f.ID, w)
				o.rc.Close()
			}
		} else {
			var prov drive.Provider
			if prov, err = e.provider(ctx, p.c.DriveID); err == nil {
				start := int64(p.c.Index) * format.ChunkSize
				err = e.partialChunk(ctx, prov, p.c, dek, f.ID, w, p.lo-start, p.hi-p.lo)
			}
		}
		if err != nil {
			return fmt.Errorf("chunk %d: %w", p.c.Index, err)
		}
	}
	return nil
}

type openedChunk struct {
	rc  io.ReadCloser
	err error
}

func closeOpened(o openedChunk) {
	if o.rc != nil {
		o.rc.Close()
	}
}

// openChunk starts fetching a whole chunk in the background.
func (e *Engine) openChunk(ctx context.Context, c store.ChunkRef) <-chan openedChunk {
	ch := make(chan openedChunk, 1)
	go func() {
		prov, err := e.provider(ctx, c.DriveID)
		if err != nil {
			ch <- openedChunk{err: err}
			return
		}
		rc, err := prov.Download(ctx, c.ObjectID)
		ch <- openedChunk{rc, err}
	}()
	return ch
}

// decryptWhole writes a whole chunk's plaintext, authenticated per segment by
// AES-GCM, and checks it against the chunk's SHA-256.
func decryptWhole(rc io.Reader, c store.ChunkRef, dek []byte, fileID bson.ObjectID, w io.Writer) error {
	h := sha256.New()
	if err := format.DecryptChunk(io.MultiWriter(w, h), rc, dek, fileID, uint32(c.Index)); err != nil {
		return err
	}
	if hex.EncodeToString(h.Sum(nil)) != c.SHA256 {
		return ErrChecksum
	}
	return nil
}

func (e *Engine) partialChunk(ctx context.Context, prov drive.Provider, c store.ChunkRef, dek []byte, fileID bson.ObjectID, w io.Writer, off, n int64) error {
	hdr, err := prov.DownloadRange(ctx, c.ObjectID, 0, format.HeaderSize)
	if err != nil {
		return err
	}
	b, err := io.ReadAll(hdr)
	hdr.Close()
	if err != nil {
		return err
	}
	salt, err := format.ParseHeader(b)
	if err != nil {
		return err
	}
	first, last, encOff, encLen := format.Span(c.Size, off, n)
	rc, err := prov.DownloadRange(ctx, c.ObjectID, encOff, encLen)
	if err != nil {
		return err
	}
	defer rc.Close()
	return format.DecryptSegments(w, rc, dek, fileID, uint32(c.Index), salt, c.Size, first, last, off-int64(first)*format.SegmentSize, n)
}

// Collect aborts expired uploads and deletes queued Drive objects. Every step
// is idempotent, so a crash at any point is repaired by the next run.
func (e *Engine) Collect(ctx context.Context) error {
	ctx = WithoutRetries(ctx) // a failed deletion is retried by the next run
	expired, err := e.Store.ExpiredUploads(ctx, time.Now())
	if err != nil {
		return err
	}
	for _, u := range expired {
		if err := e.Store.AbortUpload(ctx, u.OwnerID, u.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
	}
	for {
		batch, err := e.Store.PendingGarbage(ctx, 100)
		if err != nil || len(batch) == 0 {
			return err
		}
		progressed := false
		for _, g := range batch {
			prov, err := e.provider(ctx, g.DriveID)
			if errors.Is(err, store.ErrNotFound) { // account removed; nothing left to delete
				err = e.Store.GarbageDone(ctx, g)
				progressed = progressed || err == nil
				continue
			}
			if err == nil {
				err = prov.Delete(ctx, g.ObjectID)
			}
			if err != nil && !errors.Is(err, drive.ErrNotFound) {
				slog.WarnContext(ctx, "gc: delete failed, will retry", "drive", g.DriveID.Hex(), "class", drive.Class(err))
				_ = e.Store.RaiseNotice(ctx, "gc_failed", "warn", g.DriveID.Hex())
				continue
			}
			if err := e.Store.GarbageDone(ctx, g); err != nil {
				return err
			}
			progressed = true
		}
		if !progressed {
			return nil // everything left is failing; retry next run
		}
	}
}

// RunGC refreshes Drive quotas and collects garbage every interval until ctx ends.
func (e *Engine) RunGC(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		e.RefreshQuotas(ctx)
		if err := e.Collect(ctx); err != nil && ctx.Err() == nil {
			slog.ErrorContext(ctx, "gc run failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
