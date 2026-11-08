package drive

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
	gdrive "google.golang.org/api/drive/v3"
	"google.golang.org/api/googleapi"
	"google.golang.org/api/option"
)

// Scope limits Pinakes to files it created itself.
const Scope = gdrive.DriveFileScope

func OAuthConfig(clientID, clientSecret, redirectURL string) *oauth2.Config {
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
	ts := oauth2.ReuseTokenSource(tok, &notifyingSource{base: cfg.TokenSource(context.Background(), tok), last: tok.AccessToken, onRefresh: onRefresh})
	svc, err := gdrive.NewService(ctx, option.WithTokenSource(ts))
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

// AccountEmail identifies the Google account behind a fresh token.
func AccountEmail(ctx context.Context, cfg *oauth2.Config, tok *oauth2.Token) (string, error) {
	svc, err := gdrive.NewService(ctx, option.WithTokenSource(cfg.TokenSource(ctx, tok)))
	if err != nil {
		return "", err
	}
	about, err := svc.About.Get().Fields("user(emailAddress)").Context(ctx).Do()
	if err != nil {
		return "", mapErr(err)
	}
	return about.User.EmailAddress, nil
}

// CreateFolder creates the account's Pinakes folder that holds all chunk objects.
func CreateFolder(ctx context.Context, cfg *oauth2.Config, tok *oauth2.Token) (string, error) {
	svc, err := gdrive.NewService(ctx, option.WithTokenSource(cfg.TokenSource(ctx, tok)))
	if err != nil {
		return "", err
	}
	f, err := svc.Files.Create(&gdrive.File{Name: "Pinakes", MimeType: "application/vnd.google-apps.folder"}).
		Fields("id").Context(ctx).Do()
	if err != nil {
		return "", mapErr(err)
	}
	return f.Id, nil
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

func (g *Google) Quota(ctx context.Context) (Quota, error) {
	about, err := g.svc.About.Get().Fields("storageQuota(limit,usage)").Context(ctx).Do()
	if err != nil {
		return Quota{}, mapErr(err)
	}
	return Quota{Limit: about.StorageQuota.Limit, Usage: about.StorageQuota.Usage}, nil
}

// Revoke invalidates the refresh token at Google (used when disconnecting).
func Revoke(ctx context.Context, tok *oauth2.Token) error {
	t := tok.RefreshToken
	if t == "" {
		t = tok.AccessToken
	}
	req, _ := http.NewRequestWithContext(ctx, "POST", "https://oauth2.googleapis.com/revoke",
		strings.NewReader(url.Values{"token": {t}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusBadRequest { // 400: already revoked/expired
		return fmt.Errorf("drive: revoke returned %s", res.Status)
	}
	return nil
}

func mapErr(err error) error {
	if err == nil {
		return nil
	}
	var re *oauth2.RetrieveError
	if errors.As(err, &re) {
		return fmt.Errorf("%w: %v", ErrAuth, err)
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
		}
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
