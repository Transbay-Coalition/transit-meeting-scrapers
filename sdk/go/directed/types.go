// Package directed implements the whole-run scraper contract.
package directed

import (
	"context"
	"time"
)

const Version = 1

// DefaultMaxRequests is the per-invocation request budget used by the host and replay.
const DefaultMaxRequests = 300

// Start identifies a source and its inclusive time window for this invocation.
type Start struct {
	Version     int             `json:"version"`
	Source      string          `json:"source"`
	BaseURL     string          `json:"base_url"`
	Timezone    string          `json:"timezone"`
	Params      map[string]any  `json:"params"`
	From        time.Time       `json:"from"`
	Through     time.Time       `json:"through"`
	Now         time.Time       `json:"now"`
	Hints       map[string]Hint `json:"hints"`
	MaxRequests int             `json:"max_requests"`
}

// Hint is advisory. Compare Evidence with the current listing before skipping.
type Hint struct {
	CheckedAt time.Time `json:"checked_at"`
	Due       bool      `json:"due"`
	Retry     bool      `json:"retry"`
	Evidence  string    `json:"evidence,omitempty"`
	Documents []string  `json:"documents,omitempty"`
}

// Request asks the host for one GET, capture or read-only form submission.
type Request struct {
	ID      int                 `json:"id"`
	Method  string              `json:"method"`
	URL     string              `json:"url"`
	Form    map[string][]string `json:"form,omitempty"`
	Capture bool                `json:"capture,omitempty"`
}

// Response carries the body, or a prefix and a run-scoped capture handle.
type Response struct {
	ID      int    `json:"id"`
	Status  int    `json:"status,omitempty"`
	URL     string `json:"url,omitempty"`
	Body    []byte `json:"body,omitempty"`
	Capture string `json:"capture,omitempty"`
	Error   string `json:"error,omitempty"`
}

// Document preserves the published URL separately from the optional direct download.
type Document struct {
	Key         string `json:"key"`
	Kind        string `json:"kind"`
	URL         string `json:"url"`
	FetchURL    string `json:"fetch_url,omitempty"`
	Capture     string `json:"capture,omitempty"`
	Title       string `json:"title,omitempty"`
	ContentType string `json:"content_type,omitempty"`
	ChangeToken string `json:"change_token,omitempty"`
	External    bool   `json:"external,omitempty"`
}

// Meeting contains the facts and files found for a stable source-local key.
type Meeting struct {
	Key        string     `json:"key"`
	Body       string     `json:"body"`
	BodyKey    string     `json:"body_key,omitempty"`
	Title      string     `json:"title"`
	Start      time.Time  `json:"start"`
	StartLocal string     `json:"start_local,omitempty"`
	Location   string     `json:"location,omitempty"`
	Status     string     `json:"status,omitempty"`
	URL        string     `json:"url,omitempty"`
	Evidence   string     `json:"evidence,omitempty"`
	Documents  []Document `json:"documents,omitempty"`
	Problems   []Problem  `json:"problems,omitempty"`
}

// Problem reports a gap in discovery or a single meeting.
type Problem struct {
	Scope     string `json:"scope"`
	Detail    string `json:"detail"`
	Retryable bool   `json:"retryable"`
}

// Result reports listing coverage, records and intentionally skipped keys once.
type Result struct {
	Complete bool      `json:"complete"`
	Meetings []Meeting `json:"meetings,omitempty"`
	Seen     []string  `json:"seen,omitempty"`
	Problems []Problem `json:"problems,omitempty"`
}

// Fetch reports recoverable failures in Response.Error. A Go error stops the run.
type Fetch func(context.Context, Request) (Response, error)

// Runner starts a scraper and relays its requests until the terminal batch.
type Runner interface {
	RunDirected(context.Context, string, Start, Fetch) (Result, error)
}
