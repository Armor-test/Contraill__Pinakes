package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/Contraill/Pinakes/backend/internal/auth"
	"github.com/Contraill/Pinakes/backend/internal/drive"
	"github.com/Contraill/Pinakes/backend/internal/keys"
	"github.com/Contraill/Pinakes/backend/internal/store"
	"go.mongodb.org/mongo-driver/v2/bson"
	"golang.org/x/oauth2"
)

const oauthStateCookie = "pinakes_oauth_state"

func (s *Server) driveConfigured(w http.ResponseWriter) bool {
	if s.OAuth == nil || s.Pool == nil {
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
	for i := range accs {
		accs[i].HasCredentials = creds[accs[i].ID]
		if accs[i].Status == store.DriveActive && accs[i].ThrottledUntil.After(time.Now()) {
			accs[i].Status = store.DriveThrottled
		}
	}
	writeJSON(w, http.StatusOK, accs) // quota figures are refreshed in the background
}

// connectDrive starts Google's consent flow; the browser comes back to driveCallback.
func (s *Server) connectDrive(w http.ResponseWriter, r *http.Request, _ *store.User) {
	if !s.driveConfigured(w) {
		return
	}
	state := auth.NewToken()
	http.SetCookie(w, &http.Cookie{
		Name: oauthStateCookie, Value: state, Path: "/api/v1/drive/callback", MaxAge: 600,
		HttpOnly: true, Secure: s.Config.CookieSecure, SameSite: http.SameSiteLaxMode,
	})
	// prompt=consent guarantees a refresh token even when reconnecting.
	url := s.OAuth.AuthCodeURL(state, oauth2.AccessTypeOffline, oauth2.ApprovalForce)
	writeJSON(w, http.StatusOK, map[string]string{"url": url})
}

func (s *Server) driveCallback(w http.ResponseWriter, r *http.Request, owner *store.User) {
	if !s.driveConfigured(w) {
		return
	}
	c, err := r.Cookie(oauthStateCookie)
	if err != nil || !auth.ConstantTimeEqual(c.Value, r.URL.Query().Get("state")) {
		writeError(w, http.StatusBadRequest, "invalid_oauth_state")
		return
	}
	http.SetCookie(w, &http.Cookie{Name: oauthStateCookie, Path: "/api/v1/drive/callback", MaxAge: -1})
	if r.URL.Query().Get("error") != "" {
		http.Redirect(w, r, "/?drive=denied#/pool", http.StatusSeeOther)
		return
	}
	ctx := r.Context()
	tok, err := s.OAuth.Exchange(ctx, r.URL.Query().Get("code"))
	if err != nil {
		slog.WarnContext(ctx, "drive oauth exchange failed", "error", err)
		http.Redirect(w, r, "/?drive=failed#/pool", http.StatusSeeOther)
		return
	}
	if tok.RefreshToken == "" {
		http.Redirect(w, r, "/?drive=failed#/pool", http.StatusSeeOther)
		return
	}
	email, err := drive.AccountEmail(ctx, s.OAuth, tok)
	if err != nil {
		fail(w, r, err)
		return
	}
	acc, err := s.Store.DriveByEmail(ctx, email)
	switch {
	case err == nil: // reconnect: keep the folder and data, replace the token
		err = s.Store.SetDriveToken(ctx, acc.ID, s.Pool.SealToken(acc.ID, tok), store.DriveActive)
		s.Pool.Forget(acc.ID)
	case errors.Is(err, store.ErrNotFound):
		var folder string
		if folder, err = drive.CreateFolder(ctx, s.OAuth, tok); err == nil {
			acc = &store.DriveAccount{ID: bson.NewObjectID(), Email: email, FolderID: folder, Status: store.DriveActive}
			acc.Token = s.Pool.SealToken(acc.ID, tok)
			err = s.Store.CreateDrive(ctx, acc)
		}
	}
	if err != nil {
		fail(w, r, err)
		return
	}
	if err := s.Engine.RefreshQuota(ctx, acc.ID); err != nil {
		slog.WarnContext(ctx, "quota read after connect failed", "drive", acc.ID.Hex(), "error", err)
	}
	s.audit(r, owner.Username, "drive.connect", email, "")
	http.Redirect(w, r, "/?drive=connected#/pool", http.StatusSeeOther)
}

// removeDrive disconnects an account that holds no Pinakes data: deletes the
// record, removes the empty Pinakes folder and revokes the token at Google.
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
				slog.WarnContext(ctx, "could not delete Pinakes folder", "drive", id.Hex(), "error", err)
			}
		}
		if tok, err := s.Pool.OpenToken(acc); err == nil {
			if err := drive.Revoke(ctx, tok); err != nil {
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
	next := store.DriveActive
	if body.Disabled {
		next = store.DriveDisabled
	}
	if err := s.Store.SetDriveStatus(r.Context(), id, next); err != nil {
		fail(w, r, err)
		return
	}
	if next == store.DriveActive { // may land on FULL or AUTH_REQUIRED
		_ = s.Engine.RefreshQuota(r.Context(), id)
	}
	s.audit(r, owner.Username, "drive."+map[bool]string{true: "disable", false: "enable"}[body.Disabled], acc.Email, "")
	acc, err = s.Store.Drive(r.Context(), id)
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, acc)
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
	bundle, err := s.Store.ExportMetadata(r.Context())
	if err != nil {
		fail(w, r, err)
		return
	}
	bundle["format"] = "pinakes-recovery/v1"
	bundle["createdAt"] = time.Now().UTC()
	bundle["masterKey"] = s.Keys.Export()
	bundle["keyCheck"] = s.Keys.Check()
	plain, err := json.Marshal(bundle)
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
