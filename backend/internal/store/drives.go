package store

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

type DriveStatus string

const (
	DriveActive       DriveStatus = "ACTIVE"
	DriveFull         DriveStatus = "FULL"
	DriveThrottled    DriveStatus = "THROTTLED" // reported only; derived from ThrottledUntil
	DriveAuthRequired DriveStatus = "AUTH_REQUIRED"
	DriveDisabled     DriveStatus = "DISABLED"
)

// DriveHeadroom is kept free on every account so Google's own overhead and
// stale usage figures never push it over its limit.
const DriveHeadroom = 256 << 20

var ErrDriveInUse = errors.New("drive account still holds Pinakes data")

// DriveAccount is one connected Google Drive. Token is the sealed OAuth token
// (keys.PurposeToken, bound to the account ID); it never leaves the server.
type DriveAccount struct {
	ID       bson.ObjectID `bson:"_id" json:"id"`
	Email    string        `bson:"email" json:"email"`
	FolderID string        `bson:"folderId" json:"-"`
	Token    []byte        `bson:"token" json:"-"`
	Status   DriveStatus   `bson:"status" json:"status"`
	// Objects/StoredBytes count Pinakes chunk objects on this account.
	Objects        int64     `bson:"objects" json:"objects"`
	StoredBytes    int64     `bson:"storedBytes" json:"storedBytes"`
	QuotaLimit     int64     `bson:"quotaLimit" json:"quotaLimit"`
	QuotaUsage     int64     `bson:"quotaUsage" json:"quotaUsage"`
	QuotaCheckedAt time.Time `bson:"quotaCheckedAt" json:"quotaCheckedAt"`
	// ReservedBytes is held by chunk uploads in flight; UnaccountedBytes was
	// written since QuotaUsage was last read from Google.
	ReservedBytes    int64     `bson:"reservedBytes" json:"reservedBytes"`
	UnaccountedBytes int64     `bson:"unaccountedBytes" json:"-"`
	UnaccountedSince time.Time `bson:"unaccountedSince,omitempty" json:"-"`
	ThrottledUntil   time.Time `bson:"throttledUntil" json:"throttledUntil,omitzero"`
	CreatedAt        time.Time `bson:"createdAt" json:"createdAt"`
	HasCredentials   bool      `bson:"-" json:"hasCredentials"`
}

// Used is the best estimate of occupied bytes, including in-flight uploads.
func (d *DriveAccount) Used() int64 { return d.QuotaUsage + d.UnaccountedBytes + d.ReservedBytes }

func (s *Store) drives() *mongo.Collection { return s.DB.Collection("drives") }

func (s *Store) DriveByEmail(ctx context.Context, email string) (*DriveAccount, error) {
	return s.findDrive(ctx, bson.M{"email": email})
}

func (s *Store) Drive(ctx context.Context, id bson.ObjectID) (*DriveAccount, error) {
	return s.findDrive(ctx, bson.M{"_id": id})
}

func (s *Store) findDrive(ctx context.Context, filter bson.M) (*DriveAccount, error) {
	var d DriveAccount
	err := s.drives().FindOne(ctx, filter).Decode(&d)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrNotFound
	}
	return &d, err
}

func (s *Store) CreateDrive(ctx context.Context, d *DriveAccount) error {
	d.CreatedAt = time.Now().UTC().Truncate(time.Millisecond)
	_, err := s.drives().InsertOne(ctx, d)
	return err
}

func (s *Store) ListDrives(ctx context.Context) ([]DriveAccount, error) {
	cur, err := s.drives().Find(ctx, bson.M{}, options.Find().SetSort(bson.M{"createdAt": 1}))
	if err != nil {
		return nil, err
	}
	out := []DriveAccount{}
	return out, cur.All(ctx, &out)
}

// PlacementCandidates returns accounts that may receive new chunks now.
func (s *Store) PlacementCandidates(ctx context.Context, now time.Time) ([]DriveAccount, error) {
	cur, err := s.drives().Find(ctx, bson.M{"status": DriveActive, "throttledUntil": bson.M{"$not": bson.M{"$gt": now}}},
		options.Find().SetSort(bson.M{"createdAt": 1}))
	if err != nil {
		return nil, err
	}
	out := []DriveAccount{}
	return out, cur.All(ctx, &out)
}

func (s *Store) SetDriveToken(ctx context.Context, id bson.ObjectID, sealed []byte, status DriveStatus) error {
	_, err := s.drives().UpdateOne(ctx, bson.M{"_id": id}, bson.M{"$set": bson.M{"token": sealed, "status": status}})
	return err
}

func (s *Store) SetDriveStatus(ctx context.Context, id bson.ObjectID, status DriveStatus) error {
	_, err := s.drives().UpdateOne(ctx, bson.M{"_id": id}, bson.M{"$set": bson.M{"status": status}})
	return err
}

// unaccountedTrust is how long Pinakes keeps counting its own writes on top
// of Google's usage figure; Google reflects new files well within it.
const unaccountedTrust = 24 * time.Hour

// SetDriveQuota stores fresh figures from Google and flips the account between
// ACTIVE and FULL (other states are left alone). Google's usage lags behind
// recent uploads, so bytes Pinakes wrote are only written off as far as the
// reported usage actually grew; after unaccountedTrust Google's figure wins.
func (s *Store) SetDriveQuota(ctx context.Context, id bson.ObjectID, limit, usage int64) error {
	now := time.Now().UTC()
	grown := bson.M{"$max": bson.A{0, bson.M{"$subtract": bson.A{usage, "$quotaUsage"}}}}
	pending := bson.M{"$cond": bson.A{
		bson.M{"$lt": bson.A{"$unaccountedSince", now.Add(-unaccountedTrust)}}, // missing sorts lowest: also 0
		0,
		bson.M{"$max": bson.A{0, bson.M{"$subtract": bson.A{"$unaccountedBytes", grown}}}},
	}}
	full := bson.M{"$and": bson.A{limit > 0, bson.M{"$gt": bson.A{bson.M{"$add": bson.A{usage, pending, DriveHeadroom}}, limit}}}}
	_, err := s.drives().UpdateOne(ctx, bson.M{"_id": id}, bson.A{bson.M{"$set": bson.M{
		"quotaLimit": limit, "quotaUsage": usage, "quotaCheckedAt": now,
		"unaccountedBytes": pending,
		"unaccountedSince": bson.M{"$cond": bson.A{bson.M{"$eq": bson.A{pending, 0}}, "$$REMOVE", "$unaccountedSince"}},
		"status": bson.M{"$cond": bson.A{
			bson.M{"$in": bson.A{"$status", bson.A{DriveActive, DriveFull}}},
			bson.M{"$cond": bson.A{full, DriveFull, DriveActive}},
			"$status",
		}},
	}}})
	return err
}

// ReserveOnDrive atomically books n bytes of physical space, failing (false)
// when the account is not ACTIVE, is throttled, or would exceed its limit.
func (s *Store) ReserveOnDrive(ctx context.Context, id bson.ObjectID, n int64, now time.Time) (bool, error) {
	res, err := s.drives().UpdateOne(ctx, bson.M{
		"_id": id, "status": DriveActive, "throttledUntil": bson.M{"$not": bson.M{"$gt": now}},
		"$or": bson.A{
			bson.M{"quotaLimit": 0},
			bson.M{"$expr": bson.M{"$lte": bson.A{
				bson.M{"$add": bson.A{"$quotaUsage", "$unaccountedBytes", "$reservedBytes", n, DriveHeadroom}}, "$quotaLimit",
			}}},
		},
	}, bson.M{"$inc": bson.M{"reservedBytes": n}})
	if err != nil {
		return false, err
	}
	return res.ModifiedCount == 1, nil
}

// ReleaseOnDrive ends a reservation; stored bytes stay counted until Google's
// usage figure catches up at the next quota refresh.
func (s *Store) ReleaseOnDrive(ctx context.Context, id bson.ObjectID, n int64, stored bool) error {
	set := bson.M{"reservedBytes": bson.M{"$subtract": bson.A{"$reservedBytes", n}}}
	if stored {
		set["unaccountedBytes"] = bson.M{"$add": bson.A{bson.M{"$ifNull": bson.A{"$unaccountedBytes", 0}}, n}}
		set["unaccountedSince"] = bson.M{"$ifNull": bson.A{"$unaccountedSince", time.Now().UTC()}}
	}
	_, err := s.drives().UpdateOne(ctx, bson.M{"_id": id}, bson.A{bson.M{"$set": set}})
	return err
}

func (s *Store) ThrottleDrive(ctx context.Context, id bson.ObjectID, until time.Time) error {
	_, err := s.drives().UpdateOne(ctx, bson.M{"_id": id}, bson.M{"$set": bson.M{"throttledUntil": until}})
	return err
}

// MarkDriveFull is used when Google rejects an upload for lack of space.
func (s *Store) MarkDriveFull(ctx context.Context, id bson.ObjectID) error {
	_, err := s.drives().UpdateOne(ctx, bson.M{"_id": id, "status": DriveActive}, bson.M{"$set": bson.M{"status": DriveFull}})
	return err
}

// DeleteDrive removes an account only if no Pinakes chunk objects remain on it.
func (s *Store) DeleteDrive(ctx context.Context, id bson.ObjectID) error {
	res, err := s.drives().DeleteOne(ctx, bson.M{"_id": id, "objects": 0})
	if err != nil {
		return err
	}
	if res.DeletedCount == 0 {
		if _, err := s.Drive(ctx, id); err != nil {
			return err
		}
		return ErrDriveInUse
	}
	return s.DeleteDriveCredentials(ctx, id) // saved sign-in details go with the account
}

func (s *Store) countDriveObject(ctx context.Context, id bson.ObjectID, objects, bytes int64) error {
	_, err := s.drives().UpdateOne(ctx, bson.M{"_id": id}, bson.M{"$inc": bson.M{"objects": objects, "storedBytes": bytes}})
	return err
}
