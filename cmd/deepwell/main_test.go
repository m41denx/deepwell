package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRootDispatcherPrecedence(t *testing.T) {
	tagHandler := func(tag string) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Handler", tag)
			w.WriteHeader(http.StatusOK)
		})
	}

	h := newRootDispatcher(tagHandler("api"), tagHandler("hf"), tagHandler("spa"))

	tests := []struct {
		path string
		want string
	}{
		{"/healthz", "api"},
		{"/api/v1/dashboard", "api"},
		{"/api/v1/auth/status", "api"},
		{"/api/whoami-v2", "hf"},
		{"/api/models", "hf"},
		{"/api/models/unsloth/Qwen3-GGUF/revision/refs%2Fconvert%2Fparquet", "hf"},
		{"/api/datasets/org/ds/tree/main", "hf"},
		{"/unsloth/Qwen3-GGUF/resolve/main/model.gguf", "hf"},
		{"/datasets/org/ds/resolve/refs%2Fconvert%2Fparquet/train.parquet", "hf"},
		{"/unsloth/Qwen3-GGUF/raw/main/README.md", "hf"},
		{"/", "spa"},
		{"/explore", "spa"},
		{"/library/model/unsloth/Qwen3-GGUF", "spa"},
		{"/settings", "spa"},
	}

	for _, tc := range tests {
		t.Run(tc.path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			h.ServeHTTP(rec, req)
			if got := rec.Header().Get("X-Handler"); got != tc.want {
				t.Fatalf("path %q routed to %q, want %q", tc.path, got, tc.want)
			}
		})
	}
}
