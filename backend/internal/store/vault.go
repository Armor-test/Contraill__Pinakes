package store

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// Saved Google sign-in details for a Drive account. Sealed holds the
// encrypted JSON (keys.PurposeVault, bound to the drive ID); plaintext never
// reaches the DB. The collection is deliberately left out of metadata exports.

func (s *Store) vault() *mongo.Collection { return s.DB.Collection("drive_credentials") }

func (s *Store) SetDriveCredentials(ctx context.Context, driveID bson.ObjectID, sealed []byte) error {
	if _, err := s.Drive(ctx, driveID); err != nil {
		return err
	}
	_, err := s.vault().UpdateOne(ctx, bson.M{"_id": driveID},
		bson.M{"$set": bson.M{"sealed": sealed, "updatedAt": time.Now().UTC()}}, options.UpdateOne().SetUpsert(true))
	return err
}

func (s *Store) DriveCredentials(ctx context.Context, driveID bson.ObjectID) ([]byte, error) {
	var doc struct {
		Sealed []byte `bson:"sealed"`
	}
	err := s.vault().FindOne(ctx, bson.M{"_id": driveID}).Decode(&doc)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrNotFound
	}
	return doc.Sealed, err
}

func (s *Store) DeleteDriveCredentials(ctx context.Context, driveID bson.ObjectID) error {
	_, err := s.vault().DeleteOne(ctx, bson.M{"_id": driveID})
	return err
}

func (s *Store) DrivesWithCredentials(ctx context.Context) (map[bson.ObjectID]bool, error) {
	cur, err := s.vault().Find(ctx, bson.M{}, options.Find().SetProjection(bson.M{"_id": 1}))
	if err != nil {
		return nil, err
	}
	var docs []struct {
		ID bson.ObjectID `bson:"_id"`
	}
	if err := cur.All(ctx, &docs); err != nil {
		return nil, err
	}
	out := map[bson.ObjectID]bool{}
	for _, d := range docs {
		out[d.ID] = true
	}
	return out, nil
}
