package api

import (
	"cmp"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/Contraill/Pinakes/backend/internal/auth"
	"github.com/Contraill/Pinakes/backend/internal/store"
)

const (
	sessionCookie = "pinakes_session"
	sessionTTL    = 14 * 24 * time.Hour
)

var usernameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{2,31}$`)

type credentials struct {
	Username string `json:"username"`
	Email    string `json:"email,omitempty"`
	Password string `json:"password"`
}

// validForRegistration normalizes the fields and checks them.
func (c *credentials) validForRegistration() bool {
	c.Username = strings.ToLower(strings.TrimSpace(c.Username))
	c.Email = strings.ToLower(strings.TrimSpace(c.Email))
	at := strings.IndexByte(c.Email, '@')
	validEmail := len(c.Email) <= 254 && at > 0 && at < len(c.Email)-1 && !strings.ContainsAny(c.Email, " \t\r\n")
	return usernameRe.MatchString(c.Username) && validEmail && auth.ValidPassword(c.Password)
}

// instance tells the login screen what to show. firstRun is true only when
// the database answers and holds no accounts; a database error is a 503,
// never an empty installation.
func (s *Server) instance(w http.ResponseWriter, r *http.Request) {
	n, err := s.Store.UserCount(r.Context())
	if err != nil {
		dbUnavailable(w, r, err)
		return
	}
	st, err := s.Store.GetSettings(r.Context())
	if err != nil {
		dbUnavailable(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"firstRun": n == 0, "registrationOpen": st.RegistrationOpen,
		"publicSharing": st.PublicSharing, "shareBaseUrl": cmp.Or(s.Config.ShareBaseURL, s.Config.AppURL),
	})
}

func dbUnavailable(w http.ResponseWriter, r *http.Request, err error) {
	slog.WarnContext(r.Context(), "database unavailable", "error", err)
	writeError(w, http.StatusServiceUnavailable, "db_unavailable")
}

// register creates an account. On a fresh installation (no accounts at all)
// the first registration becomes the Owner, with no token or other gate:
// whoever controls the deployment controls who reaches it first. The single
// Owner is enforced by a unique index, so concurrent first registrations
// yield exactly one Owner; the others are treated as ordinary registrations,
// which are closed by default.
func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	var c credentials
	if !readJSON(w, r, &c) {
		return
	}
	if !s.limiter.Allow("register-ip:" + s.clientIP(r)) {
		writeError(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	if !c.validForRegistration() {
		writeError(w, http.StatusBadRequest, "invalid_credentials_format")
		return
	}
	hash, err := auth.HashPassword(c.Password)
	if err != nil {
		fail(w, r, err)
		return
	}
	n, err := s.Store.UserCount(r.Context())
	if err != nil {
		dbUnavailable(w, r, err)
		return
	}
	if n == 0 {
		u, err := s.Store.CreateUser(r.Context(), c.Username, c.Email, hash, store.RoleOwner, store.UnlimitedQuota)
		if err == nil {
			slog.InfoContext(r.Context(), "owner account created", "username", u.Username)
			s.audit(r, u.Username, "owner.register", u.Username, "")
			s.finishRegistration(w, r, u)
			return
		}
		if !errors.Is(err, store.ErrOwnerExists) {
			fail(w, r, err)
			return
		}
		// Lost the race for the first account: continue as a normal registration.
	}
	st, err := s.Store.GetSettings(r.Context())
	if err != nil {
		dbUnavailable(w, r, err)
		return
	}
	if !st.RegistrationOpen {
		writeError(w, http.StatusForbidden, "registration_closed")
		return
	}
	u, err := s.Store.CreateUser(r.Context(), c.Username, c.Email, hash, store.RoleUser, s.Config.DefaultQuota)
	if err != nil {
		fail(w, r, err)
		return
	}
	s.finishRegistration(w, r, u)
}

func (s *Server) finishRegistration(w http.ResponseWriter, r *http.Request, u *store.User) {
	if err := s.startSession(w, r, u); err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, u)
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var c credentials
	if !readJSON(w, r, &c) {
		return
	}
	c.Username = strings.ToLower(strings.TrimSpace(c.Username))
	if !s.limiter.Allow("login-ip:"+s.clientIP(r), "login-user:"+c.Username) {
		writeError(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	u, err := s.Store.UserByLogin(r.Context(), c.Username) // username or email
	if errors.Is(err, store.ErrNotFound) {
		auth.BurnPasswordCheck(c.Password)
		writeError(w, http.StatusUnauthorized, "invalid_credentials")
		return
	}
	if err != nil {
		fail(w, r, err)
		return
	}
	if ok, err := auth.VerifyPassword(c.Password, u.PasswordHash); err != nil || !ok {
		// Only for existing accounts: an unknown name may be a mistyped password.
		s.audit(r, u.Username, "auth.login_failed", u.Username, "")
		writeError(w, http.StatusUnauthorized, "invalid_credentials")
		return
	}
	if u.Disabled {
		writeError(w, http.StatusForbidden, "account_disabled")
		return
	}
	s.limiter.Reset("login-user:" + c.Username)
	if err := s.startSession(w, r, u); err != nil {
		fail(w, r, err)
		return
	}
	s.audit(r, u.Username, "auth.login", u.Username, "")
	writeJSON(w, http.StatusOK, u)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		if err := s.Store.DeleteSession(r.Context(), auth.TokenID(c.Value)); err != nil {
			fail(w, r, err)
			return
		}
	}
	s.setSessionCookie(w, "", -1)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) me(w http.ResponseWriter, r *http.Request, u *store.User) {
	writeJSON(w, http.StatusOK, u)
}

func (s *Server) startSession(w http.ResponseWriter, r *http.Request, u *store.User) error {
	tok := auth.NewToken()
	if err := s.Store.CreateSession(r.Context(), auth.TokenID(tok), u.ID, sessionTTL, r.UserAgent(), s.clientIP(r)); err != nil {
		return err
	}
	s.setSessionCookie(w, tok, int(sessionTTL.Seconds()))
	return nil
}

func (s *Server) setSessionCookie(w http.ResponseWriter, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: s.Config.CookieSecure, SameSite: http.SameSiteLaxMode,
	})
}

type userHandler func(http.ResponseWriter, *http.Request, *store.User)

// withUser authenticates the session cookie; disabled users and expired
// sessions get 401 on every request, not just at login.
func (s *Server) withUser(h userHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(sessionCookie)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		u, err := s.Store.SessionUser(r.Context(), auth.TokenID(c.Value))
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		if err != nil {
			fail(w, r, err)
			return
		}
		h(w, r, u)
	}
}

func (s *Server) ownerOnly(h userHandler) http.HandlerFunc {
	return s.withUser(func(w http.ResponseWriter, r *http.Request, u *store.User) {
		if u.Role != store.RoleOwner {
			writeError(w, http.StatusForbidden, "forbidden")
			return
		}
		h(w, r, u)
	})
}

// changePassword lets a signed-in user replace their own password. Every
// other session of the user ends; this browser gets a fresh session.
func (s *Server) changePassword(w http.ResponseWriter, r *http.Request, u *store.User) {
	var body struct {
		CurrentPassword string `json:"currentPassword"`
		NewPassword     string `json:"newPassword"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if !s.limiter.Allow("password-user:" + u.ID.Hex()) {
		writeError(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	if ok, err := auth.VerifyPassword(body.CurrentPassword, u.PasswordHash); err != nil || !ok {
		writeError(w, http.StatusUnauthorized, "invalid_credentials")
		return
	}
	if !auth.ValidPassword(body.NewPassword) {
		writeError(w, http.StatusBadRequest, "weak_password")
		return
	}
	hash, err := auth.HashPassword(body.NewPassword)
	if err == nil {
		err = s.Store.SetPassword(r.Context(), u.ID, hash)
	}
	if err == nil {
		err = s.startSession(w, r, u)
	}
	if err != nil {
		fail(w, r, err)
		return
	}
	s.audit(r, u.Username, "password.change", u.Username, "")
	w.WriteHeader(http.StatusNoContent)
}

// freshWindow is how long a password confirmation unlocks sensitive actions.
const freshWindow = 5 * time.Minute

// confirmPassword re-authenticates the signed-in user, opening a short window
// for sensitive actions (credential vault, recovery export).
func (s *Server) confirmPassword(w http.ResponseWriter, r *http.Request, u *store.User) {
	var body struct {
		Password string `json:"password"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if !s.limiter.Allow("confirm-user:" + u.ID.Hex()) {
		writeError(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	if ok, err := auth.VerifyPassword(body.Password, u.PasswordHash); err != nil || !ok {
		s.audit(r, u.Username, "auth.confirm_failed", u.Username, "")
		writeError(w, http.StatusUnauthorized, "invalid_credentials")
		return
	}
	if err := s.Store.MarkSessionFresh(r.Context(), currentTokenID(r), time.Now().Add(freshWindow)); err != nil {
		fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ownerFresh is ownerOnly plus a password confirmation within freshWindow.
func (s *Server) ownerFresh(h userHandler) http.HandlerFunc {
	return s.ownerOnly(func(w http.ResponseWriter, r *http.Request, u *store.User) {
		fresh, err := s.Store.SessionFresh(r.Context(), currentTokenID(r), time.Now())
		if err != nil {
			fail(w, r, err)
			return
		}
		if !fresh {
			writeError(w, http.StatusForbidden, "confirm_required")
			return
		}
		h(w, r, u)
	})
}

// currentTokenID is the stored ID of the request's session (withUser checked the cookie).
func currentTokenID(r *http.Request) string {
	c, _ := r.Cookie(sessionCookie)
	return auth.TokenID(c.Value)
}

func (s *Server) listSessions(w http.ResponseWriter, r *http.Request, u *store.User) {
	list, err := s.Store.UserSessions(r.Context(), u.ID)
	if err != nil {
		fail(w, r, err)
		return
	}
	cur := currentTokenID(r)
	for i := range list {
		list[i].Current = list[i].ID == cur
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) revokeSession(w http.ResponseWriter, r *http.Request, u *store.User) {
	if err := s.Store.DeleteUserSession(r.Context(), u.ID, r.PathValue("sessionId")); err != nil {
		fail(w, r, err)
		return
	}
	s.audit(r, u.Username, "auth.session_revoked", u.Username, "")
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) revokeOtherSessions(w http.ResponseWriter, r *http.Request, u *store.User) {
	if err := s.Store.DeleteOtherSessions(r.Context(), u.ID, currentTokenID(r)); err != nil {
		fail(w, r, err)
		return
	}
	s.audit(r, u.Username, "auth.sessions_revoked", u.Username, "")
	w.WriteHeader(http.StatusNoContent)
}
