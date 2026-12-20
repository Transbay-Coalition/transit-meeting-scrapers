package walker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/catalog"
	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/meeting"
)

// scripted is a site and its parser in one: each URL has the response the
// parser gives for that page. It records every URL fetched.
type scripted struct {
	pages map[string]string
	hits  []string
}

func (s *scripted) Fetch(_ context.Context, u string) ([]byte, error) {
	s.hits = append(s.hits, u)
	if _, ok := s.pages[u]; !ok {
		return nil, fmt.Errorf("no page at %s", u)
	}
	return []byte(u), nil
}

func (s *scripted) Run(_ context.Context, _ string, request []byte) ([]byte, error) {
	var req struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(request, &req); err != nil {
		return nil, err
	}
	return []byte(s.pages[req.URL]), nil
}

const origin = "https://example.invalid"

// town is a source in America/Los_Angeles with the given listings.
func town(listings ...catalog.Listing) catalog.Resolved {
	return catalog.Resolved{
		ID: "town", Timezone: "America/Los_Angeles", Scraper: "town", Runtime: catalog.Python,
		BaseURL: origin, Format: "json", Listings: listings,
	}
}

func walk(t *testing.T, cfg catalog.Resolved, pages map[string]string) (*Adapter, *scripted) {
	t.Helper()
	s := &scripted{pages: map[string]string{}}
	for route, response := range pages {
		s.pages[origin+route] = response
	}
	c, err := New(cfg, s, s, Options{})
	if err != nil {
		t.Fatal(err)
	}
	return c, s
}

// problemsOf returns the problems of a partial result and fails the test on
// any other error.
func problemsOf(t *testing.T, err error) []meeting.Problem {
	t.Helper()
	if err == nil {
		return nil
	}
	var partial *meeting.PartialError
	if !errors.As(err, &partial) {
		t.Fatalf("want a partial result, got %v", err)
	}
	return partial.Problems
}

var year2026 = meeting.Window{From: time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC), To: time.Date(2027, 1, 1, 8, 0, 0, 0, time.UTC)}

func TestRowProblemsKeepTheOtherRows(t *testing.T) {
	c, _ := walk(t, town(catalog.Listing{URL: "/list?page={page}", Body: "Council"}), map[string]string{
		"/list?page=0": `{"version":1,"listing":{"has_next":true,"meetings":[
			{"title":"First","detail":"/m/1","local_start":"2026-03-03"},
			{"title":"Third","detail":"/m/3","local_start":"2026-03-17"}],
			"problems":[{"row":2,"detail":"Missing a[href]"}]}}`,
		// Every row of this page was deliberately skipped except the bad one.
		"/list?page=1": `{"version":1,"listing":{"has_next":false,"meetings":[],"skipped":4,
			"problems":[{"row":5,"detail":"Expected '%B %d, %Y', got 'TBD'"}]}}`,
	})
	rows, err := c.Discover(t.Context(), year2026)
	problems := problemsOf(t, err)
	if len(rows) != 2 || rows[0].SourceKey != "/m/1" || rows[1].SourceKey != "/m/3" {
		t.Errorf("rows %+v", rows)
	}
	want := []meeting.Problem{
		{Scope: origin + "/list?page=0 row 2", Detail: "Missing a[href]", Retryable: true},
		{Scope: origin + "/list?page=1 row 5", Detail: "Expected '%B %d, %Y', got 'TBD'", Retryable: true},
	}
	if len(problems) != len(want) {
		t.Fatalf("problems %+v, want %+v", problems, want)
	}
	for i := range want {
		if problems[i] != want[i] {
			t.Errorf("problem %d: got %+v, want %+v", i, problems[i], want[i])
		}
	}
}

// A page that lost its structure still fails the listing, with whatever the
// other listings found.
func TestStructureErrorFailsTheListing(t *testing.T) {
	c, _ := walk(t, town(catalog.Listing{URL: "/list", Body: "Council"}), map[string]string{
		"/list": `{"version":1,"structure_error":"Missing table.meetings"}`,
	})
	rows, err := c.Discover(t.Context(), year2026)
	if !errors.Is(err, meeting.ErrListStructureMissing) || len(rows) != 0 {
		t.Fatalf("rows %v, err %v", rows, err)
	}
	var partial *meeting.PartialError
	if errors.As(err, &partial) {
		t.Fatalf("a lost page is a failure, not a partial result: %v", err)
	}
}

// The draft expectation for a page with an unreadable row names the row, so
// the author either fixes the parser or records the gap.
func TestInspectDraftsProblems(t *testing.T) {
	c, _ := walk(t, town(catalog.Listing{URL: "/list", Body: "Council"}), map[string]string{
		"/list": `{"version":1,"listing":{"has_next":false,"meetings":[{"title":"First","detail":"/m/1"}],
			"problems":[{"row":2,"detail":"Missing a[href]"}]}}`,
	})
	target, err := c.SelectFixture(FixtureSelection{Listing: 0, Page: -1})
	if err != nil {
		t.Fatal(err)
	}
	draft, err := c.InspectFixture(t.Context(), target, "list.json", []byte(origin+"/list"), true)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"problems:", "scope: /list row 2", "detail: Missing a[href]"} {
		if !strings.Contains(string(draft), want) {
			t.Errorf("draft lacks %q:\n%s", want, draft)
		}
	}
}

// The draft for a complete row has its body and start, and the details the
// host records for it: the kinds it assigned and the document counts.
func TestInspectDraftsACompleteRow(t *testing.T) {
	cfg := town(catalog.Listing{URL: "/list", Body: "Council", NoMeetingPage: true})
	cfg.ClassifyByLabel, cfg.Minutes = true, "current"
	c, _ := walk(t, cfg, map[string]string{
		"/list": `{"version":1,"listing":{"has_next":false,"meetings":[{"title":"Regular","key":"m-1",
			"local_start":"2026-03-03","documents":[{"key":"a","href":"/a.pdf","label":"Agenda Packet"}],
			"inline_detail":{"cancelled":true,"documents":[{"key":"v","href":"https://video.invalid/1","kind":"video"}]}}]}}`,
	})
	target, err := c.SelectFixture(FixtureSelection{Listing: 0, Page: -1})
	if err != nil {
		t.Fatal(err)
	}
	draft, err := c.InspectFixture(t.Context(), target, "list.json", []byte(origin+"/list"), true)
	if err != nil {
		t.Fatal(err)
	}
	want := `details:
    m-1:
        artifacts:
            a:
                kind: agenda
                title: Agenda Packet
            v:
                kind: video
        documents: 1
        external: 1
        status: cancelled
headers:
    m-1:
        body: Council
        start: "2026-03-03T00:00:00-08:00"
        title: Regular
pagination:
    list.json:
        has_next: false
`
	if string(draft) != want {
		t.Errorf("draft:\n%s\nwant:\n%s", draft, want)
	}
}

// A row the host cannot use costs that row only: the page's other rows are
// kept, and the row is reported by its place among the response's meetings
// with a problem that retrying cannot heal.
func TestUnusableRowCostsOnlyItself(t *testing.T) {
	for name, tc := range map[string]struct{ row, detail string }{
		"detail link on another host":    {`{"title":"Council","detail":"https://elsewhere.invalid/m/2","local_start":"2026-03-10"}`, `invalid detail link "https://elsewhere.invalid/m/2"`},
		"detail link not a page":         {`{"title":"Council","detail":"javascript:void(0)","local_start":"2026-03-10"}`, `invalid detail link`},
		"page on a linked row":           {`{"title":"Council","detail":"/m/2","page":"/p/2","local_start":"2026-03-10"}`, `page "/p/2" on a row with a detail link`},
		"blank key":                      {`{"title":"Council","detail":"/m/2","key":" ","local_start":"2026-03-10"}`, `blank meeting key`},
		"no title":                       {`{"title":" ","detail":"/m/2","local_start":"2026-03-10"}`, `missing title or body for /m/2`},
		"unreadable start":               {`{"title":"Council","detail":"/m/2","local_start":"time unknown"}`, `invalid local_start`},
		"complete row without a key":     {`{"title":"Council","inline_detail":{"documents":[]},"local_start":"2026-03-10"}`, `inline meeting requires a key`},
		"complete row without documents": {`{"title":"Council","key":"k","inline_detail":{},"local_start":"2026-03-10"}`, `inline meeting requires a key, documents`},
		"complete row's page elsewhere":  {`{"title":"Council","key":"k","page":"https://elsewhere.invalid/p","inline_detail":{"documents":[]},"local_start":"2026-03-10"}`, `invalid page link`},
		"complete row's other key":       {`{"title":"Council","key":"k","page":"/p","inline_detail":{"key":"j","documents":[]},"local_start":"2026-03-10"}`, `meeting key mismatch`},
		"complete row's attachments url": {`{"title":"Council","key":"k","page":"/p","inline_detail":{"attachments_url":"https://elsewhere.invalid/f","documents":[]},"local_start":"2026-03-10"}`, `invalid attachments_url`},
		"complete row's source url":      {`{"title":"Council","key":"k","page":"/p","inline_detail":{"source_url":"ftp://example.invalid/x","documents":[]},"local_start":"2026-03-10"}`, `invalid source_url`},
	} {
		c, _ := walk(t, town(catalog.Listing{URL: "/list", Body: "Council"}), map[string]string{
			"/list": listingOf(linked("/m/1", "2026-03-03"), tc.row, linked("/m/3", "2026-03-17")),
		})
		rows, err := c.Discover(t.Context(), year2026)
		problems := problemsOf(t, err)
		if len(rows) != 2 || rows[0].SourceKey != "/m/1" || rows[1].SourceKey != "/m/3" {
			t.Errorf("%s: rows %+v", name, rows)
		}
		if len(problems) != 1 || problems[0].Scope != origin+"/list meeting 2" || problems[0].Retryable ||
			!strings.Contains(problems[0].Detail, "dropped") || !strings.Contains(problems[0].Detail, tc.detail) {
			t.Errorf("%s: problems %+v; want one for meeting 2, not retryable, containing %q", name, problems, tc.detail)
		}
	}
}

// A dropped row is reported when it may be in the window: its start is in
// the window, or it has none the host could read. One the window would have
// discarded is not.
func TestUnusableRowOutsideTheWindow(t *testing.T) {
	c, _ := walk(t, town(catalog.Listing{URL: "/list", Body: "Council"}), map[string]string{
		"/list": listingOf(linked("/m/1", "2026-03-03"),
			`{"title":"Council","detail":"javascript:void(0)","local_start":"2026-03-10"}`,
			`{"title":"Council","detail":"javascript:void(1)","local_start":"2025-03-10"}`,
			`{"title":"Council","detail":"javascript:void(2)","local_start":"January 19, 2021"}`,
			`{"title":"Council","detail":"javascript:void(3)"}`),
	})
	rows, err := c.Discover(t.Context(), year2026)
	var scopes []string
	for _, p := range problemsOf(t, err) {
		scopes = append(scopes, strings.TrimPrefix(p.Scope, origin+"/list "))
	}
	if len(rows) != 1 || strings.Join(scopes, ",") != "meeting 2,meeting 4,meeting 5" {
		t.Errorf("rows %+v, problems %v; want meetings 2, 4 and 5", rows, scopes)
	}
}

// A page of which the host could use no row, and on which the parser skipped
// none, has changed, not one row: the listing fails, as for a page whose
// rows the parser could not read.
func TestNoUsableRowFailsThePage(t *testing.T) {
	bad := `{"title":"Council","detail":"javascript:void(0)","local_start":"2026-03-10"}`
	c, _ := walk(t, town(catalog.Listing{URL: "/list", Body: "Council"}), map[string]string{"/list": listingOf(bad, bad)})
	if rows, err := c.Discover(t.Context(), year2026); !errors.Is(err, meeting.ErrListStructureMissing) || len(rows) != 0 {
		t.Errorf("rows %+v, %v; want the listing to fail", rows, err)
	}
	c, _ = walk(t, town(catalog.Listing{URL: "/list", Body: "Council"}), map[string]string{
		"/list": `{"version":1,"listing":{"has_next":false,"skipped":2,"meetings":[` + bad + `]}}`,
	})
	rows, err := c.Discover(t.Context(), year2026)
	if problems := problemsOf(t, err); len(rows) != 0 || len(problems) != 1 || problems[0].Scope != origin+"/list meeting 1" {
		t.Errorf("rows %+v, problems %+v; want the one dropped row reported", rows, problems)
	}
}

// A dropped row's start counts when the walk decides whether the listing
// goes on, as a usable row's does, so dropping it neither ends the walk
// early nor keeps it going. A row with no readable start keeps it going, as
// an undated row does.
func TestUnusableRowAndTheStopRule(t *testing.T) {
	for name, tc := range map[string]struct {
		dropped string
		pages   int
	}{
		"in the window":   {`{"title":"Council","detail":"javascript:void(0)","local_start":"2026-01-15"}`, 3},
		"before it":       {`{"title":"Council","detail":"javascript:void(0)","local_start":"2025-12-15"}`, 2},
		"start unknown":   {`{"title":"Council","detail":"javascript:void(0)","local_start":"time unknown"}`, 3},
		"a usable row in": {linked("/m/x", "2026-01-15"), 3},
	} {
		page := func(hasNext bool, rows ...string) string {
			return fmt.Sprintf(`{"version":1,"listing":{"has_next":%t,"meetings":[%s]}}`, hasNext, strings.Join(rows, ","))
		}
		c, s := walk(t, town(catalog.Listing{URL: "/list?page={page}", Body: "Council", NewestFirst: true}), map[string]string{
			"/list?page=0": page(true, linked("/m/1", "2026-03-03"), linked("/m/2", "2026-02-01")),
			"/list?page=1": page(true, tc.dropped, linked("/m/3", "2025-12-01"), linked("/m/4", "2025-11-01")),
			"/list?page=2": page(false, linked("/m/5", "2025-10-01"), linked("/m/6", "2025-09-01")),
		})
		if _, err := c.Discover(t.Context(), meeting.IncrementalWindow(time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC))); err != nil {
			problemsOf(t, err)
		}
		if len(s.hits) != tc.pages {
			t.Errorf("%s: requests %v, want %d pages", name, s.hits, tc.pages)
		}
	}
}

// A server that ignores the page number repeats the same rows, a dropped one
// included, and the walk stops at the repeat. The dropped row's problem
// names the page it was on, so it is not what identifies the row.
func TestRepeatedPageWithADroppedRow(t *testing.T) {
	same := `{"version":1,"listing":{"has_next":true,"meetings":[` + linked("/m/1", "2026-03-03") + `,` +
		`{"title":"Council","key":"k","page":"/p","local_start":"2026-03-10","inline_detail":{"attachments_url":"https://elsewhere.invalid/f","documents":[]}}]}}`
	pages := map[string]string{}
	for n := range 5 {
		pages[fmt.Sprintf("/list?page=%d", n)] = same
	}
	c, s := walk(t, town(catalog.Listing{URL: "/list?page={page}", Body: "Council"}), pages)
	rows, err := c.Discover(t.Context(), year2026)
	problems := problemsOf(t, err)
	if len(rows) != 1 || len(s.hits) != 2 || len(problems) != 2 || !strings.Contains(problems[0].Detail, "repeated listing") ||
		problems[1].Scope != origin+"/list?page=0 meeting 2" {
		t.Errorf("rows %+v, requests %v, problems %+v; want the walk to stop at the repeat", rows, s.hits, problems)
	}
}

// A dropped row is part of what makes two pages the same page. A server that
// ignores the page number and returns only rows the walk drops is still caught
// as a repeat, and two pages that differ only in a dropped row are not one.
func TestRepeatedPageOfOnlyDroppedRows(t *testing.T) {
	dropped := func(day string) string {
		return `{"title":"Council","detail":"javascript:void(0)","local_start":"` + day + `"}`
	}
	page := func(hasNext bool, rows ...string) string {
		return fmt.Sprintf(`{"version":1,"listing":{"has_next":%t,"meetings":[%s]}}`, hasNext, strings.Join(rows, ","))
	}
	t.Run("same dropped row", func(t *testing.T) {
		pages := map[string]string{}
		for n := range 5 {
			pages[fmt.Sprintf("/list?page=%d", n)] = page(true, dropped("2027-03-10"))
		}
		c, s := walk(t, town(catalog.Listing{URL: "/list?page={page}", Body: "Council"}), pages)
		_, err := c.Discover(t.Context(), year2026)
		if len(s.hits) != 2 || err == nil || !strings.Contains(err.Error(), "repeated listing") {
			t.Errorf("requests %v, %v; want the walk to stop at the repeat", s.hits, err)
		}
	})
	t.Run("another dropped row", func(t *testing.T) {
		c, s := walk(t, town(catalog.Listing{URL: "/list?page={page}", Body: "Council"}), map[string]string{
			"/list?page=0": page(true, linked("/m/1", "2026-03-03"), dropped("2027-03-10")),
			"/list?page=1": page(false, linked("/m/1", "2026-03-03"), dropped("2027-03-11")),
		})
		rows, err := c.Discover(t.Context(), year2026)
		if err != nil || len(rows) != 1 || len(s.hits) != 2 {
			t.Errorf("rows %+v, requests %v, %v; want both pages read and no repeat", rows, s.hits, err)
		}
	})
}

// Only a dropped row that would be reported counts toward a page of which
// nothing could be used: a page whose dropped rows all lie before the window
// is a page of rows the window discards.
func TestDroppedRowsBeforeTheWindowDoNotFailThePage(t *testing.T) {
	c, _ := walk(t, town(catalog.Listing{URL: "/list", Body: "Council"}), map[string]string{
		"/list": listingOf(`{"title":"Council","detail":"javascript:void(0)","local_start":"2025-03-10"}`),
	})
	if rows, err := c.Discover(t.Context(), year2026); err != nil || len(rows) != 0 {
		t.Errorf("rows %+v, %v; want nothing and no error", rows, err)
	}
}
