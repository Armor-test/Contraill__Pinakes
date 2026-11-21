package store

import (
	"context"
	"fmt"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// migration is a forward-only, idempotent data change. Applied IDs are
// recorded in the settings document, so each runs once; migrations must also
// be harmless if re-run after a crash between applying and recording.
type migration struct {
	id  string
	run func(ctx context.Context, s *Store) error
}

var migrations = []migration{
	{"2026-11-15-drive-state-split", func(ctx context.Context, s *Store) error {
		// One combined status became separate auth and storage states.
		for old, to := range map[string][2]string{
			"ACTIVE": {string(AuthOK), string(StorageActive)}, "FULL": {string(AuthOK), string(StorageFull)},
			"AUTH_REQUIRED": {string(AuthRequired), string(StorageActive)}, "DISABLED": {string(AuthOK), string(StorageDisabled)},
		} {
			if _, err := s.drives().UpdateMany(ctx, bson.M{"status": old},
				bson.M{"$set": bson.M{"auth": to[0], "storage": to[1]}, "$unset": bson.M{"status": ""}}); err != nil {
				return err
			}
		}
		if _, err := s.drives().UpdateMany(ctx, bson.M{"auth": bson.M{"$exists": false}}, bson.M{"$set": bson.M{"auth": AuthOK}}); err != nil {
			return err
		}
		_, err := s.drives().UpdateMany(ctx, bson.M{"storage": bson.M{"$exists": false}}, bson.M{"$set": bson.M{"storage": StorageActive}})
		return err
	}},
	{"2026-11-15-owner-unlimited-quota", func(ctx context.Context, s *Store) error {
		_, err := s.users().UpdateMany(ctx, bson.M{"role": RoleOwner, "quotaBytes": bson.M{"$gte": 0}},
			bson.M{"$set": bson.M{"quotaBytes": UnlimitedQuota}})
		return err
	}},
	{"2026-11-21-drop-user-email", func(ctx context.Context, s *Store) error {
		// Accounts no longer have an email address; don't keep the old ones.
		if _, err := s.users().UpdateMany(ctx, bson.M{"email": bson.M{"$exists": true}}, bson.M{"$unset": bson.M{"email": ""}}); err != nil {
			return err
		}
		if err := s.users().Indexes().DropOne(ctx, "email_unique"); err != nil && !strings.Contains(err.Error(), "not found") {
			return err
		}
		return nil
	}},
	{"2026-11-17-vault-opt-in", func(ctx context.Context, s *Store) error {
		// The vault became opt-in; installations already using it keep it on.
		n, err := s.vault().CountDocuments(ctx, bson.M{})
		if err != nil || n == 0 {
			return err
		}
		_, err = s.DB.Collection("settings").UpdateOne(ctx, bson.M{"_id": settingsID, "credentialVault": bson.M{"$exists": false}},
			bson.M{"$set": bson.M{"credentialVault": true}})
		return err
	}},
}

// ReapplyMigrations runs every migration again (they are idempotent). Restore
// uses it: a bundle from an older version brings data in its old shape.
func (s *Store) ReapplyMigrations(ctx context.Context) error {
	if _, err := s.DB.Collection("settings").UpdateOne(ctx, bson.M{"_id": settingsID},
		bson.M{"$set": bson.M{"migrations": bson.A{}}}, options.UpdateOne().SetUpsert(true)); err != nil {
		return err
	}
	return s.migrate(ctx)
}

func (s *Store) migrate(ctx context.Context) error {
	var doc struct {
		Applied []string `bson:"migrations"`
	}
	_ = s.DB.Collection("settings").FindOne(ctx, bson.M{"_id": settingsID}).Decode(&doc) // missing doc: none applied
	done := map[string]bool{}
	for _, id := range doc.Applied {
		done[id] = true
	}
	for _, m := range migrations {
		if done[m.id] {
			continue
		}
		if err := m.run(ctx, s); err != nil {
			return fmt.Errorf("%s: %w", m.id, err)
		}
		if _, err := s.DB.Collection("settings").UpdateOne(ctx, bson.M{"_id": settingsID},
			bson.M{"$addToSet": bson.M{"migrations": m.id}}, options.UpdateOne().SetUpsert(true)); err != nil {
			return err
		}
	}
	return nil
}
