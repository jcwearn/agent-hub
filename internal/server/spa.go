package server

import (
	"errors"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

// spa serves the built SPA. A path naming a file serves that file; anything
// else without a file extension serves index.html, so client-side routes such as /t/12 survive a
// reload. Vite fingerprints everything under assets/, so those are cached
// for good, and index.html, which names them, never is.
func (s *Server) spa() http.Handler {
	files := http.FileServerFS(s.ui)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if name != "" && name != "index.html" {
			if info, err := fs.Stat(s.ui, name); err == nil && !info.IsDir() {
				if strings.HasPrefix(name, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				files.ServeHTTP(w, r)
				return
			}
			// A missing file is a 404, not the app: a stale asset URL
			// answered with HTML fails confusingly in the browser.
			if path.Ext(name) != "" {
				http.NotFound(w, r)
				return
			}
		}
		index, err := fs.ReadFile(s.ui, "index.html")
		if errors.Is(err, fs.ErrNotExist) {
			http.Error(w, "The UI was not built into this binary. Run `npm run build` before `go build`.",
				http.StatusServiceUnavailable)
			return
		}
		if err != nil {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(index)
	})
}
