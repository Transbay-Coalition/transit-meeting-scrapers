package replay

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/catalog"
	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/meeting"
	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/walker"
)

// Options names what one replay needs.
type Options struct {
	Source catalog.Resolved
	Dir    string        // the source's directory: fixtures.yaml, inventory.yaml, fixtures/
	Runner walker.Runner // runs the scraper's parser
	Log    io.Writer     // optional: the checked meetings, for a person reading along
}

// Report is the outcome of one replay.
type Report struct {
	Source   string
	Meetings int // meetings discovered in the fixture window
	Records  int // of those and of listed_start entries, the ones hydrated
	Inline   int // hydrated from the listing row alone
	Rejected int // negative examples the parser refused
	Accepted int // saved pages under accept that read as expected
	// Listings is the pages Discover fetched. PerMeeting is the most follow-up
	// uses in one Hydrate, including uses served from an earlier response.
	Listings, PerMeeting int
	// PhysicalRequests and FollowUpUses include separate row-page checks.
	// PhysicalPerMeeting is the most transport requests in one Hydrate.
	PhysicalRequests, FollowUpUses, PhysicalPerMeeting int
	// Problems are the gaps the walker reported: unreadable listing rows,
	// dropped documents, failed follow-up pages. Each one fixtures.yaml does
	// not expect under `problems` is also a failure.
	Problems []meeting.Problem
	// Failures holds one line per failed expectation. Empty means the
	// replay passed.
	Failures []string
}

// Err summarizes the failures, or returns nil when the replay passed.
func (r Report) Err() error {
	if len(r.Failures) == 0 {
		return nil
	}
	return fmt.Errorf("%s: %d failed checks:\n  %s", r.Source, len(r.Failures), strings.Join(r.Failures, "\n  "))
}

// Verify replays one source's saved pages twice and checks the result against
// its fixtures.yaml: the meeting count, pagination, the listed headers and
// details, the reported problems, use of each saved page, identical
// results on repeat, each negative example under reject and each page under
// accept. It makes no network request; a page missing from inventory.yaml is
// a failure.
func Verify(ctx context.Context, opts Options) (report Report) {
	f := &findings{log: opts.Log}
	report.Source = opts.Source.ID
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(stop); !ok {
				panic(r)
			}
		}
		report.Failures = f.failures
	}()
	if opts.Runner == nil {
		f.Fatalf("replay needs a runner for the scraper's parser")
	}
	s := loadSite(ctx, f, opts.Source, opts.Runner, opts.Dir)
	s.verify(&report)
	for _, parser := range slices.Sorted(maps.Keys(s.spec.Reject)) {
		for _, file := range s.spec.Reject[parser] {
			if s.reject(parser, file) {
				report.Rejected++
			}
		}
	}
	for _, parser := range slices.Sorted(maps.Keys(s.spec.Accept)) {
		for _, want := range s.spec.Accept[parser] {
			if s.accept(parser, want) {
				report.Accepted++
			}
		}
	}
	return report
}

// pass is what one replay produced.
type pass struct {
	rows                                               []meeting.Header
	meetings                                           map[string]meeting.Meeting
	inline                                             int
	problems                                           []meeting.Problem
	listings, perMeeting                               int
	physicalRequests, followUpUses, physicalPerMeeting int
}

// partial returns the problems of a usable but incomplete result. Any other
// error ends the replay.
func (s *site) partial(what string, err error) []meeting.Problem {
	var incomplete *meeting.PartialError
	if err == nil {
		return nil
	}
	if !errors.As(err, &incomplete) {
		s.Fatalf("%s: %v", what, err)
	}
	return incomplete.Problems
}

func (s *site) verify(report *Report) {
	first := s.replay(true)
	report.Meetings, report.Records, report.Inline = len(first.rows), len(first.meetings), first.inline
	report.Listings, report.PerMeeting = first.listings, first.perMeeting
	report.PhysicalRequests, report.FollowUpUses, report.PhysicalPerMeeting = first.physicalRequests, first.followUpUses, first.physicalPerMeeting
	report.Problems = first.problems
	s.checkProblems(first.problems)
	s.checkRequests(first)
	again := s.replay(false)
	// Evidence is the one place a row's stamp shows, so compare it on its
	// own: a parser must say the same thing about one page every time.
	for i, h := range first.rows {
		if i < len(again.rows) && h.Evidence != again.rows[i].Evidence {
			s.Fatalf("%s: evidence changed on repeat: a row's fields differ between two parses of one page", h.SourceKey)
		}
	}
	if !reflect.DeepEqual(first.rows, again.rows) {
		s.Fatalf("discovery changed on repeat")
	}
	if !reflect.DeepEqual(first.problems, again.problems) {
		s.Errorf("problems changed on repeat")
	}
	for _, key := range slices.Sorted(maps.Keys(first.meetings)) {
		m := first.meetings[key]
		if !reflect.DeepEqual(m, again.meetings[key]) {
			s.Errorf("%s: result changed on repeat", key)
		}
		check, explicit := s.spec.Details[key]
		if explicit {
			s.Logf("\n%s · %s · %s", m.Body, m.StartLocal, m.Status)
		}
		s.checkDetail(m, check, explicit)
	}
}

// checkRequests fails a replay whose requests differ from what fixtures.yaml
// pins, so that every change to a cost, up or down, is an edit a reviewer
// sees and a loose pin cannot hide a rise.
func (s *site) checkRequests(p pass) {
	want := s.spec.Requests
	s.Logf("requests: %d listing pages, %d physical requests, %d follow-up uses, at most %d uses and %d physical requests per meeting",
		p.listings, p.physicalRequests, p.followUpUses, p.perMeeting, p.physicalPerMeeting)
	if p.listings != *want.Listings {
		s.Errorf("requests: Discover fetched %d listing pages; requests.listings pins %d", p.listings, *want.Listings)
	}
	if p.perMeeting != *want.PerMeeting {
		s.Errorf("requests: the costliest meeting read had %d follow-up uses; requests.per_meeting pins %d", p.perMeeting, *want.PerMeeting)
	}
}

// Every reported problem must be expected, and every expected one reported.
// An unexpected problem is a gap nobody has looked at.
func (s *site) checkProblems(got []meeting.Problem) {
	for _, p := range got {
		s.Logf("problem: %s: %s", p.Scope, p.Detail)
	}
	for _, failure := range s.spec.expectations().CheckProblems(got) {
		s.Errorf("%s", failure)
	}
}

// Each pass uses a fresh adapter. Check every available meeting, even when
// the contributor only wrote assertions for a few interesting examples. The
// first pass also checks what a source claims about its meeting pages.
func (s *site) replay(first bool) pass {
	clear(s.hits)
	c := s.external()
	unchecked := maps.Clone(s.spec.Pagination)
	c.OnListing = func(u string, more bool, cursor string) {
		file := s.files[u]
		want, ok := s.spec.Pagination[file]
		if !ok {
			return
		}
		delete(unchecked, file)
		if want.HasNext != nil && *want.HasNext != more {
			s.Errorf("%s has_next: got %t, want %t", file, more, *want.HasNext)
		}
		if want.NextCursor != nil && *want.NextCursor != cursor {
			s.Errorf("%s next_cursor: got %q, want %q", file, cursor, *want.NextCursor)
		}
	}
	discover := c.Discover
	if s.spec.Sample {
		s.Logf("sample replay: first page of each listing only")
		discover = c.DiscoverSample
	}
	rows, err := discover(s.ctx, s.window())
	listings := s.requests()
	for _, u := range slices.Sorted(maps.Keys(s.hits)) {
		if got := s.hits[u]; got > 1 {
			s.Errorf("%s: got %d listing requests, want 1", u, got)
		}
	}
	problems := s.partial("discover", err)
	for _, file := range slices.Sorted(maps.Keys(unchecked)) {
		s.Errorf("pagination: listing %q not replayed", file)
	}
	if len(rows) != *s.spec.Meetings {
		s.Fatalf("meetings: got %d, want %d", len(rows), *s.spec.Meetings)
	}
	headers := make(map[string]meeting.Header)
	available := make(map[string]meeting.Header)
	inline := 0
	for _, h := range rows {
		if _, ok := headers[h.SourceKey]; ok || h.SourceKey == "" {
			s.Fatalf("duplicate or empty key %q", h.SourceKey)
		}
		headers[h.SourceKey] = h
		if path := walker.DetailPath(h); path == "" {
			inline++
			available[h.SourceKey] = h
		} else if _, ok := s.pages[s.resolve(path)]; ok {
			available[h.SourceKey] = h
		}
	}
	for _, key := range slices.Sorted(maps.Keys(s.spec.Headers)) {
		h, ok := headers[key]
		if !ok {
			s.Fatalf("headers: missing %s", key)
		}
		s.spec.Headers[key].check(s.findings, h)
	}
	for _, key := range slices.Sorted(maps.Keys(s.spec.Details)) {
		check := s.spec.Details[key]
		if !check.ListedStart.IsZero() {
			if _, found := headers[key]; found {
				s.Fatalf("%s: listed_start would overwrite a discovered meeting", key)
			}
			available[key] = meeting.Header{SourceKey: key, StartUTC: check.ListedStart}
		}
		if _, ok := available[key]; !ok {
			s.Fatalf("details: missing %q in listing or inventory.yaml", key)
		}
	}
	meetings := make(map[string]meeting.Meeting)
	perMeeting, physicalPerMeeting := 0, 0
	for _, key := range slices.Sorted(maps.Keys(available)) {
		h := available[key]
		before, beforeUses := s.requests(), c.FollowUpUses()
		m, err := c.Hydrate(s.ctx, h)
		perMeeting = max(perMeeting, c.FollowUpUses()-beforeUses)
		physicalPerMeeting = max(physicalPerMeeting, s.requests()-before)
		problems = append(problems, s.partial(h.SourceKey, err)...)
		if path := walker.DetailPath(h); path == "" {
			if len(m.RawBlob) != 0 || len(m.Raw) == 0 {
				s.Errorf("%s: expected a self-contained inline record", key)
			}
		} else if !bytes.Equal(m.RawBlob, s.pages[s.resolve(path)]) {
			s.Errorf("%s: original page bytes differ", key)
		}
		meetings[key] = m
	}
	s.checkRowPages(c, rows, first)
	for _, u := range slices.Sorted(maps.Keys(s.pages)) {
		if s.hits[u] == 0 {
			s.Errorf("%s: got 0 requests, want at least 1 per replay", u)
		}
	}
	s.Logf("%s · %d meetings · %d records verified (%d inline)", c.ID(), len(rows), len(meetings), inline)
	return pass{rows: rows, meetings: meetings, inline: inline, problems: problems, listings: listings, perMeeting: perMeeting,
		physicalRequests: s.requests(), followUpUses: c.FollowUpUses(), physicalPerMeeting: physicalPerMeeting}
}

// requests counts the requests made since the replay began.
func (s *site) requests() int {
	n := 0
	for _, hits := range s.hits {
		n += hits
	}
	return n
}

// checkRowPages makes the check Hydrate makes near the window's edge on
// every saved meeting page a complete row names with page, and with report
// set fails on anything the page shows that the row does not, and on a page
// that cannot be read. A source whose rows name pages needs at least one such
// page saved, with a document on it, or the check proves nothing. The reads
// are included in the pass totals and omitted from per-meeting measurements.
func (s *site) checkRowPages(c *walker.Adapter, rows []meeting.Header, report bool) {
	named, checked, withDocuments := 0, 0, 0
	for _, h := range rows {
		page := walker.RowPage(h)
		if page == "" {
			continue
		}
		named++
		u := s.resolve(page)
		if _, saved := s.pages[u]; !saved {
			continue
		}
		check, err := c.CheckRowPage(s.ctx, h)
		if !report {
			continue
		}
		if err != nil {
			s.Errorf("%s: its meeting page %s could not be checked: %v", h.SourceKey, page, err)
			continue
		}
		checked++
		if check.Documents > 0 {
			withDocuments++
		}
		for _, p := range check.Problems {
			s.Errorf("%s: %s", p.Scope, p.Detail)
		}
	}
	if report && named > 0 {
		s.Logf("meeting pages: %d rows name one, %d saved pages checked against their rows", named, checked)
	}
	if report && named > 0 && withDocuments == 0 {
		s.Errorf("rows name their meeting page with page, but no saved meeting page with a document was checked: " +
			"capture the page of one meeting that has documents, so replay can compare it with its row")
	}
}

func describe(t time.Time) string {
	if t.IsZero() {
		return "an unknown time"
	}
	return t.UTC().Format(time.RFC3339)
}

func checkField(f *findings, key, field, got, want string) {
	if want != "" && got != want {
		f.Errorf("%s %s: got %q, want %q", key, field, got, want)
	}
}

func (want headerCheck) check(f *findings, h meeting.Header) {
	checkField(f, h.SourceKey, "title", h.Title, want.Title)
	checkField(f, h.SourceKey, "body", h.Body, want.Body)
	checkField(f, h.SourceKey, "body_key", h.BodyKey, want.BodyKey)
	if want.Start != "" {
		got := "unknown"
		if !h.StartUTC.IsZero() {
			got = h.StartUTC.UTC().Format(time.RFC3339)
		}
		if when, err := time.Parse(time.RFC3339, want.Start); err == nil {
			want.Start = when.UTC().Format(time.RFC3339)
		}
		checkField(f, h.SourceKey, "start", got, want.Start)
	}
}

func (s *site) checkDetail(m meeting.Meeting, want detailCheck, verbose bool) {
	f, key := s.findings, m.SourceKey
	want.headerCheck.check(f, m.Header)
	checkField(f, key, "status", m.Status, want.Status)
	if want.SourceURL != "" {
		checkField(f, key, "source_url", m.SourceURL, s.resolve(want.SourceURL))
	}
	if !strings.Contains(m.Location, want.LocationContains) {
		s.Errorf("%s location: %q missing %q", key, m.Location, want.LocationContains)
	}
	byID := map[string]meeting.ArtifactRef{}
	external := 0
	for _, a := range m.Artifacts {
		if a.External {
			external++
		}
		if _, ok := byID[a.Key]; ok || a.Key == "" {
			s.Errorf("%s: duplicate or empty artifact key %q", key, a.Key)
		}
		byID[a.Key] = a
		if verbose {
			s.Logf("  %-14s %-12s %s", a.Kind, a.Key, a.Title)
		}
	}
	if n := want.Documents; n != nil && *n != len(m.Artifacts)-external {
		s.Errorf("%s documents: got %d, want %d", key, len(m.Artifacts)-external, *n)
	}
	if n := want.External; n != nil && *n != external {
		s.Errorf("%s external: got %d, want %d", key, external, *n)
	}
	for _, id := range slices.Sorted(maps.Keys(want.Artifacts)) {
		w := want.Artifacts[id]
		a, ok := byID[id]
		if !ok {
			s.Errorf("%s: missing artifact %q", key, id)
			continue
		}
		name := key + " artifact " + id
		checkField(f, name, "kind", string(a.Kind), w.Kind)
		checkField(f, name, "change_token", a.ChangeToken, w.ChangeToken)
		checkField(f, name, "title", a.Title, w.Title)
		checkField(f, name, "item", a.ItemLabel, w.Item)
		if w.URL != "" {
			checkField(f, name, "url", a.URL, s.resolve(w.URL))
		}
		if w.External != nil && a.External != *w.External {
			s.Errorf("%s external: got %t, want %t", name, a.External, *w.External)
		}
		date := "unknown"
		if !a.CoversDate.IsZero() {
			date = a.CoversDate.Format(time.DateOnly)
		}
		checkField(f, name, "covers", date, w.Covers)
	}
}

// Only the structural error counts. A broken executable or missing file
// must not make a negative example pass.
func (s *site) reject(parser, file string) bool {
	body := s.read(file)
	err := s.external().CheckPage(s.ctx, parser, body)
	if !errors.Is(err, meeting.ErrListStructureMissing) {
		s.Errorf("reject %s/%s: %s should report missing structure, got %v", parser, file, file, err)
		return false
	}
	return true
}

// accept reads one saved page with a listing parser and compares what it
// returned with the expectation.
func (s *site) accept(parser string, want acceptCheck) bool {
	got, err := s.external().CountListing(s.ctx, parser, s.read(want.File))
	if err != nil {
		s.Errorf("accept %s/%s: %v", parser, want.File, err)
		return false
	}
	ok := true
	if got.Meetings != *want.Meetings {
		s.Errorf("accept %s/%s meetings: got %d, want %d", parser, want.File, got.Meetings, *want.Meetings)
		ok = false
	}
	if got.Problems != want.Problems {
		s.Errorf("accept %s/%s problems: got %d, want %d", parser, want.File, got.Problems, want.Problems)
		ok = false
	}
	return ok
}
