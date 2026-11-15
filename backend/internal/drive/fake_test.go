package drive

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"golang.org/x/oauth2"
	"google.golang.org/api/googleapi"
)

func TestFakeDriveRoundTripAndQuota(t *testing.T) {
	ctx := context.Background()
	f := NewFakeDrive(10)
	f.SetForeignUsage(4)

	id, err := f.Upload(ctx, "a", strings.NewReader("hello"), 5)
	if err != nil {
		t.Fatal(err)
	}
	rc, err := f.Download(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(rc)
	if string(got) != "hello" {
		t.Fatalf("got %q", got)
	}
	if q, _ := f.Quota(ctx); q.Usage != 9 || q.Limit != 10 {
		t.Fatalf("quota = %+v", q)
	}
	if _, err := f.Upload(ctx, "b", strings.NewReader("xx"), 2); !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("want ErrQuotaExceeded, got %v", err)
	}
	if err := f.Delete(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Download(ctx, id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestFakeDriveRejectsSizeMismatch(t *testing.T) {
	f := NewFakeDrive(0)
	if _, err := f.Upload(context.Background(), "a", strings.NewReader("abc"), 4); err == nil {
		t.Fatal("short body accepted")
	}
	if _, err := f.Upload(context.Background(), "a", strings.NewReader("abcde"), 4); err == nil {
		t.Fatal("long body accepted")
	}
	if f.Len() != 0 {
		t.Fatal("failed uploads must not store objects")
	}
}

func TestFakeDriveFaults(t *testing.T) {
	ctx := context.Background()
	f := NewFakeDrive(0)
	id, _ := f.Upload(ctx, "a", bytes.NewReader([]byte{1, 2, 3}), 3)

	f.Fault = func(op Op, gotID, _ string) error {
		if op == OpDownload && gotID == id {
			return ErrRateLimited
		}
		return nil
	}
	if _, err := f.Download(ctx, id); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("want ErrRateLimited, got %v", err)
	}
	f.Fault = nil

	f.FailUploadAfter = 2
	if _, err := f.Upload(ctx, "b", bytes.NewReader([]byte{9, 9, 9}), 3); err == nil {
		t.Fatal("mid-transfer failure not injected")
	}
	if _, err := f.Upload(ctx, "c", bytes.NewReader([]byte{9}), 1); err != nil {
		t.Fatalf("FailUploadAfter should reset after firing: %v", err)
	}

	f.Corrupt(id, 0)
	rc, _ := f.Download(ctx, id)
	got, _ := io.ReadAll(rc)
	if got[0] == 1 {
		t.Fatal("corruption not applied")
	}

	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := f.Quota(cctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("want context.Canceled, got %v", err)
	}
}

func TestErrorClassification(t *testing.T) {
	resp := func(code int) *http.Response { return &http.Response{StatusCode: code} }
	for _, tc := range []struct {
		err  error
		want error
	}{
		{&oauth2.RetrieveError{ErrorCode: "invalid_grant", Response: resp(400)}, ErrAuth},
		{&oauth2.RetrieveError{Response: resp(503)}, ErrUnavailable},
		{&oauth2.RetrieveError{Response: resp(429)}, ErrRateLimited},
		{&oauth2.RetrieveError{Response: resp(401)}, ErrAuth},
		{&url.Error{Op: "Post", URL: "https://oauth2.googleapis.com/token", Err: &net.DNSError{IsTimeout: true}}, ErrUnavailable},
		{context.DeadlineExceeded, ErrUnavailable},
		{&googleapi.Error{Code: 503}, ErrUnavailable},
		{&googleapi.Error{Code: 404}, ErrNotFound},
		{&googleapi.Error{Code: 403, Errors: []googleapi.ErrorItem{{Reason: "storageQuotaExceeded"}}}, ErrQuotaExceeded},
		{&googleapi.Error{Code: 403, Errors: []googleapi.ErrorItem{{Reason: "userRateLimitExceeded"}}}, ErrRateLimited},
	} {
		if got := mapErr(tc.err); !errors.Is(got, tc.want) {
			t.Errorf("mapErr(%v) = %v, want %v", tc.err, got, tc.want)
		}
	}
	if Class(mapErr(&oauth2.RetrieveError{Response: resp(502)})) != "unavailable" {
		t.Fatal("a token endpoint outage must not read as a revoked grant")
	}
}
