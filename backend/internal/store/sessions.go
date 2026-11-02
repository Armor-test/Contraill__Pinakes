package store

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

type session struct {
	ID        string        `bson:"_id"` // SHA-256 of the cookie token, never the token itself
	UserID    bson.ObjectID `bson:"userId"`
	ExpiresAt time.Time     `bson:"expiresAt"` // TTL index removes expired sessions
}

func (s *Store) sessions() *mongo.Collection { return s.DB.Collection("sessions") }

func (s *Store) CreateSession(ctx context.Context, tokenID string, userID bson.ObjectID, ttl time.Duration) error {
	_, err := s.sessions().InsertOne(ctx, session{ID: tokenID, UserID: userID, ExpiresAt: time.Now().Add(ttl)})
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
