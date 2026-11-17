package store

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

type session struct {
	ID        string        `bson:"_id"` // SHA-256 of the cookie token, never the token itself
	UserID    bson.ObjectID `bson:"userId"`
	ExpiresAt time.Time     `bson:"expiresAt"` // TTL index removes expired sessions
	CreatedAt time.Time     `bson:"createdAt,omitempty"`
	UserAgent string        `bson:"userAgent,omitempty"`
	IP        string        `bson:"ip,omitempty"`
	// FreshUntil is set when the user re-entered their password; sensitive
	// operations (vault, recovery export) require it to be in the future.
	FreshUntil time.Time `bson:"freshUntil,omitempty"`
}

func (s *Store) sessions() *mongo.Collection { return s.DB.Collection("sessions") }

func (s *Store) CreateSession(ctx context.Context, tokenID string, userID bson.ObjectID, ttl time.Duration, userAgent, ip string) error {
	if len(userAgent) > 200 {
		userAgent = userAgent[:200]
	}
	now := time.Now().UTC()
	_, err := s.sessions().InsertOne(ctx, session{ID: tokenID, UserID: userID, ExpiresAt: now.Add(ttl), CreatedAt: now, UserAgent: userAgent, IP: ip})
	return err
}

// SessionInfo describes a live session for its owner. ID is the stored
// SHA-256 of the cookie token, which cannot be used to sign in.
type SessionInfo struct {
	ID        string    `bson:"_id" json:"id"`
	CreatedAt time.Time `bson:"createdAt" json:"createdAt,omitzero"`
	ExpiresAt time.Time `bson:"expiresAt" json:"expiresAt"`
	UserAgent string    `bson:"userAgent" json:"userAgent,omitempty"`
	IP        string    `bson:"ip" json:"ip,omitempty"`
	Current   bool      `bson:"-" json:"current"`
}

func (s *Store) UserSessions(ctx context.Context, userID bson.ObjectID) ([]SessionInfo, error) {
	cur, err := s.sessions().Find(ctx, bson.M{"userId": userID, "expiresAt": bson.M{"$gt": time.Now()}},
		options.Find().SetSort(bson.M{"createdAt": -1}).SetLimit(100))
	if err != nil {
		return nil, err
	}
	out := []SessionInfo{}
	return out, cur.All(ctx, &out)
}

// DeleteUserSession ends one of the user's sessions; ErrNotFound if it isn't theirs.
func (s *Store) DeleteUserSession(ctx context.Context, userID bson.ObjectID, tokenID string) error {
	res, err := s.sessions().DeleteOne(ctx, bson.M{"_id": tokenID, "userId": userID})
	if err == nil && res.DeletedCount == 0 {
		return ErrNotFound
	}
	return err
}

// DeleteOtherSessions ends every session of the user except keep.
func (s *Store) DeleteOtherSessions(ctx context.Context, userID bson.ObjectID, keep string) error {
	_, err := s.sessions().DeleteMany(ctx, bson.M{"userId": userID, "_id": bson.M{"$ne": keep}})
	return err
}

// SessionUser resolves a live session to an enabled user; anything else is ErrNotFound.
func (s *Store) SessionUser(ctx context.Context, tokenID string) (*User, error) {
	var sess session
	err := s.sessions().FindOne(ctx, bson.M{"_id": tokenID, "expiresAt": bson.M{"$gt": time.Now()}}).Decode(&sess)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	u, err := s.UserByID(ctx, sess.UserID)
	if err != nil {
		return nil, err
	}
	if u.Disabled {
		return nil, ErrNotFound
	}
	return u, nil
}

func (s *Store) DeleteSession(ctx context.Context, tokenID string) error {
	_, err := s.sessions().DeleteOne(ctx, bson.M{"_id": tokenID})
	return err
}

func (s *Store) DeleteUserSessions(ctx context.Context, userID bson.ObjectID) error {
	_, err := s.sessions().DeleteMany(ctx, bson.M{"userId": userID})
	return err
}

func (s *Store) MarkSessionFresh(ctx context.Context, tokenID string, until time.Time) error {
	_, err := s.sessions().UpdateOne(ctx, bson.M{"_id": tokenID}, bson.M{"$set": bson.M{"freshUntil": until}})
	return err
}

func (s *Store) SessionFresh(ctx context.Context, tokenID string, now time.Time) (bool, error) {
	n, err := s.sessions().CountDocuments(ctx, bson.M{"_id": tokenID, "freshUntil": bson.M{"$gt": now}})
	return n > 0, err
}
