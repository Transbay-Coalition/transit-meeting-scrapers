package walker

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/catalog"
	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/meeting"
)

const emptyListing = `{"version":1,"listing":{"has_next":false,"meetings":[],"skipped":1}}`

func at(value string) time.Time {
	t, err := time.Parse(time.RFC3339, value)
	if err != nil {
		panic(err)
	}
	return t
}

// windowWalk discovers one window over a single listing and returns the URLs
// requested, in order, without the origin. Every URL answers with a page of
// skipped rows, so the test sees what the walker asks for whatever it asks.
func windowWalk(t *testing.T, listing catalog.Listing, w meeting.Window, opts Options) ([]string, error) {
	t.Helper()
	s := &echo{response: emptyListing}
	c, err := New(town(listing), s, s, opts)
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Discover(t.Context(), w)
	return s.routes(), err
}

// echo serves every URL and answers every parser call with one response.
type echo struct {
	scripted
	response string
}

func (e *echo) Fetch(_ context.Context, u string) ([]byte, error) {
	e.hits = append(e.hits, u)
	return []byte(u), nil
}

func (e *echo) Run(_ context.Context, _ string, _ []byte) ([]byte, error) {
	return []byte(e.response), nil
}

func (s *scripted) routes() []string {
	var out []string
	for _, u := range s.hits {
		out = append(out, strings.TrimPrefix(u, origin))
	}
	return out
}

// {from} and {to} are whole local days in the source's timezone, rounded
// outward, in the listing's date_format and escaped for where they land.
func TestWindowPlaceholders(t *testing.T) {
	search := catalog.Listing{URL: "/search?from={from}&to={to}", DateFormat: "MM/DD/YYYY", Body: "Council"}
	// 05:00 UTC on March 2 is 21:00 on March 1 in Los Angeles.
	from := at("2026-03-02T05:00:00Z")
	// 06:30 UTC on March 27 is 23:30 on March 26 in Los Angeles.
	now, forward := at("2026-03-06T06:30:00Z"), 21*24*time.Hour
	clock := func() time.Time { return now }
	for _, tc := range []struct {
		name    string
		listing catalog.Listing
		window  meeting.Window
		want    string
	}{
		{"open window ends at now plus the forward limit", search, meeting.IncrementalWindow(from),
			"/search?from=03%2F01%2F2026&to=03%2F26%2F2026"},
		{"an earlier window end wins", search, meeting.Window{From: from, To: at("2026-03-10T06:59:59Z")},
			"/search?from=03%2F01%2F2026&to=03%2F09%2F2026"},
		// The end is exclusive, but the day that contains it is still asked for.
		{"window end at local midnight", search, meeting.Window{From: from, To: at("2026-03-10T07:00:00Z")},
			"/search?from=03%2F01%2F2026&to=03%2F10%2F2026"},
		{"a later window end does not extend the forward limit", search, meeting.Window{From: from, To: at("2027-01-01T00:00:00Z")},
			"/search?from=03%2F01%2F2026&to=03%2F26%2F2026"},
		{"default format", catalog.Listing{URL: "/search?from={from}&to={to}", Body: "Council"}, meeting.IncrementalWindow(from),
			"/search?from=2026-03-01&to=2026-03-26"},
		{"in a path", catalog.Listing{URL: "/day/{from}/to/{to}/list", DateFormat: "MM/DD/YYYY", Body: "Council"}, meeting.IncrementalWindow(from),
			"/day/03%2F01%2F2026/to/03%2F26%2F2026/list"},
		{"other separators", catalog.Listing{URL: "/search?from={from}", DateFormat: "DD.MM.YYYY", Body: "Council"}, meeting.IncrementalWindow(from),
			"/search?from=01.03.2026"},
		{"only the end", catalog.Listing{URL: "/search?before={to}", DateFormat: "YYYY MM DD", Body: "Council"}, meeting.Window{},
			"/search?before=2026+03+26"},
		// A site that leaves out {to}'s day is sent the day after the last one wanted.
		{"to_exclusive", catalog.Listing{URL: "/search?from={from}&to={to}", Body: "Council", ToExclusive: true}, meeting.IncrementalWindow(from),
			"/search?from=2026-03-01&to=2026-03-27"},
		// 07:59:59 UTC on March 1 is February 28 here.
		{"to_exclusive across a month", catalog.Listing{URL: "/search?from={from}&to={to}", Body: "Council", ToExclusive: true},
			meeting.Window{From: at("2026-02-20T08:00:00Z"), To: at("2026-03-01T07:59:59Z")},
			"/search?from=2026-02-20&to=2026-03-01"},
	} {
		got, err := windowWalk(t, tc.listing, tc.window, Options{Forward: forward, Now: clock})
		// A window listing is one request unless it also pages.
		if err != nil || !slices.Equal(got, []string{tc.want}) {
			t.Errorf("%s: requested %q, %v; want %q", tc.name, got, err, tc.want)
		}
	}

	// Without a lower bound there is no day to ask from.
	got, err := windowWalk(t, search, meeting.Window{}, Options{Forward: forward, Now: clock})
	if err == nil || !strings.Contains(err.Error(), "{from}") || len(got) != 0 {
		t.Errorf("unbounded {from}: requested %q, %v", got, err)
	}
}

// Now defaults to the wall clock.
func TestWindowDefaultClock(t *testing.T) {
	loc, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Fatal(err)
	}
	listing := catalog.Listing{URL: "/search?to={to}", Body: "Council"}
	before := time.Now().Add(48 * time.Hour).In(loc).Format(time.DateOnly)
	got, err := windowWalk(t, listing, meeting.Window{}, Options{Forward: 48 * time.Hour})
	after := time.Now().Add(48 * time.Hour).In(loc).Format(time.DateOnly)
	if err != nil || len(got) != 1 || (got[0] != "/search?to="+before && got[0] != "/search?to="+after) {
		t.Errorf("requested %q, %v; want the day 48 hours from now, %s", got, err, after)
	}
}

func TestWindowNeedsForwardLimit(t *testing.T) {
	uses := func(url string) catalog.Resolved { return town(catalog.Listing{URL: url, Body: "Council"}) }
	s := &scripted{}
	if _, err := New(uses("/search?from={from}&to={to}"), s, s, Options{}); err == nil || !strings.Contains(err.Error(), "{to}") {
		t.Errorf("{to} without a forward limit: %v", err)
	}
	if _, err := New(uses("/search?from={from}&to={to}"), s, s, Options{Forward: time.Hour}); err != nil {
		t.Error(err)
	}
	if _, err := New(uses("/search?from={from}"), s, s, Options{}); err != nil {
		t.Errorf("{from} alone needs no forward limit: %v", err)
	}
	if _, err := New(uses("/search?from={from}"), s, s, Options{Forward: -time.Hour}); err == nil {
		t.Error("accepted a negative forward limit")
	}
}

// A window listing that also has {page} or {cursor} pages as usual, and a
// window listing without them must not be silently cut at its first page.
func TestWindowListingPagination(t *testing.T) {
	from := at("2026-03-02T05:00:00Z")
	opts := Options{Forward: 24 * time.Hour, Now: func() time.Time { return at("2026-03-05T12:00:00Z") }}
	row := func(n string) string {
		return `{"title":"Council","detail":"/m/` + n + `","local_start":"2026-03-0` + n + `"}`
	}
	pages := map[string]string{
		origin + "/paged?from=2026-03-01&to=2026-03-06&page=0": `{"version":1,"listing":{"has_next":true,"meetings":[` + row("3") + `]}}`,
		origin + "/paged?from=2026-03-01&to=2026-03-06&page=1": `{"version":1,"listing":{"has_next":false,"meetings":[` + row("4") + `]}}`,
		origin + "/cursor/2026-03-01?after=a":                  `{"version":1,"listing":{"has_next":true,"next_cursor":"b c","meetings":[` + row("3") + `]}}`,
		origin + "/cursor/2026-03-01?after=b+c":                `{"version":1,"listing":{"has_next":false,"meetings":[` + row("4") + `]}}`,
		// The server ignored the window: one row is before it.
		origin + "/once?from=2026-03-01": `{"version":1,"listing":{"has_next":false,"meetings":[
			{"title":"Council","detail":"/m/old","local_start":"2026-02-27"},` + row("4") + `]}}`,
		origin + "/more?from=2026-03-01": `{"version":1,"listing":{"has_next":true,"meetings":[` + row("4") + `]}}`,
	}
	for _, tc := range []struct {
		listing catalog.Listing
		keys    []string
		problem string
	}{
		{catalog.Listing{URL: "/paged?from={from}&to={to}&page={page}", Body: "Council"}, []string{"/m/3", "/m/4"}, ""},
		{catalog.Listing{URL: "/cursor/{from}?after={cursor}", FirstCursor: "a", Body: "Council"}, []string{"/m/3", "/m/4"}, ""},
		// The walker still filters rows by the window itself.
		{catalog.Listing{URL: "/once?from={from}", Body: "Council"}, []string{"/m/4"}, ""},
		{catalog.Listing{URL: "/more?from={from}", Body: "Council"}, nil, "unexpectedly has a next page"},
	} {
		s := &scripted{pages: pages}
		c, err := New(town(tc.listing), s, s, opts)
		if err != nil {
			t.Fatal(err)
		}
		rows, err := c.Discover(t.Context(), meeting.IncrementalWindow(from))
		var keys []string
		for _, h := range rows {
			keys = append(keys, h.SourceKey)
		}
		if !slices.Equal(keys, tc.keys) || (tc.problem == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), tc.problem)) {
			t.Errorf("%s: rows %v, %v", tc.listing.URL, keys, err)
		}
	}
}

// capture and inspect name the days themselves.
func TestSelectWindowFixture(t *testing.T) {
	s := &scripted{}
	cfg := town(catalog.Listing{URL: "/search?from={from}&to={to}&page={page}", DateFormat: "MM/DD/YYYY", Body: "Council"},
		catalog.Listing{URL: "/all", Body: "Council"})
	c, err := New(cfg, s, s, Options{Forward: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	target, err := c.SelectFixture(FixtureSelection{Listing: 0, Page: 2, From: "2026-03-01", To: "2026-03-26"})
	if err != nil || target.URL.RequestURI() != "/search?from=03%2F01%2F2026&to=03%2F26%2F2026&page=2" {
		t.Errorf("selected %v, %v", target.URL, err)
	}
	for _, bad := range []FixtureSelection{
		{Listing: 0, Page: -1},
		{Listing: 0, Page: -1, From: "2026-03-01"},
		{Listing: 0, Page: -1, From: "03/01/2026", To: "2026-03-26"},
		{Listing: 0, Page: -1, From: "2026-03-01", To: "2026-02-30"},
		{Listing: 1, Page: -1, From: "2026-03-01"},
		{Listing: -1, Page: -1, Detail: "/m/1", To: "2026-03-01"},
	} {
		if target, err := c.SelectFixture(bad); err == nil {
			t.Errorf("%+v selected %s", bad, target.URL)
		}
	}
}

// A numbered newest-first listing is read in order from its first page, even
// for a bounded window. Seeking would probe page 4 before page 3.
func TestListingDoesNotSeek(t *testing.T) {
	for _, pattern := range []string{"/archive?page=%d", "/archive?from=2026-03-01&page=%d"} {
		page := func(n int, day string, more bool) (string, string) {
			return fmt.Sprintf(pattern, n),
				fmt.Sprintf(`{"version":1,"listing":{"has_next":%t,"meetings":[{"title":"Council","detail":"/m/%d","local_start":%q}]}}`, more, n, day)
		}
		pages := map[string]string{}
		var want []string
		for n, day := range []string{"2026-04-20", "2026-04-15", "2026-04-10", "2026-04-05", "2026-03-03"} {
			route, response := page(n, day, n < 4)
			pages[route] = response
			want = append(want, route)
		}
		listing := strings.Replace(pattern, "2026-03-01", "{from}", 1)
		listing = strings.Replace(listing, "%d", "{page}", 1)
		c, s := walk(t, town(catalog.Listing{URL: listing, NewestFirst: true, Body: "Council"}), pages)
		rows, err := c.Discover(t.Context(), meeting.Window{From: at("2026-03-01T08:00:00Z"), To: at("2026-03-08T08:00:00Z")})
		if err != nil || len(rows) != 1 || rows[0].SourceKey != "/m/4" {
			t.Fatalf("%s: rows %v, %v", listing, rows, err)
		}
		if got := s.routes(); !slices.Equal(got, want) {
			t.Errorf("%s: requested %v, want %v", listing, got, want)
		}
	}
}

// A listing cut at both ends has a page budget sized for the days asked for,
// not for the time since the window's start.
func TestWindowListingPageBudget(t *testing.T) {
	g := &generated{respond: func(u *url.URL) string {
		return fmt.Sprintf(`{"version":1,"listing":{"has_next":true,"meetings":[{"title":"Council","detail":"/m/%s","local_start":"2001-01-03"}]}}`, u.Query().Get("page"))
	}}
	listing := catalog.Listing{URL: "/search?from={from}&to={to}&page={page}", Body: "Council"}
	c, err := New(town(listing), g, g, Options{Forward: 24 * time.Hour, Now: func() time.Time { return at("2001-01-05T12:00:00Z") }})
	if err != nil {
		t.Fatal(err)
	}
	rows, err := c.Discover(t.Context(), meeting.IncrementalWindow(at("2001-01-02T12:00:00Z")))
	problems := problemsOf(t, err)
	if len(rows) != MinListingPages || g.fetched.Load() != MinListingPages || len(problems) != 1 {
		t.Errorf("%d rows, %d requests, problems %+v; want %d pages", len(rows), g.fetched.Load(), problems, MinListingPages)
	}
}
