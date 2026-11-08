package store

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

var (
	ErrNameTaken      = errors.New("name already exists in folder")
	ErrFolderNotEmpty = errors.New("folder not empty")
)

type EntryKind string

const (
	KindFolder EntryKind = "folder"
	KindFile   EntryKind = "file"
)

// Entry is a file or folder. Every query filters by OwnerID, so guessing
// another user's entry ID always yields ErrNotFound.
type Entry struct {
	ID       bson.ObjectID  `bson:"_id" json:"id"`
	OwnerID  bson.ObjectID  `bson:"ownerId" json:"-"`
	ParentID *bson.ObjectID `bson:"parentId" json:"parentId"` // nil = root
	Name     string         `bson:"name" json:"name"`
	Kind     EntryKind      `bson:"kind" json:"kind"`
	Size     int64          `bson:"size" json:"size"`
	// ChildCount is bumped before a child is inserted, so deleting a folder
	// with DeleteOne({childCount: 0}) cannot race with a concurrent create.
	ChildCount int64     `bson:"childCount" json:"-"`
	CreatedAt  time.Time `bson:"createdAt" json:"createdAt"`
	Manifest   *Manifest `bson:"manifest,omitempty" json:"-"` // files only
	// Available is set in listings: false when a chunk sits on an account that
	// cannot be read right now (missing or needs sign-in). Never stored.
	Available *bool `bson:"-" json:"available,omitempty"`
}

func (s *Store) entries() *mongo.Collection { return s.DB.Collection("entries") }

func (s *Store) Entry(ctx context.Context, owner, id bson.ObjectID) (*Entry, error) {
	var e Entry
	err := s.entries().FindOne(ctx, bson.M{"_id": id, "ownerId": owner}).Decode(&e)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrNotFound
	}
	return &e, err
}

func (s *Store) CreateFolder(ctx context.Context, owner bson.ObjectID, parent *bson.ObjectID, name string) (*Entry, error) {
	if parent != nil {
		res, err := s.entries().UpdateOne(ctx, bson.M{"_id": *parent, "ownerId": owner, "kind": KindFolder},
			bson.M{"$inc": bson.M{"childCount": 1}})
		if err != nil {
			return nil, err
		}
		if res.MatchedCount == 0 {
			return nil, ErrNotFound
		}
	}
	e := &Entry{
		ID: bson.NewObjectID(), OwnerID: owner, ParentID: parent, Name: name,
		Kind: KindFolder, CreatedAt: time.Now().UTC().Truncate(time.Millisecond),
	}
	if _, err := s.entries().InsertOne(ctx, e); err != nil {
		if parent != nil {
			_, _ = s.entries().UpdateOne(context.WithoutCancel(ctx), bson.M{"_id": *parent}, bson.M{"$inc": bson.M{"childCount": -1}})
		}
		if mongo.IsDuplicateKeyError(err) {
			return nil, ErrNameTaken
		}
		return nil, err
	}
	return e, nil
}

// ListEntries lists a folder (nil = root). A parent the caller does not own is ErrNotFound.
func (s *Store) ListEntries(ctx context.Context, owner bson.ObjectID, parent *bson.ObjectID) ([]Entry, error) {
	if parent != nil {
		if _, err := s.Entry(ctx, owner, *parent); err != nil {
			return nil, err
		}
	}
	cur, err := s.entries().Find(ctx, bson.M{"ownerId": owner, "parentId": parent},
		options.Find().SetSort(bson.D{{Key: "kind", Value: -1}, {Key: "name", Value: 1}}))
	if err != nil {
		return nil, err
	}
	out := []Entry{}
	return out, cur.All(ctx, &out)
}

// DeleteEntry removes an empty folder, or tombstones a file.
func (s *Store) DeleteEntry(ctx context.Context, owner, id bson.ObjectID) error {
	e, err := s.Entry(ctx, owner, id)
	if err != nil {
		return err
	}
	if e.Kind == KindFile {
		return s.TombstoneFile(ctx, owner, id)
	}
	res, err := s.entries().DeleteOne(ctx, bson.M{"_id": id, "ownerId": owner, "childCount": 0})
	if err != nil {
		return err
	}
	if res.DeletedCount == 0 {
		return ErrFolderNotEmpty
	}
	if e.ParentID != nil {
		_, err = s.entries().UpdateOne(ctx, bson.M{"_id": *e.ParentID}, bson.M{"$inc": bson.M{"childCount": -1}})
	}
	return err
}
