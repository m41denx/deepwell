package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestHandler_SPAAndReservedPaths(t *testing.T) {
	mockFS := fstest.MapFS{
		"index.html":        &fstest.MapFile{Data: []byte("<html><body>deepwell-spa</body></html>")},
		"assets/app-123.js": &fstest.MapFile{Data: []byte("console.log('ok');")},
	}
	h := newFSHandler(mockFS)

	t.Run("root serves index.html", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "deepwell-spa") {
			t.Fatalf("body = %q, want deepwell-spa", rec.Body.String())
		}
		if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
			t.Fatalf("Content-Type = %q, want text/html", ct)
		}
	})

	t.Run("client route falls back to index.html", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/library/model/unsloth/qwen", nil)
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "deepwell-spa") {
			t.Fatalf("expected SPA fallback body, got %q", rec.Body.String())
		}
	})

	t.Run("static asset served with immutable cache header", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/assets/app-123.js", nil)
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "console.log") {
			t.Fatalf("unexpected asset body: %q", rec.Body.String())
		}
		if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") {
			t.Fatalf("Cache-Control = %q, want immutable", cc)
		}
	})

	t.Run("missing asset returns 404", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/assets/missing.js", nil)
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404", rec.Code)
		}
	})

	for _, blocked := range []string{
		"/api/models",
		"/api/v1/dashboard",
		"/org/model/resolve/main/file.gguf",
		"/datasets/org/ds/resolve/main/train.parquet",
		"/org/model/raw/main/README.md",
	} {
		t.Run("never intercepts "+blocked, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, blocked, nil)
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusNotFound {
				t.Fatalf("path %s: status = %d, want 404", blocked, rec.Code)
			}
		})
	}
}

func TestNewHandler_EmbeddedPlaceholder(t *testing.T) {
	h := NewHandler()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if !strings.Contains(strings.ToLower(rec.Body.String()), "deepwell") {
		t.Fatalf("expected embedded HTML to mention Deepwell, got %q", rec.Body.String())
	}
}
