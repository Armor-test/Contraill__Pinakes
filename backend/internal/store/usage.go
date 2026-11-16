package store

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// Daily Drive egress (bytes downloaded from Google), kept in the database so
// restarts don't reset the budget. Documents expire after a week.

func (s *Store) Egress(ctx context.Context, day string) (int64, error) {
	var doc struct {
		Bytes int64 `bson:"bytes"`
	}
	err := s.DB.Collection("usage").FindOne(ctx, bson.M{"_id": "egress-" + day}).Decode(&doc)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return 0, nil
	}
	return doc.Bytes, err
}

func (s *Store) AddEgress(ctx context.Context, day string, n int64) error {
	_, err := s.DB.Collection("usage").UpdateOne(ctx, bson.M{"_id": "egress-" + day},
		bson.M{"$inc": bson.M{"bytes": n}, "$setOnInsert": bson.M{"expireAt": time.Now().Add(8 * 24 * time.Hour)}},
		options.UpdateOne().SetUpsert(true))
	return err
}
