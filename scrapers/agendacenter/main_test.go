package main

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/sdk/go/emb"
)

// The pages under testdata show what a source's fixtures.yaml cannot: a
// search that found nothing, single rows that cannot be read, and a search
// across New Year. They are trimmed captures of www.saratoga.ca.us and
// www.sanbruno.ca.gov, one of them edited by hand.

const search = "https://www.example.gov/AgendaCenter/Search/?term=&CIDs=all&dateRange=&dateSelector="

// parse runs the listing parser on a page under testdata, as if the host had
// asked for the days from and to (MM/DD/YYYY). Empty days leave them out of
// the page's address.
func parse(t *testing.T, name, from, to string) emb.Listing {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	address := search
	if from != "" {
		address += "&startDate=" + from + "&endDate=" + to
	}
	page, err := emb.NewPage(body, address, "html", map[string]any{"host": "www.example.gov"})
	if err != nil {
		t.Fatal(err)
	}
	list, err := emb.Call(listing, page)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func keys(docs []emb.Document) []string {
	var out []string
	for _, d := range docs {
		out = append(out, d.Key)
	}
	return out
}

func TestSearchThatFoundNothing(t *testing.T) {
	list := parse(t, "no-results.html", "06/01/2030", "06/02/2030")
	if len(list.Meetings) != 0 || len(list.Problems) != 0 {
		t.Errorf("got %+v", list)
	}
}

// San Bruno's council held special meetings at 6:00 pm and 7:00 pm on
// November 17, 2026. The page gives each its own row, and three more rows for
// that day that belong to neither.
func TestRowsOfOneDayAreOneMeeting(t *testing.T) {
	list := parse(t, "same-day-meetings.html", "11/17/2026", "12/31/2026")
	documents := map[string][]string{}
	cancelled := map[string]bool{}
	for _, m := range list.Meetings {
		documents[m.Key] = keys(m.Documents)
		cancelled[m.Key] = m.Cancelled
	}
	if len(list.Meetings) != 5 || len(list.Problems) != 0 {
		t.Fatalf("got %d meetings and problems %+v", len(list.Meetings), list.Problems)
	}
	want := []string{"agenda-2690", "agenda-2692", "agenda-2691",
		"agenda-2686", "minutes-2686", "media-2686", "agenda-2687", "minutes-2687", "media-2687"}
	if got := documents["cat17-2026-11-17"]; !slices.Equal(got, want) {
		t.Errorf("November 17: got %v, want %v", got, want)
	}
	// A notice of cancellation alone cancels the day. Beside the agenda of a
	// special meeting it does not.
	if !cancelled["cat17-2026-11-24"] || cancelled["cat12-2026-12-15"] {
		t.Errorf("cancelled: got %v", cancelled)
	}
}

func TestUnreadableRowIsAProblem(t *testing.T) {
	list := parse(t, "three-unreadable-rows.html", "11/17/2026", "12/31/2026")
	if len(list.Meetings) != 5 || len(list.Problems) != 3 {
		t.Fatalf("got %d meetings and problems %+v", len(list.Meetings), list.Problems)
	}
	// Row 2 has no date. Row 4 links the minutes of another row. Row 5 offers
	// a second file in its Download menu.
	for i, row := range []int{2, 4, 5} {
		if list.Problems[i].Row != row {
			t.Errorf("got %+v", list.Problems)
		}
	}
}

// two-years.html is San Bruno's search from December 1, 2025 to January 31,
// 2026. Eight bodies have rows in both years and show only 2026; 2025 is a
// button. The Disaster Council has rows only in 2025 and shows them.
func TestHiddenYearInsideTheDatesIsAProblem(t *testing.T) {
	want := map[int]string{
		1:  "City Council",
		11: "Complete Streets Committee",
		12: "Crime Prevention Committee",
		16: "Emergency Preparedness Committee",
		18: "Parks & Recreation Commission",
		19: "Planning Commission",
		21: "San Bruno Community Foundation",
		22: "Senior Advisory Board",
	}
	// Without dates in the address, every hidden year is reported. The last
	// case asks for days ending in 2025, which the parser does not check
	// against the rows shown.
	for _, dates := range [][2]string{{"12/01/2025", "01/31/2026"}, {"", ""}, {"12/01/2024", "01/31/2025"}} {
		list := parse(t, "two-years.html", dates[0], dates[1])
		got := map[int]string{}
		for _, p := range list.Problems {
			body, _, _ := strings.Cut(p.Detail, ":")
			got[p.Row] = body
			if !strings.HasSuffix(p.Detail, "the page shows one year, so the agendas of 2025 in these dates were not read") {
				t.Errorf("dates %v: problem %+v", dates, p)
			}
		}
		if len(list.Meetings) != 14 || len(list.Problems) != len(want) || !maps.Equal(got, want) {
			t.Errorf("dates %v: %d meetings, problems %v; want 14 and %v", dates, len(list.Meetings), got, want)
		}
	}
	// A year outside the dates asked for is not a gap. As if the host had
	// asked for January alone, 2025 stays a button and no row is missing.
	// The same holds for a year after the dates.
	for _, dates := range [][2]string{{"01/01/2026", "01/31/2026"}, {"01/01/2024", "12/31/2024"}} {
		if list := parse(t, "two-years.html", dates[0], dates[1]); len(list.Problems) != 0 || len(list.Meetings) != 14 {
			t.Errorf("dates %v: %d meetings, problems %+v", dates, len(list.Meetings), list.Problems)
		}
	}
}

// The documents of one day, from two-years.html: the council's special and
// regular meetings of January 27, 2026, four rows, two with minutes and a
// media link.
func TestDocumentsOfOneDay(t *testing.T) {
	list := parse(t, "two-years.html", "12/01/2025", "01/31/2026")
	byKey := map[string]emb.Meeting{}
	for _, m := range list.Meetings {
		byKey[m.Key] = m
	}
	council := byKey["cat17-2026-01-27"]
	want := []string{"agenda-2500", "agenda-2499", "agenda-2497", "minutes-2497", "media-2497", "agenda-2496", "minutes-2496", "media-2496"}
	if got := keys(council.Documents); !slices.Equal(got, want) || council.Body != "City Council" ||
		council.Start.Local != "2026-01-27" || council.SourceURL != "/AgendaCenter" || council.Cancelled {
		t.Fatalf("January 27: %+v", council)
	}
	for _, d := range council.Documents {
		switch {
		case strings.HasPrefix(d.Key, "minutes-"):
			if d.Kind != emb.KindMinutes || d.External || d.Href != "/AgendaCenter/ViewFile/Minutes/_01272026-"+strings.TrimPrefix(d.Key, "minutes-") {
				t.Errorf("minutes %+v", d)
			}
		case strings.HasPrefix(d.Key, "media-"):
			if d.Kind != emb.KindVideo || !d.External || !strings.HasPrefix(d.Href, "https://sanbruno.primegov.com/") {
				t.Errorf("media %+v", d)
			}
		default:
			// The host classifies a file in the Agenda column by its title.
			if d.Kind != "" || d.Href != "/AgendaCenter/ViewFile/Agenda/_01272026-"+strings.TrimPrefix(d.Key, "agenda-") {
				t.Errorf("agenda column %+v", d)
			}
		}
	}
	// A notice of cancellation alone cancels the day; beside a special
	// meeting's agenda it does not.
	if !byKey["cat8-2026-01-20"].Cancelled || byKey["cat4-2026-01-08"].Cancelled {
		t.Errorf("cancelled: January 20 %t, January 8 %t", byKey["cat8-2026-01-20"].Cancelled, byKey["cat4-2026-01-08"].Cancelled)
	}
}
