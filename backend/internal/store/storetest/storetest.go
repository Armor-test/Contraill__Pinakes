// Package storetest provides a throwaway database for integration tests.
package storetest

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/Contraill/Pinakes/backend/internal/store"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// New connects to PINAKES_TEST_MONGO_URI and returns a store on a fresh
// database dropped at cleanup. Without the URI the test is skipped, unless
// PINAKES_REQUIRE_MONGO=1 (CI, `make test`) turns the skip into a failure.
func New(t testing.TB) *store.Store {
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
	s, err := store.Connect(ctx, uri, "pinakes_test_"+bson.NewObjectID().Hex())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = s.DB.Drop(context.Background())
		_ = s.Close(context.Background())
	})
	return s
}
