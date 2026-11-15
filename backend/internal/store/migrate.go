package store

import (
	"context"
	"fmt"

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
	{"2026-11-15-owner-unlimited-quota", func(ctx context.Context, s *Store) error {
		_, err := s.users().UpdateMany(ctx, bson.M{"role": RoleOwner, "quotaBytes": bson.M{"$gte": 0}},
			bson.M{"$set": bson.M{"quotaBytes": UnlimitedQuota}})
		return err
	}},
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
