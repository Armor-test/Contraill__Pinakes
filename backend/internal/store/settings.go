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
	// PublicSharing enables share links; off by default (nothing is exposed).
	PublicSharing bool `bson:"publicSharing" json:"publicSharing"`
	// CredentialVault enables the optional, encrypted store of Google sign-in
	// details; off by default. Drive access never depends on it.
	CredentialVault bool `bson:"credentialVault" json:"credentialVault"`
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

// ErrWrongMasterKey means the DB was written with a different master key.
var ErrWrongMasterKey = errors.New("master key does not match the one this database was created with")

// EnsureKeyCheck stores the master key fingerprint on first start and
// afterwards refuses a different key, so data is never mixed across keys.
func (s *Store) EnsureKeyCheck(ctx context.Context, check string) error {
	_, err := s.DB.Collection("settings").UpdateOne(ctx,
		bson.M{"_id": settingsID, "keyCheck": bson.M{"$exists": false}},
		bson.M{"$set": bson.M{"keyCheck": check}}, options.UpdateOne().SetUpsert(true))
	if err != nil && !mongo.IsDuplicateKeyError(err) { // dup: doc exists with a keyCheck
		return err
	}
	var doc struct {
		KeyCheck string `bson:"keyCheck"`
	}
	if err := s.DB.Collection("settings").FindOne(ctx, bson.M{"_id": settingsID}).Decode(&doc); err != nil {
		return err
	}
	if doc.KeyCheck != check {
		return ErrWrongMasterKey
	}
	return nil
}
