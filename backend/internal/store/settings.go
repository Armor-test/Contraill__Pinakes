package store

import (
	"context"
	"errors"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

type Settings struct {
	RegistrationOpen bool `bson:"registrationOpen" json:"registrationOpen"`
}

const settingsID = "instance"

// GetSettings returns stored settings; a missing document means defaults
// (registration closed).
func (s *Store) GetSettings(ctx context.Context) (Settings, error) {
	var st Settings
	err := s.DB.Collection("settings").FindOne(ctx, bson.M{"_id": settingsID}).Decode(&st)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return Settings{}, nil
	}
	return st, err
}

func (s *Store) SaveSettings(ctx context.Context, st Settings) error {
	_, err := s.DB.Collection("settings").UpdateOne(ctx, bson.M{"_id": settingsID},
		bson.M{"$set": st}, options.UpdateOne().SetUpsert(true))
	return err
}
