package store

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

// OAuthState is a pending Google consent: the PKCE verifier and, for a
// reconnect, the account the Owner meant to reauthorize. Single use, kept
// ten minutes (TTL index), so a restart does not break a flow in progress.
type OAuthState struct {
	ID        string         `bson:"_id"`
	Verifier  string         `bson:"verifier"`
	OwnerID   bson.ObjectID  `bson:"ownerId"`
	Target    *bson.ObjectID `bson:"target,omitempty"`
	ExpiresAt time.Time      `bson:"expiresAt"`
}

func (s *Store) PutOAuthState(ctx context.Context, st OAuthState) error {
	_, err := s.DB.Collection("oauth_states").InsertOne(ctx, st)
	return err
}

// TakeOAuthState returns and deletes a live state; replays get ErrNotFound.
func (s *Store) TakeOAuthState(ctx context.Context, id string) (*OAuthState, error) {
	var st OAuthState
	err := s.DB.Collection("oauth_states").FindOneAndDelete(ctx, bson.M{"_id": id, "expiresAt": bson.M{"$gt": time.Now()}}).Decode(&st)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrNotFound
	}
	return &st, err
}
