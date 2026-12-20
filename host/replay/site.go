package replay

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/meeting"
	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/walker"
)

// Site serves a source's saved pages as a walker.Fetcher: each route of
// inventory.yaml answers with its file under fixtures/, and any other URL is
// an error. It is the transport Verify uses, for a host that runs its own
// walker over the same pages.
type Site struct {
	pages map[string][]byte // by absolute URL
	files map[string]string // fixture file name, by absolute URL
}

// OpenSite reads inventory.yaml and the pages it names from a source's
// directory. baseURL is the source's resolved base_url, which the routes are
// relative to.
func OpenSite(dir, baseURL string) (*Site, error) {
	base, err := url.Parse(baseURL)
	if err != nil || base.Host == "" {
		return nil, fmt.Errorf("invalid base_url %q", baseURL)
	}
	routes, err := walker.LoadInventory(dir)
	if err != nil {
		return nil, err
	}
	if len(routes) == 0 {
		return nil, fmt.Errorf("supply at least one page in %s", filepath.Join(dir, "inventory.yaml"))
	}
	s := &Site{pages: map[string][]byte{}, files: map[string]string{}}
	for route, name := range routes {
		u, err := base.Parse(route)
		if err != nil || route == "" {
			return nil, fmt.Errorf("invalid fixture URL %q", route)
		}
		if _, exists := s.pages[u.String()]; exists {
			return nil, fmt.Errorf("duplicate fixture route %s", u)
		}
		body, err := os.ReadFile(filepath.Join(dir, "fixtures", name))
		if err != nil {
			return nil, err
		}
		s.pages[u.String()], s.files[u.String()] = body, name
	}
	return s, nil
}

// Fetch returns the saved page for u.
func (s *Site) Fetch(_ context.Context, u string) ([]byte, error) {
	body, ok := s.pages[u]
	if !ok {
		return nil, fmt.Errorf("unexpected GET %s — check inventory.yaml", u)
	}
	return body, nil
}

// Expectations is what a source's fixtures.yaml says a replay of its saved
// pages finds, in the terms of a walk.
type Expectations struct {
	// Window is the replay window, from `from` and `to`.
	Window meeting.Window
	// Options pin the walker's clock and forward limit, so a listing with
	// {from} or {to} asks for the days the saved pages are for.
	Options walker.Options
	// Meetings is the number of meetings Discover returns.
	Meetings int
	// Sample says Verify replays with DiscoverSample.
	Sample bool
	// Problems are the problems the walk must report, and no others.
	Problems []ProblemCheck
}

// ProblemCheck expects one reported problem. Scope and Detail are each
// matched as a part of the problem's.
type ProblemCheck struct {
	Scope  string
	Detail string
}

// LoadExpectations reads fixtures.yaml from a source's directory.
func LoadExpectations(dir string) (Expectations, error) {
	file, err := os.Open(filepath.Join(dir, "fixtures.yaml"))
	if err != nil {
		return Expectations{}, err
	}
	defer file.Close()
	spec, err := readSuite(file)
	if err != nil {
		return Expectations{}, fmt.Errorf("%s: %w", file.Name(), err)
	}
	return spec.expectations(), nil
}

func (spec suite) expectations() Expectations {
	return Expectations{Window: meeting.Window{From: spec.From, To: spec.To}, Options: spec.options(),
		Meetings: *spec.Meetings, Sample: spec.Sample, Problems: spec.Problems}
}

// options makes a replay independent of the day it runs on. The walker's
// clock stands at `now`, or at the window's start without it, and the forward
// limit reaches at least to the window's end, so {from} is the local day
// containing `from` and {to} the local day containing `to`. Without `to` there
// is no forward limit, which Verify refuses for a listing with {to}.
func (spec suite) options() walker.Options {
	if spec.From.IsZero() {
		return walker.Options{}
	}
	now := spec.From
	if !spec.Now.IsZero() {
		now = spec.Now
	}
	opts := walker.Options{Now: func() time.Time { return now }}
	if !spec.To.IsZero() {
		opts.Forward = max(spec.To.Sub(now), spec.To.Sub(spec.From))
	}
	return opts
}

// CheckProblems compares the problems a walk reported with the expected
// ones. It returns one line for each reported problem none of them matches
// and for each expected one no reported problem matches.
func (e Expectations) CheckProblems(got []meeting.Problem) []string {
	var failures []string
	matched := make([]bool, len(e.Problems))
	for _, p := range got {
		expected := false
		for i, want := range e.Problems {
			if strings.Contains(p.Scope, want.Scope) && strings.Contains(p.Detail, want.Detail) {
				matched[i], expected = true, true
			}
		}
		if !expected {
			failures = append(failures, fmt.Sprintf("unexpected problem %s: %s", p.Scope, p.Detail))
		}
	}
	for i, want := range e.Problems {
		if !matched[i] {
			failures = append(failures, fmt.Sprintf("problems: expected scope %q detail %q, not reported", want.Scope, want.Detail))
		}
	}
	return failures
}
