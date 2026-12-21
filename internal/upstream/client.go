package upstream

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// DefaultBaseURL is the default Hugging Face Hub origin.
	DefaultBaseURL = "https://huggingface.co"
	// DefaultStallTimeout is the default inactivity timeout during active Read() calls.
	DefaultStallTimeout = 2 * time.Minute
	// DefaultMetadataTimeout is the default timeout for metadata/API requests.
	DefaultMetadataTimeout = 30 * time.Second
	// DefaultUserAgent is sent on all upstream HTTP requests unless overridden.
	DefaultUserAgent = "deepwell/1.0"
	// DefaultMaxRedirects is the default HTTP redirect cap.
	DefaultMaxRedirects = 10
	// DefaultMaxTreePages caps pagination loops in ListTree to protect against broken servers.
	DefaultMaxTreePages = 1000

	maxErrorBodyBytes  = 4 * 1024
	maxReadmeBodyBytes = 4 * 1024 * 1024
)

// UpstreamClient communicates with Hugging Face Hub (or another HF-compatible hub)
// over plain resumable HTTPS.
type UpstreamClient interface {
	Search(ctx context.Context, q SearchQuery) ([]RemoteRepo, error)
	RepoInfo(ctx context.Context, kind RepoKind, repoID, revision string) (RemoteRepoInfo, error)
	ListTree(ctx context.Context, kind RepoKind, repoID, revision string) ([]RemoteFile, error)
	FetchReadme(ctx context.Context, kind RepoKind, repoID, revision string) (string, error)
	OpenFile(ctx context.Context, kind RepoKind, repoID, revision, path string, rangeStart, rangeEnd int64) (UpstreamStream, error)
	TestConnection(ctx context.Context) (username string, err error)
}

// ConfigProvider dynamically supplies the upstream base URL and optional bearer token.
// It is invoked per request so runtime settings updates take effect immediately.
type ConfigProvider func(ctx context.Context) (baseURL string, token string, err error)

// StaticConfig returns a ConfigProvider with a fixed base URL and token.
func StaticConfig(baseURL, token string) ConfigProvider {
	return func(context.Context) (string, string, error) {
		return baseURL, token, nil
	}
}

// Options configures an HTTPClient.
type Options struct {
	ConfigProvider  ConfigProvider
	Transport       http.RoundTripper
	StallTimeout    time.Duration
	MetadataTimeout time.Duration
	UserAgent       string
	MaxRedirects    int
	MaxTreePages    int
}

// HTTPClient is the default HTTPS implementation of UpstreamClient.
type HTTPClient struct {
	cfgProvider     ConfigProvider
	httpClient      *http.Client
	stallTimeout    time.Duration
	metadataTimeout time.Duration
	userAgent       string
	maxTreePages    int
}

// Verify HTTPClient satisfies UpstreamClient at compile time.
var _ UpstreamClient = (*HTTPClient)(nil)

// NewHTTPClient constructs an HTTPClient with cross-origin redirect credential stripping
// and stall-timeout stream protection.
func NewHTTPClient(opts Options) *HTTPClient {
	provider := opts.ConfigProvider
	if provider == nil {
		provider = StaticConfig(DefaultBaseURL, "")
	}

	transport := opts.Transport
	if transport == nil {
		transport = &http.Transport{
			Proxy: http.ProxyFromEnvironment,
			DialContext: (&net.Dialer{
				Timeout:   30 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          100,
			MaxIdleConnsPerHost:   20,
			IdleConnTimeout:       90 * time.Second,
			TLSHandshakeTimeout:   15 * time.Second,
			ResponseHeaderTimeout: 30 * time.Second,
			ExpectContinueTimeout: 1 * time.Second,
		}
	}

	stallTimeout := opts.StallTimeout
	if stallTimeout <= 0 {
		stallTimeout = DefaultStallTimeout
	}

	metadataTimeout := opts.MetadataTimeout
	if metadataTimeout <= 0 {
		metadataTimeout = DefaultMetadataTimeout
	}

	userAgent := strings.TrimSpace(opts.UserAgent)
	if userAgent == "" {
		userAgent = DefaultUserAgent
	}

	maxRedirects := opts.MaxRedirects
	if maxRedirects <= 0 {
		maxRedirects = DefaultMaxRedirects
	}

	maxTreePages := opts.MaxTreePages
	if maxTreePages <= 0 {
		maxTreePages = DefaultMaxTreePages
	}

	client := &http.Client{
		Transport: transport,
		// Timeout is intentionally 0 so large multi-GB OpenFile streams are governed
		// by stallTimeout during active reads rather than total transfer duration.
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return fmt.Errorf("upstream: stopped after %d redirects", maxRedirects)
			}
			if len(via) == 0 {
				return nil
			}
			initial := via[0].URL
			// If any previous hop or the current hop left the initial origin,
			// strip Authorization and Cookie headers so credentials are never leaked.
			for _, prev := range via {
				if !sameOrigin(prev.URL, initial) {
					req.Header.Del("Authorization")
					req.Header.Del("Cookie")
					return nil
				}
			}
			if !sameOrigin(req.URL, initial) {
				req.Header.Del("Authorization")
				req.Header.Del("Cookie")
				return nil
			}
			if auth := via[0].Header.Get("Authorization"); auth != "" && req.Header.Get("Authorization") == "" {
				req.Header.Set("Authorization", auth)
			}
			return nil
		},
	}

	return &HTTPClient{
		cfgProvider:     provider,
		httpClient:      client,
		stallTimeout:    stallTimeout,
		metadataTimeout: metadataTimeout,
		userAgent:       userAgent,
		maxTreePages:    maxTreePages,
	}
}

// Search queries the upstream hub for models or datasets matching q.
func (c *HTTPClient) Search(ctx context.Context, q SearchQuery) ([]RemoteRepo, error) {
	kind := q.Kind
	if kind == "" {
		kind = KindModel
	} else {
		var err error
		kind, err = ParseRepoKind(string(kind))
		if err != nil {
			return nil, err
		}
	}

	baseURL, token, err := c.resolveConfig(ctx)
	if err != nil {
		return nil, err
	}

	params := url.Values{}
	if query := strings.TrimSpace(q.Query); query != "" {
		params.Set("search", query)
	}
	if filter := strings.TrimSpace(q.Filter); filter != "" {
		params.Set("filter", filter)
	}
	if kind == KindModel {
		if numParams := strings.TrimSpace(q.NumParameters); numParams != "" {
			params.Set("num_parameters", numParams)
		}
	}
	if sortBy := normalizeSearchSort(q.Sort); sortBy != "" {
		params.Set("sort", sortBy)
		params.Set("direction", "-1")
	}
	if q.Limit > 0 {
		params.Set("limit", strconv.Itoa(q.Limit))
	}
	for _, field := range searchExpandFields(kind) {
		params.Add("expand", field)
	}

	endpoint := fmt.Sprintf("%s/api/%s", baseURL, kind.Plural())
	if encoded := params.Encode(); encoded != "" {
		endpoint += "?" + encoded
	}

	body, err := c.doMetadataGET(ctx, endpoint, token)
	if err != nil {
		return nil, err
	}

	var rawItems []hfSearchItem
	if err := json.Unmarshal(body, &rawItems); err != nil {
		return nil, fmt.Errorf("upstream: decode search response: %w", err)
	}

	results := make([]RemoteRepo, 0, len(rawItems))
	for _, item := range rawItems {
		id := item.ID
		if id == "" {
			id = item.ModelID
		}
		author := item.Author
		if author == "" {
			if idx := strings.IndexByte(id, '/'); idx > 0 {
				author = id[:idx]
			}
		}
		tags := item.Tags
		if tags == nil {
			tags = []string{}
		}
		var numParams int64
		if item.GGUF != nil && item.GGUF.Total > 0 {
			numParams = item.GGUF.Total
		} else if item.Safetensors != nil && item.Safetensors.Total > 0 {
			numParams = item.Safetensors.Total
		}
		results = append(results, RemoteRepo{
			ID:            id,
			Kind:          kind,
			Author:        author,
			Likes:         item.Likes,
			Downloads:     item.Downloads,
			PipelineTag:   item.PipelineTag,
			Tags:          tags,
			LastModified:  item.LastModified,
			Private:       item.Private,
			Gated:         bool(item.Gated),
			License:       extractLicense(item.License, item.CardData, item.Tags),
			NumParameters: numParams,
		})
	}
	return results, nil
}

func normalizeSearchSort(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return ""
	case "trending", "trendingscore", "trending_score":
		return "trendingScore"
	case "downloads":
		return "downloads"
	case "downloadsalltime", "downloads_all_time":
		return "downloadsAllTime"
	case "likes":
		return "likes"
	case "lastmodified", "last_modified", "updated":
		return "lastModified"
	case "createdat", "created_at", "created":
		return "createdAt"
	default:
		return strings.TrimSpace(raw)
	}
}

func searchExpandFields(kind RepoKind) []string {
	fields := []string{"author", "downloads", "likes", "lastModified", "gated", "private", "tags"}
	if kind == KindModel {
		fields = append(fields, "pipeline_tag", "gguf", "safetensors")
	}
	return fields
}

// RepoInfo fetches repository metadata for a model or dataset at the given revision.
func (c *HTTPClient) RepoInfo(ctx context.Context, kind RepoKind, repoID, revision string) (RemoteRepoInfo, error) {
	parsedKind, err := ParseRepoKind(string(kind))
	if err != nil {
		return RemoteRepoInfo{}, err
	}
	repoID = strings.Trim(strings.TrimSpace(repoID), "/")
	if repoID == "" {
		return RemoteRepoInfo{}, errors.New("upstream: repoID must not be empty")
	}

	baseURL, token, err := c.resolveConfig(ctx)
	if err != nil {
		return RemoteRepoInfo{}, err
	}

	endpoint := fmt.Sprintf("%s/api/%s/%s", baseURL, parsedKind.Plural(), escapePathSegments(repoID))
	if rev := strings.TrimSpace(revision); rev != "" {
		endpoint += "/revision/" + url.PathEscape(rev)
	}

	rawJSON, err := c.doMetadataGET(ctx, endpoint, token)
	if err != nil {
		return RemoteRepoInfo{}, err
	}

	var payload hfRepoInfoPayload
	if err := json.Unmarshal(rawJSON, &payload); err != nil {
		return RemoteRepoInfo{}, fmt.Errorf("upstream: decode repo info: %w", err)
	}

	id := payload.ID
	if id == "" {
		id = payload.ModelID
	}
	if id == "" {
		id = repoID
	}
	tags := payload.Tags
	if tags == nil {
		tags = []string{}
	}

	return RemoteRepoInfo{
		ID:           id,
		Kind:         parsedKind,
		SHA:          payload.SHA,
		Private:      payload.Private,
		Gated:        bool(payload.Gated),
		PipelineTag:  payload.PipelineTag,
		Tags:         tags,
		CardData:     payload.CardData,
		Downloads:    payload.Downloads,
		Likes:        payload.Likes,
		LastModified: payload.LastModified,
		RawJSON:      rawJSON,
	}, nil
}

// ListTree recursively lists all files in a repository at the specified revision,
// automatically following RFC 8288 Link: rel="next" pagination headers.
func (c *HTTPClient) ListTree(ctx context.Context, kind RepoKind, repoID, revision string) ([]RemoteFile, error) {
	parsedKind, err := ParseRepoKind(string(kind))
	if err != nil {
		return nil, err
	}
	repoID = strings.Trim(strings.TrimSpace(repoID), "/")
	if repoID == "" {
		return nil, errors.New("upstream: repoID must not be empty")
	}
	rev := strings.TrimSpace(revision)
	if rev == "" {
		rev = "main"
	}

	baseURL, token, err := c.resolveConfig(ctx)
	if err != nil {
		return nil, err
	}
	baseParsed, err := url.Parse(baseURL)
	if err != nil {
		return nil, fmt.Errorf("upstream: invalid base URL %q: %w", baseURL, err)
	}

	nextURL := fmt.Sprintf("%s/api/%s/%s/tree/%s?recursive=1",
		baseURL, parsedKind.Plural(), escapePathSegments(repoID), url.PathEscape(rev))

	files := make([]RemoteFile, 0)
	for page := 0; nextURL != ""; page++ {
		if page >= c.maxTreePages {
			return nil, fmt.Errorf("upstream: tree pagination exceeded %d pages", c.maxTreePages)
		}

		curParsed, err := url.Parse(nextURL)
		if err != nil {
			return nil, fmt.Errorf("upstream: invalid tree pagination URL %q: %w", nextURL, err)
		}

		pageToken := ""
		if sameOrigin(curParsed, baseParsed) {
			pageToken = token
		}

		body, headers, err := c.doMetadataGETWithHeaders(ctx, nextURL, pageToken)
		if err != nil {
			return nil, err
		}

		var items []hfTreeItem
		if err := json.Unmarshal(body, &items); err != nil {
			return nil, fmt.Errorf("upstream: decode tree response: %w", err)
		}

		for _, item := range items {
			typ := item.Type
			if typ == "directory" {
				continue
			}
			if typ == "" {
				typ = "file"
			}
			rf := RemoteFile{
				Path: item.Path,
				Type: typ,
				Size: item.Size,
				OID:  item.OID,
			}
			if item.LFS != nil {
				rf.LFS = true
				rf.LFSSHA256 = item.LFS.OID
				rf.LFSSize = item.LFS.Size
				if rf.Size == 0 && item.LFS.Size > 0 {
					rf.Size = item.LFS.Size
				}
			}
			files = append(files, rf)
		}

		nextHref := parseNextLink(headers.Values("Link"))
		if nextHref == "" {
			nextURL = ""
			continue
		}
		resolved, err := curParsed.Parse(nextHref)
		if err != nil {
			return nil, fmt.Errorf("upstream: resolve next link %q: %w", nextHref, err)
		}
		nextURL = resolved.String()
	}

	return files, nil
}

// FetchReadme fetches the repository's README.md content at the specified revision.
func (c *HTTPClient) FetchReadme(ctx context.Context, kind RepoKind, repoID, revision string) (string, error) {
	parsedKind, err := ParseRepoKind(string(kind))
	if err != nil {
		return "", err
	}
	repoID = strings.Trim(strings.TrimSpace(repoID), "/")
	if repoID == "" {
		return "", errors.New("upstream: repoID must not be empty")
	}
	rev := strings.TrimSpace(revision)
	if rev == "" {
		rev = "main"
	}

	baseURL, token, err := c.resolveConfig(ctx)
	if err != nil {
		return "", err
	}

	endpoint := buildResolveURL(baseURL, parsedKind, repoID, rev, "README.md")

	reqCtx, cancel := c.withMetadataTimeout(ctx)
	defer cancel()

	req, err := c.newRequest(reqCtx, http.MethodGet, endpoint, token)
	if err != nil {
		return "", err
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("upstream: fetch README: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", mapHTTPError(resp)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxReadmeBodyBytes))
	if err != nil {
		return "", fmt.Errorf("upstream: read README: %w", err)
	}
	return string(data), nil
}

// OpenFile opens a streaming HTTPS download for a file at the specified revision.
//
// Range semantics:
//   - rangeStart < 0: request the full file (no Range header)
//   - rangeStart >= 0 && rangeEnd < 0: request open-ended range "bytes=<rangeStart>-"
//   - rangeStart >= 0 && rangeEnd >= 0: request closed range "bytes=<rangeStart>-<rangeEnd>"
func (c *HTTPClient) OpenFile(ctx context.Context, kind RepoKind, repoID, revision, path string, rangeStart, rangeEnd int64) (UpstreamStream, error) {
	parsedKind, err := ParseRepoKind(string(kind))
	if err != nil {
		return UpstreamStream{}, err
	}
	repoID = strings.Trim(strings.TrimSpace(repoID), "/")
	if repoID == "" {
		return UpstreamStream{}, errors.New("upstream: repoID must not be empty")
	}
	path = strings.TrimLeft(strings.TrimSpace(path), "/")
	if path == "" {
		return UpstreamStream{}, errors.New("upstream: file path must not be empty")
	}
	rev := strings.TrimSpace(revision)
	if rev == "" {
		rev = "main"
	}

	var rangeHeader string
	if rangeStart >= 0 {
		if rangeEnd < 0 {
			rangeHeader = fmt.Sprintf("bytes=%d-", rangeStart)
		} else {
			if rangeEnd < rangeStart {
				return UpstreamStream{}, fmt.Errorf("upstream: invalid byte range %d-%d", rangeStart, rangeEnd)
			}
			rangeHeader = fmt.Sprintf("bytes=%d-%d", rangeStart, rangeEnd)
		}
	}

	baseURL, token, err := c.resolveConfig(ctx)
	if err != nil {
		return UpstreamStream{}, err
	}

	endpoint := buildResolveURL(baseURL, parsedKind, repoID, rev, path)

	streamCtx, cancel := context.WithCancel(ctx)
	req, err := c.newRequest(streamCtx, http.MethodGet, endpoint, token)
	if err != nil {
		cancel()
		return UpstreamStream{}, err
	}
	// Request raw bytes so net/http never requests transparent gzip and strips Content-Length.
	req.Header.Set("Accept-Encoding", "identity")
	if rangeHeader != "" {
		req.Header.Set("Range", rangeHeader)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		cancel()
		return UpstreamStream{}, fmt.Errorf("upstream: open file %q: %w", path, err)
	}

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		mapped := mapHTTPError(resp)
		_ = resp.Body.Close()
		cancel()
		return UpstreamStream{}, mapped
	}

	totalSize := resolveTotalSize(resp)
	etag := resp.Header.Get("X-Linked-Etag")
	if etag == "" {
		etag = resp.Header.Get("ETag")
	}

	return UpstreamStream{
		Body:        newStallTimeoutReadCloser(resp.Body, cancel, c.stallTimeout),
		Size:        resp.ContentLength,
		TotalSize:   totalSize,
		StatusCode:  resp.StatusCode,
		ETag:        etag,
		ContentType: resp.Header.Get("Content-Type"),
	}, nil
}

// TestConnection verifies connectivity to the configured upstream hub.
// When a token is configured, it validates credentials via /api/whoami-v2 and returns
// the authenticated username. When anonymous, it probes /api/models?limit=1 and returns "".
func (c *HTTPClient) TestConnection(ctx context.Context) (string, error) {
	baseURL, token, err := c.resolveConfig(ctx)
	if err != nil {
		return "", err
	}

	if token != "" {
		body, err := c.doMetadataGET(ctx, baseURL+"/api/whoami-v2", token)
		if err != nil {
			return "", err
		}
		var whoami struct {
			Name     string `json:"name"`
			Fullname string `json:"fullname"`
			ID       string `json:"id"`
		}
		if err := json.Unmarshal(body, &whoami); err != nil {
			return "", fmt.Errorf("upstream: decode whoami response: %w", err)
		}
		if whoami.Name != "" {
			return whoami.Name, nil
		}
		if whoami.Fullname != "" {
			return whoami.Fullname, nil
		}
		return whoami.ID, nil
	}

	if _, err := c.doMetadataGET(ctx, baseURL+"/api/models?limit=1", ""); err != nil {
		return "", err
	}
	return "", nil
}

func (c *HTTPClient) resolveConfig(ctx context.Context) (baseURL, token string, err error) {
	baseURL, token, err = c.cfgProvider(ctx)
	if err != nil {
		return "", "", fmt.Errorf("upstream: resolve config: %w", err)
	}
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	token = strings.TrimSpace(token)
	return baseURL, token, nil
}

func (c *HTTPClient) withMetadataTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	if c.metadataTimeout <= 0 {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, c.metadataTimeout)
}

func (c *HTTPClient) newRequest(ctx context.Context, method, endpoint, token string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("upstream: create request: %w", err)
	}
	req.Header.Set("User-Agent", c.userAgent)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return req, nil
}

func (c *HTTPClient) doMetadataGET(ctx context.Context, endpoint, token string) ([]byte, error) {
	body, _, err := c.doMetadataGETWithHeaders(ctx, endpoint, token)
	return body, err
}

func (c *HTTPClient) doMetadataGETWithHeaders(ctx context.Context, endpoint, token string) ([]byte, http.Header, error) {
	reqCtx, cancel := c.withMetadataTimeout(ctx)
	defer cancel()

	req, err := c.newRequest(reqCtx, http.MethodGet, endpoint, token)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("upstream: request %s: %w", endpoint, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, resp.Header, mapHTTPError(resp)
	}

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, resp.Header, fmt.Errorf("upstream: read response body: %w", err)
	}
	return data, resp.Header, nil
}

// buildResolveURL builds the Hugging Face file resolve URL for a model or dataset.
func buildResolveURL(baseURL string, kind RepoKind, repoID, revision, filePath string) string {
	escapedRepo := escapePathSegments(repoID)
	escapedRev := url.PathEscape(revision)
	escapedFile := escapePathSegments(filePath)
	if kind == KindDataset {
		return fmt.Sprintf("%s/datasets/%s/resolve/%s/%s", baseURL, escapedRepo, escapedRev, escapedFile)
	}
	return fmt.Sprintf("%s/%s/resolve/%s/%s", baseURL, escapedRepo, escapedRev, escapedFile)
}

func escapePathSegments(p string) string {
	parts := strings.Split(p, "/")
	for i, seg := range parts {
		parts[i] = url.PathEscape(seg)
	}
	return strings.Join(parts, "/")
}

func sameOrigin(a, b *url.URL) bool {
	if a == nil || b == nil {
		return false
	}
	schemeA := strings.ToLower(a.Scheme)
	schemeB := strings.ToLower(b.Scheme)
	if schemeA != schemeB {
		return false
	}
	hostA := strings.ToLower(a.Hostname())
	hostB := strings.ToLower(b.Hostname())
	if hostA != hostB {
		return false
	}
	return effectivePort(schemeA, a.Port()) == effectivePort(schemeB, b.Port())
}

func effectivePort(scheme, port string) string {
	if port != "" {
		return port
	}
	switch scheme {
	case "http":
		return "80"
	case "https":
		return "443"
	default:
		return ""
	}
}

func mapHTTPError(resp *http.Response) error {
	errorCode := strings.TrimSpace(resp.Header.Get("X-Error-Code"))
	errorMsg := strings.TrimSpace(resp.Header.Get("X-Error-Message"))

	if resp.Body != nil {
		bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyBytes))
		if errorMsg == "" && len(bodyBytes) > 0 {
			var errJSON struct {
				Error   string `json:"error"`
				Message string `json:"message"`
			}
			if json.Unmarshal(bodyBytes, &errJSON) == nil {
				if errJSON.Error != "" {
					errorMsg = errJSON.Error
				} else if errJSON.Message != "" {
					errorMsg = errJSON.Message
				}
			}
			if errorMsg == "" {
				errorMsg = strings.TrimSpace(string(bodyBytes))
			}
		}
	}

	var sentinel error
	switch strings.ToLower(errorCode) {
	case "gatedrepo":
		sentinel = ErrGated
	case "reponotfound", "entrynotfound", "revisionnotfound":
		sentinel = ErrNotFound
	case "invalidcredentials":
		sentinel = ErrUnauthorized
	}

	if sentinel == nil {
		switch resp.StatusCode {
		case http.StatusUnauthorized:
			sentinel = ErrUnauthorized
		case http.StatusForbidden:
			if strings.Contains(strings.ToLower(errorMsg), "gated") {
				sentinel = ErrGated
			} else {
				sentinel = ErrUnauthorized
			}
		case http.StatusNotFound, http.StatusGone:
			sentinel = ErrNotFound
		case http.StatusUnavailableForLegalReasons:
			sentinel = ErrUnavailableLegal
		case http.StatusTooManyRequests:
			sentinel = ErrRateLimited
		}
	}

	return &UpstreamError{
		StatusCode: resp.StatusCode,
		ErrorCode:  errorCode,
		Message:    errorMsg,
		Err:        sentinel,
	}
}

func resolveTotalSize(resp *http.Response) int64 {
	if resp.StatusCode == http.StatusPartialContent {
		if total, ok := parseContentRangeTotal(resp.Header.Get("Content-Range")); ok {
			return total
		}
		if linked, ok := parsePositiveInt64(resp.Header.Get("X-Linked-Size")); ok {
			return linked
		}
		return -1
	}
	if linked, ok := parsePositiveInt64(resp.Header.Get("X-Linked-Size")); ok {
		return linked
	}
	return resp.ContentLength
}

func parseContentRangeTotal(h string) (int64, bool) {
	h = strings.TrimSpace(h)
	if h == "" {
		return -1, false
	}
	slash := strings.LastIndexByte(h, '/')
	if slash < 0 || slash == len(h)-1 {
		return -1, false
	}
	totalStr := strings.TrimSpace(h[slash+1:])
	if totalStr == "*" {
		return -1, false
	}
	n, err := strconv.ParseInt(totalStr, 10, 64)
	if err != nil || n < 0 {
		return -1, false
	}
	return n, true
}

func parsePositiveInt64(s string) (int64, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return -1, false
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 {
		return -1, false
	}
	return n, true
}

// parseNextLink extracts the target URL with rel="next" from RFC 8288 Link headers.
func parseNextLink(headers []string) string {
	for _, header := range headers {
		rest := header
		for len(rest) > 0 {
			lt := strings.IndexByte(rest, '<')
			if lt < 0 {
				break
			}
			rest = rest[lt+1:]
			gt := strings.IndexByte(rest, '>')
			if gt < 0 {
				break
			}
			target := strings.TrimSpace(rest[:gt])
			rest = rest[gt+1:]

			inQuotes := false
			paramEnd := len(rest)
			for i := 0; i < len(rest); i++ {
				switch rest[i] {
				case '"':
					inQuotes = !inQuotes
				case ',':
					if !inQuotes {
						paramEnd = i
					}
				}
				if paramEnd != len(rest) {
					break
				}
			}
			params := rest[:paramEnd]
			if paramEnd < len(rest) {
				rest = rest[paramEnd+1:]
			} else {
				rest = ""
			}

			if hasNextRel(params) && target != "" {
				return target
			}
		}
	}
	return ""
}

func hasNextRel(params string) bool {
	for _, part := range strings.Split(params, ";") {
		part = strings.TrimSpace(part)
		eq := strings.IndexByte(part, '=')
		if eq < 0 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(part[:eq]))
		if key != "rel" {
			continue
		}
		val := strings.TrimSpace(part[eq+1:])
		val = strings.Trim(val, `"`)
		for _, tok := range strings.Fields(strings.ToLower(val)) {
			if tok == "next" {
				return true
			}
		}
	}
	return false
}

func extractLicense(direct string, cardData map[string]any, tags []string) string {
	if s := strings.TrimSpace(direct); s != "" {
		return s
	}
	if cardData != nil {
		if raw, ok := cardData["license"]; ok {
			switch v := raw.(type) {
			case string:
				if s := strings.TrimSpace(v); s != "" {
					return s
				}
			case []any:
				var parts []string
				for _, elem := range v {
					if s, ok := elem.(string); ok && strings.TrimSpace(s) != "" {
						parts = append(parts, strings.TrimSpace(s))
					}
				}
				if len(parts) > 0 {
					return strings.Join(parts, ", ")
				}
			}
		}
	}
	for _, tag := range tags {
		if strings.HasPrefix(tag, "license:") {
			if lic := strings.TrimSpace(strings.TrimPrefix(tag, "license:")); lic != "" {
				return lic
			}
		}
	}
	return ""
}

// stallTimeoutReadCloser wraps an HTTP response body and aborts the underlying stream
// if a single Read() call blocks longer than timeout. The timer runs ONLY while Read()
// is active, so idle pauses between Read() calls never trigger false timeouts.
type stallTimeoutReadCloser struct {
	body      io.ReadCloser
	cancel    context.CancelFunc
	timeout   time.Duration
	timedOut  atomic.Bool
	closeOnce sync.Once
	closeErr  error
}

func newStallTimeoutReadCloser(body io.ReadCloser, cancel context.CancelFunc, timeout time.Duration) *stallTimeoutReadCloser {
	return &stallTimeoutReadCloser{
		body:    body,
		cancel:  cancel,
		timeout: timeout,
	}
}

func (s *stallTimeoutReadCloser) Read(p []byte) (int, error) {
	if s.timeout <= 0 {
		return s.body.Read(p)
	}
	if s.timedOut.Load() {
		return 0, fmt.Errorf("%w after %s", ErrStallTimeout, s.timeout)
	}

	var mu sync.Mutex
	done := false
	fired := false

	timer := time.AfterFunc(s.timeout, func() {
		mu.Lock()
		if done {
			mu.Unlock()
			return
		}
		fired = true
		s.timedOut.Store(true)
		mu.Unlock()
		s.abort()
	})

	n, err := s.body.Read(p)

	mu.Lock()
	done = true
	wasFired := fired
	mu.Unlock()
	timer.Stop()

	if wasFired {
		if n > 0 && err == nil {
			return n, nil
		}
		return n, fmt.Errorf("%w after %s", ErrStallTimeout, s.timeout)
	}
	return n, err
}

func (s *stallTimeoutReadCloser) abort() {
	s.closeOnce.Do(func() {
		s.cancel()
		s.closeErr = s.body.Close()
	})
}

func (s *stallTimeoutReadCloser) Close() error {
	s.abort()
	return s.closeErr
}

type hfParamSummary struct {
	Total int64 `json:"total"`
}

type hfSearchItem struct {
	ID           string          `json:"id"`
	ModelID      string          `json:"modelId"`
	Author       string          `json:"author"`
	Likes        int             `json:"likes"`
	Downloads    int             `json:"downloads"`
	PipelineTag  string          `json:"pipeline_tag"`
	Tags         []string        `json:"tags"`
	LastModified string          `json:"lastModified"`
	Private      bool            `json:"private"`
	Gated        gatedFlag       `json:"gated"`
	License      string          `json:"license"`
	CardData     map[string]any  `json:"cardData"`
	GGUF         *hfParamSummary `json:"gguf"`
	Safetensors  *hfParamSummary `json:"safetensors"`
}

type hfRepoInfoPayload struct {
	ID           string         `json:"id"`
	ModelID      string         `json:"modelId"`
	SHA          string         `json:"sha"`
	Private      bool           `json:"private"`
	Gated        gatedFlag      `json:"gated"`
	PipelineTag  string         `json:"pipeline_tag"`
	Tags         []string       `json:"tags"`
	CardData     map[string]any `json:"cardData"`
	Downloads    int            `json:"downloads"`
	Likes        int            `json:"likes"`
	LastModified string         `json:"lastModified"`
}

type hfTreeItem struct {
	Type string     `json:"type"`
	Path string     `json:"path"`
	Size int64      `json:"size"`
	OID  string     `json:"oid"`
	LFS  *hfLFSInfo `json:"lfs,omitempty"`
}

type hfLFSInfo struct {
	OID         string `json:"oid"`
	Size        int64  `json:"size"`
	PointerSize int64  `json:"pointerSize"`
}
