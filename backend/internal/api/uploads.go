package api

import (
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
	key := r.Header.Get("Idempotency-Key")
	if len(key) > 128 {
		writeError(w, http.StatusBadRequest, "invalid_key")
		return
	}
	up, err := s.Engine.OpenUpload(r.Context(), u.ID, parent, name, body.Size, key)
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
	s.serveContent(w, r, f)
}

func pathID(w http.ResponseWriter, r *http.Request, name string) (bson.ObjectID, bool) {
	id, err := bson.ObjectIDFromHex(r.PathValue(name))
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found")
		return id, false
	}
	return id, true
}
