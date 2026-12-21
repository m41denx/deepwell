package upstream

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestParseRepoKindAndPlural(t *testing.T) {
	tests := []struct {
		in      string
		want    RepoKind
		plural  string
		wantErr bool
	}{
		{in: "model", want: KindModel, plural: "models"},
		{in: "Models", want: KindModel, plural: "models"},
		{in: " dataset ", want: KindDataset, plural: "datasets"},
		{in: "DATASETS", want: KindDataset, plural: "datasets"},
		{in: "space", wantErr: true},
		{in: "", wantErr: true},
	}

	for _, tc := range tests {
		got, err := ParseRepoKind(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Errorf("ParseRepoKind(%q): expected error, got %q", tc.in, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("ParseRepoKind(%q): unexpected error: %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("ParseRepoKind(%q) = %q, want %q", tc.in, got, tc.want)
		}
		if got.Plural() != tc.plural {
			t.Errorf("%q.Plural() = %q, want %q", got, got.Plural(), tc.plural)
		}
	}
}

func TestSearchModelsAndDatasets(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer hf_test_token" {
			t.Errorf("Authorization = %q, want %q", got, "Bearer hf_test_token")
		}
		switch r.URL.Path {
		case "/api/models":
			q := r.URL.Query()
			if q.Get("search") != "qwen3 gguf" {
				t.Errorf("search = %q, want %q", q.Get("search"), "qwen3 gguf")
			}
			if q.Get("filter") != "gguf" {
				t.Errorf("filter = %q, want %q", q.Get("filter"), "gguf")
			}
			if q.Get("sort") != "downloads" || q.Get("direction") != "-1" {
				t.Errorf("sort=%q direction=%q, want downloads/-1", q.Get("sort"), q.Get("direction"))
			}
			if q.Get("limit") != "10" {
				t.Errorf("limit = %q, want 10", q.Get("limit"))
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `[
				{
					"id": "unsloth/Qwen3-235B-A22B-GGUF",
					"likes": 420,
					"downloads": 125000,
					"pipeline_tag": "text-generation",
					"tags": ["gguf", "license:apache-2.0"],
					"lastModified": "2026-12-20T10:00:00.000Z",
					"private": false,
					"gated": false
				},
				{
					"id": "meta-llama/Llama-4-Scout",
					"author": "meta-llama",
					"likes": 900,
					"downloads": 500000,
					"pipeline_tag": "text-generation",
					"tags": ["transformers", "license:llama4"],
					"lastModified": "2026-12-19T00:00:00.000Z",
					"private": false,
					"gated": "manual"
				}
			]`)
		case "/api/datasets":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `[
				{
					"id": "HuggingFaceFW/fineweb",
					"likes": 300,
					"downloads": 99000,
					"tags": ["parquet", "license:odc-by"],
					"lastModified": "2026-12-18T00:00:00.000Z",
					"private": false,
					"gated": "auto"
				}
			]`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := NewHTTPClient(Options{
		ConfigProvider: StaticConfig(srv.URL, "hf_test_token"),
	})

	models, err := client.Search(context.Background(), SearchQuery{
		Query:  "qwen3 gguf",
		Kind:   KindModel,
		Filter: "gguf",
		Sort:   "downloads",
		Limit:  10,
	})
	if err != nil {
		t.Fatalf("Search(models) error: %v", err)
	}
	if len(models) != 2 {
		t.Fatalf("len(models) = %d, want 2", len(models))
	}
	if models[0].ID != "unsloth/Qwen3-235B-A22B-GGUF" || models[0].Author != "unsloth" || models[0].License != "apache-2.0" || models[0].Gated {
		t.Errorf("unexpected models[0]: %+v", models[0])
	}
	if models[1].ID != "meta-llama/Llama-4-Scout" || !models[1].Gated || models[1].License != "llama4" {
		t.Errorf("unexpected models[1]: %+v", models[1])
	}

	datasets, err := client.Search(context.Background(), SearchQuery{
		Query: "fineweb",
		Kind:  KindDataset,
	})
	if err != nil {
		t.Fatalf("Search(datasets) error: %v", err)
	}
	if len(datasets) != 1 || datasets[0].Kind != KindDataset || !datasets[0].Gated || datasets[0].License != "odc-by" {
		t.Errorf("unexpected datasets: %+v", datasets)
	}
}

func TestRepoInfoGatedVariantsAndRevisionEscaping(t *testing.T) {
	tests := []struct {
		name      string
		kind      RepoKind
		repoID    string
		revision  string
		wantPath  string
		gatedJSON string
		wantGated bool
	}{
		{
			name:      "gated false default revision",
			kind:      KindModel,
			repoID:    "unsloth/Qwen3-GGUF",
			revision:  "",
			wantPath:  "/api/models/unsloth/Qwen3-GGUF",
			gatedJSON: `false`,
			wantGated: false,
		},
		{
			name:      "gated manual explicit revision",
			kind:      KindModel,
			repoID:    "meta-llama/Llama-4",
			revision:  "main",
			wantPath:  "/api/models/meta-llama/Llama-4/revision/main",
			gatedJSON: `"manual"`,
			wantGated: true,
		},
		{
			name:      "gated auto with escaped dataset ref",
			kind:      KindDataset,
			repoID:    "org/ds",
			revision:  "refs/convert/parquet",
			wantPath:  "/api/datasets/org/ds/revision/refs%2Fconvert%2Fparquet",
			gatedJSON: `"auto"`,
			wantGated: true,
		},
		{
			name:      "gated true boolean",
			kind:      KindModel,
			repoID:    "org/gated-bool",
			revision:  "v1",
			wantPath:  "/api/models/org/gated-bool/revision/v1",
			gatedJSON: `true`,
			wantGated: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rawPayload := fmt.Sprintf(`{
				"id": %q,
				"sha": "deadbeef1234",
				"private": false,
				"gated": %s,
				"pipeline_tag": "text-generation",
				"tags": ["gguf"],
				"cardData": {"license": "mit"},
				"downloads": 42,
				"likes": 7,
				"lastModified": "2026-12-20T12:00:00.000Z"
			}`, tc.repoID, tc.gatedJSON)

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.EscapedPath() != tc.wantPath {
					t.Errorf("EscapedPath = %q, want %q", r.URL.EscapedPath(), tc.wantPath)
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, rawPayload)
			}))
			defer srv.Close()

			client := NewHTTPClient(Options{ConfigProvider: StaticConfig(srv.URL, "")})
			info, err := client.RepoInfo(context.Background(), tc.kind, tc.repoID, tc.revision)
			if err != nil {
				t.Fatalf("RepoInfo error: %v", err)
			}
			if info.ID != tc.repoID || info.Kind != tc.kind || info.SHA != "deadbeef1234" {
				t.Errorf("unexpected info identity: %+v", info)
			}
			if info.Gated != tc.wantGated {
				t.Errorf("info.Gated = %v, want %v", info.Gated, tc.wantGated)
			}
			if info.CardData["license"] != "mit" {
				t.Errorf("info.CardData = %+v, want license=mit", info.CardData)
			}
			if !bytes.Equal(info.RawJSON, []byte(rawPayload)) {
				t.Errorf("RawJSON mismatch")
			}
		})
	}
}

func TestListTreePaginatedAndLFS(t *testing.T) {
	var pageHits int32
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/models/unsloth/Qwen3-GGUF/tree/main" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		if r.URL.Query().Get("recursive") != "1" {
			t.Errorf("expected recursive=1, got %q", r.URL.RawQuery)
		}
		if r.Header.Get("Authorization") != "Bearer hf_tok" {
			t.Errorf("expected bearer token on same-origin tree page")
		}
		atomic.AddInt32(&pageHits, 1)

		cursor := r.URL.Query().Get("cursor")
		w.Header().Set("Content-Type", "application/json")
		switch cursor {
		case "":
			// Page 1: includes directory entry (should be skipped), normal file, and LFS file.
			// Link header includes both prev and next (absolute URL).
			w.Header().Set("Link", fmt.Sprintf(`<%s/api/models/unsloth/Qwen3-GGUF/tree/main?recursive=1&cursor=page2>; rel="next"`, srv.URL))
			_, _ = io.WriteString(w, `[
				{"type": "directory", "oid": "dir1", "path": "engram"},
				{"type": "file", "oid": "gitoid1", "size": 256, "path": "README.md"},
				{
					"type": "file",
					"oid": "pointeroid1",
					"size": 1073741824,
					"path": "UD-Q4_K_XL/Model-UD-Q4_K_XL-00001-of-00002.gguf",
					"lfs": {"oid": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "size": 1073741824, "pointerSize": 134}
				}
			]`)
		case "page2":
			// Page 2: relative Link header to page3.
			w.Header().Set("Link", `</api/models/unsloth/Qwen3-GGUF/tree/main?recursive=1&cursor=page1>; rel="prev", </api/models/unsloth/Qwen3-GGUF/tree/main?recursive=1&cursor=page3>; rel="next"`)
			_, _ = io.WriteString(w, `[
				{
					"type": "file",
					"oid": "pointeroid2",
					"size": 0,
					"path": "engram/Model-engram-Q8_0.gguf_file",
					"lfs": {"oid": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "size": 536870912, "pointerSize": 132}
				}
			]`)
		case "page3":
			// Final page: no Link rel="next".
			_, _ = io.WriteString(w, `[
				{"type": "file", "oid": "gitoid3", "size": 512, "path": "config.json"}
			]`)
		default:
			http.Error(w, "unknown cursor", http.StatusBadRequest)
		}
	}))
	defer srv.Close()

	client := NewHTTPClient(Options{
		ConfigProvider: StaticConfig(srv.URL, "hf_tok"),
	})

	files, err := client.ListTree(context.Background(), KindModel, "unsloth/Qwen3-GGUF", "main")
	if err != nil {
		t.Fatalf("ListTree error: %v", err)
	}
	if got := atomic.LoadInt32(&pageHits); got != 3 {
		t.Fatalf("pageHits = %d, want 3", got)
	}
	if len(files) != 4 {
		t.Fatalf("len(files) = %d, want 4 (directories skipped): %+v", len(files), files)
	}

	if files[0].Path != "README.md" || files[0].LFS || files[0].Size != 256 || files[0].OID != "gitoid1" {
		t.Errorf("unexpected files[0]: %+v", files[0])
	}
	if files[1].Path != "UD-Q4_K_XL/Model-UD-Q4_K_XL-00001-of-00002.gguf" || !files[1].LFS ||
		files[1].LFSSHA256 != "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" ||
		files[1].LFSSize != 1073741824 || files[1].Size != 1073741824 {
		t.Errorf("unexpected files[1]: %+v", files[1])
	}
	// Verify Size falls back to LFSSize when top-level size is 0.
	if files[2].Path != "engram/Model-engram-Q8_0.gguf_file" || !files[2].LFS || files[2].Size != 536870912 || files[2].LFSSize != 536870912 {
		t.Errorf("unexpected files[2]: %+v", files[2])
	}
	if files[3].Path != "config.json" || files[3].Size != 512 {
		t.Errorf("unexpected files[3]: %+v", files[3])
	}
}

func TestFetchReadme(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/unsloth/Qwen3/resolve/main/README.md":
			_, _ = io.WriteString(w, "# Qwen3 GGUF\n")
		case "/datasets/org/ds/resolve/main/README.md":
			_, _ = io.WriteString(w, "---\nconfigs:\n- config_name: default\n---\n")
		default:
			w.Header().Set("X-Error-Code", "EntryNotFound")
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := NewHTTPClient(Options{ConfigProvider: StaticConfig(srv.URL, "")})

	md, err := client.FetchReadme(context.Background(), KindModel, "unsloth/Qwen3", "main")
	if err != nil {
		t.Fatalf("FetchReadme model error: %v", err)
	}
	if md != "# Qwen3 GGUF\n" {
		t.Errorf("got %q", md)
	}

	dsMD, err := client.FetchReadme(context.Background(), KindDataset, "org/ds", "")
	if err != nil {
		t.Fatalf("FetchReadme dataset error: %v", err)
	}
	if !strings.Contains(dsMD, "config_name: default") {
		t.Errorf("unexpected dataset README: %q", dsMD)
	}

	_, err = client.FetchReadme(context.Background(), KindModel, "org/no-readme", "main")
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("expected ErrNotFound, got %v", err)
	}
}

func TestOpenFileFullAndRanges(t *testing.T) {
	content := []byte("0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/org/model/resolve/main/weights/part-1.gguf" &&
			r.URL.Path != "/datasets/org/ds/resolve/main/data/train.parquet" {
			http.NotFound(w, r)
			return
		}
		if got := r.Header.Get("Accept-Encoding"); got != "identity" {
			t.Errorf("Accept-Encoding = %q, want identity", got)
		}

		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("ETag", `"outer-etag"`)
		w.Header().Set("X-Linked-Etag", `"sha256-abcdef"`)
		w.Header().Set("X-Linked-Size", strconv.Itoa(len(content)))

		rng := r.Header.Get("Range")
		if rng == "" {
			w.Header().Set("Content-Length", strconv.Itoa(len(content)))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(content)
			return
		}

		if !strings.HasPrefix(rng, "bytes=") {
			http.Error(w, "bad range", http.StatusBadRequest)
			return
		}
		spec := strings.TrimPrefix(rng, "bytes=")
		parts := strings.SplitN(spec, "-", 2)
		start, err := strconv.Atoi(parts[0])
		if err != nil {
			http.Error(w, "bad range start", http.StatusBadRequest)
			return
		}
		end := len(content) - 1
		if parts[1] != "" {
			end, err = strconv.Atoi(parts[1])
			if err != nil {
				http.Error(w, "bad range end", http.StatusBadRequest)
				return
			}
		}
		slice := content[start : end+1]
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(content)))
		w.Header().Set("Content-Length", strconv.Itoa(len(slice)))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(slice)
	}))
	defer srv.Close()

	client := NewHTTPClient(Options{ConfigProvider: StaticConfig(srv.URL, "hf_tok")})

	// 1. Full file (rangeStart < 0)
	full, err := client.OpenFile(context.Background(), KindModel, "org/model", "main", "weights/part-1.gguf", -1, -1)
	if err != nil {
		t.Fatalf("OpenFile full error: %v", err)
	}
	defer full.Body.Close()
	gotFull, err := io.ReadAll(full.Body)
	if err != nil {
		t.Fatalf("ReadAll full error: %v", err)
	}
	if !bytes.Equal(gotFull, content) {
		t.Errorf("full body mismatch: got %q", string(gotFull))
	}
	if full.StatusCode != http.StatusOK || full.Size != int64(len(content)) || full.TotalSize != int64(len(content)) {
		t.Errorf("unexpected full stream meta: %+v", full)
	}
	if full.ETag != `"sha256-abcdef"` || full.ContentType != "application/octet-stream" {
		t.Errorf("unexpected headers: ETag=%q ContentType=%q", full.ETag, full.ContentType)
	}

	// 2. Closed byte range [10, 19]
	closed, err := client.OpenFile(context.Background(), KindModel, "org/model", "main", "weights/part-1.gguf", 10, 19)
	if err != nil {
		t.Fatalf("OpenFile closed range error: %v", err)
	}
	defer closed.Body.Close()
	gotClosed, err := io.ReadAll(closed.Body)
	if err != nil {
		t.Fatalf("ReadAll closed range error: %v", err)
	}
	if string(gotClosed) != "abcdefghij" {
		t.Errorf("closed range body = %q, want %q", string(gotClosed), "abcdefghij")
	}
	if closed.StatusCode != http.StatusPartialContent || closed.Size != 10 || closed.TotalSize != int64(len(content)) {
		t.Errorf("unexpected closed stream meta: %+v", closed)
	}

	// 3. Open-ended byte range [52, -1] (dataset path)
	openEnded, err := client.OpenFile(context.Background(), KindDataset, "org/ds", "main", "data/train.parquet", 52, -1)
	if err != nil {
		t.Fatalf("OpenFile open-ended error: %v", err)
	}
	defer openEnded.Body.Close()
	gotOpen, err := io.ReadAll(openEnded.Body)
	if err != nil {
		t.Fatalf("ReadAll open-ended error: %v", err)
	}
	if string(gotOpen) != "QRSTUVWXYZ" {
		t.Errorf("open-ended body = %q, want %q", string(gotOpen), "QRSTUVWXYZ")
	}
	if openEnded.StatusCode != http.StatusPartialContent || openEnded.Size != 10 || openEnded.TotalSize != int64(len(content)) {
		t.Errorf("unexpected open-ended meta: %+v", openEnded)
	}

	// 4. Invalid range (rangeEnd < rangeStart)
	if _, err := client.OpenFile(context.Background(), KindModel, "org/model", "main", "weights/part-1.gguf", 20, 10); err == nil {
		t.Errorf("expected error for invalid byte range 20-10")
	}
}

func TestCrossOriginRedirectStripsAuthAndCookie(t *testing.T) {
	var cdnGotAuth string
	var cdnGotCookie string
	var cdnGotRange string

	// Server B: simulates CDN / S3 presigned URL on a different host:port.
	cdnServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cdnGotAuth = r.Header.Get("Authorization")
		cdnGotCookie = r.Header.Get("Cookie")
		cdnGotRange = r.Header.Get("Range")

		if r.URL.Path == "/bounce-back" {
			// Redirect back to origin to verify credentials are NOT re-attached after leaving origin.
			http.Redirect(w, r, r.URL.Query().Get("target"), http.StatusFound)
			return
		}

		payload := []byte("cdn-payload-bytes")
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		w.Header().Set("Content-Range", fmt.Sprintf("bytes 0-%d/%d", len(payload)-1, len(payload)))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(payload)
	}))
	defer cdnServer.Close()

	var hubGotAuth string
	var sameOriginGotAuth string
	var bounceBackGotAuth string

	// Server A: simulates Hugging Face Hub origin.
	var hubServer *httptest.Server
	hubServer = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/org/repo/resolve/main/model.gguf":
			hubGotAuth = r.Header.Get("Authorization")
			http.Redirect(w, r, cdnServer.URL+"/signed/model.gguf?sig=abc", http.StatusFound)
		case "/org/repo/resolve/main/same-origin.bin":
			http.Redirect(w, r, hubServer.URL+"/final-same-origin", http.StatusFound)
		case "/final-same-origin":
			sameOriginGotAuth = r.Header.Get("Authorization")
			_, _ = io.WriteString(w, "same-origin-ok")
		case "/org/repo/resolve/main/bounce.bin":
			http.Redirect(w, r, cdnServer.URL+"/bounce-back?target="+hubServer.URL+"/after-bounce", http.StatusFound)
		case "/after-bounce":
			bounceBackGotAuth = r.Header.Get("Authorization")
			_, _ = io.WriteString(w, "bounce-ok")
		default:
			http.NotFound(w, r)
		}
	}))
	defer hubServer.Close()

	client := NewHTTPClient(Options{
		ConfigProvider: StaticConfig(hubServer.URL, "hf_super_secret"),
	})

	// 1. Cross-origin redirect: hub gets auth, CDN gets NO auth/cookie, Range IS forwarded.
	stream, err := client.OpenFile(context.Background(), KindModel, "org/repo", "main", "model.gguf", 0, 16)
	if err != nil {
		t.Fatalf("OpenFile cross-origin redirect error: %v", err)
	}
	body, err := io.ReadAll(stream.Body)
	_ = stream.Body.Close()
	if err != nil {
		t.Fatalf("ReadAll error: %v", err)
	}
	if string(body) != "cdn-payload-bytes" {
		t.Errorf("body = %q, want cdn-payload-bytes", string(body))
	}
	if hubGotAuth != "Bearer hf_super_secret" {
		t.Errorf("hub Authorization = %q, want Bearer hf_super_secret", hubGotAuth)
	}
	if cdnGotAuth != "" {
		t.Errorf("SECURITY VIOLATION: CDN received Authorization header %q", cdnGotAuth)
	}
	if cdnGotCookie != "" {
		t.Errorf("SECURITY VIOLATION: CDN received Cookie header %q", cdnGotCookie)
	}
	if cdnGotRange != "bytes=0-16" {
		t.Errorf("CDN Range = %q, want bytes=0-16", cdnGotRange)
	}

	// 2. Same-origin redirect keeps Authorization.
	sameStream, err := client.OpenFile(context.Background(), KindModel, "org/repo", "main", "same-origin.bin", -1, -1)
	if err != nil {
		t.Fatalf("OpenFile same-origin redirect error: %v", err)
	}
	_, _ = io.ReadAll(sameStream.Body)
	_ = sameStream.Body.Close()
	if sameOriginGotAuth != "Bearer hf_super_secret" {
		t.Errorf("same-origin redirect Authorization = %q, want Bearer hf_super_secret", sameOriginGotAuth)
	}

	// 3. Cross-origin bounce back (A -> B -> A) must NOT re-attach Authorization.
	bounceStream, err := client.OpenFile(context.Background(), KindModel, "org/repo", "main", "bounce.bin", -1, -1)
	if err != nil {
		t.Fatalf("OpenFile bounce redirect error: %v", err)
	}
	_, _ = io.ReadAll(bounceStream.Body)
	_ = bounceStream.Body.Close()
	if bounceBackGotAuth != "" {
		t.Errorf("SECURITY VIOLATION: bounce-back received Authorization %q", bounceBackGotAuth)
	}
}

func TestStallTimeoutOnlyDuringActiveReads(t *testing.T) {
	t.Run("active read stall triggers ErrStallTimeout", func(t *testing.T) {
		unblock := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			flusher, _ := w.(http.Flusher)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("hello"))
			if flusher != nil {
				flusher.Flush()
			}
			select {
			case <-unblock:
			case <-r.Context().Done():
			}
		}))
		defer func() {
			close(unblock)
			srv.Close()
		}()

		client := NewHTTPClient(Options{
			ConfigProvider: StaticConfig(srv.URL, ""),
			StallTimeout:   80 * time.Millisecond,
		})

		stream, err := client.OpenFile(context.Background(), KindModel, "org/repo", "main", "stall.bin", -1, -1)
		if err != nil {
			t.Fatalf("OpenFile error: %v", err)
		}
		defer stream.Body.Close()

		buf := make([]byte, 5)
		n, err := io.ReadFull(stream.Body, buf)
		if err != nil || n != 5 || string(buf) != "hello" {
			t.Fatalf("initial read got (%d, %q, %v), want (5, hello, nil)", n, string(buf), err)
		}

		// Second read blocks on stalled upstream and must time out.
		_, err = stream.Body.Read(buf)
		if !errors.Is(err, ErrStallTimeout) {
			t.Fatalf("expected ErrStallTimeout, got %v", err)
		}
	})

	t.Run("idle pause between reads does not time out", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Length", "10")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("0123456789"))
		}))
		defer srv.Close()

		client := NewHTTPClient(Options{
			ConfigProvider: StaticConfig(srv.URL, ""),
			StallTimeout:   60 * time.Millisecond,
		})

		stream, err := client.OpenFile(context.Background(), KindModel, "org/repo", "main", "fast.bin", -1, -1)
		if err != nil {
			t.Fatalf("OpenFile error: %v", err)
		}
		defer stream.Body.Close()

		part1 := make([]byte, 4)
		if _, err := io.ReadFull(stream.Body, part1); err != nil {
			t.Fatalf("first read error: %v", err)
		}
		// Pause longer than StallTimeout while NOT inside Read().
		time.Sleep(130 * time.Millisecond)

		rest, err := io.ReadAll(stream.Body)
		if err != nil {
			t.Fatalf("second read after idle pause failed: %v", err)
		}
		if string(part1)+string(rest) != "0123456789" {
			t.Errorf("combined body = %q, want 0123456789", string(part1)+string(rest))
		}
	})
}

func TestErrorMapping(t *testing.T) {
	tests := []struct {
		name      string
		status    int
		errCode   string
		errMsg    string
		body      string
		wantErr   error
		wantCode  string
	}{
		{
			name:     "401 unauthorized",
			status:   http.StatusUnauthorized,
			errMsg:   "Invalid credentials in Authorization header",
			wantErr:  ErrUnauthorized,
		},
		{
			name:     "403 forbidden without gated code",
			status:   http.StatusForbidden,
			body:     `{"error":"Access denied"}`,
			wantErr:  ErrUnauthorized,
		},
		{
			name:     "403 GatedRepo header",
			status:   http.StatusForbidden,
			errCode:  "GatedRepo",
			errMsg:   "Access to model is restricted",
			wantErr:  ErrGated,
			wantCode: "GatedRepo",
		},
		{
			name:     "401 GatedRepo header",
			status:   http.StatusUnauthorized,
			errCode:  "GatedRepo",
			wantErr:  ErrGated,
			wantCode: "GatedRepo",
		},
		{
			name:     "404 RepoNotFound",
			status:   http.StatusNotFound,
			errCode:  "RepoNotFound",
			wantErr:  ErrNotFound,
			wantCode: "RepoNotFound",
		},
		{
			name:     "404 EntryNotFound",
			status:   http.StatusNotFound,
			errCode:  "EntryNotFound",
			wantErr:  ErrNotFound,
			wantCode: "EntryNotFound",
		},
		{
			name:     "404 RevisionNotFound",
			status:   http.StatusNotFound,
			errCode:  "RevisionNotFound",
			wantErr:  ErrNotFound,
			wantCode: "RevisionNotFound",
		},
		{
			name:    "404 plain",
			status:  http.StatusNotFound,
			wantErr: ErrNotFound,
		},
		{
			name:    "410 gone",
			status:  http.StatusGone,
			wantErr: ErrNotFound,
		},
		{
			name:    "451 unavailable for legal reasons",
			status:  http.StatusUnavailableForLegalReasons,
			body:    `{"error":"Repository disabled due to DMCA"}`,
			wantErr: ErrUnavailableLegal,
		},
		{
			name:    "429 rate limited",
			status:  http.StatusTooManyRequests,
			body:    `{"error":"Rate limit exceeded"}`,
			wantErr: ErrRateLimited,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.errCode != "" {
					w.Header().Set("X-Error-Code", tc.errCode)
				}
				if tc.errMsg != "" {
					w.Header().Set("X-Error-Message", tc.errMsg)
				}
				w.WriteHeader(tc.status)
				if tc.body != "" {
					_, _ = io.WriteString(w, tc.body)
				}
			}))
			defer srv.Close()

			client := NewHTTPClient(Options{ConfigProvider: StaticConfig(srv.URL, "")})

			// Test via RepoInfo
			_, err := client.RepoInfo(context.Background(), KindModel, "org/repo", "main")
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("RepoInfo error = %v, want %v", err, tc.wantErr)
			}
			var ue *UpstreamError
			if !errors.As(err, &ue) {
				t.Fatalf("expected *UpstreamError, got %T", err)
			}
			if ue.StatusCode != tc.status {
				t.Errorf("StatusCode = %d, want %d", ue.StatusCode, tc.status)
			}
			if tc.wantCode != "" && ue.ErrorCode != tc.wantCode {
				t.Errorf("ErrorCode = %q, want %q", ue.ErrorCode, tc.wantCode)
			}

			// Test via OpenFile as well
			_, err = client.OpenFile(context.Background(), KindModel, "org/repo", "main", "file.gguf", -1, -1)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("OpenFile error = %v, want %v", err, tc.wantErr)
			}
		})
	}
}

func TestDynamicConfigProviderAndTestConnection(t *testing.T) {
	srv1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/whoami-v2":
			if r.Header.Get("Authorization") != "Bearer hf_valid" {
				w.Header().Set("X-Error-Message", "Invalid credentials")
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"name": "alice"})
		case "/api/models":
			_, _ = io.WriteString(w, `[]`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv1.Close()

	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/whoami-v2" && r.Header.Get("Authorization") == "Bearer hf_second" {
			_ = json.NewEncoder(w).Encode(map[string]any{"name": "bob"})
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv2.Close()

	var currentURL atomic.Value
	var currentToken atomic.Value
	currentURL.Store(srv1.URL)
	currentToken.Store("")

	client := NewHTTPClient(Options{
		ConfigProvider: func(ctx context.Context) (string, string, error) {
			return currentURL.Load().(string), currentToken.Load().(string), nil
		},
	})

	// 1. Anonymous connection to srv1
	user, err := client.TestConnection(context.Background())
	if err != nil {
		t.Fatalf("anonymous TestConnection error: %v", err)
	}
	if user != "" {
		t.Errorf("anonymous username = %q, want empty", user)
	}

	// 2. Update token dynamically -> authenticated as alice on srv1
	currentToken.Store("hf_valid")
	user, err = client.TestConnection(context.Background())
	if err != nil {
		t.Fatalf("authenticated TestConnection error: %v", err)
	}
	if user != "alice" {
		t.Errorf("username = %q, want alice", user)
	}

	// 3. Invalid token -> ErrUnauthorized
	currentToken.Store("hf_bad")
	if _, err := client.TestConnection(context.Background()); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("expected ErrUnauthorized for bad token, got %v", err)
	}

	// 4. Switch baseURL + token dynamically -> authenticated as bob on srv2
	currentURL.Store(srv2.URL)
	currentToken.Store("hf_second")
	user, err = client.TestConnection(context.Background())
	if err != nil {
		t.Fatalf("srv2 TestConnection error: %v", err)
	}
	if user != "bob" {
		t.Errorf("username = %q, want bob", user)
	}
}

func TestCheckRedirectOriginRules(t *testing.T) {
	client := NewHTTPClient(Options{})
	check := client.httpClient.CheckRedirect

	tests := []struct {
		name           string
		fromURL        string
		toURL          string
		wantStripCreds bool
	}{
		{
			name:           "same origin exact",
			fromURL:        "https://huggingface.co/a/b",
			toURL:          "https://huggingface.co/c/d",
			wantStripCreds: false,
		},
		{
			name:           "same origin implicit vs explicit default https port",
			fromURL:        "https://huggingface.co/a",
			toURL:          "https://huggingface.co:443/b",
			wantStripCreds: false,
		},
		{
			name:           "different scheme strips creds",
			fromURL:        "https://huggingface.co/a",
			toURL:          "http://huggingface.co/a",
			wantStripCreds: true,
		},
		{
			name:           "subdomain change strips creds",
			fromURL:        "https://huggingface.co/a",
			toURL:          "https://cdn-lfs.huggingface.co/a",
			wantStripCreds: true,
		},
		{
			name:           "different port strips creds",
			fromURL:        "http://127.0.0.1:8080/a",
			toURL:          "http://127.0.0.1:9090/a",
			wantStripCreds: true,
		},
		{
			name:           "different host strips creds",
			fromURL:        "https://huggingface.co/a",
			toURL:          "https://cas-bridge.xethub.hf.co/obj",
			wantStripCreds: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			origReq, err := http.NewRequest(http.MethodGet, tc.fromURL, nil)
			if err != nil {
				t.Fatal(err)
			}
			origReq.Header.Set("Authorization", "Bearer hf_secret")
			origReq.Header.Set("Cookie", "session=topsecret")

			nextReq, err := http.NewRequest(http.MethodGet, tc.toURL, nil)
			if err != nil {
				t.Fatal(err)
			}
			// Simulate Go stdlib copying headers before calling CheckRedirect.
			nextReq.Header.Set("Authorization", "Bearer hf_secret")
			nextReq.Header.Set("Cookie", "session=topsecret")

			if err := check(nextReq, []*http.Request{origReq}); err != nil {
				t.Fatalf("CheckRedirect returned error: %v", err)
			}
			gotAuth := nextReq.Header.Get("Authorization")
			gotCookie := nextReq.Header.Get("Cookie")
			if tc.wantStripCreds {
				if gotAuth != "" || gotCookie != "" {
					t.Errorf("expected credentials stripped, got Authorization=%q Cookie=%q", gotAuth, gotCookie)
				}
			} else {
				if gotAuth != "Bearer hf_secret" {
					t.Errorf("expected Authorization preserved, got %q", gotAuth)
				}
			}
		})
	}
}

func TestParseNextLinkEdgeCases(t *testing.T) {
	tests := []struct {
		name    string
		headers []string
		want    string
	}{
		{
			name:    "single quoted next",
			headers: []string{`<https://huggingface.co/api/models/o/r/tree/main?cursor=abc>; rel="next"`},
			want:    "https://huggingface.co/api/models/o/r/tree/main?cursor=abc",
		},
		{
			name:    "comma inside URL and multiple links",
			headers: []string{`<https://example.com/a,b?p=1>; rel="prev", <https://example.com/a,b?p=2>; rel=next`},
			want:    "https://example.com/a,b?p=2",
		},
		{
			name:    "multiple header values",
			headers: []string{`</p1>; rel="prev"`, `</p3>; title="a, b"; rel="prefetch next"`},
			want:    "/p3",
		},
		{
			name:    "only prev link",
			headers: []string{`</p1>; rel="prev"`},
			want:    "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := parseNextLink(tc.headers); got != tc.want {
				t.Errorf("parseNextLink() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSearchSortNormalizationAndExpand(t *testing.T) {
	var gotSort string
	var gotExpand []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotSort = r.URL.Query().Get("sort")
		gotExpand = r.URL.Query()["expand"]
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `[]`)
	}))
	defer srv.Close()

	client := NewHTTPClient(Options{ConfigProvider: StaticConfig(srv.URL, "")})
	if _, err := client.Search(context.Background(), SearchQuery{Kind: KindModel, Sort: "trending", Limit: 5}); err != nil {
		t.Fatalf("Search(trending) error: %v", err)
	}
	if gotSort != "trendingScore" {
		t.Fatalf("sort = %q, want trendingScore", gotSort)
	}
	if len(gotExpand) == 0 {
		t.Fatalf("expected expand query params to be sent")
	}
}

func TestSearchNumParametersFilterAndDecoding(t *testing.T) {
	var gotNumParams string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotNumParams = r.URL.Query().Get("num_parameters")
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `[
			{
				"id": "unsloth/Qwen4-35B-A3B-GGUF",
				"downloads": 1000,
				"gguf": {"total": 35100000000}
			},
			{
				"id": "org/Some-70B-Safetensors",
				"downloads": 500,
				"safetensors": {"total": 70600000000}
			}
		]`)
	}))
	defer srv.Close()

	client := NewHTTPClient(Options{ConfigProvider: StaticConfig(srv.URL, "")})
	items, err := client.Search(context.Background(), SearchQuery{
		Kind:          KindModel,
		Filter:        "gguf",
		NumParameters: "min:15B,max:100B",
		Limit:         10,
	})
	if err != nil {
		t.Fatalf("Search error: %v", err)
	}
	if gotNumParams != "min:15B,max:100B" {
		t.Fatalf("num_parameters = %q, want %q", gotNumParams, "min:15B,max:100B")
	}
	if len(items) != 2 {
		t.Fatalf("got %d items, want 2", len(items))
	}
	if items[0].NumParameters != 35100000000 {
		t.Fatalf("items[0].NumParameters = %d, want 35100000000", items[0].NumParameters)
	}
	if items[1].NumParameters != 70600000000 {
		t.Fatalf("items[1].NumParameters = %d, want 70600000000", items[1].NumParameters)
	}
}


