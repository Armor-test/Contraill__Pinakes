package api

import (
	"net/http"
	"strings"
	"unicode"

	"github.com/Contraill/Pinakes/backend/internal/store"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func (s *Server) listFiles(w http.ResponseWriter, r *http.Request, u *store.User) {
	parent, ok := optionalID(w, r.URL.Query().Get("folderId"))
	if !ok {
		return
	}
	entries, err := s.Store.ListEntries(r.Context(), u.ID, parent)
	if err != nil {
		fail(w, r, err)
		return
	}
	drives, err := s.Store.ListDrives(r.Context())
	if err != nil {
		fail(w, r, err)
		return
	}
	readable := map[bson.ObjectID]bool{}
	for _, d := range drives {
		readable[d.ID] = d.Status != store.DriveAuthRequired
	}
	// Files with a chunk on an unreadable account stay listed, marked unavailable.
	for i := range entries {
		if m := entries[i].Manifest; m != nil {
			ok := true
			for _, c := range m.Chunks {
				ok = ok && readable[c.DriveID]
			}
			entries[i].Available = &ok
		}
	}
	writeJSON(w, http.StatusOK, entries)
}

func (s *Server) createFolder(w http.ResponseWriter, r *http.Request, u *store.User) {
	var body struct {
		Name     string `json:"name"`
		ParentID string `json:"parentId"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	name, ok := validName(body.Name)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_name")
		return
	}
	parent, ok := optionalID(w, body.ParentID)
	if !ok {
		return
	}
	e, err := s.Store.CreateFolder(r.Context(), u.ID, parent, name)
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, e)
}

func (s *Server) deleteFile(w http.ResponseWriter, r *http.Request, u *store.User) {
	id, err := bson.ObjectIDFromHex(r.PathValue("fileId"))
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	if err := s.Store.DeleteEntry(r.Context(), u.ID, id); err != nil {
		fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// optionalID parses an optional folder ID; a malformed one is a 404 like any
// other folder the caller cannot see.
func optionalID(w http.ResponseWriter, raw string) (*bson.ObjectID, bool) {
	if raw == "" {
		return nil, true
	}
	id, err := bson.ObjectIDFromHex(raw)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found")
		return nil, false
	}
	return &id, true
}

func validName(raw string) (string, bool) {
	name := strings.TrimSpace(raw)
	if name == "" || name == "." || name == ".." || len(name) > 255 || strings.ContainsAny(name, `/\`) {
		return "", false
	}
	for _, c := range name {
		if unicode.IsControl(c) {
			return "", false
		}
	}
	return name, true
}
