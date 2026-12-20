package walker

import (
	"fmt"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/catalog"
	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/meeting"
)

// A listing with range_limit: calendar_year asks once per calendar year its
// days cover, in the source's timezone, each request a range inside one year.
func TestCalendarYear(t *testing.T) {
	search := catalog.Listing{URL: "/search?from={from}&to={to}", DateFormat: "MM/DD/YYYY", Body: "Council", RangeLimit: catalog.RangeCalendarYear}
	// 08:00 UTC on December 10 is midnight in Los Angeles.
	from := at("2026-12-10T08:00:00Z")
	opts := Options{Forward: 800 * 24 * time.Hour, Now: func() time.Time { return from }}
	for _, tc := range []struct {
		name string
		to   time.Time
		want []string
	}{
		{"one year", at("2026-12-31T20:00:00Z"), []string{
			"/search?from=12%2F10%2F2026&to=12%2F31%2F2026"}},
		{"across one New Year", at("2027-01-07T20:00:00Z"), []string{
			"/search?from=12%2F10%2F2026&to=12%2F31%2F2026",
			"/search?from=01%2F01%2F2027&to=01%2F07%2F2027"}},
		// 05:00 UTC on January 1 is 21:00 on December 31 in Los Angeles.
		{"January 1 in UTC is December 31 here", at("2027-01-01T05:00:00Z"), []string{
			"/search?from=12%2F10%2F2026&to=12%2F31%2F2026"}},
		// 08:00 UTC on January 1 is midnight here: the end is exclusive, but
		// the day that contains it is asked for.
		{"local midnight of January 1", at("2027-01-01T08:00:00Z"), []string{
			"/search?from=12%2F10%2F2026&to=12%2F31%2F2026",
			"/search?from=01%2F01%2F2027&to=01%2F01%2F2027"}},
		{"three years", at("2028-01-03T20:00:00Z"), []string{
			"/search?from=12%2F10%2F2026&to=12%2F31%2F2026",
			"/search?from=01%2F01%2F2027&to=12%2F31%2F2027",
			"/search?from=01%2F01%2F2028&to=01%2F03%2F2028"}},
	} {
		got, err := windowWalk(t, search, meeting.Window{From: from, To: tc.to}, opts)
		if err != nil || !slices.Equal(got, tc.want) {
			t.Errorf("%s: requested %q, %v; want %q", tc.name, got, err, tc.want)
		}
	}

	// Without the key the same window is one request.
	whole := search
	whole.RangeLimit = ""
	got, err := windowWalk(t, whole, meeting.Window{From: from, To: at("2027-01-07T20:00:00Z")}, opts)
	if want := []string{"/search?from=12%2F10%2F2026&to=01%2F07%2F2027"}; err != nil || !slices.Equal(got, want) {
		t.Errorf("without range_limit: requested %q, %v; want %q", got, err, want)
	}

	// The timezone edge on the window's lower bound: 07:00 UTC on January
	// 1 is still December 31 here.
	got, err = windowWalk(t, search, meeting.Window{From: at("2027-01-01T07:00:00Z"), To: at("2027-01-07T20:00:00Z")}, opts)
	if want := []string{"/search?from=12%2F31%2F2026&to=12%2F31%2F2026", "/search?from=01%2F01%2F2027&to=01%2F07%2F2027"}; err != nil || !slices.Equal(got, want) {
		t.Errorf("lower bound on December 31: requested %q, %v; want %q", got, err, want)
	}
}

// The segments are the pages of one listing: an empty one does not end the
// walk, rows are filtered and deduplicated across them, and the problems of
// each are reported.
func TestCalendarYearSegmentsAreOneListing(t *testing.T) {
	row := func(key, day string) string {
		return `{"title":"Council","key":"` + key + `","local_start":"` + day + `","inline_detail":{"documents":[]}}`
	}
	december := "/search?from=2026-12-10&to=2026-12-31"
	january := "/search?from=2027-01-01&to=2027-01-07"
	listing := catalog.Listing{URL: "/search?from={from}&to={to}", Body: "Council", RangeLimit: catalog.RangeCalendarYear, NoMeetingPage: true}
	window := meeting.Window{From: at("2026-12-10T08:00:00Z"), To: at("2027-01-07T20:00:00Z")}
	opts := Options{Forward: 365 * 24 * time.Hour, Now: func() time.Time { return window.From }}
	for _, tc := range []struct {
		name          string
		pages         map[string]string
		keys          []string
		problemScopes []string
	}{
		{"empty first segment", map[string]string{
			december: `{"version":1,"listing":{"has_next":false,"meetings":[]}}`,
			january:  `{"version":1,"listing":{"has_next":false,"meetings":[` + row("jan", "2027-01-05") + `]}}`,
		}, []string{"jan"}, nil},
		{"rows, duplicates and problems in both", map[string]string{
			december: `{"version":1,"listing":{"has_next":false,"meetings":[` + row("dec", "2026-12-15") + `,` + row("both", "2026-12-31") + `],
				"problems":[{"row":3,"detail":"no date"}]}}`,
			// The server returned a row it was not asked for: the window
			// filter drops it.
			january: `{"version":1,"listing":{"has_next":false,"meetings":[` + row("both", "2026-12-31") + `,` + row("late", "2027-01-09") + `],
				"problems":[{"row":2,"detail":"no date"}]}}`,
		}, []string{"dec", "both"}, []string{december + " row 3", january + " row 2"}},
		// A server that ignored the range would send one page twice. The
		// second request is not a page that failed to advance.
		{"the same page twice", map[string]string{
			december: `{"version":1,"listing":{"has_next":false,"meetings":[` + row("both", "2026-12-31") + `]}}`,
			january:  `{"version":1,"listing":{"has_next":false,"meetings":[` + row("both", "2026-12-31") + `]}}`,
		}, []string{"both"}, nil},
	} {
		s := &scripted{pages: map[string]string{}}
		for route, response := range tc.pages {
			s.pages[origin+route] = response
		}
		c, err := New(town(listing), s, s, opts)
		if err != nil {
			t.Fatal(err)
		}
		rows, err := c.Discover(t.Context(), window)
		var keys, scopes []string
		for _, h := range rows {
			keys = append(keys, h.SourceKey)
		}
		for _, p := range problemsOf(t, err) {
			scopes = append(scopes, strings.TrimPrefix(p.Scope, origin))
		}
		if !slices.Equal(keys, tc.keys) || !slices.Equal(scopes, tc.problemScopes) {
			t.Errorf("%s: rows %v, problems %v; want %v and %v", tc.name, keys, scopes, tc.keys, tc.problemScopes)
		}
		if want := []string{december, january}; !slices.Equal(s.routes(), want) {
			t.Errorf("%s: requested %v, want %v", tc.name, s.routes(), want)
		}
	}
}

// The second segment's requests count against the listing's one page
// budget, and each segment's pages are numbered from first_page.
func TestCalendarYearSharePageBudget(t *testing.T) {
	g := &generated{respond: func(u *url.URL) string {
		// December has four pages. January would need three.
		from, page := u.Query().Get("from"), u.Query().Get("page")
		more := page != "3"
		if from == "2026-12-25" {
			more = page != "4"
		}
		return fmt.Sprintf(`{"version":1,"listing":{"has_next":%t,"meetings":[{"title":"Council","detail":"/m/%s/%s","local_start":%q}]}}`,
			more, from, page, from)
	}}
	listing := catalog.Listing{URL: "/search?from={from}&to={to}&page={page}", FirstPage: 1, Body: "Council", RangeLimit: catalog.RangeCalendarYear}
	// Thirteen days: a budget of MinListingPages plus one.
	window := meeting.Window{From: at("2026-12-25T08:00:00Z"), To: at("2027-01-07T08:00:00Z")}
	c, err := New(town(listing), g, g, Options{Forward: 365 * 24 * time.Hour, Now: func() time.Time { return window.From }})
	if err != nil {
		t.Fatal(err)
	}
	rows, err := c.Discover(t.Context(), window)
	problems := problemsOf(t, err)
	budget := MinListingPages + 1
	if len(rows) != budget || g.fetched.Load() != int64(budget) || len(problems) != 1 || !strings.Contains(problems[0].Detail, "page cap") {
		t.Errorf("%d rows, %d requests, problems %+v; want %d pages and a page cap problem", len(rows), g.fetched.Load(), problems, budget)
	}
	var keys []string
	for _, h := range rows {
		keys = append(keys, h.SourceKey)
	}
	want := []string{"/m/2026-12-25/1", "/m/2026-12-25/2", "/m/2026-12-25/3", "/m/2026-12-25/4", "/m/2027-01-01/1", "/m/2027-01-01/2"}
	if !slices.Equal(keys, want) {
		t.Errorf("rows %v, want %v", keys, want)
	}
}

// A sample replay reads the first page of every segment.
func TestCalendarYearSample(t *testing.T) {
	listing := catalog.Listing{URL: "/search?from={from}&to={to}&page={page}", Body: "Council", RangeLimit: catalog.RangeCalendarYear}
	s := &echo{response: `{"version":1,"listing":{"has_next":true,"meetings":[],"skipped":1}}`}
	window := meeting.Window{From: at("2026-12-10T08:00:00Z"), To: at("2027-01-07T20:00:00Z")}
	c, err := New(town(listing), s, s, Options{Forward: 365 * 24 * time.Hour, Now: func() time.Time { return window.From }})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.DiscoverSample(t.Context(), window); err != nil {
		t.Fatal(err)
	}
	want := []string{"/search?from=2026-12-10&to=2026-12-31&page=0", "/search?from=2027-01-01&to=2027-01-07&page=0"}
	if !slices.Equal(s.routes(), want) {
		t.Errorf("requested %v, want %v", s.routes(), want)
	}
}

// capture and inspect select one request, so a listing limited to a calendar
// year takes one year's days at a time.
func TestSelectCalendarYearFixture(t *testing.T) {
	s := &scripted{}
	listing := catalog.Listing{URL: "/search?from={from}&to={to}", DateFormat: "MM/DD/YYYY", Body: "Council", RangeLimit: catalog.RangeCalendarYear}
	c, err := New(town(listing), s, s, Options{Forward: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	target, err := c.SelectFixture(FixtureSelection{Listing: 0, Page: -1, From: "2027-01-01", To: "2027-01-07"})
	if err != nil || target.URL.RequestURI() != "/search?from=01%2F01%2F2027&to=01%2F07%2F2027" {
		t.Errorf("selected %v, %v", target.URL, err)
	}
	_, err = c.SelectFixture(FixtureSelection{Listing: 0, Page: -1, From: "2026-12-10", To: "2027-01-07"})
	if err == nil || !strings.Contains(err.Error(), "-from 2026-12-10 -to 2026-12-31\n  -from 2027-01-01 -to 2027-01-07") {
		t.Errorf("a selection across New Year: %v", err)
	}
}

// Each segment of a cursor listing starts again at first_cursor.
func TestCalendarYearCursor(t *testing.T) {
	page := func(more bool, next, key, day string) string {
		return fmt.Sprintf(`{"version":1,"listing":{"has_next":%t,"next_cursor":%q,"meetings":[{"title":"Council","detail":"/m/%s","local_start":%q}]}}`, more, next, key, day)
	}
	pages := map[string]string{
		"/search/2026-12-10/2026-12-31?after=a": page(true, "b", "1", "2026-12-15"),
		"/search/2026-12-10/2026-12-31?after=b": page(false, "", "2", "2026-12-20"),
		"/search/2027-01-01/2027-01-07?after=a": page(false, "", "3", "2027-01-05"),
	}
	listing := catalog.Listing{URL: "/search/{from}/{to}?after={cursor}", FirstCursor: "a", Body: "Council", RangeLimit: catalog.RangeCalendarYear}
	window := meeting.Window{From: at("2026-12-10T08:00:00Z"), To: at("2027-01-07T20:00:00Z")}
	s := &scripted{pages: map[string]string{}}
	for route, response := range pages {
		s.pages[origin+route] = response
	}
	c, err := New(town(listing), s, s, Options{Forward: 365 * 24 * time.Hour, Now: func() time.Time { return window.From }})
	if err != nil {
		t.Fatal(err)
	}
	rows, err := c.Discover(t.Context(), window)
	if err != nil || len(rows) != 3 {
		t.Errorf("rows %v, %v; requested %v", rows, err, s.routes())
	}
}
