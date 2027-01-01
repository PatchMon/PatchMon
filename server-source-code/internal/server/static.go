package server

import (
	"io/fs"
	"net/http"
	"strings"

	chimw "github.com/go-chi/chi/v5/middleware"
)

// SPAHandler serves static files from the given FS, falling back to index.html for SPA routing.
// index.html is served with Cache-Control: no-cache so browsers always fetch the latest version.
// Hashed asset files (JS/CSS) rely on Vite content-hash filenames and are cached long-term.
// Text responses are compressed.
func SPAHandler(fsys fs.FS) http.Handler {
	fileServer := http.FileServer(http.FS(fsys))
	return chimw.Compress(5)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A byte range of the file does not match the compressed body, so always send all of it.
		r.Header.Del("Range")

		path := r.URL.Path
		if len(path) > 0 && path[0] == '/' {
			path = path[1:]
		}
		if path == "" {
			path = "index.html"
		}

		f, err := fsys.Open(path)
		if err == nil {
			_ = f.Close()
			if path == "index.html" || path == "" {
				w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
				w.Header().Set("Pragma", "no-cache")
				w.Header().Set("Expires", "0")
			} else if isHashedAsset(path) {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			fileServer.ServeHTTP(w, r)
			return
		}

		// fall back to index.html for client-side routing
		w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
		w.Header().Set("Pragma", "no-cache")
		w.Header().Set("Expires", "0")
		r2 := r.Clone(r.Context())
		r2.URL.Path = "/"
		fileServer.ServeHTTP(w, r2)
	}))
}

// isHashedAsset reports whether Vite put a content hash in the filename. The logos it copies
// into assets/ from public/ have none.
func isHashedAsset(path string) bool {
	return strings.HasPrefix(path, "assets/") && (strings.HasSuffix(path, ".js") || strings.HasSuffix(path, ".css"))
}
