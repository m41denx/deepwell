package upstream

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// RepoKind identifies whether a Hugging Face repository is a model or dataset.
type RepoKind string

const (
	KindModel   RepoKind = "model"
	KindDataset RepoKind = "dataset"
)

// ParseRepoKind normalizes and validates a repository kind string.
func ParseRepoKind(s string) (RepoKind, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "model", "models":
		return KindModel, nil
	case "dataset", "datasets":
		return KindDataset, nil
	default:
		return "", fmt.Errorf("upstream: invalid repo kind %q", s)
	}
}

// Plural returns the plural URL segment used by the Hugging Face Hub API ("models" or "datasets").
func (k RepoKind) Plural() string {
	switch k {
	case KindModel:
		return "models"
	case KindDataset:
		return "datasets"
	default:
		return string(k)
	}
}

// Sentinel errors returned by UpstreamClient implementations.
var (
	ErrNotFound         = errors.New("upstream: resource not found")
	ErrGated            = errors.New("upstream: repository is gated")
	ErrUnauthorized     = errors.New("upstream: unauthorized")
	ErrUnavailableLegal = errors.New("upstream: unavailable for legal reasons")
	ErrRateLimited      = errors.New("upstream: rate limited")
	ErrStallTimeout     = errors.New("upstream: read stall timeout")
)

// UpstreamError wraps an upstream HTTP failure with status and Hugging Face error metadata.
type UpstreamError struct {
	StatusCode int
	ErrorCode  string
	Message    string
	Err        error
}

// Error implements the error interface.
func (e *UpstreamError) Error() string {
	var b strings.Builder
	b.WriteString("upstream")
	if e.StatusCode > 0 {
		fmt.Fprintf(&b, " (HTTP %d", e.StatusCode)
		if e.ErrorCode != "" {
			fmt.Fprintf(&b, ", %s", e.ErrorCode)
		}
		b.WriteByte(')')
	} else if e.ErrorCode != "" {
		fmt.Fprintf(&b, " (%s)", e.ErrorCode)
	}
	if e.Message != "" {
		b.WriteString(": ")
		b.WriteString(e.Message)
	} else if e.Err != nil {
		b.WriteString(": ")
		b.WriteString(e.Err.Error())
	}
	return b.String()
}

// Unwrap returns the underlying sentinel error so errors.Is works cleanly.
func (e *UpstreamError) Unwrap() error {
	return e.Err
}

// SearchQuery defines search parameters for discovering Hugging Face repositories.
type SearchQuery struct {
	Query         string   `json:"query"`
	Kind          RepoKind `json:"kind"`
	Filter        string   `json:"filter"`
	NumParameters string   `json:"num_parameters"`
	Sort          string   `json:"sort"`
	Limit         int      `json:"limit"`
}

// RemoteRepo represents a repository summary returned from upstream search.
type RemoteRepo struct {
	ID            string   `json:"id"`
	Kind          RepoKind `json:"kind"`
	Author        string   `json:"author"`
	Likes         int      `json:"likes"`
	Downloads     int      `json:"downloads"`
	PipelineTag   string   `json:"pipeline_tag"`
	Tags          []string `json:"tags"`
	LastModified  string   `json:"last_modified"`
	Private       bool     `json:"private"`
	Gated         bool     `json:"gated"`
	License       string   `json:"license"`
	NumParameters int64    `json:"num_parameters,omitempty"`
}

// RemoteRepoInfo represents detailed repository metadata from the Hugging Face Hub API.
type RemoteRepoInfo struct {
	ID           string         `json:"id"`
	Kind         RepoKind       `json:"kind"`
	SHA          string         `json:"sha"`
	Private      bool           `json:"private"`
	Gated        bool           `json:"gated"`
	PipelineTag  string         `json:"pipeline_tag"`
	Tags         []string       `json:"tags"`
	CardData     map[string]any `json:"card_data"`
	Downloads    int            `json:"downloads"`
	Likes        int            `json:"likes"`
	LastModified string         `json:"last_modified"`
	RawJSON      []byte         `json:"-"`
}

// RemoteFile represents a file entry returned by the recursive repository tree API.
type RemoteFile struct {
	Path      string `json:"path"`
	Type      string `json:"type"`
	Size      int64  `json:"size"`
	OID       string `json:"oid"`
	LFS       bool   `json:"lfs"`
	LFSSHA256 string `json:"lfs_sha256,omitempty"`
	LFSSize   int64  `json:"lfs_size,omitempty"`
}

// UpstreamStream represents an open file download stream from upstream.
type UpstreamStream struct {
	Body        io.ReadCloser
	Size        int64
	TotalSize   int64
	StatusCode  int
	ETag        string
	ContentType string
}

// gatedFlag unmarshals Hugging Face's polymorphic "gated" JSON field, which may be
// false, true, "auto", "manual", or null.
type gatedFlag bool

func (g *gatedFlag) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*g = false
		return nil
	}
	var b bool
	if err := json.Unmarshal(trimmed, &b); err == nil {
		*g = gatedFlag(b)
		return nil
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err == nil {
		normalized := strings.ToLower(strings.TrimSpace(s))
		*g = gatedFlag(normalized != "" && normalized != "false" && normalized != "0" && normalized != "none")
		return nil
	}
	return fmt.Errorf("upstream: invalid gated JSON value %s", string(trimmed))
}
