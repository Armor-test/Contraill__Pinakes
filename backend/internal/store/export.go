package store

import (
	"context"
	"encoding/json"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// ExportMetadata dumps the collections needed to rebuild the file index as
// relaxed MongoDB Extended JSON (lossless, restorable with UnmarshalExtJSON).
// Upload sessions are transient and left out.
func (s *Store) ExportMetadata(ctx context.Context) (map[string]any, error) {
	out := map[string]any{}
	for _, name := range []string{"settings", "users", "drives", "entries", "tombstones", "garbage"} {
		cur, err := s.DB.Collection(name).Find(ctx, bson.M{})
		if err != nil {
			return nil, err
		}
		docs := []json.RawMessage{}
		for cur.Next(ctx) {
			b, err := bson.MarshalExtJSON(cur.Current, false, false)
			if err != nil {
				cur.Close(ctx)
				return nil, err
			}
			docs = append(docs, b)
		}
		if err := cur.Err(); err != nil {
			return nil, err
		}
		out[name] = docs
	}
	return out, nil
}
