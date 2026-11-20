package store

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// Background jobs that move chunks between accounts. At most one is active
// (running or paused); all progress is stored, so a restart continues it.

const (
	JobDrain     = "drain"
	JobRebalance = "rebalance"

	JobRunning   = "RUNNING"
	JobPaused    = "PAUSED"
	JobDone      = "DONE"
	JobCancelled = "CANCELLED"
)

var ErrJobActive = errors.New("another storage job is active")

type JobFailure struct {
	FileID bson.ObjectID `bson:"fileId" json:"fileId"`
	Name   string        `bson:"name" json:"name"`
	Index  int           `bson:"index" json:"index"`
	Error  string        `bson:"error" json:"error"`
}

type Job struct {
	ID      bson.ObjectID  `bson:"_id" json:"id"`
	Kind    string         `bson:"kind" json:"kind"`
	DriveID *bson.ObjectID `bson:"driveId,omitempty" json:"driveId,omitempty"` // drain source
	// Plan is the bytes to move off each account (rebalance); Done tracks them.
	Plan   map[string]int64 `bson:"plan,omitempty" json:"plan,omitempty"`
	Done   map[string]int64 `bson:"done,omitempty" json:"done,omitempty"`
	State  string           `bson:"state" json:"state"`
	Active bool             `bson:"active,omitempty" json:"-"` // unique while running or paused
	// Scan state per source account: last file fully handled in this pass,
	// chunks moved in this pass, and unfinished uploads on the source when it began.
	Cursors          map[string]bson.ObjectID `bson:"cursors,omitempty" json:"-"`
	PassMoved        int64                    `bson:"passMoved" json:"-"`
	PassStartUploads int64                    `bson:"passStartUploads" json:"-"`
	Total            int64                    `bson:"total" json:"total"` // chunks to move, estimated at start
	Moved            int64                    `bson:"moved" json:"moved"`
	MovedBytes       int64                    `bson:"movedBytes" json:"movedBytes"`
	Failures         []JobFailure             `bson:"failures" json:"failures"`
	Waiting          string                   `bson:"waiting,omitempty" json:"waiting,omitempty"` // why it is not progressing right now
	CreatedAt        time.Time                `bson:"createdAt" json:"createdAt"`
	UpdatedAt        time.Time                `bson:"updatedAt" json:"updatedAt"`
	FinishedAt       time.Time                `bson:"finishedAt,omitempty" json:"finishedAt,omitzero"`
}

func (s *Store) jobs() *mongo.Collection { return s.DB.Collection("jobs") }

func (s *Store) CreateJob(ctx context.Context, j *Job) error {
	now := time.Now().UTC()
	j.ID, j.State, j.Active, j.CreatedAt, j.UpdatedAt = bson.NewObjectID(), JobRunning, true, now, now
	if j.Failures == nil {
		j.Failures = []JobFailure{}
	}
	_, err := s.jobs().InsertOne(ctx, j)
	if mongo.IsDuplicateKeyError(err) {
		return ErrJobActive
	}
	return err
}

// ActiveJob returns the running or paused job, or ErrNotFound.
func (s *Store) ActiveJob(ctx context.Context) (*Job, error) {
	var j Job
	err := s.jobs().FindOne(ctx, bson.M{"active": true}).Decode(&j)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrNotFound
	}
	return &j, err
}

func (s *Store) Job(ctx context.Context, id bson.ObjectID) (*Job, error) {
	var j Job
	err := s.jobs().FindOne(ctx, bson.M{"_id": id}).Decode(&j)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrNotFound
	}
	return &j, err
}

func (s *Store) ListJobs(ctx context.Context) ([]Job, error) {
	cur, err := s.jobs().Find(ctx, bson.M{}, options.Find().SetSort(bson.M{"createdAt": -1}).SetLimit(20))
	if err != nil {
		return nil, err
	}
	out := []Job{}
	return out, cur.All(ctx, &out)
}

// SetJobState moves an active job to state; finished states release the
// single-active slot. Returns ErrNotFound if the job is not active.
func (s *Store) SetJobState(ctx context.Context, id bson.ObjectID, state string) error {
	now := time.Now().UTC()
	upd := bson.M{"$set": bson.M{"state": state, "updatedAt": now}}
	if state == JobDone || state == JobCancelled {
		upd = bson.M{"$set": bson.M{"state": state, "updatedAt": now, "finishedAt": now}, "$unset": bson.M{"active": "", "waiting": ""}}
	}
	res, err := s.jobs().UpdateOne(ctx, bson.M{"_id": id, "active": true}, upd)
	if err == nil && res.MatchedCount == 0 {
		return ErrNotFound
	}
	return err
}

// JobProgress records one moved chunk (source is the account it left).
func (s *Store) JobProgress(ctx context.Context, id bson.ObjectID, source bson.ObjectID, bytes int64) error {
	_, err := s.jobs().UpdateOne(ctx, bson.M{"_id": id}, bson.M{
		"$inc": bson.M{"moved": 1, "movedBytes": bytes, "passMoved": 1, "done." + source.Hex(): bytes},
		"$set": bson.M{"updatedAt": time.Now().UTC()}, "$unset": bson.M{"waiting": ""}})
	return err
}

// JobFailed records a chunk that could not be moved. shortcut: the list keeps
// the last 1000; beyond that, older failures are retried once per pass.
func (s *Store) JobFailed(ctx context.Context, id bson.ObjectID, f JobFailure) error {
	_, err := s.jobs().UpdateOne(ctx, bson.M{"_id": id}, bson.M{
		"$push": bson.M{"failures": bson.M{"$each": bson.A{f}, "$slice": -1000}},
		"$set":  bson.M{"updatedAt": time.Now().UTC()}})
	return err
}

func (s *Store) JobCursor(ctx context.Context, id, source, cursor bson.ObjectID) error {
	_, err := s.jobs().UpdateOne(ctx, bson.M{"_id": id}, bson.M{"$set": bson.M{"cursors." + source.Hex(): cursor}})
	return err
}

// JobNewPass rewinds the scan of source.
func (s *Store) JobNewPass(ctx context.Context, id, source bson.ObjectID, uploads int64) error {
	_, err := s.jobs().UpdateOne(ctx, bson.M{"_id": id}, bson.M{"$set": bson.M{
		"cursors." + source.Hex(): bson.ObjectID{}, "passMoved": 0, "passStartUploads": uploads}})
	return err
}

func (s *Store) JobWaiting(ctx context.Context, id bson.ObjectID, why string) error {
	_, err := s.jobs().UpdateOne(ctx, bson.M{"_id": id}, bson.M{"$set": bson.M{"waiting": why, "updatedAt": time.Now().UTC()}})
	return err
}

// NextFileOnDrive returns the first file after cursor with a chunk on the
// account, or ErrNotFound at the end of a pass.
func (s *Store) NextFileOnDrive(ctx context.Context, driveID, after bson.ObjectID) (*Entry, error) {
	var e Entry
	err := s.entries().FindOne(ctx, bson.M{"manifest.chunks.driveId": driveID, "_id": bson.M{"$gt": after}},
		options.FindOne().SetSort(bson.M{"_id": 1})).Decode(&e)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrNotFound
	}
	return &e, err
}

// OnDrive counts files and unfinished uploads with chunks on the account.
func (s *Store) OnDrive(ctx context.Context, driveID bson.ObjectID) (files, uploads int64, err error) {
	if files, err = s.entries().CountDocuments(ctx, bson.M{"manifest.chunks.driveId": driveID}); err != nil {
		return
	}
	uploads, err = s.uploads().CountDocuments(ctx, bson.M{"chunks.driveId": driveID})
	return
}

// SwitchChunk points a file's chunk at its verified copy and queues the old
// object for deletion, atomically. It reports false (changing nothing) when
// the file was deleted or the chunk already changed; the copy is then the
// caller's to discard.
func (s *Store) SwitchChunk(ctx context.Context, fileID bson.ObjectID, from, to ChunkRef) (bool, error) {
	switched := false
	err := s.tx(ctx, func(ctx context.Context) error {
		res, err := s.entries().UpdateOne(ctx,
			bson.M{"_id": fileID, "manifest.chunks": bson.M{"$elemMatch": bson.M{"index": from.Index, "driveId": from.DriveID, "objectId": from.ObjectID}}},
			bson.M{"$set": bson.M{"manifest.chunks.$.driveId": to.DriveID, "manifest.chunks.$.objectId": to.ObjectID}})
		if err != nil {
			return err
		}
		if switched = res.ModifiedCount == 1; !switched {
			return nil
		}
		if err := s.countDriveObject(ctx, to.DriveID, 1, to.EncSize); err != nil {
			return err
		}
		return s.queueGarbage(ctx, []ChunkRef{from}, "moved")
	})
	return switched, err
}

func (s *Store) SetJobPlan(ctx context.Context, id bson.ObjectID, plan map[string]int64) error {
	_, err := s.jobs().UpdateOne(ctx, bson.M{"_id": id}, bson.M{"$set": bson.M{"plan": plan, "updatedAt": time.Now().UTC()}})
	return err
}
