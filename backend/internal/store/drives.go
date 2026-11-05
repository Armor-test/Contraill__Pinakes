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
	DriveAuthRequired DriveStatus = "AUTH_REQUIRED"
	DriveDisabled     DriveStatus = "DISABLED"
)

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
	CreatedAt      time.Time `bson:"createdAt" json:"createdAt"`
}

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

// ActiveDrives returns accounts that may receive new chunks, oldest first.
func (s *Store) ActiveDrives(ctx context.Context) ([]DriveAccount, error) {
	cur, err := s.drives().Find(ctx, bson.M{"status": DriveActive}, options.Find().SetSort(bson.M{"createdAt": 1}))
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

func (s *Store) SetDriveQuota(ctx context.Context, id bson.ObjectID, limit, usage int64) error {
	_, err := s.drives().UpdateOne(ctx, bson.M{"_id": id}, bson.M{"$set": bson.M{
		"quotaLimit": limit, "quotaUsage": usage, "quotaCheckedAt": time.Now().UTC(),
	}})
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
	return nil
}

func (s *Store) countDriveObject(ctx context.Context, id bson.ObjectID, objects, bytes int64) error {
	_, err := s.drives().UpdateOne(ctx, bson.M{"_id": id}, bson.M{"$inc": bson.M{"objects": objects, "storedBytes": bytes}})
	return err
}
