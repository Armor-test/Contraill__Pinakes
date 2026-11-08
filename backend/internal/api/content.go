package api

import (
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"github.com/Contraill/Pinakes/backend/internal/store"
)

// parseRange understands a single "bytes=" range. Unsupported or multi-range
// headers are ignored (full response), as RFC 9110 allows; ok=false means the
// range cannot be satisfied (416).
func parseRange(h string, size int64) (off, n int64, partial, ok bool) {
	spec, found := strings.CutPrefix(h, "bytes=")
	if !found || size == 0 || strings.Contains(spec, ",") {
		return 0, size, false, true
	}
	first, last, _ := strings.Cut(strings.TrimSpace(spec), "-")
	if first == "" { // suffix: the last N bytes
		k, err := strconv.ParseInt(last, 10, 64)
		if err != nil || k <= 0 {
			return 0, 0, false, false
		}
		k = min(k, size)
		return size - k, k, true, true
	}
	start, err := strconv.ParseInt(first, 10, 64)
	if err != nil || start < 0 {
		return 0, size, false, true
	}
	if start >= size {
		return 0, 0, false, false
	}
	end := size - 1
	if last != "" {
		e, err := strconv.ParseInt(last, 10, 64)
		if err != nil {
			return 0, size, false, true
		}
		if e < start {
			return 0, 0, false, false
		}
		end = min(e, size-1)
	}
	return start, end - start + 1, true, true
}

// serveContent streams a file's plaintext with Range support. Content is
// always a sandboxed attachment so uploaded HTML can never run on our origin.
func (s *Server) serveContent(w http.ResponseWriter, r *http.Request, f *store.Entry) (off, n int64, ok bool) {
	off, n, partial, ok := parseRange(r.Header.Get("Range"), f.Size)
	h := w.Header()
	h.Set("Accept-Ranges", "bytes")
	if !ok {
		h.Set("Content-Range", fmt.Sprintf("bytes */%d", f.Size))
		writeError(w, http.StatusRequestedRangeNotSatisfiable, "range_not_satisfiable")
		return 0, 0, false
	}
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Length", strconv.FormatInt(n, 10))
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": f.Name}))
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'")
	h.Set("Cache-Control", "private, no-store")
	status := http.StatusOK
	if partial {
		status = http.StatusPartialContent
		h.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", off, off+n-1, f.Size))
	}
	w.WriteHeader(status)
	if r.Method == http.MethodHead {
		return off, n, true
	}
	if err := s.Engine.DownloadRange(r.Context(), f, w, off, n); err != nil {
		// Headers are gone; abort so the client sees a truncated, not a corrupt, file.
		if !errors.Is(err, r.Context().Err()) {
			slog.ErrorContext(r.Context(), "download failed", "file", f.ID.Hex(), "error", err)
		}
		panic(http.ErrAbortHandler)
	}
	return off, n, true
}
