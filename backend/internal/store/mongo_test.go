package store

import (
	"context"
	"os"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

// testStore connects to PINAKES_TEST_MONGO_URI. Without it the test is skipped,
// unless PINAKES_REQUIRE_MONGO=1 (CI, `make test`) turns the skip into a failure.
func testStore(t *testing.T) *Store {
	t.Helper()
	uri := os.Getenv("PINAKES_TEST_MONGO_URI")
	if uri == "" {
		if os.Getenv("PINAKES_REQUIRE_MONGO") == "1" {
			t.Fatal("PINAKES_REQUIRE_MONGO=1 but PINAKES_TEST_MONGO_URI is empty")
		}
		t.Skip("PINAKES_TEST_MONGO_URI not set; run `make test` for integration tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	s, err := Connect(ctx, uri, "pinakes_test_"+bson.NewObjectID().Hex())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = s.DB.Drop(context.Background())
		_ = s.Close(context.Background())
	})
	return s
}

func TestConnectRequiresReplicaSetAndSupportsTransactions(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	coll := s.DB.Collection("tx")
	if err := s.DB.CreateCollection(ctx, "tx"); err != nil {
		t.Fatal(err)
	}

	sess, err := s.Client.StartSession()
	if err != nil {
		t.Fatal(err)
	}
	defer sess.EndSession(ctx)
	_, err = sess.WithTransaction(ctx, func(ctx context.Context) (any, error) {
		if _, err := coll.InsertOne(ctx, bson.M{"_id": 1}); err != nil {
			return nil, err
		}
		return coll.InsertOne(ctx, bson.M{"_id": 1}) // duplicate -> whole tx aborts
	})
	if !mongo.IsDuplicateKeyError(err) {
		t.Fatalf("want duplicate key error, got %v", err)
	}
	n, err := coll.CountDocuments(ctx, bson.M{})
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("aborted transaction left %d documents", n)
	}
}
