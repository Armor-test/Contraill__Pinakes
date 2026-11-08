package store

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

var ErrShareExhausted = errors.New("share download limit reached")

// Share is a public link to one file.
type Share struct {
	ID           bson.ObjectID `bson:"_id" json:"id"`
	Slug         string        `bson:"slug" json:"slug"`
	FileID       bson.ObjectID `bson:"fileId" json:"fileId"`
	OwnerID      bson.ObjectID `bson:"ownerId" json:"-"`
	FileName     string        `bson:"fileName" json:"fileName"`
	PasswordHash string        `bson:"passwordHash,omitempty" json:"-"`
	HasPassword  bool          `bson:"-" json:"hasPassword"`
	ExpiresAt    *time.Time    `bson:"expiresAt" json:"expiresAt"`
	MaxDownloads int64         `bson:"maxDownloads" json:"maxDownloads"` // 0 = unlimited
	Downloads    int64         `bson:"downloads" json:"downloads"`
	Revoked      bool          `bson:"revoked" json:"-"`
	CreatedAt    time.Time     `bson:"createdAt" json:"createdAt"`
}

func (s *Store) shares() *mongo.Collection { return s.DB.Collection("shares") }

func (s *Store) CreateShare(ctx context.Context, sh *Share) error {
	_, err := s.shares().InsertOne(ctx, sh)
	if mongo.IsDuplicateKeyError(err) {
		return ErrNameTaken // slug collision; caller retries with a new slug
	}
	return err
}

func (s *Store) ListShares(ctx context.Context, owner bson.ObjectID) ([]Share, error) {
	cur, err := s.shares().Find(ctx, bson.M{"ownerId": owner, "revoked": false}, options.Find().SetSort(bson.M{"createdAt": -1}))
	if err != nil {
		return nil, err
	}
	out := []Share{}
	if err := cur.All(ctx, &out); err != nil {
		return nil, err
	}
	for i := range out {
		out[i].HasPassword = out[i].PasswordHash != ""
	}
	return out, nil
}

func (s *Store) RevokeShare(ctx context.Context, owner, id bson.ObjectID) error {
	res, err := s.shares().UpdateOne(ctx, bson.M{"_id": id, "ownerId": owner, "revoked": false}, bson.M{"$set": bson.M{"revoked": true}})
	if err != nil {
		return err
	}
	if res.MatchedCount == 0 {
		return ErrNotFound
	}
	return nil
}

// LiveShare returns a share that is neither revoked nor expired.
func (s *Store) LiveShare(ctx context.Context, slug string, now time.Time) (*Share, error) {
	var sh Share
	err := s.shares().FindOne(ctx, bson.M{"slug": slug, "revoked": false,
		"$or": bson.A{bson.M{"expiresAt": nil}, bson.M{"expiresAt": bson.M{"$gt": now}}}}).Decode(&sh)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrNotFound
	}
	sh.HasPassword = sh.PasswordHash != ""
	return &sh, err
}

// CountShareDownload atomically consumes one download, so concurrent requests
// can never exceed MaxDownloads.
func (s *Store) CountShareDownload(ctx context.Context, id bson.ObjectID) error {
	res, err := s.shares().UpdateOne(ctx, bson.M{"_id": id, "revoked": false, "$or": bson.A{
		bson.M{"maxDownloads": 0},
		bson.M{"$expr": bson.M{"$lt": bson.A{"$downloads", "$maxDownloads"}}},
	}}, bson.M{"$inc": bson.M{"downloads": 1}})
	if err != nil {
		return err
	}
	if res.ModifiedCount == 0 {
		return ErrShareExhausted
	}
	return nil
}
