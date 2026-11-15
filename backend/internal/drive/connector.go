package drive

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"golang.org/x/oauth2"
	gdrive "google.golang.org/api/drive/v3"
	"google.golang.org/api/option"
)

// Identity is the Google account behind a token. GoogleID (the Drive
// permissionId) is stable; Email and DisplayName are labels that may change.
type Identity struct {
	GoogleID, Email, DisplayName string
}

// Connector runs the OAuth consent for a Drive account. The Google
// implementation talks to Google; FakeConnector simulates it for tests.
type Connector interface {
	// AuthURL starts consent. loginHint preselects an account on reconnects.
	AuthURL(state, verifier, loginHint string) string
	Exchange(ctx context.Context, code, verifier string) (*oauth2.Token, error)
	Identify(ctx context.Context, tok *oauth2.Token) (Identity, error)
	CreateFolder(ctx context.Context, tok *oauth2.Token) (string, error)
	Revoke(ctx context.Context, tok *oauth2.Token) error
	// Client builds the Provider for a stored token; onRefresh persists refreshed tokens.
	Client(ctx context.Context, tok *oauth2.Token, folderID string, onRefresh func(*oauth2.Token)) (Provider, error)
	// Refresh forces a token refresh, to tell a stale access token from a revoked grant.
	Refresh(ctx context.Context, tok *oauth2.Token) (*oauth2.Token, error)
}

// GoogleConnector uses Google's OAuth 2.0 with PKCE (S256) and offline access.
type GoogleConnector struct{ Config *oauth2.Config }

func NewGoogleConnector(clientID, clientSecret, redirectURL string) *GoogleConnector {
	return &GoogleConnector{Config: oauthConfig(clientID, clientSecret, redirectURL)}
}

func (g *GoogleConnector) AuthURL(state, verifier, loginHint string) string {
	opts := []oauth2.AuthCodeOption{oauth2.AccessTypeOffline, oauth2.ApprovalForce, oauth2.S256ChallengeOption(verifier)}
	if loginHint != "" {
		opts = append(opts, oauth2.SetAuthURLParam("login_hint", loginHint))
	}
	return g.Config.AuthCodeURL(state, opts...)
}

func (g *GoogleConnector) Exchange(ctx context.Context, code, verifier string) (*oauth2.Token, error) {
	tok, err := g.Config.Exchange(ctx, code, oauth2.VerifierOption(verifier))
	return tok, mapErr(err)
}

func (g *GoogleConnector) service(ctx context.Context, tok *oauth2.Token) (*gdrive.Service, error) {
	return gdrive.NewService(ctx, option.WithTokenSource(g.Config.TokenSource(ctx, tok)))
}

func (g *GoogleConnector) Identify(ctx context.Context, tok *oauth2.Token) (Identity, error) {
	svc, err := g.service(ctx, tok)
	if err != nil {
		return Identity{}, err
	}
	about, err := svc.About.Get().Fields("user(emailAddress,displayName,permissionId)").Context(ctx).Do()
	if err != nil {
		return Identity{}, mapErr(err)
	}
	if about.User == nil || about.User.PermissionId == "" {
		return Identity{}, fmt.Errorf("drive: Google returned no account identity")
	}
	return Identity{GoogleID: about.User.PermissionId, Email: strings.ToLower(about.User.EmailAddress), DisplayName: about.User.DisplayName}, nil
}

// CreateFolder creates the account's Pinakes folder that holds all chunk objects.
func (g *GoogleConnector) CreateFolder(ctx context.Context, tok *oauth2.Token) (string, error) {
	svc, err := g.service(ctx, tok)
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

// Revoke invalidates the grant at Google (disconnect, wrong-account consent).
func (g *GoogleConnector) Revoke(ctx context.Context, tok *oauth2.Token) error {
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

func (g *GoogleConnector) Client(ctx context.Context, tok *oauth2.Token, folderID string, onRefresh func(*oauth2.Token)) (Provider, error) {
	return NewGoogle(ctx, g.Config, tok, folderID, onRefresh)
}

func (g *GoogleConnector) Refresh(ctx context.Context, tok *oauth2.Token) (*oauth2.Token, error) {
	expired := *tok
	expired.AccessToken = "" // an empty access token makes the library use the refresh grant
	t, err := g.Config.TokenSource(ctx, &expired).Token()
	return t, mapErr(err)
}
