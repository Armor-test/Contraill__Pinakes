package api

import (
	"context"
	"encoding/json"
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/Contraill/Pinakes/backend/internal/auth"
	"github.com/Contraill/Pinakes/backend/internal/drive"
	"github.com/Contraill/Pinakes/backend/internal/keys"
	"github.com/Contraill/Pinakes/backend/internal/recovery"
	"github.com/Contraill/Pinakes/backend/internal/store"
	"go.mongodb.org/mongo-driver/v2/bson"
	"golang.org/x/oauth2"
)

const oauthStateCookie = "pinakes_oauth_state"

func (s *Server) driveConfigured(w http.ResponseWriter) bool {
	if s.Connector == nil || s.Pool == nil {
		writeError(w, http.StatusNotImplemented, "drive_not_configured")
		return false
	}
	return true
}

func (s *Server) listDrives(w http.ResponseWriter, r *http.Request, _ *store.User) {
	accs, err := s.Store.ListDrives(r.Context())
	if err != nil {
		fail(w, r, err)
		return
	}
	creds, err := s.Store.DrivesWithCredentials(r.Context())
	if err != nil {
		fail(w, r, err)
		return
	}
	now := time.Now()
	for i := range accs {
		accs[i].HasCredentials = creds[accs[i].ID]
		accs[i].Describe(now)
	}
	writeJSON(w, http.StatusOK, accs) // quota figures are refreshed in the background
}

// connectDrive starts Google consent. With driveId it reauthorizes that
// account: Google preselects its email (login_hint) and the callback accepts
// only the same Google account. PKCE protects the code exchange.
func (s *Server) connectDrive(w http.ResponseWriter, r *http.Request, owner *store.User) {
	if !s.driveConfigured(w) {
		return
	}
	var body struct {
		DriveID string `json:"driveId"`
	}
	if r.ContentLength > 0 && !readJSON(w, r, &body) {
		return
	}
	st := store.OAuthState{ID: auth.NewToken(), Verifier: oauth2.GenerateVerifier(), OwnerID: owner.ID,
		ExpiresAt: time.Now().Add(10 * time.Minute)}
	hint := ""
	if body.DriveID != "" {
		id, err := bson.ObjectIDFromHex(body.DriveID)
		if err != nil {
			writeError(w, http.StatusNotFound, "not_found")
			return
		}
		acc, err := s.Store.Drive(r.Context(), id)
		if err != nil {
			fail(w, r, err)
			return
		}
		st.Target, hint = &acc.ID, acc.Email
	}
	if err := s.Store.PutOAuthState(r.Context(), st); err != nil {
		fail(w, r, err)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: oauthStateCookie, Value: st.ID, Path: "/api/v1/drive/callback", MaxAge: 600,
		HttpOnly: true, Secure: s.Config.CookieSecure, SameSite: http.SameSiteLaxMode,
	})
	writeJSON(w, http.StatusOK, map[string]string{"url": s.Connector.AuthURL(st.ID, st.Verifier, hint)})
}

func backToPool(w http.ResponseWriter, r *http.Request, result string, extra url.Values) {
	q := url.Values{"drive": {result}}
	for k, v := range extra {
		q[k] = v
	}
	http.Redirect(w, r, "/?"+q.Encode()+"#/pool", http.StatusSeeOther)
}

// driveCallback finishes consent. The state must match both the browser's
// cookie and an unused server-side record. The Google account is identified
// by its stable ID: a known account is reattached (never duplicated), and a
// reconnect for a different account is refused and its fresh grant revoked.
func (s *Server) driveCallback(w http.ResponseWriter, r *http.Request, owner *store.User) {
	if !s.driveConfigured(w) {
		return
	}
	q := r.URL.Query()
	c, err := r.Cookie(oauthStateCookie)
	if err != nil || !auth.ConstantTimeEqual(c.Value, q.Get("state")) {
		writeError(w, http.StatusBadRequest, "invalid_oauth_state")
		return
	}
	http.SetCookie(w, &http.Cookie{Name: oauthStateCookie, Path: "/api/v1/drive/callback", MaxAge: -1})
	ctx := r.Context()
	st, err := s.Store.TakeOAuthState(ctx, q.Get("state"))
	if err != nil || st.OwnerID != owner.ID {
		writeError(w, http.StatusBadRequest, "invalid_oauth_state")
		return
	}
	if q.Get("error") != "" {
		backToPool(w, r, "denied", nil)
		return
	}
	tok, err := s.Connector.Exchange(ctx, q.Get("code"), st.Verifier)
	if err != nil || tok.RefreshToken == "" {
		slog.WarnContext(ctx, "drive oauth exchange failed", "class", drive.Class(err))
		backToPool(w, r, "failed", nil)
		return
	}
	id, err := s.Connector.Identify(ctx, tok)
	if err != nil {
		slog.WarnContext(ctx, "drive identity lookup failed", "class", drive.Class(err))
		backToPool(w, r, "failed", nil)
		return
	}
	identity := &store.Identity{GoogleID: id.GoogleID, Email: id.Email, DisplayName: id.DisplayName}

	existing, err := s.Store.DriveByGoogleID(ctx, id.GoogleID)
	if errors.Is(err, store.ErrNotFound) {
		existing, err = s.Store.DriveByEmail(ctx, id.Email) // accounts connected before IDs were stored
		if err == nil && existing.GoogleID != "" && existing.GoogleID != id.GoogleID {
			existing, err = nil, store.ErrNotFound // same address, different Google account
		}
	}
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		fail(w, r, err)
		return
	}
	if st.Target != nil && (existing == nil || existing.ID != *st.Target) {
		// The Owner asked to reconnect one account but authorized another.
		expected, _ := s.Store.Drive(ctx, *st.Target)
		_ = s.Connector.Revoke(context.WithoutCancel(ctx), tok)
		s.audit(r, owner.Username, "drive.reconnect_wrong_account", id.Email, "")
		extra := url.Values{"got": {id.Email}}
		if expected != nil {
			extra.Set("expected", expected.Email)
		}
		backToPool(w, r, "wrong_account", extra)
		return
	}

	result := "connected"
	if existing != nil { // reattach: same identity, metadata and chunk mappings untouched
		if err := s.Store.SetDriveGrant(ctx, existing.ID, s.Pool.SealToken(existing.ID, tok), identity); err != nil {
			fail(w, r, err)
			return
		}
		s.Pool.Forget(existing.ID)
		result = "reconnected"
		s.audit(r, owner.Username, "drive.reconnect", id.Email, "")
		_ = s.Engine.RefreshQuota(ctx, existing.ID)
	} else {
		folder, err := s.Connector.CreateFolder(ctx, tok)
		if err != nil {
			slog.WarnContext(ctx, "drive folder creation failed", "class", drive.Class(err))
			backToPool(w, r, "failed", nil)
			return
		}
		acc := &store.DriveAccount{ID: bson.NewObjectID(), GoogleID: id.GoogleID, Email: id.Email,
			DisplayName: id.DisplayName, FolderID: folder, LastTokenRefreshAt: time.Now().UTC()}
		acc.Token = s.Pool.SealToken(acc.ID, tok)
		if err := s.Store.CreateDrive(ctx, acc); err != nil {
			fail(w, r, err)
			return
		}
		s.audit(r, owner.Username, "drive.connect", id.Email, "")
		if err := s.Engine.RefreshQuota(ctx, acc.ID); err != nil {
			slog.WarnContext(ctx, "quota read after connect failed", "drive", acc.ID.Hex(), "class", drive.Class(err))
		}
	}
	backToPool(w, r, result, nil)
}

// removeDrive disconnects an account that holds no Pinakes data: deletes the
// record, removes the empty Pinakes folder and revokes the grant at Google.
func (s *Server) removeDrive(w http.ResponseWriter, r *http.Request, owner *store.User) {
	id, ok := pathID(w, r, "driveId")
	if !ok {
		return
	}
	acc, err := s.Store.Drive(r.Context(), id)
	if err != nil {
		fail(w, r, err)
		return
	}
	var prov drive.Provider
	if s.Pool != nil {
		prov, _ = s.Pool.Get(r.Context(), id) // before deleting: needs the stored token
	}
	if err := s.Store.DeleteDrive(r.Context(), id); err != nil {
		fail(w, r, err)
		return
	}
	if s.Pool != nil {
		s.Pool.Forget(id)
		ctx := context.WithoutCancel(r.Context())
		if prov != nil {
			if err := prov.Delete(ctx, acc.FolderID); err != nil && !errors.Is(err, drive.ErrNotFound) {
				slog.WarnContext(ctx, "could not delete Pinakes folder", "drive", id.Hex(), "class", drive.Class(err))
			}
		}
		if tok, err := s.Pool.OpenToken(acc); err == nil {
			if err := s.Connector.Revoke(ctx, tok); err != nil {
				slog.WarnContext(ctx, "token revoke failed", "drive", id.Hex(), "error", err)
			}
		}
	}
	s.audit(r, owner.Username, "drive.disconnect", acc.Email, "")
	w.WriteHeader(http.StatusNoContent)
}

// updateDrive lets the owner stop (or resume) new uploads to an account; its
// existing data stays readable either way.
func (s *Server) updateDrive(w http.ResponseWriter, r *http.Request, owner *store.User) {
	id, ok := pathID(w, r, "driveId")
	if !ok {
		return
	}
	var body struct {
		Disabled bool `json:"disabled"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	acc, err := s.Store.Drive(r.Context(), id)
	if err != nil {
		fail(w, r, err)
		return
	}
	next := store.StorageActive
	if body.Disabled {
		next = store.StorageDisabled
	}
	if err := s.Store.SetDriveStorage(r.Context(), id, next); err != nil {
		fail(w, r, err)
		return
	}
	if next == store.StorageActive { // may land on FULL
		_ = s.Engine.RefreshQuota(r.Context(), id)
	}
	s.audit(r, owner.Username, "drive."+map[bool]string{true: "disable", false: "enable"}[body.Disabled], acc.Email, "")
	acc, err = s.Store.Drive(r.Context(), id)
	if err != nil {
		fail(w, r, err)
		return
	}
	acc.Describe(time.Now())
	writeJSON(w, http.StatusOK, acc)
}

// --- Test stacks only (PINAKES_FAKE_DRIVE=1) --------------------------------

var fakeConsentPage = template.Must(template.New("consent").Parse(`<!doctype html>
<html lang="en"><meta charset="utf-8"><title>Simulated Google sign-in</title>
<body style="font-family:sans-serif;max-width:28rem;margin:3rem auto">
<h1>Simulated Google consent</h1>
<p>Test stack only: choose the Google account to authorize.</p>
<form method="get" action="/api/v1/drive/callback">
<input type="hidden" name="state" value="{{.State}}">
<label>Google account <input name="code" value="{{.Hint}}" aria-label="Google account"></label>
<button>Allow</button>
</form>
<form method="get" action="/api/v1/drive/callback">
<input type="hidden" name="state" value="{{.State}}"><input type="hidden" name="error" value="access_denied">
<button>Cancel</button>
</form>`))

func (s *Server) fakeConsent(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = fakeConsentPage.Execute(w, map[string]string{"State": r.URL.Query().Get("state"), "Hint": r.URL.Query().Get("login_hint")})
}

// fakeRevoke simulates the user removing Pinakes from a Google account.
func (s *Server) fakeRevoke(w http.ResponseWriter, r *http.Request, _ *store.User) {
	fc, ok := s.Connector.(*drive.FakeConnector)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	var body struct {
		Email string `json:"email"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	fc.RevokeEmail(body.Email)
	w.WriteHeader(http.StatusNoContent)
}

type driveCredentials struct {
	Email    string `json:"email"`
	Password string `json:"password"`
	Note     string `json:"note"`
}

// saveCredentials stores optional Google sign-in details for the owner's
// reference. Pinakes never uses them to access Drive (OAuth does that).
func (s *Server) saveCredentials(w http.ResponseWriter, r *http.Request, owner *store.User) {
	id, ok := pathID(w, r, "driveId")
	if !ok {
		return
	}
	var c driveCredentials
	if !readJSON(w, r, &c) {
		return
	}
	if len(c.Email) > 320 || len(c.Password) > 1024 || len(c.Note) > 4000 {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	b, _ := json.Marshal(c)
	if err := s.Store.SetDriveCredentials(r.Context(), id, s.Keys.Seal(keys.PurposeVault, id.Hex(), b)); err != nil {
		fail(w, r, err)
		return
	}
	s.audit(r, owner.Username, "vault.update", id.Hex(), "")
	w.WriteHeader(http.StatusNoContent)
}

// revealCredentials requires the owner's password again and is audited.
func (s *Server) revealCredentials(w http.ResponseWriter, r *http.Request, owner *store.User) {
	id, ok := pathID(w, r, "driveId")
	if !ok {
		return
	}
	var body struct {
		Password string `json:"password"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if !s.limiter.Allow("reveal-user:" + owner.ID.Hex()) {
		writeError(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	if ok, err := auth.VerifyPassword(body.Password, owner.PasswordHash); err != nil || !ok {
		s.audit(r, owner.Username, "vault.reveal_failed", id.Hex(), "")
		writeError(w, http.StatusUnauthorized, "invalid_credentials")
		return
	}
	sealed, err := s.Store.DriveCredentials(r.Context(), id)
	if err != nil {
		fail(w, r, err)
		return
	}
	b, err := s.Keys.Open(keys.PurposeVault, id.Hex(), sealed)
	if err != nil {
		fail(w, r, err)
		return
	}
	var c driveCredentials
	if err := json.Unmarshal(b, &c); err != nil {
		fail(w, r, err)
		return
	}
	s.audit(r, owner.Username, "vault.reveal", id.Hex(), "")
	writeJSON(w, http.StatusOK, c)
}

func (s *Server) deleteCredentials(w http.ResponseWriter, r *http.Request, owner *store.User) {
	id, ok := pathID(w, r, "driveId")
	if !ok {
		return
	}
	if err := s.Store.DeleteDriveCredentials(r.Context(), id); err != nil {
		fail(w, r, err)
		return
	}
	s.audit(r, owner.Username, "vault.delete", id.Hex(), "")
	w.WriteHeader(http.StatusNoContent)
}

// recoveryExport returns what is needed to rebuild the file index and decrypt
// data after losing the server: the master key, Drive accounts (tokens stay
// sealed by that key) and every file manifest. It needs the owner's password,
// and the bundle itself is encrypted with a separate passphrase, so the file
// is useless without it. Decrypt with `pinakes recovery-decrypt`.
func (s *Server) recoveryExport(w http.ResponseWriter, r *http.Request, owner *store.User) {
	var body struct {
		Password   string `json:"password"`
		Passphrase string `json:"passphrase"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if len([]rune(body.Passphrase)) < 12 || len(body.Passphrase) > 1024 {
		writeError(w, http.StatusBadRequest, "weak_passphrase")
		return
	}
	if !s.limiter.Allow("export-user:" + owner.ID.Hex()) {
		writeError(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	if ok, err := auth.VerifyPassword(body.Password, owner.PasswordHash); err != nil || !ok {
		writeError(w, http.StatusUnauthorized, "invalid_credentials")
		return
	}
	plain, err := recovery.Export(r.Context(), s.Store, s.Keys)
	if err != nil {
		fail(w, r, err)
		return
	}
	env, err := keys.SealPassphrase(body.Passphrase, plain)
	if err != nil {
		fail(w, r, err)
		return
	}
	slog.WarnContext(r.Context(), "recovery bundle exported", "by", owner.Username)
	s.audit(r, owner.Username, "recovery.export", "", "")
	w.Header().Set("Content-Disposition", `attachment; filename="pinakes-recovery-`+time.Now().UTC().Format("20060102-150405")+`.json"`)
	writeJSON(w, http.StatusOK, env)
}
