package api

import (
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Contraill/Pinakes/backend/internal/auth"
	"github.com/Contraill/Pinakes/backend/internal/keys"
	"github.com/Contraill/Pinakes/backend/internal/store"
	"go.mongodb.org/mongo-driver/v2/bson"
)

var errSharingDisabled = errors.New("public sharing is disabled")

const (
	shareUnlockTTL     = time.Hour
	downloadSessionTTL = 12 * time.Hour
)

// newSlug returns 10 base62 characters (~59 bits): short enough to type,
// unguessable together with the public rate limit.
func newSlug() string {
	const alphabet = "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"
	b := make([]byte, 10)
	rand.Read(b)
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)] // shortcut: tiny modulo bias, irrelevant at 59 bits
	}
	return string(b)
}

func (s *Server) sharingEnabled(r *http.Request) (bool, error) {
	st, err := s.Store.GetSettings(r.Context())
	return st.PublicSharing, err
}

func (s *Server) createShare(w http.ResponseWriter, r *http.Request, u *store.User) {
	var body struct {
		FileID       string     `json:"fileId"`
		Password     string     `json:"password"`
		ExpiresAt    *time.Time `json:"expiresAt"`
		MaxDownloads int64      `json:"maxDownloads"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if on, err := s.sharingEnabled(r); err != nil || !on {
		writeError(w, http.StatusForbidden, "sharing_disabled")
		return
	}
	fileID, err := bson.ObjectIDFromHex(body.FileID)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	f, err := s.Store.Entry(r.Context(), u.ID, fileID)
	if err == nil && f.Kind != store.KindFile {
		err = store.ErrNotFound
	}
	if err != nil {
		fail(w, r, err)
		return
	}
	if body.MaxDownloads < 0 || (body.ExpiresAt != nil && !body.ExpiresAt.After(time.Now())) || len(body.Password) > 1024 {
		writeError(w, http.StatusBadRequest, "invalid_share")
		return
	}
	sh := &store.Share{ID: bson.NewObjectID(), FileID: f.ID, OwnerID: u.ID, FileName: f.Name,
		ExpiresAt: body.ExpiresAt, MaxDownloads: body.MaxDownloads, CreatedAt: time.Now().UTC().Truncate(time.Millisecond)}
	if body.Password != "" {
		if sh.PasswordHash, err = auth.HashPassword(body.Password); err != nil {
			fail(w, r, err)
			return
		}
		sh.HasPassword = true
	}
	for range 3 {
		sh.Slug = newSlug()
		if err = s.Store.CreateShare(r.Context(), sh); !errors.Is(err, store.ErrNameTaken) {
			break
		}
	}
	if err != nil {
		fail(w, r, err)
		return
	}
	s.audit(r, u.Username, "share.create", sh.Slug, f.Name)
	writeJSON(w, http.StatusCreated, sh)
}

func (s *Server) listShares(w http.ResponseWriter, r *http.Request, u *store.User) {
	list, err := s.Store.ListShares(r.Context(), u.ID)
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) revokeShare(w http.ResponseWriter, r *http.Request, u *store.User) {
	id, ok := pathID(w, r, "shareId")
	if !ok {
		return
	}
	if err := s.Store.RevokeShare(r.Context(), u.ID, id); err != nil {
		fail(w, r, err)
		return
	}
	s.audit(r, u.Username, "share.revoke", id.Hex(), "")
	w.WriteHeader(http.StatusNoContent)
}

// --- Public (unauthenticated) endpoints ---------------------------------------

// liveShare resolves a slug to a usable share and its file. Every failure is
// the same 404 so the endpoint reveals nothing about why a link is dead.
func (s *Server) liveShare(w http.ResponseWriter, r *http.Request) (*store.Share, *store.Entry, bool) {
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	if !s.publicLimiter.Allow("public-ip:" + s.clientIP(r)) {
		writeError(w, http.StatusTooManyRequests, "rate_limited")
		return nil, nil, false
	}
	notFound := func() (*store.Share, *store.Entry, bool) {
		writeError(w, http.StatusNotFound, "share_unavailable")
		return nil, nil, false
	}
	if on, err := s.sharingEnabled(r); err != nil || !on {
		return notFound()
	}
	sh, err := s.Store.LiveShare(r.Context(), r.PathValue("slug"), time.Now())
	if err != nil {
		return notFound()
	}
	owner, err := s.Store.UserByID(r.Context(), sh.OwnerID)
	if err != nil || owner.Disabled {
		return notFound()
	}
	f, err := s.Store.Entry(r.Context(), sh.OwnerID, sh.FileID)
	if err != nil {
		return notFound()
	}
	return sh, f, true
}

func (s *Server) unlockValue(sh *store.Share, exp int64) string {
	return strconv.FormatInt(exp, 10) + "." + s.Keys.MAC(keys.PurposeShare, fmt.Sprintf("%s|%d", sh.ID.Hex(), exp))
}

func (s *Server) unlocked(r *http.Request, sh *store.Share) bool {
	if !sh.HasPassword {
		return true
	}
	c, err := r.Cookie("pinakes_share")
	if err != nil {
		return false
	}
	expStr, _, _ := strings.Cut(c.Value, ".")
	exp, err := strconv.ParseInt(expStr, 10, 64)
	return err == nil && time.Now().Unix() < exp && auth.ConstantTimeEqual(c.Value, s.unlockValue(sh, exp))
}

func (s *Server) publicShareInfo(w http.ResponseWriter, r *http.Request) {
	sh, f, ok := s.liveShare(w, r)
	if !ok {
		return
	}
	info := map[string]any{"hasPassword": sh.HasPassword, "expiresAt": sh.ExpiresAt, "unlocked": s.unlocked(r, sh)}
	if sh.MaxDownloads > 0 {
		info["downloadsLeft"] = max(0, sh.MaxDownloads-sh.Downloads)
	}
	if info["unlocked"] == true { // name and size stay private until the password is given
		info["name"], info["size"] = f.Name, f.Size
	}
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) unlockShare(w http.ResponseWriter, r *http.Request) {
	sh, _, ok := s.liveShare(w, r)
	if !ok {
		return
	}
	var body struct {
		Password string `json:"password"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if !s.limiter.Allow("share-unlock:" + s.clientIP(r) + ":" + sh.Slug) {
		writeError(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	if !sh.HasPassword {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if ok, err := auth.VerifyPassword(body.Password, sh.PasswordHash); err != nil || !ok {
		s.audit(r, "public", "share.unlock_failed", sh.Slug, "")
		writeError(w, http.StatusUnauthorized, "invalid_credentials")
		return
	}
	exp := time.Now().Add(shareUnlockTTL).Unix()
	http.SetCookie(w, &http.Cookie{
		Name: "pinakes_share", Value: s.unlockValue(sh, exp), Path: "/api/v1/public/shares/" + sh.Slug,
		MaxAge: int(shareUnlockTTL.Seconds()), HttpOnly: true, Secure: s.Config.CookieSecure, SameSite: http.SameSiteLaxMode,
	})
	w.WriteHeader(http.StatusNoContent)
}

// publicShareContent streams the file. Every request outside a download
// session consumes one download (atomically, so parallel requests cannot
// exceed the limit) and starts a session; within a session, ranges that do
// not start at byte 0 (resumes, video seeks) are free. A request from byte 0
// always counts as a new download, so a session cannot be replayed into
// unlimited full downloads.
func (s *Server) publicShareContent(w http.ResponseWriter, r *http.Request) {
	sh, f, ok := s.liveShare(w, r)
	if !ok {
		return
	}
	if !s.unlocked(r, sh) {
		writeError(w, http.StatusUnauthorized, "password_required")
		return
	}
	off, _, _, rangeOK := parseRange(r.Header.Get("Range"), f.Size)
	if r.Method != http.MethodHead && rangeOK && (off == 0 || !s.inDownloadSession(r, sh)) {
		if err := s.Store.CountShareDownload(r.Context(), sh.ID); err != nil {
			if errors.Is(err, store.ErrShareExhausted) {
				writeError(w, http.StatusGone, "share_exhausted")
				return
			}
			fail(w, r, err)
			return
		}
		s.startDownloadSession(w, sh)
		s.audit(r, "public", "share.download", sh.Slug, r.Header.Get("Range"))
	}
	s.serveContent(w, r, f)
}

func (s *Server) sessionValue(sh *store.Share, nonce string, exp int64) string {
	return fmt.Sprintf("%d.%s.%s", exp, nonce, s.Keys.MAC(keys.PurposeShare, fmt.Sprintf("dl|%s|%s|%d", sh.ID.Hex(), nonce, exp)))
}

func (s *Server) startDownloadSession(w http.ResponseWriter, sh *store.Share) {
	exp := time.Now().Add(downloadSessionTTL).Unix()
	http.SetCookie(w, &http.Cookie{
		Name: "pinakes_dl", Value: s.sessionValue(sh, auth.NewToken()[:22], exp),
		Path: "/api/v1/public/shares/" + sh.Slug + "/content", MaxAge: int(downloadSessionTTL.Seconds()),
		HttpOnly: true, Secure: s.Config.CookieSecure, SameSite: http.SameSiteLaxMode,
	})
}

func (s *Server) inDownloadSession(r *http.Request, sh *store.Share) bool {
	c, err := r.Cookie("pinakes_dl")
	if err != nil {
		return false
	}
	parts := strings.SplitN(c.Value, ".", 3)
	if len(parts) != 3 {
		return false
	}
	exp, err := strconv.ParseInt(parts[0], 10, 64)
	return err == nil && time.Now().Unix() < exp && auth.ConstantTimeEqual(c.Value, s.sessionValue(sh, parts[1], exp))
}

func (s *Server) audit(r *http.Request, actor, action, target, detail string) {
	s.Store.Audit(r.Context(), store.AuditEvent{Actor: actor, Action: action, Target: target, IP: s.clientIP(r), Detail: detail})
}
