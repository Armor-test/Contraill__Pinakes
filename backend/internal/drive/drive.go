// Package drive abstracts a single cloud storage account (Google Drive or the
// in-memory FakeDrive used by tests). It stores opaque, already-encrypted blobs;
// it knows nothing about files, chunks, users or keys.
package drive

import (
	"context"
	"errors"
	"io"
	"time"
)

// Provider errors are provider-agnostic so the pool can map them to account
// states (FULL, THROTTLED, AUTH_REQUIRED) without knowing the backend.
var (
	ErrNotFound      = errors.New("drive: object not found")
	ErrQuotaExceeded = errors.New("drive: storage quota exceeded")
	ErrRateLimited   = errors.New("drive: rate limited")
	ErrAuth          = errors.New("drive: authorization required")
	// ErrUnavailable is a transient failure (network, timeout, 5xx); the grant
	// is still valid and the call may be retried later.
	ErrUnavailable = errors.New("drive: temporarily unavailable")
)

// Class names an error for logs and the Owner dashboard without leaking
// provider messages (which may contain file or account details).
func Class(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrAuth):
		return "auth_required"
	case errors.Is(err, ErrRateLimited):
		return "rate_limited"
	case errors.Is(err, ErrQuotaExceeded):
		return "storage_full"
	case errors.Is(err, ErrNotFound):
		return "not_found"
	case errors.Is(err, ErrUnavailable):
		return "unavailable"
	default:
		return "error"
	}
}

type Quota struct {
	Limit int64 // total bytes; 0 means unlimited/unknown
	Usage int64 // bytes used by everything on the account, not only Pinakes
}

type Provider interface {
	// Upload stores exactly size bytes from r and returns the provider object ID.
	Upload(ctx context.Context, name string, r io.Reader, size int64) (string, error)
	Download(ctx context.Context, id string) (io.ReadCloser, error)
	// DownloadRange returns bytes [off, off+n) of an object.
	DownloadRange(ctx context.Context, id string, off, n int64) (io.ReadCloser, error)
	Delete(ctx context.Context, id string) error
	Quota(ctx context.Context) (Quota, error)
	// List returns every object in the account's Pinakes folder.
	List(ctx context.Context) ([]Object, error)
	// MD5 returns the hex MD5 the provider computed over the stored object.
	MD5(ctx context.Context, id string) (string, error)
}

// Object is a file in an account's Pinakes folder.
type Object struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Size    int64     `json:"size"`
	Created time.Time `json:"created"`
}
