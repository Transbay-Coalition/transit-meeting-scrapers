// Package replay runs a source's walker against saved pages instead of the
// network and checks the result against the expectations in fixtures.yaml.
package replay

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"go.yaml.in/yaml/v4"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/catalog"
	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/meeting"
	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/walker"
)

// suite is one source's fixtures.yaml. Fixture files are named relative to
// the source's fixtures/ directory. Page URLs are exact, including the query.
//
// From and To are instants: a bare date is midnight UTC. They are the replay
// window. Now is the walker's clock, From when it is not given; with To it
// sets the days a listing with {from} or {to} asks for (see options).
type suite struct {
	Sample     bool
	From       time.Time
	To         time.Time
	Now        time.Time
	Meetings   *int
	Requests   *requestsCheck
	Pagination map[string]paginationCheck
	Headers    map[string]headerCheck
	Details    map[string]detailCheck
	Problems   []ProblemCheck
	Reject     map[string][]string
	Accept     map[string][]acceptCheck
}

// acceptCheck is a saved page a listing parser must read: no structure
// error, exactly Meetings rows and exactly Problems problems, which are the
// unreadable rows and the rows that break the meeting-page rule.
type acceptCheck struct {
	File     string
	Meetings *int
	Problems int
}

// requestsCheck pins what a pass costs the site, at the suite's `now`. A
// replay whose count differs from either number fails.
type requestsCheck struct {
	// Listings is the pages one Discover fetches.
	Listings *int
	// PerMeeting is the most requests one meeting's read makes, counting
	// the video feed for the meeting that fetched it.
	PerMeeting *int `yaml:"per_meeting"`
}

type paginationCheck struct {
	HasNext    *bool   `yaml:"has_next"`
	NextCursor *string `yaml:"next_cursor"`
}

type headerCheck struct {
	Title   string
	Body    string
	BodyKey string `yaml:"body_key"`
	Start   string
}

type detailCheck struct {
	headerCheck      `yaml:",inline"`
	ListedStart      time.Time `yaml:"listed_start"`
	Status           string
	SourceURL        string `yaml:"source_url"`
	LocationContains string `yaml:"location_contains"`
	Documents        *int
	External         *int
	Artifacts        map[string]artifactCheck
}

type artifactCheck struct {
	ChangeToken string `yaml:"change_token"`
	Kind        string
	Title       string
	Item        string
	URL         string
	Covers      string
	External    *bool
}

func readSuite(r io.Reader) (suite, error) {
	var s suite
	dec := yaml.NewDecoder(r)
	dec.KnownFields(true)
	if err := dec.Decode(&s); err != nil {
		return s, err
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return s, errors.New("expected one YAML document")
	}
	if s.From.IsZero() || (!s.To.IsZero() && !s.To.After(s.From)) {
		return s, errors.New("a 'from' date is required and 'to' must be later if supplied")
	}
	if s.Meetings == nil || *s.Meetings < 0 {
		return s, errors.New("supply an expected meetings count")
	}
	if r := s.Requests; r == nil || r.Listings == nil || r.PerMeeting == nil || *r.Listings < 0 || *r.PerMeeting < 0 {
		return s, errors.New("supply requests: {listings, per_meeting}, the listing pages one Discover fetches and the most requests one meeting's read makes")
	}
	if s.Now.IsZero() {
		return s, errors.New("supply now, the day the pages were captured: the requests are counted on that day")
	}
	for file, p := range s.Pagination {
		if p.HasNext == nil && p.NextCursor == nil {
			return s, fmt.Errorf("pagination %q needs has_next or next_cursor", file)
		}
	}
	for i, p := range s.Problems {
		if strings.TrimSpace(p.Scope) == "" {
			return s, fmt.Errorf("problems[%d] needs a scope", i)
		}
	}
	for parser, cases := range s.Accept {
		if parser == "detail" || parser == "attachments" {
			return s, fmt.Errorf("accept takes listing parsers, not %q", parser)
		}
		for i, a := range cases {
			if a.File == "" || a.Meetings == nil || *a.Meetings < 0 || a.Problems < 0 {
				return s, fmt.Errorf("accept %s[%d] needs a file and a meetings count", parser, i)
			}
		}
	}
	for key, d := range s.Details {
		hasChecks := d.Documents != nil || d.External != nil || len(d.Artifacts) > 0 ||
			d.Status != "" || d.SourceURL != "" || d.LocationContains != "" || d.headerCheck != (headerCheck{})
		if !hasChecks {
			return s, fmt.Errorf("details %q needs at least one expectation", key)
		}
		for id, a := range d.Artifacts {
			if a.Covers != "" && a.Covers != "unknown" && a.Kind != "" && a.Kind != string(meeting.KindPriorMinutes) {
				return s, fmt.Errorf("%s artifact %s: covers only applies to prior_minutes, got kind %q", key, id, a.Kind)
			}
		}
	}
	return s, nil
}

// findings collects failed expectations. A fatal one ends the replay, because
// what follows would only repeat its cause.
type findings struct {
	failures []string
	log      io.Writer
}

type stop struct{ reason string }

func (f *findings) Errorf(format string, args ...any) {
	f.failures = append(f.failures, fmt.Sprintf(format, args...))
}

func (f *findings) Fatalf(format string, args ...any) {
	f.Errorf(format, args...)
	panic(stop{f.failures[len(f.failures)-1]})
}

func (f *findings) Logf(format string, args ...any) {
	if f.log != nil {
		fmt.Fprintf(f.log, format+"\n", args...)
	}
}

// site is the fixture transport: the only pages that exist are the ones in
// the inventory, and every request is counted.
type site struct {
	*findings
	ctx    context.Context
	cfg    catalog.Resolved
	runner walker.Runner
	dir    string
	base   *url.URL
	spec   suite
	pages  map[string][]byte
	files  map[string]string
	hits   map[string]int
}

func newSite(ctx context.Context, f *findings, cfg catalog.Resolved, runner walker.Runner, dir string) *site {
	s := &site{findings: f, ctx: ctx, cfg: cfg, runner: runner, dir: dir,
		pages: map[string][]byte{}, files: map[string]string{}, hits: map[string]int{}}
	base, err := url.Parse(cfg.BaseURL)
	if err != nil || base.Host == "" {
		s.Fatalf("source %s: invalid base_url %q", cfg.ID, cfg.BaseURL)
	}
	s.base = base
	return s
}

// loadSite reads a source directory: fixtures.yaml, inventory.yaml and the
// saved pages the inventory names.
func loadSite(ctx context.Context, f *findings, cfg catalog.Resolved, runner walker.Runner, dir string) *site {
	s := newSite(ctx, f, cfg, runner, dir)
	file, err := os.Open(filepath.Join(dir, "fixtures.yaml"))
	if err != nil {
		s.Fatalf("%v", err)
	}
	defer file.Close()
	if s.spec, err = readSuite(file); err != nil {
		s.Fatalf("%s: %v", file.Name(), err)
	}
	for _, l := range cfg.Listings {
		if l.CalendarPeriod() != "" && s.spec.To.IsZero() {
			s.Fatalf("%s: replay of a period listing needs 'to' to select the last period", file.Name())
		}
		if strings.Contains(l.URL, "{to}") && s.spec.To.IsZero() {
			s.Fatalf("%s: a listing URL has {to}, so the replay needs 'to': the window's end is the day asked for", file.Name())
		}
	}
	pages, err := OpenSite(dir, cfg.BaseURL)
	if err != nil {
		s.Fatalf("%v", err)
	}
	s.pages, s.files = pages.pages, pages.files
	return s
}

func (s *site) read(file string) []byte {
	body, err := os.ReadFile(filepath.Join(s.dir, "fixtures", file))
	if err != nil {
		s.Fatalf("%v", err)
	}
	return body
}

func (s *site) resolve(path string) string {
	u, err := s.base.Parse(path)
	if err != nil || path == "" {
		s.Fatalf("invalid fixture URL %q", path)
	}
	return u.String()
}

func (s *site) Fetch(_ context.Context, u string) ([]byte, error) {
	s.hits[u]++
	body, ok := s.pages[u]
	if !ok {
		err := fmt.Errorf("unexpected GET %s — check inventory.yaml", u)
		s.Errorf("%v", err) // Even a best-effort RSS request must have a fixture.
		return nil, err
	}
	if body == nil {
		return nil, errors.New("simulated outage")
	}
	return body, nil
}

// external builds a fresh walker over this transport.
func (s *site) external() *walker.Adapter {
	c, err := walker.New(s.cfg, s.runner, s, s.spec.options())
	if err != nil {
		s.Fatalf("%v", err)
	}
	return c
}

func (s *site) window() meeting.Window {
	return meeting.Window{From: s.spec.From, To: s.spec.To}
}
