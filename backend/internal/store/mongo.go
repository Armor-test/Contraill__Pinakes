// Package store owns the MongoDB connection and (later) the repositories.
package store

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.mongodb.org/mongo-driver/v2/mongo/readpref"
)

type Store struct {
	Client *mongo.Client
	DB     *mongo.Database
}

// Connect opens the client and verifies the server is a replica set member;
// multi-document transactions (quota, manifests) depend on it.
func Connect(ctx context.Context, uri, dbName string) (*Store, error) {
	client, err := mongo.Connect(options.Client().ApplyURI(uri))
	if err != nil {
		return nil, err
	}
	if err := client.Ping(ctx, readpref.Primary()); err != nil {
		_ = client.Disconnect(context.Background())
		return nil, fmt.Errorf("mongo ping: %w", err)
	}
	var hello struct {
		SetName string `bson:"setName"`
	}
	if err := client.Database("admin").RunCommand(ctx, bson.D{{Key: "hello", Value: 1}}).Decode(&hello); err != nil {
		_ = client.Disconnect(context.Background())
		return nil, fmt.Errorf("mongo hello: %w", err)
	}
	if hello.SetName == "" {
		_ = client.Disconnect(context.Background())
		return nil, errors.New("mongo is not running as a replica set (start mongod with --replSet)")
	}
	st := &Store{Client: client, DB: client.Database(dbName)}
	if err := st.ensureIndexes(ctx); err != nil {
		_ = client.Disconnect(context.Background())
		return nil, fmt.Errorf("mongo indexes: %w", err)
	}
	if err := st.migrate(ctx); err != nil {
		_ = client.Disconnect(context.Background())
		return nil, fmt.Errorf("mongo migrations: %w", err)
	}
	return st, nil
}

func (s *Store) ensureIndexes(ctx context.Context) error {
	idx := map[string][]mongo.IndexModel{
		"users": {
			{Keys: bson.D{{Key: "username", Value: 1}}, Options: options.Index().SetUnique(true)},
			{Keys: bson.D{{Key: "email", Value: 1}}, Options: options.Index().SetName("email_unique").SetUnique(true).
				SetPartialFilterExpression(bson.M{"email": bson.M{"$type": "string"}})},
			{Keys: bson.D{{Key: "role", Value: 1}}, Options: options.Index().SetName("single_owner").SetUnique(true).
				SetPartialFilterExpression(bson.M{"role": RoleOwner})},
		},
		"sessions": {
			{Keys: bson.D{{Key: "expiresAt", Value: 1}}, Options: options.Index().SetExpireAfterSeconds(0)},
			{Keys: bson.D{{Key: "userId", Value: 1}}},
		},
		"entries": {
			{Keys: bson.D{{Key: "ownerId", Value: 1}, {Key: "parentId", Value: 1}, {Key: "name", Value: 1}},
				Options: options.Index().SetUnique(true)},
			// Affected files, reconciliation, and the drain scan (driveId equality, _id range and order).
			{Keys: bson.D{{Key: "manifest.chunks.driveId", Value: 1}, {Key: "_id", Value: 1}}},
		},
		"notices": {{Keys: bson.D{{Key: "kind", Value: 1}, {Key: "subject", Value: 1}, {Key: "dismissed", Value: 1}}}},
		"jobs": {{Keys: bson.D{{Key: "active", Value: 1}}, Options: options.Index().SetName("one_active_job").SetUnique(true).
			SetPartialFilterExpression(bson.M{"active": true})}},
		"drives": {
			{Keys: bson.D{{Key: "email", Value: 1}}, Options: options.Index().SetUnique(true)},
			{Keys: bson.D{{Key: "googleId", Value: 1}}, Options: options.Index().SetName("google_id_unique").SetUnique(true).
				SetPartialFilterExpression(bson.M{"googleId": bson.M{"$type": "string"}})},
		},
		"oauth_states": {{Keys: bson.D{{Key: "expiresAt", Value: 1}}, Options: options.Index().SetExpireAfterSeconds(0)}},
		"usage":        {{Keys: bson.D{{Key: "expireAt", Value: 1}}, Options: options.Index().SetExpireAfterSeconds(0)}},
		"uploads": {
			{Keys: bson.D{{Key: "expiresAt", Value: 1}}},
			{Keys: bson.D{{Key: "ownerId", Value: 1}}},
			{Keys: bson.D{{Key: "chunks.driveId", Value: 1}}},
			{Keys: bson.D{{Key: "ownerId", Value: 1}, {Key: "idemKey", Value: 1}}, Options: options.Index().SetName("idem_key_unique").SetUnique(true).
				SetPartialFilterExpression(bson.M{"idemKey": bson.M{"$type": "string"}})},
		},
		"garbage": {{Keys: bson.D{{Key: "queuedAt", Value: 1}}}, {Keys: bson.D{{Key: "driveId", Value: 1}}}},
		"shares": {
			{Keys: bson.D{{Key: "slug", Value: 1}}, Options: options.Index().SetUnique(true)},
			{Keys: bson.D{{Key: "ownerId", Value: 1}, {Key: "createdAt", Value: -1}}},
			{Keys: bson.D{{Key: "fileId", Value: 1}}},
		},
		"audit": {{Keys: bson.D{{Key: "at", Value: 1}}, Options: options.Index().SetExpireAfterSeconds(180 * 24 * 3600)}},
	}
	for coll, models := range idx {
		if _, err := s.DB.Collection(coll).Indexes().CreateMany(ctx, models); err != nil {
			return fmt.Errorf("%s: %w", coll, err)
		}
	}
	return nil
}

func (s *Store) Ping(ctx context.Context) error {
	return s.Client.Ping(ctx, readpref.Primary())
}

func (s *Store) Close(ctx context.Context) error {
	return s.Client.Disconnect(ctx)
}
