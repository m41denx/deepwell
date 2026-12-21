package web

import (
	"embed"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
)

//go:embed all:dist
var embeddedDist embed.FS

// NewHandler returns an http.Handler serving the embedded Vite production bundle
// with SPA fallback to index.html. It refuses to intercept API or HF Hub resolve/raw
// paths so misrouted backend requests always return 404 instead of HTML.
func NewHandler() http.Handler {
	sub, err := fs.Sub(embeddedDist, "dist")
	if err != nil {
		return http.NotFoundHandler()
	}
	return newFSHandler(sub)
}

func newFSHandler(dist fs.FS) http.Handler {
	fileServer := http.FileServer(http.FS(dist))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
			return
		}

		rawPath := r.URL.Path
		if isReservedBackendPath(rawPath) {
			http.NotFound(w, r)
			return
		}

		cleanPath := strings.TrimPrefix(path.Clean("/"+rawPath), "/")
		if cleanPath == "" || cleanPath == "." {
			serveIndexHTML(w, r, dist)
			return
		}

		// Serve an exact embedded static asset if it exists and is not a directory.
		if f, err := dist.Open(cleanPath); err == nil {
			info, statErr := f.Stat()
			_ = f.Close()
			if statErr == nil && !info.IsDir() {
				if strings.HasPrefix(cleanPath, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				} else if ext := path.Ext(cleanPath); ext != "" {
					if ct := mime.TypeByExtension(ext); ct != "" {
						w.Header().Set("Content-Type", ct)
					}
				}
				fileServer.ServeHTTP(w, r)
				return
			}
		}

		// If the caller explicitly asked for a missing static asset under /assets/, return 404.
		if strings.HasPrefix(cleanPath, "assets/") {
			http.NotFound(w, r)
			return
		}

		// SPA fallback to index.html for client-side routes.
		serveIndexHTML(w, r, dist)
	})
}

func serveIndexHTML(w http.ResponseWriter, r *http.Request, dist fs.FS) {
	f, err := dist.Open("index.html")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()

	data, err := io.ReadAll(f)
	if err != nil {
		http.Error(w, "failed to read index.html", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}

func isReservedBackendPath(p string) bool {
	if p == "/api" || strings.HasPrefix(p, "/api/") {
		return true
	}
	if strings.Contains(p, "/resolve/") || strings.Contains(p, "/raw/") {
		return true
	}
	return false
}
