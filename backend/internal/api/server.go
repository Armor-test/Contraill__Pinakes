// Package api is the HTTP layer: routing, auth, validation, JSON encoding.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Contraill/Pinakes/backend/internal/auth"
	"github.com/Contraill/Pinakes/backend/internal/config"
	"github.com/Contraill/Pinakes/backend/internal/drive"
	"github.com/Contraill/Pinakes/backend/internal/keys"
	"github.com/Contraill/Pinakes/backend/internal/storage"
	"github.com/Contraill/Pinakes/backend/internal/store"
)

type Server struct {
	Version       string // reported to the Owner in metrics
	Store         *store.Store
	Config        config.Config
	Keys          *keys.Master
	Engine        *storage.Engine
	Pool          *storage.Pool   // nil when no Drive connector is configured
	Connector     drive.Connector // Google, or the fake one on test stacks
	limiter       *auth.Limiter   // login/register/unlock attempts
	publicLimiter *auth.Limiter   // all unauthenticated share traffic
}

func New(cfg config.Config, st *store.Store) *Server {
	return &Server{Store: st, Config: cfg,
		limiter: auth.NewLimiter(10, 15*time.Minute), publicLimiter: auth.NewLimiter(300, time.Minute)}
}

// Routes lists every API route; contract_test.go checks each one exists in
// api/openapi.yaml so the spec cannot silently drift from the code.
func (s *Server) Routes() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"GET /api/v1/health":   s.health,
		"GET /api/v1/instance": s.instance,

		"POST /api/v1/auth/register":               s.register,
		"POST /api/v1/auth/login":                  s.login,
		"POST /api/v1/auth/logout":                 s.logout,
		"GET /api/v1/auth/me":                      s.withUser(s.me),
		"POST /api/v1/auth/password":               s.withUser(s.changePassword),
		"POST /api/v1/auth/confirm":                s.withUser(s.confirmPassword),
		"GET /api/v1/auth/sessions":                s.withUser(s.listSessions),
		"DELETE /api/v1/auth/sessions":             s.withUser(s.revokeOtherSessions),
		"DELETE /api/v1/auth/sessions/{sessionId}": s.withUser(s.revokeSession),

		"GET /api/v1/admin/settings":                       s.ownerOnly(s.getSettings),
		"PATCH /api/v1/admin/settings":                     s.ownerOnly(s.updateSettings),
		"GET /api/v1/admin/users":                          s.ownerOnly(s.listUsers),
		"PATCH /api/v1/admin/users/{userId}":               s.ownerOnly(s.updateUser),
		"POST /api/v1/admin/users/{userId}/reset-password": s.ownerOnly(s.resetUserPassword),
		"GET /api/v1/files":                                s.withUser(s.listFiles),
		"POST /api/v1/folders":                             s.withUser(s.createFolder),
		"DELETE /api/v1/files/{fileId}":                    s.withUser(s.deleteFile),
		"GET /api/v1/files/{fileId}/content":               s.withUser(s.downloadFile),

		"POST /api/v1/uploads":                          s.withUser(s.createUpload),
		"GET /api/v1/uploads/{uploadId}":                s.withUser(s.getUpload),
		"DELETE /api/v1/uploads/{uploadId}":             s.withUser(s.abortUpload),
		"PUT /api/v1/uploads/{uploadId}/chunks/{index}": s.withUser(s.putChunk),
		"POST /api/v1/uploads/{uploadId}/complete":      s.withUser(s.completeUpload),

		"GET /api/v1/admin/drives":                            s.ownerOnly(s.listDrives),
		"POST /api/v1/admin/drives/connect":                   s.ownerOnly(s.connectDrive),
		"DELETE /api/v1/admin/drives/{driveId}":               s.ownerOnly(s.removeDrive),
		"GET /api/v1/drive/callback":                          s.ownerOnly(s.driveCallback),
		"POST /api/v1/admin/recovery-export":                  s.ownerFresh(s.recoveryExport),
		"PATCH /api/v1/admin/drives/{driveId}":                s.ownerOnly(s.updateDrive),
		"GET /api/v1/admin/audit":                             s.ownerOnly(s.listAudit),
		"GET /api/v1/admin/metrics":                           s.ownerOnly(s.metrics),
		"GET /api/v1/admin/notifications":                     s.ownerOnly(s.notifications),
		"POST /api/v1/admin/notifications/{noticeId}/dismiss": s.ownerOnly(s.dismissNotification),
		"GET /api/v1/admin/drives/{driveId}/files":            s.ownerOnly(s.driveFiles),
		"GET /api/v1/admin/drives/{driveId}/reconcile":        s.ownerOnly(s.reconcileDrive),
		"POST /api/v1/admin/drives/{driveId}/orphans/delete":  s.ownerFresh(s.deleteOrphans),
		"GET /api/v1/admin/drives/{driveId}/drain":            s.ownerOnly(s.drainPlan),
		"POST /api/v1/admin/drives/{driveId}/drain":           s.ownerOnly(s.startDrain),
		"GET /api/v1/admin/rebalance":                         s.ownerOnly(s.rebalancePlan),
		"POST /api/v1/admin/rebalance":                        s.ownerOnly(s.startRebalance),
		"GET /api/v1/admin/jobs":                              s.ownerOnly(s.listJobs),
		"POST /api/v1/admin/jobs/{jobId}/{action}":            s.ownerOnly(s.jobAction),

		"PUT /api/v1/admin/drives/{driveId}/credentials":         s.ownerFresh(s.saveCredentials),
		"POST /api/v1/admin/drives/{driveId}/credentials/reveal": s.ownerFresh(s.revealCredentials),
		"DELETE /api/v1/admin/drives/{driveId}/credentials":      s.ownerFresh(s.deleteCredentials),

		"POST /api/v1/shares":             s.withUser(s.createShare),
		"GET /api/v1/shares":              s.withUser(s.listShares),
		"DELETE /api/v1/shares/{shareId}": s.withUser(s.revokeShare),

		"GET /api/v1/public/shares/{slug}":          s.publicShareInfo,
		"POST /api/v1/public/shares/{slug}/unlock":  s.unlockShare,
		"GET /api/v1/public/shares/{slug}/content":  s.publicShareContent,
		"HEAD /api/v1/public/shares/{slug}/content": s.publicShareContent,
	}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	for pattern, h := range s.Routes() {
		mux.HandleFunc(pattern, h)
	}
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not_found")
	})
	if _, fake := s.Connector.(*drive.FakeConnector); fake { // test stacks only
		mux.HandleFunc("GET /api/v1/dev/fake-google", s.fakeConsent)
		mux.HandleFunc("POST /api/v1/dev/fake-google/revoke", s.ownerOnly(s.fakeRevoke))
	}
	if s.Config.WebDir != "" {
		mux.Handle("/", spa(s.Config.WebDir))
	}
	// Rejects cross-origin state-changing browser requests (Sec-Fetch-Site / Origin).
	return securityHeaders(http.NewCrossOriginProtection().Handler(mux))
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.Store.Ping(ctx); err != nil {
		slog.WarnContext(ctx, "health: db ping failed", "error", err)
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "degraded", "db": "down"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "db": "ok"})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"error": code})
}

// readJSON decodes a small JSON body strictly; on failure it has already responded.
func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return false
	}
	return true
}

// fail maps store errors to HTTP responses.
func fail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found")
	case errors.Is(err, store.ErrUsernameTaken):
		writeError(w, http.StatusConflict, "username_taken")
	case errors.Is(err, store.ErrEmailTaken):
		writeError(w, http.StatusConflict, "email_taken")
	case errors.Is(err, store.ErrOwnerExists):
		writeError(w, http.StatusConflict, "owner_exists")
	case errors.Is(err, store.ErrJobActive):
		writeError(w, http.StatusConflict, "job_active")
	case errors.Is(err, storage.ErrNoSpace):
		writeError(w, http.StatusConflict, "no_space")
	case errors.Is(err, storage.ErrBalanced):
		writeError(w, http.StatusConflict, "balanced")
	case errors.Is(err, store.ErrNameTaken):
		writeError(w, http.StatusConflict, "name_taken")
	case errors.Is(err, store.ErrFolderNotEmpty):
		writeError(w, http.StatusConflict, "folder_not_empty")
	case errors.Is(err, store.ErrQuotaExceeded):
		writeError(w, http.StatusRequestEntityTooLarge, "quota_exceeded")
	case errors.Is(err, storage.ErrChunkSize):
		writeError(w, http.StatusBadRequest, "chunk_size_mismatch")
	case errors.Is(err, storage.ErrBadChecksum):
		writeError(w, http.StatusBadRequest, "invalid_checksum")
	case errors.Is(err, storage.ErrChecksum):
		writeError(w, http.StatusUnprocessableEntity, "checksum_mismatch")
	case errors.Is(err, store.ErrChunkConflict):
		writeError(w, http.StatusConflict, "chunk_conflict")
	case errors.Is(err, store.ErrUploadIncomplete):
		writeError(w, http.StatusConflict, "upload_incomplete")
	case errors.Is(err, store.ErrDriveInUse):
		writeError(w, http.StatusConflict, "drive_in_use")
	case errors.Is(err, storage.ErrEgressLimit):
		writeError(w, http.StatusServiceUnavailable, "egress_limit")
	case errors.Is(err, storage.ErrNoDrive):
		writeError(w, http.StatusServiceUnavailable, "no_drive")
	case errors.Is(err, drive.ErrQuotaExceeded):
		writeError(w, http.StatusInsufficientStorage, "drive_full")
	case errors.Is(err, drive.ErrRateLimited):
		writeError(w, http.StatusServiceUnavailable, "drive_rate_limited")
	case errors.Is(err, drive.ErrUnavailable):
		writeError(w, http.StatusServiceUnavailable, "drive_unavailable")
	case errors.Is(err, drive.ErrAuth):
		writeError(w, http.StatusServiceUnavailable, "drive_auth_required")
	case errors.Is(err, errors.ErrUnsupported):
		writeError(w, http.StatusNotImplemented, "not_implemented")
	default:
		slog.ErrorContext(r.Context(), "request failed", "method", r.Method, "path", r.URL.Path, "error", err)
		writeError(w, http.StatusInternalServerError, "internal")
	}
}

// clientIP returns the peer address, or the address a trusted proxy reports in
// ClientIPHeader. For chained headers (X-Forwarded-For) it takes the rightmost
// address that is not itself a trusted proxy; anything malformed falls back to
// the peer, so clients can never pick their own rate-limit key.
func (s *Server) clientIP(r *http.Request) string {
	peer := r.RemoteAddr
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		peer = host
	}
	h := s.Config.ClientIPHeader
	if h == "" || !s.trustedProxy(peer) {
		return peer
	}
	hops := strings.Split(strings.Join(r.Header.Values(h), ","), ",")
	for i := len(hops) - 1; i >= 0; i-- {
		hop := strings.TrimSpace(hops[i])
		a, err := netip.ParseAddr(hop)
		if err != nil {
			return peer
		}
		if !s.trustedProxy(a.Unmap().String()) {
			return a.Unmap().String()
		}
	}
	return peer
}

func (s *Server) trustedProxy(ip string) bool {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return false
	}
	for _, p := range s.Config.TrustedProxies {
		if p.Contains(a.Unmap()) {
			return true
		}
	}
	return false
}

// spa serves built frontend files and falls back to index.html for client routes.
func spa(dir string) http.Handler {
	fs := http.FileServer(http.Dir(dir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := os.Stat(filepath.Join(dir, filepath.Clean("/"+r.URL.Path))); err != nil {
			http.ServeFile(w, r, filepath.Join(dir, "index.html"))
			return
		}
		fs.ServeHTTP(w, r)
	})
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=()")
		// The web UI is a same-origin bundle (fonts included). React sets styles
		// through the CSSOM, which style-src does not restrict. File previews
		// override this with a stricter sandbox policy (content.go).
		h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data: blob:; "+
			"media-src 'self' blob:; font-src 'self'; connect-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
		next.ServeHTTP(w, r)
	})
}
