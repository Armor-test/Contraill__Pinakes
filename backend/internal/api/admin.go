package api

import (
	"net/http"
	"strconv"

	"github.com/Contraill/Pinakes/backend/internal/auth"
	"github.com/Contraill/Pinakes/backend/internal/storage"
	"github.com/Contraill/Pinakes/backend/internal/store"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func (s *Server) getSettings(w http.ResponseWriter, r *http.Request, _ *store.User) {
	st, err := s.Store.GetSettings(r.Context())
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) updateSettings(w http.ResponseWriter, r *http.Request, owner *store.User) {
	st, err := s.Store.GetSettings(r.Context())
	if err != nil {
		fail(w, r, err)
		return
	}
	before := st
	if !readJSON(w, r, &st) { // fields left out of the body keep their value
		return
	}
	if st.PublicSharing != before.PublicSharing {
		s.audit(r, owner.Username, "settings.public_sharing", strconv.FormatBool(st.PublicSharing), "")
	}
	if st.CredentialVault != before.CredentialVault {
		s.audit(r, owner.Username, "settings.credential_vault", strconv.FormatBool(st.CredentialVault), "")
	}
	if err := s.Store.SaveSettings(r.Context(), st); err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) listUsers(w http.ResponseWriter, r *http.Request, _ *store.User) {
	users, err := s.Store.ListUsers(r.Context())
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, users)
}

func (s *Server) updateUser(w http.ResponseWriter, r *http.Request, owner *store.User) {
	id, err := bson.ObjectIDFromHex(r.PathValue("userId"))
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	var body struct {
		Disabled   *bool  `json:"disabled"`
		QuotaBytes *int64 `json:"quotaBytes"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if body.QuotaBytes != nil && *body.QuotaBytes < 0 && *body.QuotaBytes != store.UnlimitedQuota {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	if body.Disabled != nil && *body.Disabled && id == owner.ID {
		writeError(w, http.StatusBadRequest, "cannot_disable_self")
		return
	}
	u, err := s.Store.UpdateUser(r.Context(), id, store.UserUpdate{Disabled: body.Disabled, QuotaBytes: body.QuotaBytes})
	if err != nil {
		fail(w, r, err)
		return
	}
	if u.Disabled {
		if err := s.Store.DeleteUserSessions(r.Context(), u.ID); err != nil {
			fail(w, r, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, u)
}

func (s *Server) listAudit(w http.ResponseWriter, r *http.Request, _ *store.User) {
	events, err := s.Store.AuditLog(r.Context(), 200)
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, events)
}

// resetUserPassword gives a user a one-time temporary password (shown to the
// owner once) and ends that user's sessions.
func (s *Server) resetUserPassword(w http.ResponseWriter, r *http.Request, owner *store.User) {
	id, err := bson.ObjectIDFromHex(r.PathValue("userId"))
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	target, err := s.Store.UserByID(r.Context(), id)
	if err != nil {
		fail(w, r, err)
		return
	}
	temp := auth.TemporaryPassword()
	hash, err := auth.HashPassword(temp)
	if err == nil {
		err = s.Store.SetPassword(r.Context(), id, hash)
	}
	if err != nil {
		fail(w, r, err)
		return
	}
	s.audit(r, owner.Username, "password.reset", target.Username, "")
	writeJSON(w, http.StatusOK, map[string]string{"temporaryPassword": temp})
}

// metrics reports Drive API use (calls, errors by class, retries, quota
// units, bytes) since start, and today's egress against its cap.
func (s *Server) metrics(w http.ResponseWriter, r *http.Request, _ *store.User) {
	writeJSON(w, http.StatusOK, struct {
		Version string `json:"version"`
		storage.Metrics
	}{s.Version, s.Engine.Metrics(r.Context())})
}
