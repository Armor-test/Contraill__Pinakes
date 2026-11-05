// Package storage turns plaintext uploads into verified, encrypted chunk
// objects on Drive accounts and back. It owns upload sessions, manifests and
// garbage collection; HTTP, auth and account selection live elsewhere.
package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"regexp"
	"time"

	"github.com/Contraill/Pinakes/backend/internal/drive"
	"github.com/Contraill/Pinakes/backend/internal/format"
	"github.com/Contraill/Pinakes/backend/internal/keys"
	"github.com/Contraill/Pinakes/backend/internal/store"
	"go.mongodb.org/mongo-driver/v2/bson"
)

var (
	ErrNoDrive     = errors.New("no active drive account")
	ErrChunkSize   = errors.New("chunk length does not match the upload layout")
	ErrChecksum    = errors.New("chunk checksum mismatch")
	ErrBadChecksum = errors.New("X-Chunk-SHA256 must be 64 lowercase hex characters")
)

const UploadTTL = 24 * time.Hour

var errUploadStopped = errors.New("drive upload stopped reading")

// Providers resolves Drive accounts to clients.
type Providers interface {
	// Pick chooses the account for a new chunk object of encSize bytes.
	Pick(ctx context.Context, encSize int64) (bson.ObjectID, drive.Provider, error)
	Get(ctx context.Context, driveID bson.ObjectID) (drive.Provider, error)
}

type Engine struct {
	Store  *store.Store
	Keys   *keys.Master
	Drives Providers
}

func chunkCount(size int64) int {
	return int((size + format.ChunkSize - 1) / format.ChunkSize)
}

func chunkLen(size int64, index int) int64 {
	return min(format.ChunkSize, size-int64(index)*format.ChunkSize)
}

func (e *Engine) CreateUpload(ctx context.Context, owner bson.ObjectID, parent *bson.ObjectID, name string, size int64) (*store.Upload, error) {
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
		Chunks: []store.ChunkRef{}, Status: store.UploadOpen, CreatedAt: now, ExpiresAt: now.Add(UploadTTL),
	}
	return u, e.Store.CreateUpload(ctx, u)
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
	driveID, prov, err := e.Drives.Pick(ctx, encSize)
	if err != nil {
		return err
	}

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
		if errors.Is(upErr, drive.ErrAuth) {
			_ = e.Store.SetDriveStatus(context.WithoutCancel(ctx), driveID, store.DriveAuthRequired)
		}
		return upErr
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != wantSHA {
		e.discard(ctx, driveID, prov, objID)
		return ErrChecksum
	}

	added, err := e.Store.AddChunk(ctx, uploadID, store.ChunkRef{
		Index: index, DriveID: driveID, ObjectID: objID, Size: length, EncSize: encSize, SHA256: wantSHA,
	})
	if err != nil || !added {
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

// Download writes the file's plaintext to w, verifying every chunk. On error,
// already verified bytes may have been written; callers must abort the response.
func (e *Engine) Download(ctx context.Context, f *store.Entry, w io.Writer) error {
	if f.Kind != store.KindFile || f.Manifest == nil {
		return store.ErrNotFound
	}
	dek, err := e.Keys.Open(keys.PurposeDEK, f.ID.Hex(), f.Manifest.DEK)
	if err != nil {
		return err
	}
	for _, c := range f.Manifest.Chunks {
		prov, err := e.Drives.Get(ctx, c.DriveID)
		if err != nil {
			return fmt.Errorf("chunk %d: %w", c.Index, err)
		}
		rc, err := prov.Download(ctx, c.ObjectID)
		if err != nil {
			return fmt.Errorf("chunk %d: %w", c.Index, err)
		}
		h := sha256.New()
		err = format.DecryptChunk(io.MultiWriter(w, h), rc, dek, f.ID, uint32(c.Index))
		rc.Close()
		if err != nil {
			return fmt.Errorf("chunk %d: %w", c.Index, err)
		}
		if hex.EncodeToString(h.Sum(nil)) != c.SHA256 {
			return fmt.Errorf("chunk %d: %w", c.Index, ErrChecksum)
		}
	}
	return nil
}

// Collect aborts expired uploads and deletes queued Drive objects. Every step
// is idempotent, so a crash at any point is repaired by the next run.
func (e *Engine) Collect(ctx context.Context) error {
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
			prov, err := e.Drives.Get(ctx, g.DriveID)
			if errors.Is(err, store.ErrNotFound) { // account removed; nothing left to delete
				err = e.Store.GarbageDone(ctx, g)
				progressed = progressed || err == nil
				continue
			}
			if err == nil {
				err = prov.Delete(ctx, g.ObjectID)
			}
			if err != nil && !errors.Is(err, drive.ErrNotFound) {
				slog.WarnContext(ctx, "gc: delete failed, will retry", "drive", g.DriveID.Hex(), "object", g.ObjectID, "error", err)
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

// RunGC collects garbage every interval until ctx ends.
func (e *Engine) RunGC(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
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
