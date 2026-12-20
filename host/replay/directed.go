package replay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"strings"
	"time"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/catalog"
	"github.com/Transbay-Coalition/transit-meeting-scrapers/sdk/go/directed"
)

type directedExchange struct {
	Request  directed.Request  `json:"request"`
	Response directed.Response `json:"response"`
	File     string            `json:"file,omitempty"`
}

type directedTrace struct {
	From        time.Time                `json:"from"`
	Through     time.Time                `json:"through"`
	Now         time.Time                `json:"now"`
	Hints       map[string]directed.Hint `json:"hints"`
	MaxRequests *int                     `json:"max_requests"`
	Exchanges   []directedExchange       `json:"exchanges"`
	Result      json.RawMessage          `json:"result"`
}

// VerifyDirected replays one ordered fixture trace and compares its entire result.
func VerifyDirected(ctx context.Context, cfg catalog.Resolved, dir string, runner directed.Runner) (directed.Result, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return directed.Result{}, err
	}
	defer root.Close()
	file, err := root.Open("directed.json")
	if err != nil {
		return directed.Result{}, err
	}
	defer file.Close()

	var trace directedTrace
	dec := json.NewDecoder(file)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&trace); err != nil {
		return directed.Result{}, err
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return directed.Result{}, errors.New("directed.json must contain one trace")
	}
	maxRequests := directed.DefaultMaxRequests
	if trace.MaxRequests != nil {
		maxRequests = *trace.MaxRequests
	}
	if maxRequests < 0 {
		return directed.Result{}, errors.New("directed.json max_requests must be nonnegative")
	}
	if trace.Hints == nil {
		trace.Hints = map[string]directed.Hint{}
	}
	start := directed.Start{
		Version: directed.Version, Source: cfg.ID, BaseURL: cfg.BaseURL,
		Timezone: cfg.Timezone, Params: cfg.Params, MaxRequests: maxRequests, Hints: trace.Hints,
	}
	start.From, start.Through, start.Now = trace.From, trace.Through, trace.Now
	if start.From.IsZero() || start.Through.IsZero() || start.Now.IsZero() {
		return directed.Result{}, errors.New("directed.json requires RFC3339 from, through and now")
	}
	if start.Through.Before(start.From) {
		return directed.Result{}, errors.New("directed.json through precedes from")
	}
	expected, err := directed.DecodeResult(trace.Result)
	if err != nil {
		return directed.Result{}, fmt.Errorf("directed.json: %w", err)
	}
	next := 0
	got, err := runner.RunDirected(ctx, cfg.Scraper, start, func(_ context.Context, req directed.Request) (directed.Response, error) {
		if next == len(trace.Exchanges) {
			return directed.Response{}, fmt.Errorf("unexpected directed request %d", req.ID)
		}
		record := trace.Exchanges[next]
		next++
		if !reflect.DeepEqual(req, record.Request) {
			return directed.Response{}, fmt.Errorf("directed request %d: got %+v, want %+v", next, req, record.Request)
		}
		if record.File != "" {
			if !strings.HasPrefix(record.File, "fixtures/") || len(record.Response.Body) != 0 {
				return directed.Response{}, fmt.Errorf("directed request %d: use a fixtures/ path and omit response.body", next)
			}
			body, err := root.ReadFile(record.File)
			if err != nil {
				return directed.Response{}, err
			}
			record.Response.Body = body
		}
		return record.Response, nil
	})
	if err != nil {
		return directed.Result{}, err
	}
	if next != len(trace.Exchanges) {
		return directed.Result{}, fmt.Errorf("directed run used %d of %d recorded requests", next, len(trace.Exchanges))
	}
	actualJSON, err := json.Marshal(got)
	if err != nil {
		return directed.Result{}, err
	}
	expectedJSON, err := json.Marshal(expected)
	if err != nil {
		return directed.Result{}, err
	}
	if !bytes.Equal(actualJSON, expectedJSON) {
		return directed.Result{}, fmt.Errorf("directed result differs\ngot  %s\nwant %s", actualJSON, expectedJSON)
	}
	return got, nil
}
