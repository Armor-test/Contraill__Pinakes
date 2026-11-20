package api

import (
	"net/http"

	"github.com/Contraill/Pinakes/backend/internal/store"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func (s *Server) drainPlan(w http.ResponseWriter, r *http.Request, _ *store.User) {
	id, ok := pathID(w, r, "driveId")
	if !ok {
		return
	}
	p, err := s.Engine.PlanDrain(r.Context(), id)
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) startDrain(w http.ResponseWriter, r *http.Request, owner *store.User) {
	id, ok := pathID(w, r, "driveId")
	if !ok {
		return
	}
	d, err := s.Store.Drive(r.Context(), id)
	if err != nil {
		fail(w, r, err)
		return
	}
	j, err := s.Engine.StartDrain(r.Context(), id)
	if err != nil {
		fail(w, r, err)
		return
	}
	s.audit(r, owner.Username, "drive.drain_started", d.Email, "")
	writeJSON(w, http.StatusCreated, j)
}

func (s *Server) rebalancePlan(w http.ResponseWriter, r *http.Request, _ *store.User) {
	p, err := s.Engine.PlanRebalance(r.Context())
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) startRebalance(w http.ResponseWriter, r *http.Request, owner *store.User) {
	j, err := s.Engine.StartRebalance(r.Context())
	if err != nil {
		fail(w, r, err)
		return
	}
	s.audit(r, owner.Username, "pool.rebalance_started", "", "")
	writeJSON(w, http.StatusCreated, j)
}

func (s *Server) listJobs(w http.ResponseWriter, r *http.Request, _ *store.User) {
	jobs, err := s.Store.ListJobs(r.Context())
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, jobs)
}

// jobAction pauses, resumes or cancels the active job. Cancelling a drain puts
// the account back into use; chunks already moved stay where they are.
func (s *Server) jobAction(w http.ResponseWriter, r *http.Request, owner *store.User) {
	id, err := bson.ObjectIDFromHex(r.PathValue("jobId"))
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	state := map[string]string{"pause": store.JobPaused, "resume": store.JobRunning, "cancel": store.JobCancelled}[r.PathValue("action")]
	if state == "" {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	j, err := s.Store.Job(r.Context(), id)
	if err != nil {
		fail(w, r, err)
		return
	}
	if err := s.Store.SetJobState(r.Context(), id, state); err != nil {
		fail(w, r, err)
		return
	}
	if state == store.JobCancelled && j.Kind == store.JobDrain && j.DriveID != nil {
		if err := s.Store.SetDriveStorage(r.Context(), *j.DriveID, store.StorageActive); err != nil {
			fail(w, r, err)
			return
		}
		_ = s.Engine.RefreshQuota(r.Context(), *j.DriveID) // may land on FULL
	}
	s.Engine.Wake()
	s.audit(r, owner.Username, "job."+r.PathValue("action"), j.Kind, "")
	j, err = s.Store.Job(r.Context(), id)
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, j)
}
