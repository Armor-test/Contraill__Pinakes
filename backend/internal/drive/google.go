package drive

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"sync"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
	gdrive "google.golang.org/api/drive/v3"
	"google.golang.org/api/googleapi"
	"google.golang.org/api/option"
)

// Scope limits Pinakes to files it created itself.
const Scope = gdrive.DriveFileScope

func oauthConfig(clientID, clientSecret, redirectURL string) *oauth2.Config {
	return &oauth2.Config{
		ClientID: clientID, ClientSecret: clientSecret, RedirectURL: redirectURL,
		Scopes: []string{Scope}, Endpoint: google.Endpoint,
	}
}

// Google is a Provider backed by one Google Drive account. All objects live in
// the account's Pinakes folder.
type Google struct {
	svc      *gdrive.Service
	folderID string
}

var _ Provider = (*Google)(nil)

// NewGoogle builds a client whose token refreshes are reported to onRefresh so
// the caller can persist them (encrypted).
func NewGoogle(ctx context.Context, cfg *oauth2.Config, tok *oauth2.Token, folderID string, onRefresh func(*oauth2.Token)) (*Google, error) {
	// Bounded connection setup and response headers: a hung Google endpoint
	// must not block a worker forever. Bodies stream under the caller's context.
	base := &http.Client{Transport: &http.Transport{
		Proxy: http.ProxyFromEnvironment, ForceAttemptHTTP2: true, MaxIdleConnsPerHost: 8,
		TLSHandshakeTimeout: 15 * time.Second, ResponseHeaderTimeout: 90 * time.Second, IdleConnTimeout: 90 * time.Second,
		DialContext: (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
	}}
	hctx := context.WithValue(context.Background(), oauth2.HTTPClient, base)
	ts := oauth2.ReuseTokenSource(tok, &notifyingSource{base: cfg.TokenSource(hctx, tok), last: tok.AccessToken, onRefresh: onRefresh})
	svc, err := gdrive.NewService(ctx, option.WithHTTPClient(oauth2.NewClient(hctx, ts)))
	if err != nil {
		return nil, err
	}
	return &Google{svc: svc, folderID: folderID}, nil
}

type notifyingSource struct {
	mu        sync.Mutex
	base      oauth2.TokenSource
	last      string
	onRefresh func(*oauth2.Token)
}

func (n *notifyingSource) Token() (*oauth2.Token, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	t, err := n.base.Token()
	if err != nil {
		return nil, mapErr(err)
	}
	if t.AccessToken != n.last && n.onRefresh != nil {
		n.last = t.AccessToken
		n.onRefresh(t)
	}
	return t, nil
}

// FolderID is where this account keeps Pinakes objects.
func (g *Google) FolderID() string { return g.folderID }

func (g *Google) Upload(ctx context.Context, name string, r io.Reader, size int64) (string, error) {
	cr := &countingReader{r: r}
	// Resumable upload in 16 MiB pieces; the client retries pieces on transient errors.
	f, err := g.svc.Files.Create(&gdrive.File{Name: name, Parents: []string{g.folderID}}).
		Media(cr, googleapi.ChunkSize(16<<20), googleapi.ContentType("application/octet-stream")).
		Fields("id,size").Context(ctx).Do()
	if err != nil {
		return "", mapErr(err)
	}
	if cr.n != size || f.Size != size {
		_ = g.Delete(context.WithoutCancel(ctx), f.Id)
		return "", fmt.Errorf("drive: uploaded %d bytes (stored %d), expected %d", cr.n, f.Size, size)
	}
	return f.Id, nil
}

func (g *Google) Download(ctx context.Context, id string) (io.ReadCloser, error) {
	res, err := g.svc.Files.Get(id).Context(ctx).Download()
	if err != nil {
		return nil, mapErr(err)
	}
	return res.Body, nil
}

func (g *Google) DownloadRange(ctx context.Context, id string, off, n int64) (io.ReadCloser, error) {
	call := g.svc.Files.Get(id).Context(ctx)
	call.Header().Set("Range", fmt.Sprintf("bytes=%d-%d", off, off+n-1))
	res, err := call.Download()
	if err != nil {
		return nil, mapErr(err)
	}
	if res.StatusCode != http.StatusPartialContent {
		res.Body.Close()
		return nil, fmt.Errorf("drive: range request answered with %s", res.Status)
	}
	return res.Body, nil
}

func (g *Google) Delete(ctx context.Context, id string) error {
	return mapErr(g.svc.Files.Delete(id).Context(ctx).Do())
}

func (g *Google) MD5(ctx context.Context, id string) (string, error) {
	f, err := g.svc.Files.Get(id).Fields("md5Checksum").Context(ctx).Do()
	if err != nil {
		return "", mapErr(err)
	}
	return f.Md5Checksum, nil
}

func (g *Google) List(ctx context.Context) ([]Object, error) {
	out := []Object{}
	// With the drive.file scope this only sees files this OAuth project created.
	q := fmt.Sprintf("'%s' in parents and trashed = false", g.folderID)
	err := g.svc.Files.List().Q(q).Spaces("drive").PageSize(1000).Fields("nextPageToken, files(id,name,size,createdTime)").
		Pages(ctx, func(l *gdrive.FileList) error {
			for _, f := range l.Files {
				t, _ := time.Parse(time.RFC3339, f.CreatedTime)
				out = append(out, Object{ID: f.Id, Name: f.Name, Size: f.Size, Created: t})
			}
			return nil
		})
	return out, mapErr(err)
}

func (g *Google) Quota(ctx context.Context) (Quota, error) {
	about, err := g.svc.About.Get().Fields("storageQuota(limit,usage)").Context(ctx).Do()
	if err != nil {
		return Quota{}, mapErr(err)
	}
	return Quota{Limit: about.StorageQuota.Limit, Usage: about.StorageQuota.Usage}, nil
}

// mapErr turns provider errors into the package's classes. Only a rejected
// grant (invalid_grant and friends) means the Owner must reauthorize; token
// endpoint 5xx, network failures and timeouts are transient.
func mapErr(err error) error {
	if err == nil {
		return nil
	}
	for _, known := range []error{ErrAuth, ErrUnavailable, ErrRateLimited, ErrQuotaExceeded, ErrNotFound} {
		if errors.Is(err, known) {
			return err
		}
	}
	var re *oauth2.RetrieveError
	if errors.As(err, &re) {
		switch {
		case re.ErrorCode == "invalid_grant" || re.ErrorCode == "unauthorized_client" || re.ErrorCode == "invalid_client":
			return fmt.Errorf("%w: token rejected (%s)", ErrAuth, re.ErrorCode)
		case re.Response != nil && re.Response.StatusCode == 429:
			return fmt.Errorf("%w: token endpoint", ErrRateLimited)
		case re.Response != nil && re.Response.StatusCode >= 500:
			return fmt.Errorf("%w: token endpoint returned %d", ErrUnavailable, re.Response.StatusCode)
		case re.Response != nil && (re.Response.StatusCode == 400 || re.Response.StatusCode == 401):
			return fmt.Errorf("%w: token rejected (%d)", ErrAuth, re.Response.StatusCode)
		}
		return fmt.Errorf("%w: token endpoint", ErrUnavailable)
	}
	var ge *googleapi.Error
	if errors.As(err, &ge) {
		reason := ""
		if len(ge.Errors) > 0 {
			reason = ge.Errors[0].Reason
		}
		switch {
		case ge.Code == 404:
			return fmt.Errorf("%w: %v", ErrNotFound, err)
		case ge.Code == 401:
			return fmt.Errorf("%w: %v", ErrAuth, err)
		case reason == "storageQuotaExceeded":
			return fmt.Errorf("%w: %v", ErrQuotaExceeded, err)
		case ge.Code == 429 || reason == "userRateLimitExceeded" || reason == "rateLimitExceeded" || reason == "quotaExceeded":
			return fmt.Errorf("%w: %v", ErrRateLimited, err)
		case ge.Code >= 500:
			return fmt.Errorf("%w: %v", ErrUnavailable, err)
		}
		return err
	}
	var ne net.Error
	if errors.As(err, &ne) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, io.ErrUnexpectedEOF) {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return err
}

type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}
