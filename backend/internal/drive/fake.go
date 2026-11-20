package drive

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"io"
	"strconv"
	"sync"
	"time"
)

type Op string

const (
	OpUpload   Op = "upload"
	OpDownload Op = "download"
	OpDelete   Op = "delete"
	OpQuota    Op = "quota"
	OpList     Op = "list"
)

// FakeDrive is an in-memory Provider with fault injection for tests.
type FakeDrive struct {
	mu      sync.Mutex
	objects map[string][]byte
	meta    map[string]Object // name and creation time, for List
	nextID  int
	limit   int64
	usage   int64 // bytes used outside Pinakes (simulates a shared Google account)

	// Fault, when set, runs before every operation; a non-nil error aborts it.
	// id is the object ID (empty for upload/quota), name is the upload name.
	Fault func(op Op, id, name string) error
	// FailUploadAfter, when > 0, makes the next upload fail after reading that
	// many bytes, simulating a connection drop mid-transfer. It resets after firing.
	FailUploadAfter int64
}

func NewFakeDrive(limit int64) *FakeDrive {
	return &FakeDrive{objects: map[string][]byte{}, meta: map[string]Object{}, limit: limit}
}

var _ Provider = (*FakeDrive)(nil)

func (f *FakeDrive) Upload(ctx context.Context, name string, r io.Reader, size int64) (string, error) {
	if err := f.check(ctx, OpUpload, "", name); err != nil {
		return "", err
	}
	f.mu.Lock()
	failAfter := f.FailUploadAfter
	f.FailUploadAfter = 0
	f.mu.Unlock()

	if failAfter > 0 {
		_, _ = io.CopyN(io.Discard, r, failAfter)
		return "", fmt.Errorf("fake drive: connection dropped after %d bytes", failAfter)
	}
	var buf bytes.Buffer
	if _, err := io.CopyN(&buf, r, size); err != nil {
		return "", fmt.Errorf("fake drive: short upload: %w", err)
	}
	if extra, _ := io.CopyN(io.Discard, r, 1); extra != 0 {
		return "", fmt.Errorf("fake drive: body longer than declared size %d", size)
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	if f.limit > 0 && f.usage+f.storedLocked()+size > f.limit {
		return "", ErrQuotaExceeded
	}
	f.nextID++
	id := "fake-" + strconv.Itoa(f.nextID)
	f.objects[id] = buf.Bytes()
	f.meta[id] = Object{ID: id, Name: name, Size: size, Created: time.Now().UTC()}
	return id, nil
}

func (f *FakeDrive) Download(ctx context.Context, id string) (io.ReadCloser, error) {
	if err := f.check(ctx, OpDownload, id, ""); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.objects[id]
	if !ok {
		return nil, ErrNotFound
	}
	return io.NopCloser(bytes.NewReader(bytes.Clone(b))), nil
}

func (f *FakeDrive) DownloadRange(ctx context.Context, id string, off, n int64) (io.ReadCloser, error) {
	if err := f.check(ctx, OpDownload, id, ""); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.objects[id]
	if !ok {
		return nil, ErrNotFound
	}
	if off < 0 || n < 0 || off+n > int64(len(b)) {
		return nil, fmt.Errorf("fake drive: range %d+%d outside object of %d bytes", off, n, len(b))
	}
	return io.NopCloser(bytes.NewReader(bytes.Clone(b[off : off+n]))), nil
}

func (f *FakeDrive) Delete(ctx context.Context, id string) error {
	if err := f.check(ctx, OpDelete, id, ""); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.objects[id]; !ok {
		return ErrNotFound
	}
	delete(f.objects, id)
	delete(f.meta, id)
	return nil
}

func (f *FakeDrive) MD5(ctx context.Context, id string) (string, error) {
	if err := f.check(ctx, OpQuota, id, ""); err != nil {
		return "", err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.objects[id]
	if !ok {
		return "", ErrNotFound
	}
	sum := md5.Sum(b)
	return hex.EncodeToString(sum[:]), nil
}

func (f *FakeDrive) List(ctx context.Context) ([]Object, error) {
	if err := f.check(ctx, OpList, "", ""); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]Object, 0, len(f.meta))
	for _, o := range f.meta {
		out = append(out, o)
	}
	return out, nil
}

// Put stores an object directly, as if something else had uploaded it (tests:
// crash leftovers, foreign files). created backdates it.
func (f *FakeDrive) Put(name string, data []byte, created time.Time) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nextID++
	id := "fake-" + strconv.Itoa(f.nextID)
	f.objects[id] = data
	f.meta[id] = Object{ID: id, Name: name, Size: int64(len(data)), Created: created}
	return id
}

// Has reports whether an object exists.
func (f *FakeDrive) Has(id string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.objects[id]
	return ok
}

func (f *FakeDrive) Quota(ctx context.Context) (Quota, error) {
	if err := f.check(ctx, OpQuota, "", ""); err != nil {
		return Quota{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return Quota{Limit: f.limit, Usage: f.usage + f.storedLocked()}, nil
}

// SetForeignUsage simulates space taken on the account by non-Pinakes data.
func (f *FakeDrive) SetForeignUsage(n int64) {
	f.mu.Lock()
	f.usage = n
	f.mu.Unlock()
}

// Corrupt flips one byte of a stored object, simulating silent corruption.
func (f *FakeDrive) Corrupt(id string, offset int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.objects[id][offset] ^= 0xFF
}

// Remove deletes an object behind the app's back (e.g. user deleted it in Drive UI).
func (f *FakeDrive) Remove(id string) {
	f.mu.Lock()
	delete(f.objects, id)
	delete(f.meta, id)
	f.mu.Unlock()
}

func (f *FakeDrive) Len() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.objects)
}

func (f *FakeDrive) check(ctx context.Context, op Op, id, name string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	fault := f.Fault
	f.mu.Unlock()
	if fault != nil {
		return fault(op, id, name)
	}
	return nil
}

func (f *FakeDrive) storedLocked() int64 {
	var n int64
	for _, b := range f.objects {
		n += int64(len(b))
	}
	return n
}
