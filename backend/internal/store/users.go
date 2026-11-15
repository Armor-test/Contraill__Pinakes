package store

import (
	"context"
	"errors"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

type Role string

const (
	RoleOwner Role = "OWNER"
	RoleUser  Role = "USER"
)

var (
	ErrNotFound      = errors.New("not found")
	ErrOwnerExists   = errors.New("owner already exists")
	ErrUsernameTaken = errors.New("username taken")
	ErrEmailTaken    = errors.New("email taken")
	ErrQuotaExceeded = errors.New("quota exceeded")
)

type User struct {
	ID           bson.ObjectID `bson:"_id" json:"id"`
	Username     string        `bson:"username" json:"username"`
	Email        string        `bson:"email,omitempty" json:"email,omitempty"`
	PasswordHash string        `bson:"passwordHash" json:"-"`
	Role         Role          `bson:"role" json:"role"`
	Disabled     bool          `bson:"disabled" json:"disabled"`
	// QuotaBytes is a logical per-user limit, not physically reserved space;
	// UnlimitedQuota (the Owner's default) means only physical capacity limits.
	QuotaBytes    int64     `bson:"quotaBytes" json:"quotaBytes"`
	UsedBytes     int64     `bson:"usedBytes" json:"usedBytes"`
	ReservedBytes int64     `bson:"reservedBytes" json:"reservedBytes"`
	CreatedAt     time.Time `bson:"createdAt" json:"createdAt"`
}

func (s *Store) users() *mongo.Collection { return s.DB.Collection("users") }

// UnlimitedQuota marks a user without a logical quota.
const UnlimitedQuota int64 = -1

// CreateUser inserts a user. At most one OWNER can ever exist: a unique partial
// index makes concurrent first-owner registrations race-free (ErrOwnerExists).
func (s *Store) CreateUser(ctx context.Context, username, email, passwordHash string, role Role, quota int64) (*User, error) {
	u := &User{
		ID:           bson.NewObjectID(),
		Username:     username,
		Email:        email,
		PasswordHash: passwordHash,
		Role:         role,
		QuotaBytes:   quota,
		CreatedAt:    time.Now().UTC().Truncate(time.Millisecond),
	}
	if _, err := s.users().InsertOne(ctx, u); err != nil {
		switch {
		case mongo.IsDuplicateKeyError(err) && strings.Contains(err.Error(), "single_owner"):
			return nil, ErrOwnerExists
		case mongo.IsDuplicateKeyError(err) && strings.Contains(err.Error(), "email"):
			return nil, ErrEmailTaken
		case mongo.IsDuplicateKeyError(err):
			return nil, ErrUsernameTaken
		}
		return nil, err
	}
	return u, nil
}

// UserCount distinguishes a fresh installation (0) from one with accounts.
// Errors are returned as-is so an unreachable database is never mistaken for
// an empty one.
func (s *Store) UserCount(ctx context.Context) (int64, error) {
	return s.users().CountDocuments(ctx, bson.M{})
}

// UserByLogin finds a user by username or, when login contains "@", by email.
func (s *Store) UserByLogin(ctx context.Context, login string) (*User, error) {
	if strings.Contains(login, "@") {
		return s.findUser(ctx, bson.M{"email": login})
	}
	return s.findUser(ctx, bson.M{"username": login})
}

func (s *Store) HasOwner(ctx context.Context) (bool, error) {
	n, err := s.users().CountDocuments(ctx, bson.M{"role": RoleOwner}, options.Count().SetLimit(1))
	return n > 0, err
}

func (s *Store) UserByUsername(ctx context.Context, username string) (*User, error) {
	return s.findUser(ctx, bson.M{"username": username})
}

func (s *Store) UserByID(ctx context.Context, id bson.ObjectID) (*User, error) {
	return s.findUser(ctx, bson.M{"_id": id})
}

func (s *Store) findUser(ctx context.Context, filter bson.M) (*User, error) {
	var u User
	if err := s.users().FindOne(ctx, filter).Decode(&u); err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &u, nil
}

func (s *Store) ListUsers(ctx context.Context) ([]User, error) {
	cur, err := s.users().Find(ctx, bson.M{}, options.Find().SetSort(bson.M{"createdAt": 1}))
	if err != nil {
		return nil, err
	}
	users := []User{}
	return users, cur.All(ctx, &users)
}

type UserUpdate struct {
	Disabled   *bool
	QuotaBytes *int64
}

func (s *Store) UpdateUser(ctx context.Context, id bson.ObjectID, up UserUpdate) (*User, error) {
	set := bson.M{}
	if up.Disabled != nil {
		set["disabled"] = *up.Disabled
	}
	if up.QuotaBytes != nil {
		set["quotaBytes"] = *up.QuotaBytes
	}
	if len(set) == 0 {
		return s.UserByID(ctx, id)
	}
	var u User
	err := s.users().FindOneAndUpdate(ctx, bson.M{"_id": id}, bson.M{"$set": set},
		options.FindOneAndUpdate().SetReturnDocument(options.After)).Decode(&u)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrNotFound
	}
	return &u, err
}

// ReserveQuota atomically reserves n bytes for an incoming upload, failing with
// ErrQuotaExceeded if used + reserved + n would exceed the user's quota.
func (s *Store) ReserveQuota(ctx context.Context, userID bson.ObjectID, n int64) error {
	res, err := s.users().UpdateOne(ctx, bson.M{
		"_id": userID,
		"$or": bson.A{
			bson.M{"quotaBytes": bson.M{"$lt": 0}}, // unlimited
			bson.M{"$expr": bson.M{"$lte": bson.A{
				bson.M{"$add": bson.A{"$usedBytes", "$reservedBytes", n}}, "$quotaBytes",
			}}},
		},
	}, bson.M{"$inc": bson.M{"reservedBytes": n}})
	if err != nil {
		return err
	}
	if res.MatchedCount == 0 {
		return ErrQuotaExceeded
	}
	return nil
}

// ReleaseQuota returns an unused reservation (upload aborted).
func (s *Store) ReleaseQuota(ctx context.Context, userID bson.ObjectID, n int64) error {
	_, err := s.users().UpdateOne(ctx, bson.M{"_id": userID}, bson.M{"$inc": bson.M{"reservedBytes": -n}})
	return err
}

// CommitQuota turns a reservation into used space (upload completed).
func (s *Store) CommitQuota(ctx context.Context, userID bson.ObjectID, n int64) error {
	_, err := s.users().UpdateOne(ctx, bson.M{"_id": userID}, bson.M{"$inc": bson.M{"reservedBytes": -n, "usedBytes": n}})
	return err
}

// SetPassword replaces a user's password hash and ends all their sessions.
func (s *Store) SetPassword(ctx context.Context, id bson.ObjectID, hash string) error {
	res, err := s.users().UpdateOne(ctx, bson.M{"_id": id}, bson.M{"$set": bson.M{"passwordHash": hash}})
	if err != nil {
		return err
	}
	if res.MatchedCount == 0 {
		return ErrNotFound
	}
	return s.DeleteUserSessions(ctx, id)
}
