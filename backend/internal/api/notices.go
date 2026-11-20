package api

import (
	"net/http"
	"strconv"
	"time"

	"github.com/Contraill/Pinakes/backend/internal/store"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// notification is one item on the Owner dashboard. Live items describe the
// current state of accounts; stored items are events the Owner dismisses.
type notification struct {
	ID          string    `json:"id"`
	Kind        string    `json:"kind"` // reauth | unavailable | full | capacity | pool_blocked | upload_blocked | gc_failed | ...
	Level       string    `json:"level"`
	Subject     string    `json:"subject,omitempty"`
	DriveID     string    `json:"driveId,omitempty"`
	Percent     int       `json:"percent,omitempty"`
	Count       int64     `json:"count,omitempty"`
	At          time.Time `json:"at,omitzero"`
	Dismissable bool      `json:"dismissable"`
}

func (s *Server) notifications(w http.ResponseWriter, r *http.Request, _ *store.User) {
	accs, err := s.Store.ListDrives(r.Context())
	if err != nil {
		fail(w, r, err)
		return
	}
	items := []notification{}
	healthy := 0
	now := time.Now()
	for _, d := range accs {
		d.Describe(now)
		n := notification{ID: "drive-" + d.ID.Hex(), Subject: d.Email, DriveID: d.ID.Hex()}
		switch d.Status {
		case store.StatusAuthRequired:
			n.Kind, n.Level = "reauth", "danger"
		case store.StatusUnavailable:
			n.Kind, n.Level = "unavailable", "warn"
		case store.StatusFull:
			n.Kind, n.Level = "full", "warn"
		case store.StatusHealthy:
			healthy++
			if d.QuotaLimit > 0 {
				if pct := int(float64(d.QuotaUsage+d.UnaccountedBytes) * 100 / float64(d.QuotaLimit)); pct >= 90 {
					n.Kind, n.Level, n.Percent = "capacity", "warn", pct
				}
			}
		}
		if n.Kind != "" {
			items = append(items, n)
		}
	}
	if len(accs) > 0 && healthy == 0 {
		items = append(items, notification{ID: "pool", Kind: "pool_blocked", Level: "danger"})
	}
	if j, err := s.Store.ActiveJob(r.Context()); err == nil && j.Waiting != "" && j.State == store.JobRunning {
		items = append(items, notification{ID: "job-" + j.ID.Hex(), Kind: "job_waiting", Level: "warn", Subject: j.Waiting})
	}
	stored, err := s.Store.OpenNotices(r.Context())
	if err != nil {
		fail(w, r, err)
		return
	}
	for _, n := range stored {
		items = append(items, notification{ID: n.ID.Hex(), Kind: n.Kind, Level: n.Level, Subject: n.Subject,
			Count: n.Count, At: n.LastAt, Dismissable: true})
	}
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) dismissNotification(w http.ResponseWriter, r *http.Request, _ *store.User) {
	id, err := bson.ObjectIDFromHex(r.PathValue("noticeId"))
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	if err := s.Store.DismissNotice(r.Context(), id); err != nil {
		fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// driveFiles lists files with chunks on an account (which files a lost or
// disconnected account affects), plus unfinished uploads touching it.
func (s *Server) driveFiles(w http.ResponseWriter, r *http.Request, _ *store.User) {
	id, ok := pathID(w, r, "driveId")
	if !ok {
		return
	}
	if _, err := s.Store.Drive(r.Context(), id); err != nil {
		fail(w, r, err)
		return
	}
	files, total, uploads, err := s.Store.FilesOnDrive(r.Context(), id, 500)
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"files": files, "total": total, "uploadsInProgress": uploads})
}

// reconcileDrive compares the account's Pinakes folder with the database
// (dry run). Missing chunks also raise a dashboard notice.
func (s *Server) reconcileDrive(w http.ResponseWriter, r *http.Request, _ *store.User) {
	id, ok := pathID(w, r, "driveId")
	if !ok {
		return
	}
	d, err := s.Store.Drive(r.Context(), id)
	if err != nil {
		fail(w, r, err)
		return
	}
	rep, err := s.Engine.Reconcile(r.Context(), id)
	if err != nil {
		fail(w, r, err)
		return
	}
	if rep.MissingCount > 0 {
		_ = s.Store.RaiseNotice(r.Context(), "missing_chunks", "danger", d.Email)
	}
	writeJSON(w, http.StatusOK, rep)
}

// deleteOrphans queues the account's orphans older than the grace period for
// deletion; it needs a fresh password confirmation and is audited.
func (s *Server) deleteOrphans(w http.ResponseWriter, r *http.Request, owner *store.User) {
	id, ok := pathID(w, r, "driveId")
	if !ok {
		return
	}
	if _, err := s.Store.Drive(r.Context(), id); err != nil {
		fail(w, r, err)
		return
	}
	n, err := s.Engine.QueueOrphans(r.Context(), id)
	if n > 0 {
		s.audit(r, owner.Username, "drive.orphans_queued", id.Hex(), strconv.Itoa(n))
	}
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"queued": n})
}
