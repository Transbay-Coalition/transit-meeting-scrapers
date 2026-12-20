package walker

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/catalog"
)

// record keeps what the walker sends a parser and answers with a fixed page.
type record struct {
	scraper string
	request map[string]any
	page    string
}

func (r *record) Run(_ context.Context, scraper string, request []byte) ([]byte, error) {
	r.scraper, r.request = scraper, nil
	if err := json.Unmarshal(request, &r.request); err != nil {
		return nil, err
	}
	body, err := os.ReadFile(r.request["file"].(string))
	r.page = string(body)
	return []byte(`{"version":1,"listing":{"meetings":[],"has_next":false}}`), err
}

func tenant() catalog.Resolved {
	return catalog.Resolved{
		ID: "test", Timezone: "America/Chicago", Scraper: "platform", Runtime: catalog.Python,
		Params:  map[string]any{"tenant": "test-city", "categories": []int{2, 12}},
		BaseURL: "https://test-city.api.civicclerk.com", Format: "json",
		Listings: []catalog.Listing{{
			URL:         "/v1/Events/GetEventsList(fromDate='',toDate='',categoryIds=[2,12],skip=0,sortDescending=true,cursorId={cursor})",
			FirstCursor: "0", NewestFirst: true,
		}},
		ClassifyByLabel: true, Minutes: "current",
	}
}

func TestResolvedSource(t *testing.T) {
	parser := &record{}
	c, err := New(tenant(), parser, &unavailable{}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	page, err := c.SelectFixture(FixtureSelection{Listing: 0, Page: -1})
	if err != nil {
		t.Fatal(err)
	}
	const want = "https://test-city.api.civicclerk.com/v1/Events/GetEventsList(fromDate='',toDate='',categoryIds=[2,12],skip=0,sortDescending=true,cursorId=0)"
	if page.URL.String() != want || !page.spec.NewestFirst || c.cfg.Format != "json" || c.cfg.Minutes != "current" || !c.cfg.ClassifyByLabel {
		t.Fatalf("unexpected listing: %s, %+v", page.URL, c.cfg)
	}

	if err := c.CheckPage(t.Context(), "listing", []byte(`{"items":[]}`)); err != nil {
		t.Fatal(err)
	}
	file, _ := parser.request["file"].(string)
	delete(parser.request, "file")
	sent := map[string]any{"version": 1.0, "parser": "listing", "row_facts": true, "url": "https://test-city.api.civicclerk.com", "format": "json",
		"params": map[string]any{"tenant": "test-city", "categories": []any{2.0, 12.0}}}
	if parser.scraper != "platform" || !reflect.DeepEqual(parser.request, sent) || parser.page != `{"items":[]}` {
		t.Errorf("scraper %q got %v with page %q, want %v", parser.scraper, parser.request, parser.page, sent)
	}
	if _, err := os.Stat(file); file == "" || !os.IsNotExist(err) {
		t.Errorf("page file %q was not removed: %v", file, err)
	}

	// A scraper without params still receives an object.
	cfg := tenant()
	cfg.Params = nil
	if c, err = New(cfg, parser, &unavailable{}, Options{}); err != nil {
		t.Fatal(err)
	}
	if err := c.CheckPage(t.Context(), "listing", nil); err != nil {
		t.Fatal(err)
	}
	if params, ok := parser.request["params"].(map[string]any); !ok || len(params) != 0 {
		t.Errorf("params on the wire: %#v", parser.request["params"])
	}
}

func TestNewRejects(t *testing.T) {
	for name, change := range map[string]func(*catalog.Resolved){
		"native kind":        func(r *catalog.Resolved) { r.Native = true },
		"no timezone":        func(r *catalog.Resolved) { r.Timezone = "" },
		"http":               func(r *catalog.Resolved) { r.BaseURL = "http://test-city.api.civicclerk.com" },
		"no listings":        func(r *catalog.Resolved) { r.Listings = nil },
		"unknown format":     func(r *catalog.Resolved) { r.Format = "xml" },
		"no format":          func(r *catalog.Resolved) { r.Format = "" },
		"no scraper":         func(r *catalog.Resolved) { r.Scraper = "" },
		"no minutes":         func(r *catalog.Resolved) { r.Minutes = "" },
		"other origin":       func(r *catalog.Resolved) { r.Listings[0].URL = "//elsewhere.invalid/" + r.Listings[0].URL },
		"cursor and page":    func(r *catalog.Resolved) { r.Listings[0].URL += "?page={page}" },
		"missing seeds":      func(r *catalog.Resolved) { r.Listings[0].URL += "?body={seed}" },
		"reserved parser":    func(r *catalog.Resolved) { r.Listings[0].Parser = "detail" },
		"unexpanded each":    func(r *catalog.Resolved) { r.Listings[0].Each = "categories" },
		"one page twice":     func(r *catalog.Resolved) { r.Listings = append(r.Listings, r.Listings[0]) },
		"first page":         func(r *catalog.Resolved) { r.Listings[0].FirstPage = 1 },
		"feed host unlisted": func(r *catalog.Resolved) { r.GranicusByDate = "https://video.example.invalid/rss" },
		// Options{} has no forward limit.
		"to without a limit": func(r *catalog.Resolved) { r.Listings[0].URL += "?from={from}&to={to}" },
	} {
		cfg := tenant()
		change(&cfg)
		if _, err := New(cfg, &record{}, &unavailable{}, Options{}); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := New(tenant(), nil, &unavailable{}, Options{}); err == nil || !strings.Contains(err.Error(), "runner") {
		t.Errorf("accepted a walker without a runner: %v", err)
	}
	if _, err := New(tenant(), &record{}, nil, Options{}); err == nil {
		t.Error("accepted a walker without a fetcher")
	}
}

type limited struct {
	deadline time.Duration
	output   []byte
	wait     bool
}

func (l *limited) Run(ctx context.Context, _ string, _ []byte) ([]byte, error) {
	if at, ok := ctx.Deadline(); ok {
		l.deadline = time.Until(at)
	}
	if l.wait {
		<-ctx.Done()
	}
	return l.output, nil
}

// The limits hold for any Runner, including one that enforces nothing.
func TestParserLimits(t *testing.T) {
	const page = `{"version":1,"listing":{"meetings":[],"has_next":false}}`
	parser := &limited{output: []byte(page)}
	c, err := New(tenant(), parser, &unavailable{}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.CheckPage(t.Context(), "listing", nil); err != nil {
		t.Fatal(err)
	}
	if parser.deadline <= 0 || parser.deadline > ParserTimeout {
		t.Errorf("parser call had deadline %s, want at most %s", parser.deadline, ParserTimeout)
	}
	parser.output = append([]byte(page), make([]byte, MaxParserOutput)...)
	if err := c.CheckPage(t.Context(), "listing", nil); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Errorf("oversized parser output: %v", err)
	}
	// The caller's cancellation wins over whatever the runner returned.
	parser.output, parser.wait = []byte(page), true
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := c.CheckPage(ctx, "listing", nil); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled call: %v", err)
	}
}

// Options.Scratch holds the file the parser reads, and the file is removed.
func TestScratchDirectory(t *testing.T) {
	scratch := t.TempDir()
	parser := &record{}
	c, err := New(tenant(), parser, &unavailable{}, Options{Scratch: scratch})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.CheckPage(t.Context(), "listing", []byte(`{}`)); err != nil {
		t.Fatal(err)
	}
	file, _ := parser.request["file"].(string)
	if filepath.Dir(file) != scratch || parser.page != `{}` {
		t.Errorf("the parser read %q from %q, want a file in %s", parser.page, file, scratch)
	}
	if entries, err := os.ReadDir(scratch); err != nil || len(entries) != 0 {
		t.Errorf("left %v in the scratch directory: %v", entries, err)
	}
}
