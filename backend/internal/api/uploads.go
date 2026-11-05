package api

import (
	"errors"
	"log/slog"
	"mime"
	"net/http"
	"strconv"

	"github.com/Contraill/Pinakes/backend/internal/format"
	"github.com/Contraill/Pinakes/backend/internal/store"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func uploadJSON(u *store.Upload) map[string]any {
	return map[string]any{
		"id": u.ID, "name": u.Name, "size": u.Size, "status": u.Status,
		"chunkSize": format.ChunkSize, "chunkCount": u.ChunkCount, "receivedChunks": u.Received(),
	}
}

func (s *Server) createUpload(w http.ResponseWriter, r *http.Request, u *store.User) {
	var body struct {
		Name     string `json:"name"`
		Size     int64  `json:"size"`
		FolderID string `json:"folderId"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	name, ok := validName(body.Name)
	if !ok || body.Size < 0 {
		writeError(w, http.StatusBadRequest, "invalid_name")
		return
	}
	parent, ok := optionalID(w, body.FolderID)
	if !ok {
		return
	}
	up, err := s.Engine.CreateUpload(r.Context(), u.ID, parent, name, body.Size)
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, uploadJSON(up))
}

func (s *Server) getUpload(w http.ResponseWriter, r *http.Request, u *store.User) {
	id, ok := pathID(w, r, "uploadId")
	if !ok {
		return
	}
	up, err := s.Store.Upload(r.Context(), u.ID, id)
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, uploadJSON(up))
}

func (s *Server) abortUpload(w http.ResponseWriter, r *http.Request, u *store.User) {
	id, ok := pathID(w, r, "uploadId")
	if !ok {
		return
	}
	if err := s.Engine.Abort(r.Context(), u.ID, id); err != nil {
		fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) putChunk(w http.ResponseWriter, r *http.Request, u *store.User) {
	id, ok := pathID(w, r, "uploadId")
	if !ok {
		return
	}
	index, err := strconv.Atoi(r.PathValue("index"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "chunk_size_mismatch")
		return
	}
	if r.ContentLength < 0 {
		writeError(w, http.StatusLengthRequired, "length_required")
		return
	}
	err = s.Engine.PutChunk(r.Context(), u.ID, id, index, r.Body, r.ContentLength, r.Header.Get("X-Chunk-SHA256"))
	if err != nil {
		fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) completeUpload(w http.ResponseWriter, r *http.Request, u *store.User) {
	id, ok := pathID(w, r, "uploadId")
	if !ok {
		return
	}
	e, err := s.Engine.Complete(r.Context(), u.ID, id)
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, e)
}

func (s *Server) downloadFile(w http.ResponseWriter, r *http.Request, u *store.User) {
	id, ok := pathID(w, r, "fileId")
	if !ok {
		return
	}
	f, err := s.Store.Entry(r.Context(), u.ID, id)
	if err == nil && f.Kind != store.KindFile {
		err = store.ErrNotFound
	}
	if err != nil {
		fail(w, r, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Length", strconv.FormatInt(f.Size, 10))
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": f.Name}))
	h.Set("Cache-Control", "private, no-store")
	if err := s.Engine.Download(r.Context(), f, w); err != nil {
		// Headers are gone; abort so the client sees a truncated, not a corrupt, file.
		if !errors.Is(err, r.Context().Err()) {
			slog.ErrorContext(r.Context(), "download failed", "file", f.ID.Hex(), "error", err)
		}
		panic(http.ErrAbortHandler)
	}
}

func pathID(w http.ResponseWriter, r *http.Request, name string) (bson.ObjectID, bool) {
	id, err := bson.ObjectIDFromHex(r.PathValue(name))
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found")
		return id, false
	}
	return id, true
}
