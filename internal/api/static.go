// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"bytes"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"
)

// staticHandler serves the single-page web UI. Unknown paths fall back to
// index.html so client-side routes such as /pair work.
func (s *Server) staticHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
			return
		}
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if name == "" {
			name = "index.html"
		}
		data, err := fs.ReadFile(s.deps.Web, name)
		if err != nil || strings.HasPrefix(name, ".") {
			name = "index.html"
			if data, err = fs.ReadFile(s.deps.Web, name); err != nil {
				w.Header().Set("Content-Type", "text/plain; charset=utf-8")
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte("DisplayLab web UI is not built. Build it with: cd web && npm ci && npm run build, then rebuild DisplayLab.\n"))
				return
			}
		}
		switch {
		case strings.HasPrefix(name, "assets/"):
			// Vite emits content-hashed file names.
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		default:
			w.Header().Set("Cache-Control", "no-cache")
		}
		if path.Ext(name) == ".webmanifest" {
			// Not in Go's MIME table; nosniff would otherwise leave it untyped.
			w.Header().Set("Content-Type", "application/manifest+json")
		}
		http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(data))
	})
}
