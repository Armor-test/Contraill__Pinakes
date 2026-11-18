package storage

import (
	"context"
	"regexp"
	"time"

	"github.com/Contraill/Pinakes/backend/internal/drive"
	"github.com/Contraill/Pinakes/backend/internal/store"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// chunkName matches the names PutChunk gives Drive objects (<upload ID>-<index>.pnk).
// Only such objects are ever deleted as orphans; anything else in the folder is
// reported as foreign and left alone.
var chunkName = regexp.MustCompile(`^[0-9a-f]{24}-[0-9]{6}\.pnk$`)

// OrphanGrace protects objects that may belong to an upload in progress (the
// object exists on Drive a moment before the database records it).
const OrphanGrace = 24 * time.Hour

const reportLimit = 200 // listed items per category; counts are always complete

// Reconciliation compares an account's Pinakes folder with the database.
type Reconciliation struct {
	CheckedAt    time.Time         `json:"checkedAt"`
	Listed       int               `json:"listed"`
	Referenced   int               `json:"referenced"` // objects in use by files or unfinished uploads
	Queued       int               `json:"queued"`     // already waiting for deletion
	Missing      []store.ObjectRef `json:"missing"`    // in use but not on Drive: data loss
	MissingCount int               `json:"missingCount"`
	Orphans      []drive.Object    `json:"orphans"` // Pinakes chunks nothing refers to
	OrphanCount  int               `json:"orphanCount"`
	OrphanBytes  int64             `json:"orphanBytes"`
	Deletable    int               `json:"deletable"` // orphans older than the grace period
	DeletableIDs []string          `json:"-"`
	ForeignCount int               `json:"foreignCount"` // other files in the folder, never touched
	GraceHours   int               `json:"graceHours"`
}

// Reconcile lists the account's folder and classifies every object. It
// changes nothing.
func (e *Engine) Reconcile(ctx context.Context, driveID bson.ObjectID) (*Reconciliation, error) {
	prov, err := e.provider(ctx, driveID)
	if err != nil {
		return nil, err
	}
	// References first: an object recorded after this point is young and
	// therefore protected by the grace period.
	refs, err := e.Store.DriveObjectRefs(ctx, driveID)
	if err != nil {
		return nil, err
	}
	objs, err := prov.List(ctx)
	e.noteResult(ctx, driveID, err)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	r := &Reconciliation{CheckedAt: now.UTC(), Listed: len(objs), Missing: []store.ObjectRef{}, Orphans: []drive.Object{}, GraceHours: int(OrphanGrace.Hours())}
	present := make(map[string]bool, len(objs))
	for _, o := range objs {
		present[o.ID] = true
		ref, ok := refs[o.ID]
		switch {
		case ok && ref.Kind == "garbage":
			r.Queued++
		case ok:
			r.Referenced++
		case !chunkName.MatchString(o.Name):
			r.ForeignCount++
		default:
			r.OrphanCount++
			r.OrphanBytes += o.Size
			if len(r.Orphans) < reportLimit {
				r.Orphans = append(r.Orphans, o)
			}
			if now.Sub(o.Created) >= OrphanGrace {
				r.Deletable++
				r.DeletableIDs = append(r.DeletableIDs, o.ID)
			}
		}
	}
	for id, ref := range refs {
		if ref.Kind != "garbage" && !present[id] {
			r.MissingCount++
			if len(r.Missing) < reportLimit {
				r.Missing = append(r.Missing, ref)
			}
		}
	}
	return r, nil
}

// QueueOrphans reconciles again and queues the deletable orphans for the
// garbage collector. It returns how many were queued.
func (e *Engine) QueueOrphans(ctx context.Context, driveID bson.ObjectID) (int, error) {
	r, err := e.Reconcile(ctx, driveID)
	if err != nil {
		return 0, err
	}
	for i, id := range r.DeletableIDs {
		if err := e.Store.QueueOrphan(ctx, driveID, id, -1); err != nil {
			return i, err
		}
	}
	return len(r.DeletableIDs), nil
}
