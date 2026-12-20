package catalog

import (
	"strings"
	"testing"
)

func TestCalendarAndFormatSettings(t *testing.T) {
	fsys := pages(pagedWith)
	set(fsys, "scrapers/pages/parser.py", "def listing(page):\n    pass\ndef events(page):\n    pass\n")
	edit(fsys, "scrapers/pages/scraper.yaml", "listings:\n  - url: /{upcoming}/?p={page}", `detail_format: json
attachments_format: html
listings:
  - url: /{upcoming}/?Year={year}
  - url: /{upcoming}/{year}/{month02}?p={page}
    period: month
    parser: events
    format: json`)
	for _, p := range Lint(fsys, Options{Checkout: true}) {
		t.Error(p)
	}
	c, err := Load(fsys)
	if err != nil {
		t.Fatal(err)
	}
	r, err := c.Resolve("paged")
	if err != nil {
		t.Fatal(err)
	}
	if r.Listings[0].CalendarPeriod() != "year" || r.Listings[1].CalendarPeriod() != "month" || r.Listings[1].Format != "json" || r.DetailFormat != "json" || r.AttachmentsFormat != "html" {
		t.Fatalf("resolved %+v", r)
	}
}

func TestInvalidCalendarAndFormatSettings(t *testing.T) {
	for _, tc := range []struct {
		l    Listing
		want string
	}{
		{Listing{URL: "/events", Period: "year"}, "needs {year}"},
		{Listing{URL: "/{month}", Period: "month"}, "needs {year}"},
		{Listing{URL: "/{year}", Period: "month"}, "{month02}"},
		{Listing{URL: "/{year}/{month}"}, "needs period: month"},
		{Listing{URL: "/{year}/{month02}", Period: "year"}, "needs period: month"},
		{Listing{URL: "/{year}", Period: "week"}, "month or year"},
		{Listing{URL: "/{year}/{from}"}, "cannot be combined"},
		{Listing{URL: "/{year}/{to}"}, "cannot be combined"},
		{Listing{URL: "/{year}", RangeLimit: RangeCalendarYear}, "cannot be combined"},
		{Listing{URL: "/other", Format: "xml"}, "not html or json"},
		{Listing{URL: "/other", Parser: "listing", Format: "json"}, "conflicting formats"},
	} {
		r := Resolved{Listings: []Listing{{URL: "/events"}, tc.l}}
		if got := strings.Join(configProblems(&r), ", "); !strings.Contains(got, tc.want) {
			t.Errorf("%+v: %q, want %q", tc.l, got, tc.want)
		}
	}
	r := Resolved{DetailFormat: "xml", AttachmentsFormat: "csv", Listings: []Listing{{URL: "/events"}}}
	if got := configProblems(&r); len(got) != 2 {
		t.Errorf("format validation: %v", got)
	}
}
