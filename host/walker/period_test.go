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

func TestLocalCalendarPeriods(t *testing.T) {
	monthly := catalog.Listing{URL: "/events/{year}/{month}", Period: "month"}
	yearly := catalog.Listing{URL: "/meetings?Year={year}"}
	start := at("2026-12-31T23:00:00-08:00")
	midnight := at("2027-01-01T08:00:00Z")
	for _, tc := range []struct {
		name              string
		listing           catalog.Listing
		from, to, through time.Time
		want              []string
	}{
		{"one year", yearly, start, midnight, midnight, []string{"/meetings?Year=2026"}},
		{"two years", yearly, start, midnight.Add(time.Nanosecond), midnight, []string{"/meetings?Year=2026", "/meetings?Year=2027"}},
		{"exclusive midnight", monthly, start, midnight, midnight, []string{"/events/2026/12"}},
		{"inclusive midnight", monthly, start, time.Time{}, midnight, []string{"/events/2026/12", "/events/2027/1"}},
		{"leap day and DST", monthly, at("2024-02-29T23:59:59-08:00"), at("2024-04-01T07:00:00Z"), midnight, []string{"/events/2024/2", "/events/2024/3"}},
	} {
		got, err := windowWalk(t, tc.listing, meeting.Window{From: tc.from, To: tc.to}, Options{Through: tc.through})
		if err != nil || !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v, %v; want %v", tc.name, got, err, tc.want)
		}
	}
}

func TestSelectPeriodFixture(t *testing.T) {
	s := &scripted{}
	cfg := town(catalog.Listing{URL: "/{year}/{month02}?p={page}", Period: "month", FirstPage: 1})
	c, err := New(cfg, s, s, Options{Forward: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	target, err := c.SelectFixture(FixtureSelection{Listing: 0, Page: -1, From: "2024-02-29"})
	if err != nil || target.URL.RequestURI() != "/2024/02?p=1" {
		t.Fatalf("%+v, %v", target, err)
	}
	for _, sel := range []FixtureSelection{{Page: -1}, {Page: -1, From: "2024-02-29", To: "2024-03-01"}} {
		if _, err := c.SelectFixture(sel); err == nil {
			t.Errorf("accepted %+v", sel)
		}
	}
}

func TestMonthlyGridHydratesOnce(t *testing.T) {
	const grid = `{"version":1,"listing":{"has_next":false,"meetings":[{"title":"Council","detail":"/event/7","local_start":"2027-01-01"}],"skipped":1}}`
	for _, first := range []string{
		grid,
		`{"version":1,"listing":{"has_next":false,"meetings":[]}}`,
		`{"version":1,"listing":{"has_next":false,"meetings":[{"title":"A","detail":"/a","local_start":"2026-12-02"},{"title":"B","detail":"/b","local_start":"2026-12-01"}]}}`,
	} {
		s := &scripted{pages: map[string]string{
			origin + "/2026/12": first, origin + "/2027/1": grid,
			origin + "/event/7": `{"version":1,"detail":{"documents":[]}}`,
		}}
		cfg := town(catalog.Listing{URL: "/{year}/{month}", Period: "month", Body: "Council", NewestFirst: true})
		c, err := New(cfg, s, s, Options{Through: at("2027-01-02T08:00:00Z")})
		if err != nil {
			t.Fatal(err)
		}
		rows, err := c.Discover(t.Context(), meeting.IncrementalWindow(at("2026-12-31T08:00:00Z")))
		if err != nil || len(rows) != 1 {
			t.Fatalf("rows %v, %v", rows, err)
		}
		if _, err := c.Hydrate(t.Context(), rows[0]); err != nil {
			t.Fatal(err)
		}
		if got := s.routes(); !slices.Equal(got, []string{"/2026/12", "/2027/1", "/event/7"}) {
			t.Errorf("requests %v", got)
		}
	}
}

func TestForwardPageBudget(t *testing.T) {
	now := at("2027-01-07T08:00:00Z")
	opts := Options{Now: func() time.Time { return now }, Forward: 21 * 24 * time.Hour}
	listing := catalog.Listing{URL: "/events?p={page}", Body: "Council"}
	g := &generated{respond: func(u *url.URL) string {
		n := u.Query().Get("p")
		return fmt.Sprintf(`{"version":1,"listing":{"has_next":%t,"meetings":[{"title":"Council","detail":"/m/%s","local_start":"2027-01-08"}]}}`, n != "8", n)
	}}
	c, err := New(town(listing), g, g, opts)
	if err != nil {
		t.Fatal(err)
	}
	w := meeting.IncrementalWindow(now.Add(-7 * 24 * time.Hour))
	rows, err := c.Discover(t.Context(), w)
	if err != nil || len(rows) != 9 {
		t.Fatalf("%d rows, %v", len(rows), err)
	}
	// A short bounded window still has the smaller budget.
	w.To = now.Add(2 * 24 * time.Hour)
	rows, err = c.Discover(t.Context(), w)
	if len(rows) != 6 || err == nil || !strings.Contains(err.Error(), "page cap") {
		t.Fatalf("%d rows, %v", len(rows), err)
	}
}

func TestPeriodsRestartPagingWithinOneBudget(t *testing.T) {
	listing := catalog.Listing{URL: "/{year}/{month}?p={page}", Period: "month", FirstPage: 1, Body: "Council"}
	g := &generated{respond: func(u *url.URL) string {
		return fmt.Sprintf(`{"version":1,"listing":{"has_next":%t,"meetings":[{"title":"Council","detail":%q,"local_start":"2027-01-01"}]}}`, u.Query().Get("p") != "3", u.RequestURI())
	}}
	c, err := New(town(listing), g, g, Options{Through: at("2027-01-02T08:00:00Z")})
	if err != nil {
		t.Fatal(err)
	}
	rows, err := c.Discover(t.Context(), meeting.IncrementalWindow(at("2026-12-31T08:00:00Z")))
	if err == nil || !strings.Contains(err.Error(), "page cap") || len(rows) != 5 || rows[3].SourceKey != "/2027/1?p=1" {
		t.Fatalf("rows %v, %v", rows, err)
	}
}
