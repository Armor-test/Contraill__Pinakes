package store_test

import (
	"context"
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Contraill/Pinakes/backend/internal/store"
	"github.com/Contraill/Pinakes/backend/internal/store/storetest"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

var ctx = context.Background()

func TestTransactionsWork(t *testing.T) {
	s := storetest.New(t)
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
	if n, _ := coll.CountDocuments(ctx, bson.M{}); n != 0 {
		t.Fatalf("aborted transaction left %d documents", n)
	}
}

func TestConcurrentOwnerCreationYieldsExactlyOne(t *testing.T) {
	s := storetest.New(t)
	var ok, exists atomic.Int32
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			_, err := s.CreateUser(ctx, "owner"+string(rune('a'+i)), "h", store.RoleOwner, 0)
			switch {
			case err == nil:
				ok.Add(1)
			case errors.Is(err, store.ErrOwnerExists):
				exists.Add(1)
			default:
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if ok.Load() != 1 || exists.Load() != 19 {
		t.Fatalf("created=%d rejected=%d", ok.Load(), exists.Load())
	}
}

func TestDuplicateUsername(t *testing.T) {
	s := storetest.New(t)
	if _, err := s.CreateUser(ctx, "alice", "h", store.RoleUser, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateUser(ctx, "alice", "h", store.RoleUser, 0); !errors.Is(err, store.ErrUsernameTaken) {
		t.Fatalf("want ErrUsernameTaken, got %v", err)
	}
}

func TestParallelReservationsNeverExceedQuota(t *testing.T) {
	s := storetest.New(t)
	u, err := s.CreateUser(ctx, "alice", "h", store.RoleUser, 100)
	if err != nil {
		t.Fatal(err)
	}
	var granted atomic.Int32
	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() {
			err := s.ReserveQuota(ctx, u.ID, 7)
			if err == nil {
				granted.Add(1)
			} else if !errors.Is(err, store.ErrQuotaExceeded) {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	got, _ := s.UserByID(ctx, u.ID)
	if granted.Load() != 14 || got.ReservedBytes != 98 {
		t.Fatalf("granted=%d reserved=%d, want 14 and 98", granted.Load(), got.ReservedBytes)
	}

	if err := s.CommitQuota(ctx, u.ID, 7); err != nil {
		t.Fatal(err)
	}
	if err := s.ReleaseQuota(ctx, u.ID, 91); err != nil {
		t.Fatal(err)
	}
	got, _ = s.UserByID(ctx, u.ID)
	if got.UsedBytes != 7 || got.ReservedBytes != 0 {
		t.Fatalf("used=%d reserved=%d", got.UsedBytes, got.ReservedBytes)
	}
	if err := s.ReserveQuota(ctx, u.ID, 94); !errors.Is(err, store.ErrQuotaExceeded) {
		t.Fatalf("used(7)+94 > 100 must fail, got %v", err)
	}
}

func TestSessionsDieWithDisabledUser(t *testing.T) {
	s := storetest.New(t)
	u, _ := s.CreateUser(ctx, "alice", "h", store.RoleUser, 0)
	if err := s.CreateSession(ctx, "tok", u.ID, time.Hour, "", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateSession(ctx, "old", u.ID, -time.Second, "", ""); err != nil {
		t.Fatal(err)
	}
	if got, err := s.SessionUser(ctx, "tok"); err != nil || got.ID != u.ID {
		t.Fatalf("live session: %v", err)
	}
	if _, err := s.SessionUser(ctx, "old"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expired session accepted: %v", err)
	}
	disabled := true
	if _, err := s.UpdateUser(ctx, u.ID, store.UserUpdate{Disabled: &disabled}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SessionUser(ctx, "tok"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("disabled user's session accepted: %v", err)
	}
}

func TestEntriesAreOwnerScoped(t *testing.T) {
	s := storetest.New(t)
	a, _ := s.CreateUser(ctx, "alice", "h", store.RoleUser, 0)
	b, _ := s.CreateUser(ctx, "bob", "h", store.RoleUser, 0)

	bf, err := s.CreateFolder(ctx, b.ID, nil, "secret")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Entry(ctx, a.ID, bf.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("alice read bob's entry: %v", err)
	}
	if _, err := s.ListEntries(ctx, a.ID, &bf.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("alice listed bob's folder: %v", err)
	}
	if _, err := s.CreateFolder(ctx, a.ID, &bf.ID, "x"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("alice created inside bob's folder: %v", err)
	}
	if err := s.DeleteEntry(ctx, a.ID, bf.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("alice deleted bob's folder: %v", err)
	}
	if _, err := s.CreateFolder(ctx, a.ID, nil, "secret"); err != nil {
		t.Fatalf("same name for a different owner must be allowed: %v", err)
	}
	if _, err := s.CreateFolder(ctx, b.ID, nil, "secret"); !errors.Is(err, store.ErrNameTaken) {
		t.Fatalf("want ErrNameTaken, got %v", err)
	}
}

func TestFolderDeleteRespectsChildren(t *testing.T) {
	s := storetest.New(t)
	u, _ := s.CreateUser(ctx, "alice", "h", store.RoleUser, 0)
	parent, _ := s.CreateFolder(ctx, u.ID, nil, "p")
	child, err := s.CreateFolder(ctx, u.ID, &parent.ID, "c")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteEntry(ctx, u.ID, parent.ID); !errors.Is(err, store.ErrFolderNotEmpty) {
		t.Fatalf("want ErrFolderNotEmpty, got %v", err)
	}
	if _, err := s.CreateFolder(ctx, u.ID, &parent.ID, "c"); !errors.Is(err, store.ErrNameTaken) {
		t.Fatalf("want ErrNameTaken, got %v", err)
	}
	if err := s.DeleteEntry(ctx, u.ID, child.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteEntry(ctx, u.ID, parent.ID); err != nil {
		t.Fatalf("failed name collision must not leave childCount raised: %v", err)
	}
}

func TestSettingsDefaultClosed(t *testing.T) {
	s := storetest.New(t)
	st, err := s.GetSettings(ctx)
	if err != nil || st.RegistrationOpen {
		t.Fatalf("default settings = %+v, %v", st, err)
	}
	if err := s.SaveSettings(ctx, store.Settings{RegistrationOpen: true}); err != nil {
		t.Fatal(err)
	}
	if st, _ := s.GetSettings(ctx); !st.RegistrationOpen {
		t.Fatal("setting not persisted")
	}
}

func TestQuotaRefreshKeepsWritesGoogleHasNotCounted(t *testing.T) {
	s := storetest.New(t)
	const MiB, GiB = 1 << 20, 1 << 30
	d := &store.DriveAccount{ID: bson.NewObjectID(), Email: "lag@example.com"}
	if err := s.CreateDrive(ctx, d); err != nil {
		t.Fatal(err)
	}
	get := func() *store.DriveAccount {
		got, err := s.Drive(ctx, d.ID)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	_ = s.SetDriveQuota(ctx, d.ID, 15*GiB, 10*GiB)
	if ok, _ := s.ReserveOnDrive(ctx, d.ID, 100*MiB, time.Now()); !ok {
		t.Fatal("reserve")
	}
	_ = s.ReleaseOnDrive(ctx, d.ID, 100*MiB, true)
	if g := get(); g.UnaccountedBytes != 100*MiB || g.ReservedBytes != 0 {
		t.Fatalf("after write: unaccounted=%d reserved=%d", g.UnaccountedBytes, g.ReservedBytes)
	}
	_ = s.SetDriveQuota(ctx, d.ID, 15*GiB, 10*GiB) // Google has not caught up yet
	if g := get(); g.UnaccountedBytes != 100*MiB {
		t.Fatalf("lagging refresh wiped pending writes: %d", g.UnaccountedBytes)
	}
	_ = s.SetDriveQuota(ctx, d.ID, 15*GiB, 10*GiB+60*MiB) // partly reflected
	if g := get(); g.UnaccountedBytes != 40*MiB {
		t.Fatalf("partial catch-up: %d", g.UnaccountedBytes)
	}
	_ = s.SetDriveQuota(ctx, d.ID, 15*GiB, 9*GiB) // foreign data deleted: keep counting ours
	if g := get(); g.UnaccountedBytes != 40*MiB {
		t.Fatalf("shrinking usage must not write off our bytes: %d", g.UnaccountedBytes)
	}
	// Close to the limit, pending writes count towards FULL: Google's 9 GiB
	// alone would fit, 9 GiB + our 40 MiB does not.
	_ = s.SetDriveQuota(ctx, d.ID, 9*GiB+store.DriveHeadroom+20*MiB, 9*GiB)
	if g := get(); g.Storage != store.StorageFull {
		t.Fatalf("pending writes ignored for FULL: %s", g.Status)
	}
	if _, err := s.DB.Collection("drives").UpdateByID(ctx, d.ID, bson.M{"$set": bson.M{"unaccountedSince": time.Now().Add(-25 * time.Hour)}}); err != nil {
		t.Fatal(err)
	}
	_ = s.SetDriveQuota(ctx, d.ID, 15*GiB, 10*GiB)
	if g := get(); g.UnaccountedBytes != 0 || !g.UnaccountedSince.IsZero() || g.Storage != store.StorageActive {
		t.Fatalf("after trust window: unaccounted=%d since=%v status=%s", g.UnaccountedBytes, g.UnaccountedSince, g.Status)
	}
}

func TestUnlimitedQuota(t *testing.T) {
	s := storetest.New(t)
	o, err := s.CreateUser(ctx, "boss", "h", store.RoleOwner, store.UnlimitedQuota)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ReserveQuota(ctx, o.ID, 1<<50); err != nil {
		t.Fatalf("unlimited quota refused a reservation: %v", err)
	}
}

// Accounts from 0.9.0 had an email address; the migration removes the field
// and its unique index.
func TestUserEmailMigration(t *testing.T) {
	s := storetest.New(t)
	u, _ := s.CreateUser(ctx, "legacy", "h", store.RoleOwner, store.UnlimitedQuota)
	if _, err := s.DB.Collection("users").UpdateOne(ctx, bson.M{"_id": u.ID}, bson.M{"$set": bson.M{"email": "legacy@example.com"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Collection("users").Indexes().CreateOne(ctx, mongo.IndexModel{Keys: bson.D{{Key: "email", Value: 1}},
		Options: options.Index().SetName("email_unique").SetUnique(true).SetPartialFilterExpression(bson.M{"email": bson.M{"$type": "string"}})}); err != nil {
		t.Fatal(err)
	}
	if err := s.ReapplyMigrations(ctx); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.DB.Collection("users").CountDocuments(ctx, bson.M{"email": bson.M{"$exists": true}}); n != 0 {
		t.Fatal("email addresses kept")
	}
	specs, _ := s.DB.Collection("users").Indexes().ListSpecifications(ctx)
	for _, sp := range specs {
		if sp.Name == "email_unique" {
			t.Fatal("email index kept")
		}
	}
	if err := s.ReapplyMigrations(ctx); err != nil { // idempotent: the index is already gone
		t.Fatal(err)
	}
}

func TestOwnerQuotaMigration(t *testing.T) {
	s := storetest.New(t)
	o, _ := s.CreateUser(ctx, "legacy-owner", "h", store.RoleOwner, 5<<30) // created before the change
	if _, err := s.DB.Collection("settings").UpdateOne(ctx, bson.M{"_id": "instance"},
		bson.M{"$pull": bson.M{"migrations": "2026-11-15-owner-unlimited-quota"}}); err != nil {
		t.Fatal(err)
	}
	reopened, err := store.Connect(ctx, os.Getenv("PINAKES_TEST_MONGO_URI"), s.DB.Name()) // runs migrations
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close(ctx)
	got, _ := reopened.UserByID(ctx, o.ID)
	if got.QuotaBytes != store.UnlimitedQuota {
		t.Fatalf("owner quota after migration = %d", got.QuotaBytes)
	}
}

func TestDriveStateSplitMigration(t *testing.T) {
	s := storetest.New(t)
	for status, email := range map[string]string{"AUTH_REQUIRED": "a@x", "FULL": "f@x", "DISABLED": "d@x", "ACTIVE": "ok@x"} {
		if _, err := s.DB.Collection("drives").InsertOne(ctx, bson.M{"_id": bson.NewObjectID(), "email": email, "status": status}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.ReapplyMigrations(ctx); err != nil { // what a restore of an old bundle does
		t.Fatal(err)
	}
	want := map[string][2]string{"a@x": {"AUTH_REQUIRED", "ACTIVE"}, "f@x": {"OK", "FULL"}, "d@x": {"OK", "DISABLED"}, "ok@x": {"OK", "ACTIVE"}}
	for email, w := range want {
		d, err := s.DriveByEmail(ctx, email)
		if err != nil {
			t.Fatal(err)
		}
		if string(d.Auth) != w[0] || string(d.Storage) != w[1] {
			t.Fatalf("%s: auth=%s storage=%s", email, d.Auth, d.Storage)
		}
		if n, _ := s.DB.Collection("drives").CountDocuments(ctx, bson.M{"email": email, "status": bson.M{"$exists": true}}); n != 0 {
			t.Fatalf("%s: old status field left behind", email)
		}
	}
}
