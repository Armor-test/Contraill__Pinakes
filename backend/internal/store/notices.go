package store

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// Notice is a persisted event for the Owner dashboard (upload blocked,
// rebalance or garbage-collection failures, recovery problems). Conditions
// that can be read from current state (an account needing reauthorization,
// capacity) are computed live instead and never stored.
type Notice struct {
	ID        bson.ObjectID `bson:"_id" json:"id"`
	Kind      string        `bson:"kind" json:"kind"`
	Level     string        `bson:"level" json:"level"` // info | warn | danger
	Subject   string        `bson:"subject,omitempty" json:"subject,omitempty"`
	Count     int64         `bson:"count" json:"count"`
	FirstAt   time.Time     `bson:"firstAt" json:"firstAt"`
	LastAt    time.Time     `bson:"lastAt" json:"lastAt"`
	Dismissed bool          `bson:"dismissed" json:"-"`
}

func (s *Store) notices() *mongo.Collection { return s.DB.Collection("notices") }

// RaiseNotice records an occurrence; repeats of an open notice with the same
// kind and subject only bump its count, so a failing loop cannot flood the
// dashboard.
func (s *Store) RaiseNotice(ctx context.Context, kind, level, subject string) error {
	now := time.Now().UTC()
	_, err := s.notices().UpdateOne(ctx, bson.M{"kind": kind, "subject": subject, "dismissed": false},
		bson.M{"$inc": bson.M{"count": 1}, "$set": bson.M{"lastAt": now, "level": level},
			"$setOnInsert": bson.M{"_id": bson.NewObjectID(), "firstAt": now}},
		options.UpdateOne().SetUpsert(true))
	return err
}

func (s *Store) OpenNotices(ctx context.Context) ([]Notice, error) {
	cur, err := s.notices().Find(ctx, bson.M{"dismissed": false}, options.Find().SetSort(bson.M{"lastAt": -1}).SetLimit(100))
	if err != nil {
		return nil, err
	}
	out := []Notice{}
	return out, cur.All(ctx, &out)
}

func (s *Store) DismissNotice(ctx context.Context, id bson.ObjectID) error {
	_, err := s.notices().UpdateOne(ctx, bson.M{"_id": id}, bson.M{"$set": bson.M{"dismissed": true}})
	return err
}

// AffectedFile is a file with at least one chunk on a given account.
type AffectedFile struct {
	ID    bson.ObjectID `bson:"_id" json:"id"`
	Name  string        `bson:"name" json:"name"`
	Size  int64         `bson:"size" json:"size"`
	Owner string        `bson:"owner" json:"owner"`
}

// FilesOnDrive lists (up to limit) files with chunks on the account, the total
// count, and how many unfinished uploads have chunks there.
func (s *Store) FilesOnDrive(ctx context.Context, driveID bson.ObjectID, limit int64) ([]AffectedFile, int64, int64, error) {
	filter := bson.M{"manifest.chunks.driveId": driveID}
	total, err := s.entries().CountDocuments(ctx, filter)
	if err != nil {
		return nil, 0, 0, err
	}
	cur, err := s.entries().Aggregate(ctx, bson.A{
		bson.M{"$match": filter},
		bson.M{"$sort": bson.M{"name": 1}},
		bson.M{"$limit": limit},
		bson.M{"$lookup": bson.M{"from": "users", "localField": "ownerId", "foreignField": "_id", "as": "u"}},
		bson.M{"$project": bson.M{"name": 1, "size": 1, "owner": bson.M{"$first": "$u.username"}}},
	})
	if err != nil {
		return nil, 0, 0, err
	}
	files := []AffectedFile{}
	if err := cur.All(ctx, &files); err != nil {
		return nil, 0, 0, err
	}
	uploads, err := s.uploads().CountDocuments(ctx, bson.M{"chunks.driveId": driveID})
	return files, total, uploads, err
}
