package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// ExportedCollections are part of a recovery bundle. The credential vault is
// included still sealed with the master key (the bundle adds its own
// passphrase encryption). Sessions, uploads in progress, share links and the
// audit log are not.
var ExportedCollections = []string{"settings", "users", "drives", "entries", "tombstones", "garbage", "drive_credentials"}

// Snapshot is a consistent copy of the exported collections as relaxed
// MongoDB Extended JSON (lossless, restorable with UnmarshalExtJSON).
type Snapshot struct {
	Collections map[string][]json.RawMessage
	Checksums   map[string]string // SHA-256 of each collection's documents, see Checksum
	Counts      map[string]int
	Migrations  []string // applied at the time of the snapshot
}

// Checksum hashes a collection's documents in order.
func Checksum(docs []json.RawMessage) string {
	h := sha256.New()
	for _, d := range docs {
		h.Write(d)
		h.Write([]byte{'\n'})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// ExportSnapshot reads every exported collection at one point in time
// (snapshot read concern), so a file completed during the export is either
// fully in the bundle, quota included, or not at all. MongoDB keeps snapshot
// history for 5 minutes by default, which bounds the export's duration.
func (s *Store) ExportSnapshot(ctx context.Context) (*Snapshot, error) {
	sess, err := s.Client.StartSession(options.Session().SetSnapshot(true))
	if err != nil {
		return nil, err
	}
	defer sess.EndSession(ctx)
	sctx := mongo.NewSessionContext(ctx, sess)
	snap := &Snapshot{Collections: map[string][]json.RawMessage{}, Checksums: map[string]string{}, Counts: map[string]int{}}
	for _, name := range ExportedCollections {
		cur, err := s.DB.Collection(name).Find(sctx, bson.M{}, options.Find().SetSort(bson.M{"_id": 1}))
		if err != nil {
			return nil, err
		}
		docs := []json.RawMessage{}
		for cur.Next(sctx) {
			b, err := bson.MarshalExtJSON(cur.Current, false, false)
			if err != nil {
				cur.Close(sctx)
				return nil, err
			}
			docs = append(docs, b)
		}
		if err := cur.Err(); err != nil {
			return nil, err
		}
		snap.Collections[name], snap.Checksums[name], snap.Counts[name] = docs, Checksum(docs), len(docs)
		if name == "settings" {
			for _, d := range docs {
				var st struct {
					ID         string   `json:"_id"`
					Migrations []string `json:"migrations"`
				}
				if json.Unmarshal(d, &st) == nil && st.ID == settingsID {
					snap.Migrations = st.Migrations
				}
			}
		}
	}
	return snap, nil
}

// KnownMigrations lists every migration this version can apply; a bundle that
// recorded others comes from a newer version.
func KnownMigrations() map[string]bool {
	out := map[string]bool{}
	for _, m := range migrations {
		out[m.id] = true
	}
	return out
}

// Restore marker: written before a restore touches the database and removed
// when it finished, so an interrupted restore is detected and can be retried.
// It lives outside the exported collections.

type restoreMarker struct {
	ID        string    `bson:"_id"`
	Bundle    string    `bson:"bundle"` // SHA-256 of the plaintext bundle
	StartedAt time.Time `bson:"startedAt"`
}

func (s *Store) restoreState() *mongo.Collection { return s.DB.Collection("restore_state") }

// RestoreMarker returns the bundle hash of an interrupted restore, or "".
func (s *Store) RestoreMarker(ctx context.Context) (string, error) {
	var m restoreMarker
	err := s.restoreState().FindOne(ctx, bson.M{"_id": "restore"}).Decode(&m)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return "", nil
	}
	return m.Bundle, err
}

func (s *Store) SetRestoreMarker(ctx context.Context, bundle string) error {
	_, err := s.restoreState().UpdateOne(ctx, bson.M{"_id": "restore"},
		bson.M{"$set": bson.M{"bundle": bundle, "startedAt": time.Now().UTC()}}, options.UpdateOne().SetUpsert(true))
	return err
}

func (s *Store) ClearRestoreMarker(ctx context.Context) error {
	_, err := s.restoreState().DeleteOne(ctx, bson.M{"_id": "restore"})
	return err
}

// WipeExported empties the exported collections (an interrupted restore's
// partial data). Indexes stay.
func (s *Store) WipeExported(ctx context.Context) error {
	for _, name := range ExportedCollections {
		if _, err := s.DB.Collection(name).DeleteMany(ctx, bson.M{}); err != nil {
			return err
		}
	}
	return nil
}
