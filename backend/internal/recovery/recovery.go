// Package recovery builds and restores the metadata bundle that, together with
// the Drive objects, is enough to rebuild a Pinakes server after losing it.
package recovery

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Contraill/Pinakes/backend/internal/keys"
	"github.com/Contraill/Pinakes/backend/internal/store"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// Format identifies bundles. Version 2 added the snapshot export, per-collection
// checksums and the migration list; version 1 bundles still restore.
const (
	Format  = "pinakes-recovery/v1"
	Version = 2
)

var (
	ErrNotEmpty    = errors.New("recovery: target already holds users, drives or files; restore only into a fresh installation")
	ErrBadBundle   = errors.New("recovery: not a Pinakes recovery bundle")
	ErrCorrupt     = errors.New("recovery: bundle content does not match its checksums")
	ErrNewer       = errors.New("recovery: the bundle was made by a newer Pinakes version; upgrade this installation first")
	ErrOtherBundle = errors.New("recovery: a restore of a different bundle was interrupted; finish it with that bundle, or start from an empty database")
	// ErrInterrupted is returned by CheckStartup while a restore is unfinished.
	ErrInterrupted = errors.New("recovery: a restore was interrupted; run `pinakes restore` again with the same bundle")
)

// Export returns the plaintext bundle (encrypt it before it leaves the server).
func Export(ctx context.Context, st *store.Store, master *keys.Master) ([]byte, error) {
	snap, err := st.ExportSnapshot(ctx)
	if err != nil {
		return nil, err
	}
	bundle := map[string]any{
		"format": Format, "version": Version, "createdAt": time.Now().UTC(),
		"masterKey": master.Export(), "keyCheck": master.Check(),
		"migrations": snap.Migrations, "checksums": snap.Checksums, "counts": snap.Counts,
	}
	for name, docs := range snap.Collections {
		bundle[name] = docs
	}
	return json.Marshal(bundle)
}

type header struct {
	Format     string            `json:"format"`
	Version    int               `json:"version"`
	CreatedAt  time.Time         `json:"createdAt"`
	MasterKey  string            `json:"masterKey"`
	KeyCheck   string            `json:"keyCheck"`
	Migrations []string          `json:"migrations"`
	Checksums  map[string]string `json:"checksums"`
}

// Plan is what a restore would do, from Check (a dry run).
type Plan struct {
	Version     int            `json:"version"`
	CreatedAt   time.Time      `json:"createdAt,omitzero"`
	Counts      map[string]int `json:"counts"`
	KeyCheck    string         `json:"keyCheck"`
	Resume      bool           `json:"resume"` // an interrupted restore of this bundle will be redone
	bundleHash  string
	master      *keys.Master
	collections map[string][]json.RawMessage
}

// Check validates a plaintext bundle against this version and the target
// database without writing anything.
func Check(ctx context.Context, st *store.Store, plain []byte) (*Plan, error) {
	var h header
	var fields map[string]json.RawMessage
	if json.Unmarshal(plain, &h) != nil || h.Format != Format || json.Unmarshal(plain, &fields) != nil {
		return nil, ErrBadBundle
	}
	master, err := keys.Parse(h.MasterKey)
	if err != nil || master.Check() != h.KeyCheck {
		return nil, ErrBadBundle
	}
	known := store.KnownMigrations()
	for _, m := range h.Migrations {
		if !known[m] {
			return nil, fmt.Errorf("%w (unknown migration %s)", ErrNewer, m)
		}
	}
	sum := sha256.Sum256(plain)
	p := &Plan{Version: max(h.Version, 1), CreatedAt: h.CreatedAt, Counts: map[string]int{}, KeyCheck: h.KeyCheck,
		bundleHash: hex.EncodeToString(sum[:]), master: master, collections: map[string][]json.RawMessage{}}
	for _, coll := range store.ExportedCollections {
		var docs []json.RawMessage
		if f, ok := fields[coll]; ok {
			if err := json.Unmarshal(f, &docs); err != nil {
				return nil, ErrBadBundle
			}
		}
		if want, ok := h.Checksums[coll]; ok && store.Checksum(docs) != want {
			return nil, fmt.Errorf("%w (%s)", ErrCorrupt, coll)
		}
		for _, raw := range docs { // parse now so a bad document fails the dry run, not the restore
			var d bson.D
			if err := bson.UnmarshalExtJSON(raw, false, &d); err != nil {
				return nil, fmt.Errorf("%w (%s: %v)", ErrBadBundle, coll, err)
			}
		}
		p.collections[coll], p.Counts[coll] = docs, len(docs)
	}

	marker, err := st.RestoreMarker(ctx)
	if err != nil {
		return nil, err
	}
	switch {
	case marker == p.bundleHash:
		p.Resume = true
	case marker != "":
		return nil, ErrOtherBundle
	default:
		for _, coll := range []string{"users", "drives", "entries"} {
			n, err := st.DB.Collection(coll).CountDocuments(ctx, bson.M{})
			if err != nil {
				return nil, err
			}
			if n > 0 {
				return nil, ErrNotEmpty
			}
		}
	}
	return p, nil
}

// afterCollection is a test hook that runs after each restored collection.
var afterCollection = func(string) error { return nil }

// Restore loads a plaintext bundle into an empty database and puts its master
// key into dataDir. If it is interrupted, the database is marked and the app
// refuses to start; running Restore again with the same bundle redoes it from
// the beginning. Sessions and in-flight uploads are not part of a bundle:
// users sign in again and reservations start from zero.
func Restore(ctx context.Context, st *store.Store, plain []byte, dataDir string) (map[string]int, error) {
	p, err := Check(ctx, st, plain)
	if err != nil {
		return nil, err
	}
	if err := st.SetRestoreMarker(ctx, p.bundleHash); err != nil {
		return nil, err
	}
	// Partial data from an interrupted attempt, or the settings and key check
	// a fresh install wrote for itself.
	if err := st.WipeExported(ctx); err != nil {
		return nil, err
	}
	if err := installKey(p.master, filepath.Join(dataDir, "master.key")); err != nil {
		return nil, err
	}
	counts := map[string]int{}
	for _, coll := range store.ExportedCollections {
		docs := make([]any, 0, len(p.collections[coll]))
		for _, raw := range p.collections[coll] {
			var d bson.D
			_ = bson.UnmarshalExtJSON(raw, false, &d) // validated by Check
			docs = append(docs, d)
		}
		if len(docs) > 0 {
			if _, err := st.DB.Collection(coll).InsertMany(ctx, docs); err != nil {
				return nil, fmt.Errorf("recovery: %s: %w", coll, err)
			}
			counts[coll] = len(docs)
		}
		if err := afterCollection(coll); err != nil {
			return nil, err
		}
	}
	// Nothing was in flight in the restored world.
	if _, err := st.DB.Collection("users").UpdateMany(ctx, bson.M{}, bson.M{"$set": bson.M{"reservedBytes": 0}}); err != nil {
		return nil, err
	}
	if _, err := st.ResetDriveReservations(ctx); err != nil {
		return nil, err
	}
	if err := st.ReapplyMigrations(ctx); err != nil { // the bundle may predate them
		return nil, err
	}
	if err := st.EnsureKeyCheck(ctx, p.master.Check()); err != nil {
		return nil, err
	}
	return counts, st.ClearRestoreMarker(ctx)
}

// CheckStartup refuses to serve a database whose restore did not finish.
func CheckStartup(ctx context.Context, st *store.Store) error {
	m, err := st.RestoreMarker(ctx)
	if err != nil {
		return err
	}
	if m != "" {
		return ErrInterrupted
	}
	return nil
}

// installKey puts the bundle's key in place. Restore only runs on a fresh
// installation, so a different existing key has encrypted nothing; it is
// moved aside (never deleted) rather than overwritten.
func installKey(master *keys.Master, path string) error {
	if b, err := os.ReadFile(path); err == nil {
		existing, err := keys.Parse(strings.TrimSpace(string(b)))
		if err == nil && existing.Check() == master.Check() {
			return nil
		}
		if err := os.Rename(path, fmt.Sprintf("%s.unused-%d", path, time.Now().Unix())); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(master.Export() + "\n"); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
