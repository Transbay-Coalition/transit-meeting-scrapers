package walker

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/catalog"
	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/meeting"
)

// twoLists is a source with an upcoming list and an archive, each one page.
func twoLists() catalog.Resolved {
	return town(catalog.Listing{URL: "/upcoming", Body: "Council"}, catalog.Listing{URL: "/archive", Body: "Council", NewestFirst: true})
}

func listingOf(rows ...string) string {
	return `{"version":1,"listing":{"has_next":false,"meetings":[` + strings.Join(rows, ",") + `]}}`
}

func linked(path, start string) string {
	return fmt.Sprintf(`{"title":"Council","detail":%q,"local_start":%q}`, path, start)
}

// One identity on two listings is one meeting when the rows agree, and when
// they differ only in that one of them has the time of day.
func TestSameMeetingOnTwoListings(t *testing.T) {
	for _, tc := range []struct {
		name, upcoming, archive string
		want                    string // the kept start, local; "" for a conflict
	}{
		{"identical days", "2026-12-17", "2026-12-17", "2026-12-17T00:00:00"},
		{"identical times", "2026-12-17T19:00:00", "2026-12-17T19:00:00", "2026-12-17T19:00:00"},
		{"the day, then a time on it", "2026-12-17", "2026-12-17T19:00:00", "2026-12-17T19:00:00"},
		{"a time, then its day", "2026-12-17T19:00:00", "2026-12-17", "2026-12-17T19:00:00"},
		// 23:30 in Los Angeles is the next day in UTC: the day compared is the local one.
		{"a late time and its day", "2026-12-17T23:30:00", "2026-12-17", "2026-12-17T23:30:00"},
		{"a day and a time on the next day", "2026-12-17", "2026-12-18T00:30:00", ""},
		{"a day and a time on the day before", "2026-12-17", "2026-12-16T19:00:00", ""},
		{"two times", "2026-12-17T18:00:00", "2026-12-17T19:00:00", ""},
		{"two days", "2026-12-17", "2026-12-18", ""},
		{"a day and no start", "2026-12-17", "", ""},
		{"a time and no start", "", "2026-12-17T19:00:00", ""},
	} {
		c, _ := walk(t, twoLists(), map[string]string{
			"/upcoming": listingOf(linked("/m/1", tc.upcoming), linked("/m/2", "2026-12-21")),
			"/archive":  listingOf(linked("/m/1", tc.archive), linked("/m/3", "2026-11-16")),
		})
		rows, err := c.Discover(t.Context(), year2026)
		problems := problemsOf(t, err)
		var keys []string
		got := ""
		for _, h := range rows {
			keys = append(keys, h.SourceKey)
			if h.SourceKey == "/m/1" {
				got = h.StartUTC.In(c.loc).Format("2006-01-02T15:04:05")
			}
		}
		if tc.want != "" {
			if got != tc.want || strings.Join(keys, " ") != "/m/1 /m/2 /m/3" || len(problems) != 0 {
				t.Errorf("%s: kept %q in %v with problems %+v, want %q", tc.name, got, keys, problems, tc.want)
			}
			continue
		}
		// A real conflict drops both rows, keeps the others and says so.
		if strings.Join(keys, " ") != "/m/2 /m/3" {
			t.Errorf("%s: rows %v, want the conflicting meeting dropped and the others kept", tc.name, keys)
		}
		if len(problems) != 1 || problems[0].Scope != "/m/1" || !problems[0].Retryable ||
			!strings.Contains(problems[0].Detail, `conflicting meetings for key "/m/1"`) || !strings.Contains(problems[0].Detail, "both dropped") {
			t.Errorf("%s: problems %+v", tc.name, problems)
		}
	}

	// With nothing else to return, the conflict is the pass's error.
	c, _ := walk(t, twoLists(), map[string]string{
		"/upcoming": listingOf(linked("/m/1", "2026-12-17")),
		"/archive":  listingOf(linked("/m/1", "2026-12-18")),
	})
	if rows, err := c.Discover(t.Context(), year2026); err == nil || len(rows) != 0 ||
		!strings.Contains(err.Error(), "Council at 2026-12-17 and Council at 2026-12-18") {
		t.Errorf("rows %v, err %v", rows, err)
	}

	// A third row for a dropped key does not bring it back or report it twice.
	c, _ = walk(t, twoLists(), map[string]string{
		"/upcoming": listingOf(linked("/m/1", "2026-12-17"), linked("/m/2", "2026-12-21")),
		"/archive":  listingOf(linked("/m/1", "2026-12-18"), linked("/m/1", "2026-12-19"), linked("/m/1", "2026-12-17")),
	})
	rows, err := c.Discover(t.Context(), year2026)
	if problems := problemsOf(t, err); len(rows) != 1 || rows[0].SourceKey != "/m/2" || len(problems) != 1 {
		t.Errorf("three rows: rows %v, problems %+v", rows, problems)
	}
}

// A row complete in itself is never the same meeting as a linked one.
func TestInlineAndLinkedDiffer(t *testing.T) {
	inline := meeting.Header{Detail: inlineRecord{data: &detail{}}}
	if sameInline(inline, meeting.Header{}, true) || sameInline(meeting.Header{}, inline, false) {
		t.Error("an inline row and a linked row compared equal")
	}
	if !sameInline(meeting.Header{}, meeting.Header{}, false) {
		t.Error("two linked rows have no records to differ in")
	}
}

// The row that is kept decides whether the meeting is in the window. A day
// overlaps a window that starts during it; a known midnight does not.
func TestKeptRowDecidesTheWindow(t *testing.T) {
	w := meeting.Window{From: at("2026-12-17T18:00:00Z"), To: at("2027-01-01T08:00:00Z")}
	for archive, want := range map[string]int{"2026-12-17": 1, "2026-12-17T00:00:00": 0, "2026-12-17T19:00:00": 1} {
		c, _ := walk(t, twoLists(), map[string]string{
			"/upcoming": listingOf(linked("/m/1", "2026-12-17")),
			"/archive":  listingOf(linked("/m/1", archive)),
		})
		rows, err := c.Discover(t.Context(), w)
		if err != nil || len(rows) != want {
			t.Errorf("archive row at %s: %d rows, %v; want %d", archive, len(rows), err, want)
		}
	}
}

// Rows that differ in anything but the start are two meetings, as before,
// and a row complete in itself is reconciled like a linked one.
func TestRowsThatAreNotTheSameMeeting(t *testing.T) {
	inline := func(start, location string) string {
		return fmt.Sprintf(`{"title":"Council","key":"event-7","local_start":%q,"page":"/e/7","inline_detail":{"local_start":%q,"location":%q,"documents":[]}}`, start, start, location)
	}
	// A row whose own record prints another time than the row does.
	const printedLater = `{"title":"Council","key":"event-7","local_start":"2026-12-17T19:00:00","page":"/e/7","inline_detail":{"local_start":"2026-12-17T19:00:00","time_text":"7:30 PM","location":"Hall","documents":[]}}`
	for name, tc := range map[string]struct {
		upcoming, archive string
		rows              int
	}{
		"another title":                 {linked("/m/1", "2026-12-17"), `{"title":"Special","detail":"/m/1","local_start":"2026-12-17T19:00:00"}`, 0},
		"another body":                  {linked("/m/1", "2026-12-17"), `{"title":"Council","body":"Board","detail":"/m/1","local_start":"2026-12-17T19:00:00"}`, 0},
		"other documents":               {linked("/m/1", "2026-12-17"), `{"title":"Council","detail":"/m/1","local_start":"2026-12-17T19:00:00","documents":[{"key":"a","href":"/a.pdf"}]}`, 1},
		"other stamps":                  {`{"title":"Council","detail":"/m/1","local_start":"2026-12-17","stamp":"Agenda"}`, `{"title":"Council","detail":"/m/1","local_start":"2026-12-17","stamp":"Agenda, Minutes"}`, 1},
		"another page, one key":         {`{"title":"Council","key":"k","detail":"/m/1","local_start":"2026-12-17"}`, `{"title":"Council","key":"k","detail":"/m/2","local_start":"2026-12-17T19:00:00"}`, 0},
		"inline day and time":           {inline("2026-12-17", "Hall"), inline("2026-12-17T19:00:00", "Hall"), 1},
		"inline, another location":      {inline("2026-12-17", "Hall"), inline("2026-12-17T19:00:00", "Library"), 0},
		"inline twice":                  {inline("2026-12-17T19:00:00", "Hall"), inline("2026-12-17T19:00:00", "Hall"), 1},
		"inline, one start, other text": {inline("2026-12-17T19:00:00", "Hall"), printedLater, 0},
		"inline and linked":             {inline("2026-12-17", "Hall"), `{"title":"Council","key":"event-7","detail":"/m/1","local_start":"2026-12-17T19:00:00"}`, 0},
	} {
		c, _ := walk(t, twoLists(), map[string]string{"/upcoming": listingOf(tc.upcoming), "/archive": listingOf(tc.archive)})
		rows, err := c.Discover(t.Context(), year2026)
		if len(rows) != tc.rows || (tc.rows == 0) != (err != nil && strings.Contains(err.Error(), "conflicting meetings")) {
			t.Errorf("%s: rows %+v, err %v", name, rows, err)
			continue
		}
		if tc.rows == 1 && name == "inline day and time" {
			// The kept row is the one with the time, whole.
			m, err := c.Hydrate(t.Context(), rows[0])
			if err != nil || m.StartUTC.In(c.loc).Format("15:04") != "19:00" || m.Location != "Hall" {
				t.Errorf("%s: hydrated %+v, %v", name, m.Header, err)
			}
		}
	}
}

// The problem for two rows that share an identity names what differs, also
// when the rows print alike.
func TestConflictNamesTheDifference(t *testing.T) {
	inline := func(start, fields string) string {
		return `{"title":"Council","key":"k","local_start":"` + start + `","page":"/e/7","inline_detail":{` + fields + `"documents":[]}}`
	}
	for name, tc := range map[string]struct{ upcoming, archive, want string }{
		"an inline field": {inline("2026-12-17T19:00:00", `"location":"Hall",`), inline("2026-12-17T19:00:00", `"location":"Library",`), "they differ in inline_detail.location"},
		"printed time":    {inline("2026-12-17T19:00:00", ``), inline("2026-12-17T19:00:00", `"time_text":"7:30 PM",`), "they differ in inline_detail.time_text"},
		"a day and an inline field": {inline("2026-12-17", `"local_start":"2026-12-17","location":"Hall",`), inline("2026-12-17T19:00:00", `"location":"Library",`),
			"they differ in inline_detail.location; both dropped"},
		"row kind":       {inline("2026-12-17T19:00:00", ``), `{"title":"Council","key":"k","detail":"/e/7","local_start":"2026-12-17T19:00:00"}`, "one row links detail and the other is complete"},
		"detail links":   {`{"title":"Council","key":"k","detail":"/m/1","local_start":"2026-12-17"}`, `{"title":"Council","key":"k","detail":"/m/2","local_start":"2026-12-17T19:00:00"}`, "they differ in detail link; both dropped"},
		"body":           {linked("/m/1", "2026-12-17"), `{"title":"Council","body":"Board","detail":"/m/1","local_start":"2026-12-17"}`, "they differ in body; both dropped"},
		"start and page": {inline("2026-12-17T18:00:00", ``), strings.Replace(inline("2026-12-17T19:00:00", ``), "/e/7", "/e/8", 1), "they differ in start, page; both dropped"},
	} {
		c, _ := walk(t, twoLists(), map[string]string{"/upcoming": listingOf(tc.upcoming), "/archive": listingOf(tc.archive)})
		rows, err := c.Discover(t.Context(), year2026)
		if len(rows) != 0 || err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: rows %+v, err %v; want it to contain %q", name, rows, err, tc.want)
		}
	}
}

// Rows on listings in two directories compare their records' links
// resolved: one value can name two pages, and two values one page. The kept
// row's evidence does not depend on which listing comes first.
func TestInlineLinksComparedResolved(t *testing.T) {
	a, b := catalog.Listing{URL: "/a/list", Body: "Council"}, catalog.Listing{URL: "/b/list", Body: "Council"}
	for _, field := range []string{"attachments_url", "source_url"} {
		row := func(link string) string {
			return `{"title":"Council","key":"k","local_start":"2026-12-17T19:00:00","page":"/e/7","inline_detail":{"` + field + `":"` + link + `","documents":[]}}`
		}
		// "files" is /a/files on one listing and /b/files on the other.
		c, _ := walk(t, town(a, b), map[string]string{"/a/list": listingOf(row("files")), "/b/list": listingOf(row("files"))})
		if rows, err := c.Discover(t.Context(), year2026); len(rows) != 0 || err == nil || !strings.Contains(err.Error(), "they differ in inline_detail."+field) {
			t.Errorf("%s, one value for two pages: rows %+v, err %v", field, rows, err)
		}
		// "files" on /a/list and "/a/files" on /b/list are one page.
		pages := map[string]string{"/a/list": listingOf(row("files")), "/b/list": listingOf(row("/a/files"))}
		var evidences []string
		for _, cfg := range []catalog.Resolved{town(a, b), town(b, a)} {
			c, _ := walk(t, cfg, pages)
			rows, err := c.Discover(t.Context(), year2026)
			if err != nil || len(rows) != 1 {
				t.Fatalf("%s, two values for one page: rows %+v, %v", field, rows, err)
			}
			evidences = append(evidences, rows[0].Evidence)
		}
		if evidences[0] != evidences[1] {
			t.Errorf("%s: the merged row's evidence depends on the order of the listings", field)
		}
	}
}

// A row without local_start has an unknown start unless the scraper declares
// that its titles carry the date.
func TestDateFromTitleIsOptIn(t *testing.T) {
	pages := map[string]string{"/list": listingOf(
		`{"title":"Board Meeting, May 19, 2026","detail":"/m/1"}`,
		`{"title":"Board Meeting, May 19, 2026","detail":"/m/2","local_start":"2026-06-02T18:00:00"}`,
		`{"title":"Board Meeting","detail":"/m/3"}`,
	)}
	for _, declared := range []bool{false, true} {
		cfg := town(catalog.Listing{URL: "/list", Body: "Board"})
		cfg.DateFromTitle = declared
		c, _ := walk(t, cfg, pages)
		rows, err := c.Discover(t.Context(), year2026)
		if err != nil || len(rows) != 3 {
			t.Fatalf("date_from_title %t: rows %+v, %v", declared, rows, err)
		}
		want := []string{"unknown", "2026-06-02T18:00", "unknown"}
		if declared {
			want[0] = "2026-05-19T00:00"
		}
		for i, h := range rows {
			got := "unknown"
			if !h.StartUTC.IsZero() {
				got = h.StartUTC.In(c.loc).Format("2006-01-02T15:04")
			}
			if got != want[i] {
				t.Errorf("date_from_title %t: %s starts at %s, want %s", declared, h.SourceKey, got, want[i])
			}
		}
	}
	// An unknown start is in every window, so the meeting is not lost.
	c, _ := walk(t, town(catalog.Listing{URL: "/list", Body: "Board"}), pages)
	rows, err := c.Discover(t.Context(), meeting.Window{From: at("2027-01-01T08:00:00Z")})
	if err != nil || len(rows) != 2 || rows[0].SourceKey != "/m/1" || rows[1].SourceKey != "/m/3" {
		t.Errorf("a later window: rows %+v, %v", rows, err)
	}
}

// {page} has the site's own number for the first page.
func TestFirstPage(t *testing.T) {
	page := func(n int, more bool) string {
		return fmt.Sprintf(`{"version":1,"listing":{"has_next":%t,"meetings":[{"title":"Council","detail":"/m/%d","local_start":"2026-03-0%d"}]}}`, more, n, n)
	}
	for first, want := range map[int]string{0: "/list?p=0 /list?p=1", 1: "/list?p=1 /list?p=2"} {
		listing := catalog.Listing{URL: "/list?p={page}", Body: "Council", FirstPage: first}
		c, s := walk(t, town(listing), map[string]string{
			fmt.Sprintf("/list?p=%d", first):   page(1, true),
			fmt.Sprintf("/list?p=%d", first+1): page(2, false),
		})
		rows, err := c.Discover(t.Context(), year2026)
		if err != nil || len(rows) != 2 || strings.Join(s.routes(), " ") != want {
			t.Errorf("first_page %d: rows %d, requests %v, %v", first, len(rows), s.routes(), err)
		}
		// capture and inspect name a page by the number in its URL.
		for selected, route := range map[int]string{-1: fmt.Sprintf("/list?p=%d", first), first: fmt.Sprintf("/list?p=%d", first), first + 3: fmt.Sprintf("/list?p=%d", first+3)} {
			target, err := c.SelectFixture(FixtureSelection{Listing: 0, Page: selected})
			if err != nil || target.URL.RequestURI() != route {
				t.Errorf("first_page %d, -page %d: %v, %v; want %s", first, selected, target.URL, err, route)
			}
		}
		if target, err := c.SelectFixture(FixtureSelection{Listing: 0, Page: first - 1}); first == 1 && (err == nil || !strings.Contains(err.Error(), "count from 1")) {
			t.Errorf("first_page 1, -page 0: %v, %v", target.URL, err)
		}
	}
}

// feed serves a scripted site whose video feed has a body of its own.
type feed struct {
	*scripted
	rss string
	err error
}

const feedURL = "https://video.example.invalid/rss"

func (f feed) Fetch(ctx context.Context, u string) ([]byte, error) {
	if u != feedURL {
		return f.scripted.Fetch(ctx, u)
	}
	f.hits = append(f.hits, u)
	return []byte(f.rss), f.err
}

// A feed that cannot be read leaves the meetings intact and is reported with
// each meeting hydrated without it.
func TestVideoFeedFailureIsAProblem(t *testing.T) {
	const rss = `<rss><channel><item><title>Council - Mar 3, 2026</title><link>https://video.example.invalid/MediaPlayer.php?clip_id=9</link></item></channel></rss>`
	for name, tc := range map[string]struct {
		rss    string
		err    error
		detail string
	}{
		"feed read":      {rss: rss},
		"request failed": {err: errors.New("503 Service Unavailable"), detail: "503 Service Unavailable"},
		"not a feed":     {rss: "<html><body>Maintenance", detail: "parsing granicus RSS"},
	} {
		cfg := town(catalog.Listing{URL: "/list", Body: "Council"})
		cfg.GranicusByDate, cfg.DocumentHosts = feedURL, []string{"video.example.invalid"}
		c, s := walk(t, cfg, map[string]string{
			"/list": listingOf(linked("/m/1", "2026-03-03T18:00:00"), linked("/m/2", "2026-03-10T18:00:00")),
			"/m/1":  `{"version":1,"detail":{"local_start":"2026-03-03T18:00:00","documents":[{"key":"agenda","href":"/a.pdf"}]}}`,
			"/m/2":  `{"version":1,"detail":{"local_start":"2026-03-10T18:00:00","documents":[]}}`,
		})
		c.fetcher = feed{scripted: s, rss: tc.rss, err: tc.err}
		rows, err := c.Discover(t.Context(), year2026)
		if err != nil || len(rows) != 2 {
			t.Fatalf("%s: rows %+v, %v", name, rows, err)
		}
		for i, h := range rows {
			m, err := c.Hydrate(t.Context(), h)
			problems := problemsOf(t, err)
			if m.SourceKey != h.SourceKey || m.Status != "scheduled" {
				t.Errorf("%s: %s was not returned: %+v", name, h.SourceKey, m.Header)
			}
			if tc.detail == "" {
				if videos := artifactURLs(m)["video-9"]; len(problems) != 0 || (i == 0) != (videos != "") {
					t.Errorf("%s: %s has artifacts %v and problems %+v", name, h.SourceKey, artifactURLs(m), problems)
				}
				continue
			}
			if len(problems) != 1 || problems[0].Scope != feedURL || !problems[0].Retryable || !strings.Contains(problems[0].Detail, tc.detail) {
				t.Errorf("%s: %s problems %+v", name, h.SourceKey, problems)
			}
			if i == 0 && !sameStrings(artifactURLs(m), map[string]string{"agenda": origin + "/a.pdf"}) {
				t.Errorf("%s: artifacts %v", name, artifactURLs(m))
			}
		}
		// One request for the feed, however many meetings wanted it.
		feeds := 0
		for _, u := range s.hits {
			if u == feedURL {
				feeds++
			}
		}
		if feeds != 1 {
			t.Errorf("%s: %d feed requests, want 1", name, feeds)
		}
	}
}

// A page its parser refused is a structure error under a message about that
// page. The sentinel and its text are what a consumer matches.
func TestStructureErrorWording(t *testing.T) {
	const sentinel = "connector: list page missing expected structure"
	if got := meeting.ErrListStructureMissing.Error(); got != sentinel {
		t.Fatalf("the sentinel's text changed to %q", got)
	}
	for parser, want := range map[string]string{
		"listing":     sentinel + ": Missing h1",
		"detail":      "detail page missing expected structure: Missing h1",
		"attachments": "attachments page missing expected structure: Missing h1",
	} {
		_, err := decode(parser, []byte(`{"version":1,"structure_error":"Missing h1"}`))
		if !errors.Is(err, meeting.ErrListStructureMissing) || err.Error() != want {
			t.Errorf("%s: %v, want %q matching the sentinel", parser, err, want)
		}
	}

	c, _ := walk(t, town(catalog.Listing{URL: "/list", Body: "Council"}), map[string]string{
		"/list":      listingOf(linked("/m/1", "2026-03-03"), linked("/m/2", "2026-03-10")),
		"/m/1":       `{"version":1,"structure_error":"Missing h1"}`,
		"/m/2":       `{"version":1,"detail":{"attachments_url":"/m/2/files","documents":[]}}`,
		"/m/2/files": `{"version":1,"structure_error":"Missing table.files"}`,
	})
	rows, err := c.Discover(t.Context(), year2026)
	if err != nil || len(rows) != 2 {
		t.Fatalf("rows %+v, %v", rows, err)
	}
	_, err = c.Hydrate(t.Context(), rows[0])
	if want := "detail " + origin + "/m/1: detail page missing expected structure: Missing h1"; !errors.Is(err, meeting.ErrListStructureMissing) || err.Error() != want {
		t.Errorf("detail page: %v, want %q", err, want)
	}
	_, err = c.Hydrate(t.Context(), rows[1])
	problems := problemsOf(t, err)
	if want := "attachments " + origin + "/m/2/files: attachments page missing expected structure: Missing table.files"; len(problems) != 1 || problems[0].Detail != want {
		t.Errorf("attachments page: %+v, want %q", problems, want)
	}
}

// The feed is read only for a meeting whose local day has come. A meeting
// that has not happened has no recording to look up.
func TestVideoFeedOnlyForStartedMeetings(t *testing.T) {
	const rss = `<rss><channel><item><title>Council - Mar 3, 2026</title><link>https://video.example.invalid/MediaPlayer.php?clip_id=9</link></item></channel></rss>`
	cfg := town(catalog.Listing{URL: "/list", Body: "Council"})
	cfg.GranicusByDate, cfg.DocumentHosts = feedURL, []string{"video.example.invalid"}
	pages := map[string]string{
		"/list": listingOf(linked("/m/1", "2026-03-03T18:00:00"), linked("/m/2", "2026-03-05T18:00:00"), linked("/m/3", "2026-03-06T09:00:00")),
		"/m/1":  `{"version":1,"detail":{"local_start":"2026-03-03T18:00:00","documents":[]}}`,
		"/m/2":  `{"version":1,"detail":{"local_start":"2026-03-05T18:00:00","documents":[]}}`,
		"/m/3":  `{"version":1,"detail":{"local_start":"2026-03-06T09:00:00","documents":[]}}`,
	}
	// 10:00 on March 5 in Los Angeles: /m/2 is later today, /m/3 tomorrow.
	now := at("2026-03-05T18:00:00Z")
	for key, wants := range map[string]bool{"/m/1": true, "/m/2": true, "/m/3": false} {
		s := &scripted{pages: map[string]string{}}
		for route, response := range pages {
			s.pages[origin+route] = response
		}
		c, err := New(cfg, s, feed{scripted: s, rss: rss}, Options{Now: func() time.Time { return now }})
		if err != nil {
			t.Fatal(err)
		}
		rows, err := c.Discover(t.Context(), year2026)
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range rows {
			if h.SourceKey != key {
				continue
			}
			if _, err := c.Hydrate(t.Context(), h); err != nil {
				t.Fatalf("%s: %v", key, err)
			}
		}
		if got := slices.Contains(s.hits, feedURL); got != wants {
			t.Errorf("%s: feed requested %t, want %t (requests %v)", key, got, wants, s.hits)
		}
	}
}
