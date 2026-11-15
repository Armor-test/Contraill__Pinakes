package drive

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/oauth2"
)

// FakeConnector simulates Google consent for test stacks (PINAKES_FAKE_DRIVE).
// Its consent page lets a test pick any email, so connect, reconnect and the
// wrong-account case can be exercised end to end. Each email gets its own
// in-memory FakeDrive; Revoke makes every call on it fail with ErrAuth until
// the account consents again.
type FakeConnector struct {
	// ConsentURL is the local page that plays Google's consent screen.
	ConsentURL string

	mu      sync.Mutex
	drives  map[string]*FakeDrive // by email
	revoked map[string]bool
}

func NewFakeConnector(consentURL string) *FakeConnector {
	return &FakeConnector{ConsentURL: consentURL, drives: map[string]*FakeDrive{}, revoked: map[string]bool{}}
}

func fakeEmail(tok *oauth2.Token) string {
	return strings.TrimPrefix(tok.RefreshToken, "fake-refresh:")
}

// FakeIdentity is the stable identity the fake gives an email.
func FakeIdentity(email string) Identity {
	sum := sha256.Sum256([]byte(email))
	local, _, _ := strings.Cut(email, "@")
	return Identity{GoogleID: "fake-" + hex.EncodeToString(sum[:8]), Email: email, DisplayName: local}
}

func (f *FakeConnector) AuthURL(state, _, loginHint string) string {
	return f.ConsentURL + "?" + url.Values{"state": {state}, "login_hint": {loginHint}}.Encode()
}

// Exchange accepts the email the consent page sent back as the code.
func (f *FakeConnector) Exchange(_ context.Context, code, _ string) (*oauth2.Token, error) {
	email := strings.ToLower(strings.TrimSpace(code))
	if !strings.Contains(email, "@") {
		return nil, fmt.Errorf("%w: invalid fake code", ErrAuth)
	}
	f.mu.Lock()
	delete(f.revoked, email) // a new consent restores access
	f.mu.Unlock()
	return &oauth2.Token{AccessToken: "fake-access", RefreshToken: "fake-refresh:" + email, Expiry: time.Now().Add(time.Hour)}, nil
}

func (f *FakeConnector) Identify(_ context.Context, tok *oauth2.Token) (Identity, error) {
	return FakeIdentity(fakeEmail(tok)), nil
}

func (f *FakeConnector) CreateFolder(context.Context, *oauth2.Token) (string, error) {
	return "fake-folder", nil
}

func (f *FakeConnector) Revoke(_ context.Context, tok *oauth2.Token) error {
	f.RevokeEmail(fakeEmail(tok))
	return nil
}

// RevokeEmail simulates the user removing Pinakes from their Google account.
func (f *FakeConnector) RevokeEmail(email string) {
	f.mu.Lock()
	f.revoked[email] = true
	f.mu.Unlock()
}

func (f *FakeConnector) Drive(email string) *FakeDrive {
	f.mu.Lock()
	defer f.mu.Unlock()
	d := f.drives[email]
	if d == nil {
		d = NewFakeDrive(15 << 30) // a free Google account
		d.Fault = func(Op, string, string) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			if f.revoked[email] {
				return fmt.Errorf("%w: fake grant revoked", ErrAuth)
			}
			return nil
		}
		f.drives[email] = d
	}
	return d
}

func (f *FakeConnector) Client(_ context.Context, tok *oauth2.Token, _ string, _ func(*oauth2.Token)) (Provider, error) {
	return f.Drive(fakeEmail(tok)), nil
}

func (f *FakeConnector) Refresh(_ context.Context, tok *oauth2.Token) (*oauth2.Token, error) {
	f.mu.Lock()
	revoked := f.revoked[fakeEmail(tok)]
	f.mu.Unlock()
	if revoked {
		return nil, fmt.Errorf("%w: invalid_grant (fake)", ErrAuth)
	}
	t := *tok
	t.Expiry = time.Now().Add(time.Hour)
	return &t, nil
}
