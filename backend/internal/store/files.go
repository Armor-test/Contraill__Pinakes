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
	ErrUploadIncomplete = errors.New("upload has missing chunks")
	ErrChunkConflict    = errors.New("chunk already stored with different content")
)

// ChunkRef locates one encrypted chunk object.
type ChunkRef struct {
	Index    int           `bson:"index" json:"index"`
	DriveID  bson.ObjectID `bson:"driveId" json:"-"`
	ObjectID string        `bson:"objectId" json:"-"`
	Size     int64         `bson:"size" json:"-"`    // plaintext bytes
	EncSize  int64         `bson:"encSize" json:"-"` // bytes on Drive
	SHA256   string        `bson:"sha256" json:"-"`  // of the plaintext chunk
}

// Manifest describes how to rebuild a file. Version increases on every
// content change; Format is the chunk format version (format.Version).
type Manifest struct {
	Version int        `bson:"version"`
	Format  int        `bson:"format"`
	DEK     []byte     `bson:"dek"` // sealed with keys.PurposeDEK, bound to the file ID
	Chunks  []ChunkRef `bson:"chunks"`
}

type UploadStatus string

const UploadOpen UploadStatus = "OPEN"

// Upload is an in-progress file. Its ID becomes the file ID, which is bound
// into every chunk's AAD.
type Upload struct {
	ID         bson.ObjectID  `bson:"_id" json:"id"`
	OwnerID    bson.ObjectID  `bson:"ownerId" json:"-"`
	ParentID   *bson.ObjectID `bson:"parentId" json:"-"`
	Name       string         `bson:"name" json:"name"`
	Size       int64          `bson:"size" json:"size"`
	ChunkCount int            `bson:"chunkCount" json:"chunkCount"`
	Format     int            `bson:"format" json:"-"`
	DEK        []byte         `bson:"dek" json:"-"`
	Chunks     []ChunkRef     `bson:"chunks" json:"-"`
	Status     UploadStatus   `bson:"status" json:"status"`
	// IdemKey lets a client re-create the same upload (retry, page reload) and
	// get the open session back instead of a second one.
	IdemKey   string    `bson:"idemKey,omitempty" json:"-"`
	CreatedAt time.Time `bson:"createdAt" json:"createdAt"`
	ExpiresAt time.Time `bson:"expiresAt" json:"expiresAt"`
}

// Received lists stored chunk indexes, for clients resuming an upload.
func (u *Upload) Received() []int {
	out := make([]int, 0, len(u.Chunks))
	for _, c := range u.Chunks {
		out = append(out, c.Index)
	}
	return out
}

func (u *Upload) Chunk(index int) *ChunkRef {
	for i := range u.Chunks {
		if u.Chunks[i].Index == index {
			return &u.Chunks[i]
		}
	}
	return nil
}

func (s *Store) uploads() *mongo.Collection { return s.DB.Collection("uploads") }
func (s *Store) garbage() *mongo.Collection { return s.DB.Collection("garbage") }

func (s *Store) tx(ctx context.Context, fn func(ctx context.Context) error) error {
	sess, err := s.Client.StartSession()
	if err != nil {
		return err
	}
	defer sess.EndSession(ctx)
	_, err = sess.WithTransaction(ctx, func(ctx context.Context) (any, error) { return nil, fn(ctx) })
	return err
}

// CreateUpload reserves the owner's quota and opens the session atomically.
// A name already taken in the folder is refused now rather than after the
// whole file was sent. With an IdemKey that matches an open session of the
// same owner, that session is returned instead (resumed reports true).
func (s *Store) CreateUpload(ctx context.Context, u *Upload) (resumed *Upload, err error) {
	if u.IdemKey != "" {
		if prev, err := s.uploadByKey(ctx, u.OwnerID, u.IdemKey); err == nil {
			return prev, nil
		}
	}
	err = s.tx(ctx, func(ctx context.Context) error {
		n, err := s.entries().CountDocuments(ctx, bson.M{"ownerId": u.OwnerID, "parentId": u.ParentID, "name": u.Name})
		if err != nil {
			return err
		}
		if n > 0 {
			return ErrNameTaken
		}
		if err := s.ReserveQuota(ctx, u.OwnerID, u.Size); err != nil {
			return err
		}
		_, err = s.uploads().InsertOne(ctx, u)
		return err
	})
	if mongo.IsDuplicateKeyError(err) && u.IdemKey != "" { // a concurrent identical request won
		return s.uploadByKey(ctx, u.OwnerID, u.IdemKey)
	}
	return nil, err
}

func (s *Store) uploadByKey(ctx context.Context, owner bson.ObjectID, key string) (*Upload, error) {
	var u Upload
	err := s.uploads().FindOne(ctx, bson.M{"ownerId": owner, "idemKey": key}).Decode(&u)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrNotFound
	}
	return &u, err
}

// ObjectRef says what holds a Drive object: a file's chunk, an unfinished
// upload's chunk, or a pending deletion.
type ObjectRef struct {
	Kind   string        `bson:"kind" json:"kind"` // file | upload | garbage
	ID     bson.ObjectID `bson:"id" json:"id"`
	Name   string        `bson:"name" json:"name"`
	Index  int           `bson:"index" json:"index"`
	Object string        `bson:"objectId" json:"-"`
}

// DriveObjectRefs returns every reference to objects on the account, keyed
// by Drive object ID.
func (s *Store) DriveObjectRefs(ctx context.Context, driveID bson.ObjectID) (map[string]ObjectRef, error) {
	out := map[string]ObjectRef{}
	for _, src := range []struct{ coll, kind, field string }{
		{"entries", "file", "manifest.chunks"}, {"uploads", "upload", "chunks"},
	} {
		cur, err := s.DB.Collection(src.coll).Aggregate(ctx, bson.A{
			bson.M{"$match": bson.M{src.field + ".driveId": driveID}},
			bson.M{"$unwind": "$" + src.field},
			bson.M{"$match": bson.M{src.field + ".driveId": driveID}},
			bson.M{"$project": bson.M{"_id": 0, "kind": src.kind, "id": "$_id", "name": 1,
				"index": "$" + src.field + ".index", "objectId": "$" + src.field + ".objectId"}},
		})
		if err != nil {
			return nil, err
		}
		var refs []ObjectRef
		if err := cur.All(ctx, &refs); err != nil {
			return nil, err
		}
		for _, r := range refs {
			out[r.Object] = r
		}
	}
	cur, err := s.garbage().Find(ctx, bson.M{"driveId": driveID})
	if err != nil {
		return nil, err
	}
	var gs []Garbage
	if err := cur.All(ctx, &gs); err != nil {
		return nil, err
	}
	for _, g := range gs {
		if _, ok := out[g.ObjectID]; !ok {
			out[g.ObjectID] = ObjectRef{Kind: "garbage", ID: g.ID, Name: g.Reason, Object: g.ObjectID}
		}
	}
	return out, nil
}

func (s *Store) Upload(ctx context.Context, owner, id bson.ObjectID) (*Upload, error) {
	var u Upload
	err := s.uploads().FindOne(ctx, bson.M{"_id": id, "ownerId": owner}).Decode(&u)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrNotFound
	}
	return &u, err
}

// AddChunk records a stored chunk unless that index is already present
// (added=false: a concurrent or repeated upload won; the caller must clean up).
func (s *Store) AddChunk(ctx context.Context, uploadID bson.ObjectID, c ChunkRef) (added bool, err error) {
	err = s.tx(ctx, func(ctx context.Context) error {
		res, err := s.uploads().UpdateOne(ctx,
			bson.M{"_id": uploadID, "status": UploadOpen, "chunks.index": bson.M{"$ne": c.Index}},
			bson.M{"$push": bson.M{"chunks": c}})
		if err != nil {
			return err
		}
		added = res.ModifiedCount == 1
		if !added {
			return nil
		}
		return s.countDriveObject(ctx, c.DriveID, 1, c.EncSize)
	})
	return added, err
}

// CompleteUpload verifies every chunk is present and, in one transaction,
// creates the file entry with its manifest, turns the reservation into used
// quota and removes the session.
func (s *Store) CompleteUpload(ctx context.Context, owner, id bson.ObjectID) (*Entry, error) {
	var entry *Entry
	err := s.tx(ctx, func(ctx context.Context) error {
		u, err := s.Upload(ctx, owner, id)
		if err != nil {
			return err
		}
		if len(u.Chunks) != u.ChunkCount {
			return ErrUploadIncomplete
		}
		chunks := make([]ChunkRef, u.ChunkCount)
		for _, c := range u.Chunks {
			chunks[c.Index] = c
		}
		if u.ParentID != nil {
			res, err := s.entries().UpdateOne(ctx, bson.M{"_id": *u.ParentID, "ownerId": owner, "kind": KindFolder},
				bson.M{"$inc": bson.M{"childCount": 1}})
			if err != nil {
				return err
			}
			if res.MatchedCount == 0 {
				return ErrNotFound
			}
		}
		entry = &Entry{
			ID: u.ID, OwnerID: owner, ParentID: u.ParentID, Name: u.Name, Kind: KindFile, Size: u.Size,
			CreatedAt: time.Now().UTC().Truncate(time.Millisecond),
			Manifest:  &Manifest{Version: 1, Format: u.Format, DEK: u.DEK, Chunks: chunks},
		}
		if _, err := s.entries().InsertOne(ctx, entry); err != nil {
			if mongo.IsDuplicateKeyError(err) {
				return ErrNameTaken
			}
			return err
		}
		if err := s.CommitQuota(ctx, owner, u.Size); err != nil {
			return err
		}
		_, err = s.uploads().DeleteOne(ctx, bson.M{"_id": id})
		return err
	})
	return entry, err
}

// AbortUpload drops the session, releases its reservation and queues its
// chunks for deletion.
func (s *Store) AbortUpload(ctx context.Context, owner, id bson.ObjectID) error {
	return s.tx(ctx, func(ctx context.Context) error {
		u, err := s.Upload(ctx, owner, id)
		if err != nil {
			return err
		}
		if _, err := s.uploads().DeleteOne(ctx, bson.M{"_id": id}); err != nil {
			return err
		}
		if err := s.ReleaseQuota(ctx, owner, u.Size); err != nil {
			return err
		}
		return s.queueGarbage(ctx, u.Chunks, "upload aborted")
	})
}

// ExpiredUploads returns sessions past their deadline.
func (s *Store) ExpiredUploads(ctx context.Context, now time.Time) ([]Upload, error) {
	cur, err := s.uploads().Find(ctx, bson.M{"expiresAt": bson.M{"$lt": now}})
	if err != nil {
		return nil, err
	}
	out := []Upload{}
	return out, cur.All(ctx, &out)
}

// TombstoneFile removes a file from the owner's view, frees their quota and
// queues its chunks for deletion; the tombstone records that it was deleted.
func (s *Store) TombstoneFile(ctx context.Context, owner, id bson.ObjectID) error {
	return s.tx(ctx, func(ctx context.Context) error {
		e, err := s.Entry(ctx, owner, id)
		if err != nil {
			return err
		}
		if e.Kind != KindFile {
			return errors.ErrUnsupported
		}
		if _, err := s.entries().DeleteOne(ctx, bson.M{"_id": id, "ownerId": owner}); err != nil {
			return err
		}
		if _, err := s.DB.Collection("tombstones").InsertOne(ctx, bson.M{
			"_id": id, "ownerId": owner, "name": e.Name, "size": e.Size,
			"manifestVersion": e.Manifest.Version, "deletedAt": time.Now().UTC(),
		}); err != nil {
			return err
		}
		if e.ParentID != nil {
			if _, err := s.entries().UpdateOne(ctx, bson.M{"_id": *e.ParentID}, bson.M{"$inc": bson.M{"childCount": -1}}); err != nil {
				return err
			}
		}
		if _, err := s.users().UpdateOne(ctx, bson.M{"_id": owner}, bson.M{"$inc": bson.M{"usedBytes": -e.Size}}); err != nil {
			return err
		}
		if _, err := s.shares().UpdateMany(ctx, bson.M{"fileId": id}, bson.M{"$set": bson.M{"revoked": true}}); err != nil {
			return err
		}
		return s.queueGarbage(ctx, e.Manifest.Chunks, "file deleted")
	})
}

// Garbage is a Drive object that must be deleted.
type Garbage struct {
	ID       bson.ObjectID `bson:"_id"`
	DriveID  bson.ObjectID `bson:"driveId"`
	ObjectID string        `bson:"objectId"`
	EncSize  int64         `bson:"encSize"`
	Reason   string        `bson:"reason"`
	QueuedAt time.Time     `bson:"queuedAt"`
}

func (s *Store) queueGarbage(ctx context.Context, chunks []ChunkRef, reason string) error {
	if len(chunks) == 0 {
		return nil
	}
	docs := make([]Garbage, 0, len(chunks))
	for _, c := range chunks {
		docs = append(docs, Garbage{ID: bson.NewObjectID(), DriveID: c.DriveID, ObjectID: c.ObjectID,
			EncSize: c.EncSize, Reason: reason, QueuedAt: time.Now().UTC()})
	}
	_, err := s.garbage().InsertMany(ctx, docs)
	return err
}

// QueueOrphan records a Drive object that was uploaded but never referenced.
func (s *Store) QueueOrphan(ctx context.Context, driveID bson.ObjectID, objectID string, encSize int64) error {
	_, err := s.garbage().InsertOne(ctx, Garbage{ID: bson.NewObjectID(), DriveID: driveID, ObjectID: objectID,
		EncSize: -1, Reason: "orphan", QueuedAt: time.Now().UTC()})
	return err
}

func (s *Store) PendingGarbage(ctx context.Context, limit int64) ([]Garbage, error) {
	cur, err := s.garbage().Find(ctx, bson.M{}, options.Find().SetLimit(limit).SetSort(bson.M{"queuedAt": 1}))
	if err != nil {
		return nil, err
	}
	out := []Garbage{}
	return out, cur.All(ctx, &out)
}

// GarbageDone removes a deleted object from the queue and the account's counters.
// Orphans (EncSize < 0) were never counted.
func (s *Store) GarbageDone(ctx context.Context, g Garbage) error {
	return s.tx(ctx, func(ctx context.Context) error {
		res, err := s.garbage().DeleteOne(ctx, bson.M{"_id": g.ID})
		if err != nil || res.DeletedCount == 0 || g.EncSize < 0 {
			return err
		}
		return s.countDriveObject(ctx, g.DriveID, -1, -g.EncSize)
	})
}
