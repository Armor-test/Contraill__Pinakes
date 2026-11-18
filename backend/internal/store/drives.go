package store

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// AuthState is whether Pinakes holds a working OAuth grant for the account.
type AuthState string

const (
	AuthOK       AuthState = "OK"
	AuthRequired AuthState = "AUTH_REQUIRED"
)

// StorageState is the account's role in the pool, independent of auth.
type StorageState string

const (
	StorageActive   StorageState = "ACTIVE"
	StorageFull     StorageState = "FULL"
	StorageDraining StorageState = "DRAINING"
	StorageDisabled StorageState = "DISABLED"
)

// DriveStatus is the single status shown to the Owner, derived from the auth
// state, the storage state and transient conditions (see Describe).
type DriveStatus string

const (
	StatusHealthy      DriveStatus = "HEALTHY"
	StatusAuthRequired DriveStatus = "AUTH_REQUIRED"
	StatusUnavailable  DriveStatus = "UNAVAILABLE"
	StatusRateLimited  DriveStatus = "RATE_LIMITED"
	StatusFull         DriveStatus = "STORAGE_FULL"
	StatusDraining     DriveStatus = "DRAINING"
	StatusDisabled     DriveStatus = "DISABLED"
)

// DriveHeadroom is kept free on every account so Google's own overhead and
// stale usage figures never push it over its limit.
const DriveHeadroom = 256 << 20

var ErrDriveInUse = errors.New("drive account still holds Pinakes data")

// DriveAccount is one connected Google Drive. Token is the sealed OAuth token
// (keys.PurposeToken, bound to the account ID); it never leaves the server.
// GoogleID (Google's stable permissionId) identifies the account across
// reconnects; the email is only a label and may change.
type DriveAccount struct {
	ID          bson.ObjectID `bson:"_id" json:"id"`
	GoogleID    string        `bson:"googleId,omitempty" json:"googleId,omitempty"`
	Email       string        `bson:"email" json:"email"`
	DisplayName string        `bson:"displayName,omitempty" json:"displayName,omitempty"`
	FolderID    string        `bson:"folderId" json:"-"`
	Token       []byte        `bson:"token" json:"-"`

	Auth    AuthState    `bson:"auth" json:"auth"`
	Storage StorageState `bson:"storage" json:"storage"`
	Status  DriveStatus  `bson:"-" json:"status"` // set by Describe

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

	ThrottledUntil     time.Time `bson:"throttledUntil" json:"throttledUntil,omitzero"`
	UnavailableUntil   time.Time `bson:"unavailableUntil,omitempty" json:"unavailableUntil,omitzero"`
	LastAPISuccessAt   time.Time `bson:"lastApiSuccessAt,omitempty" json:"lastApiSuccessAt,omitzero"`
	LastTokenRefreshAt time.Time `bson:"lastTokenRefreshAt,omitempty" json:"lastTokenRefreshAt,omitzero"`
	LastError          string    `bson:"lastError,omitempty" json:"lastError,omitempty"` // error class, never raw provider text
	LastErrorAt        time.Time `bson:"lastErrorAt,omitempty" json:"lastErrorAt,omitzero"`
	CreatedAt          time.Time `bson:"createdAt" json:"createdAt"`
	HasCredentials     bool      `bson:"-" json:"hasCredentials"`
}

// Used is the best estimate of occupied bytes, including in-flight uploads.
func (d *DriveAccount) Used() int64 { return d.QuotaUsage + d.UnaccountedBytes + d.ReservedBytes }

// Readable reports whether stored chunks can be fetched (auth is all reads need).
func (d *DriveAccount) Readable() bool { return d.Auth == AuthOK }

// Describe sets Status from the stored states. Order matters: what the Owner
// must act on comes first.
func (d *DriveAccount) Describe(now time.Time) {
	switch {
	case d.Auth == AuthRequired:
		d.Status = StatusAuthRequired
	case d.Storage == StorageDisabled:
		d.Status = StatusDisabled
	case d.Storage == StorageDraining:
		d.Status = StatusDraining
	case d.ThrottledUntil.After(now):
		d.Status = StatusRateLimited
	case d.UnavailableUntil.After(now):
		d.Status = StatusUnavailable
	case d.Storage == StorageFull:
		d.Status = StatusFull
	default:
		d.Status = StatusHealthy
	}
}

func (s *Store) drives() *mongo.Collection { return s.DB.Collection("drives") }

func (s *Store) DriveByEmail(ctx context.Context, email string) (*DriveAccount, error) {
	return s.findDrive(ctx, bson.M{"email": email})
}

func (s *Store) DriveByGoogleID(ctx context.Context, googleID string) (*DriveAccount, error) {
	return s.findDrive(ctx, bson.M{"googleId": googleID})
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
	if d.Auth == "" {
		d.Auth = AuthOK
	}
	if d.Storage == "" {
		d.Storage = StorageActive
	}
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

// placeable selects accounts that may receive new chunks at now.
func placeable(now time.Time) bson.M {
	return bson.M{
		"auth": AuthOK, "storage": StorageActive,
		"throttledUntil":   bson.M{"$not": bson.M{"$gt": now}},
		"unavailableUntil": bson.M{"$not": bson.M{"$gt": now}},
	}
}

// PlacementCandidates returns accounts that may receive new chunks now.
func (s *Store) PlacementCandidates(ctx context.Context, now time.Time) ([]DriveAccount, error) {
	cur, err := s.drives().Find(ctx, placeable(now), options.Find().SetSort(bson.M{"createdAt": 1}))
	if err != nil {
		return nil, err
	}
	out := []DriveAccount{}
	return out, cur.All(ctx, &out)
}

// Identity is what Google tells us about the account behind a token.
type Identity struct {
	GoogleID, Email, DisplayName string
}

// SetDriveGrant stores a new or refreshed OAuth token: the account is
// authorized again and its last-refresh time is updated. identity, when
// given (after a consent), refreshes the labels.
func (s *Store) SetDriveGrant(ctx context.Context, id bson.ObjectID, sealed []byte, identity *Identity) error {
	set := bson.M{"token": sealed, "auth": AuthOK, "lastTokenRefreshAt": time.Now().UTC()}
	if identity != nil {
		set["googleId"], set["email"] = identity.GoogleID, identity.Email
		if identity.DisplayName != "" {
			set["displayName"] = identity.DisplayName
		}
	}
	_, err := s.drives().UpdateOne(ctx, bson.M{"_id": id}, bson.M{"$set": set, "$unset": bson.M{"lastError": "", "lastErrorAt": ""}})
	return err
}

// SetDriveAuthRequired records that Google rejected the grant (invalid_grant).
func (s *Store) SetDriveAuthRequired(ctx context.Context, id bson.ObjectID) error {
	_, err := s.drives().UpdateOne(ctx, bson.M{"_id": id}, bson.M{"$set": bson.M{
		"auth": AuthRequired, "lastError": "auth_required", "lastErrorAt": time.Now().UTC(),
	}})
	return err
}

// SetDriveStorage changes the pool role (Owner pause/resume, draining).
func (s *Store) SetDriveStorage(ctx context.Context, id bson.ObjectID, state StorageState) error {
	_, err := s.drives().UpdateOne(ctx, bson.M{"_id": id}, bson.M{"$set": bson.M{"storage": state}})
	return err
}

// NoteDriveSuccess records the last successful API call and closes the breaker.
func (s *Store) NoteDriveSuccess(ctx context.Context, id bson.ObjectID, at time.Time) error {
	_, err := s.drives().UpdateOne(ctx, bson.M{"_id": id},
		bson.M{"$set": bson.M{"lastApiSuccessAt": at}, "$unset": bson.M{"unavailableUntil": ""}})
	return err
}

// NoteDriveError records a sanitized error class.
func (s *Store) NoteDriveError(ctx context.Context, id bson.ObjectID, class string) error {
	_, err := s.drives().UpdateOne(ctx, bson.M{"_id": id}, bson.M{"$set": bson.M{"lastError": class, "lastErrorAt": time.Now().UTC()}})
	return err
}

// SetDriveUnavailable opens the account's circuit until the given time.
func (s *Store) SetDriveUnavailable(ctx context.Context, id bson.ObjectID, until time.Time) error {
	_, err := s.drives().UpdateOne(ctx, bson.M{"_id": id}, bson.M{"$set": bson.M{"unavailableUntil": until}})
	return err
}

// unaccountedTrust is how long Pinakes keeps counting its own writes on top
// of Google's usage figure; Google reflects new files well within it.
const unaccountedTrust = 24 * time.Hour

// SetDriveQuota stores fresh figures from Google and flips the storage state
// between ACTIVE and FULL (DRAINING/DISABLED are left alone). Google's usage
// lags behind recent uploads, so bytes Pinakes wrote are only written off as
// far as the reported usage actually grew; after unaccountedTrust Google's
// figure wins.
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
		"quotaLimit": limit, "quotaUsage": usage, "quotaCheckedAt": now, "lastApiSuccessAt": now,
		"unaccountedBytes": pending,
		"unaccountedSince": bson.M{"$cond": bson.A{bson.M{"$eq": bson.A{pending, 0}}, "$$REMOVE", "$unaccountedSince"}},
		"storage": bson.M{"$cond": bson.A{
			bson.M{"$in": bson.A{"$storage", bson.A{StorageActive, StorageFull}}},
			bson.M{"$cond": bson.A{full, StorageFull, StorageActive}},
			"$storage",
		}},
	}}})
	return err
}

// ReserveOnDrive atomically books n bytes of physical space, failing (false)
// when the account may not take new chunks or would exceed its limit.
func (s *Store) ReserveOnDrive(ctx context.Context, id bson.ObjectID, n int64, now time.Time) (bool, error) {
	filter := placeable(now)
	filter["_id"] = id
	filter["$or"] = bson.A{
		bson.M{"quotaLimit": 0},
		bson.M{"$expr": bson.M{"$lte": bson.A{
			bson.M{"$add": bson.A{"$quotaUsage", "$unaccountedBytes", "$reservedBytes", n, DriveHeadroom}}, "$quotaLimit",
		}}},
	}
	res, err := s.drives().UpdateOne(ctx, filter, bson.M{"$inc": bson.M{"reservedBytes": n}})
	if err != nil {
		return false, err
	}
	return res.ModifiedCount == 1, nil
}

// ReleaseOnDrive ends a reservation; stored bytes stay counted until Google's
// usage figure catches up at the next quota refresh.
// ResetDriveReservations clears per-chunk reservations left by a process that
// stopped mid-upload. Reservations only live as long as a chunk PUT, so at
// startup (Pinakes runs as a single instance) none can be legitimate. It
// returns how many accounts had a leftover.
func (s *Store) ResetDriveReservations(ctx context.Context) (int64, error) {
	res, err := s.drives().UpdateMany(ctx, bson.M{"reservedBytes": bson.M{"$ne": 0}}, bson.M{"$set": bson.M{"reservedBytes": 0}})
	if err != nil {
		return 0, err
	}
	return res.ModifiedCount, nil
}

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
	_, err := s.drives().UpdateOne(ctx, bson.M{"_id": id}, bson.M{"$set": bson.M{
		"throttledUntil": until, "lastError": "rate_limited", "lastErrorAt": time.Now().UTC(),
	}})
	return err
}

// MarkDriveFull is used when Google rejects an upload for lack of space.
func (s *Store) MarkDriveFull(ctx context.Context, id bson.ObjectID) error {
	_, err := s.drives().UpdateOne(ctx, bson.M{"_id": id, "storage": StorageActive}, bson.M{"$set": bson.M{"storage": StorageFull}})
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
