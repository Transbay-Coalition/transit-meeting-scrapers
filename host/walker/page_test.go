package walker

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/catalog"
	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/meeting"
)

// inlineWithPage is a complete row whose meeting has its own page.
func inlineWithPage(page string) string {
	return `{"title":"Council","key":"/v1/Events/7","local_start":"2026-12-17T19:00:00","page":` + page +
		`,"inline_detail":{"location":"Hall","documents":[{"key":"a","href":"/a.pdf"}]}}`
}

// A row's page is validated as a detail link is, and only a complete row may
// name one.
func TestRowPage(t *testing.T) {
	cfg := town(catalog.Listing{URL: "/list", Body: "Council"})
	for name, tc := range map[string]struct {
		row  string
		own  string // the kept request path, or "" for an error
		fail string
	}{
		"relative":            {inlineWithPage(`"v1/Events/7"`), "/v1/Events/7", ""},
		"absolute, same host": {inlineWithPage(`"https://example.invalid/v1/Events/7?x=1"`), "/v1/Events/7?x=1", ""},
		"another host":        {inlineWithPage(`"https://other.invalid/v1/Events/7"`), "", "invalid page link"},
		"another scheme":      {inlineWithPage(`"http://example.invalid/v1/Events/7"`), "", "invalid page link"},
		"credentials":         {inlineWithPage(`"https://u:p@example.invalid/v1/Events/7"`), "", "invalid page link"},
		"blank":               {inlineWithPage(`"  "`), "", "invalid page link"},
		"with a detail link":  {`{"title":"Council","detail":"/m/1","page":"/m/1"}`, "", "page belongs to a row with inline_detail"},
	} {
		c, _ := walk(t, cfg, map[string]string{"/list": listingOf(tc.row)})
		rows, err := c.Discover(t.Context(), year2026)
		if tc.fail != "" {
			if err == nil || !strings.Contains(err.Error(), tc.fail) {
				t.Errorf("%s: rows %+v, err %v; want an error containing %q", name, rows, err, tc.fail)
			}
			continue
		}
		if err != nil || len(rows) != 1 {
			t.Fatalf("%s: rows %+v, %v", name, rows, err)
		}
		if got := rows[0].Detail.(inlineRecord).own; got != tc.own {
			t.Errorf("%s: page %q, want %q", name, got, tc.own)
		}
	}
}

// A complete row names its meeting's page unless its listing states, with
// no_meeting_page, that its meetings have none. On such a listing a row that
// names a page, by page or by detail, contradicts the listing. A row that
// breaks the rule is kept as the parser gave it, with one problem that is not
// retryable.
func TestNoMeetingPage(t *testing.T) {
	noPage := strings.Replace(inlineWithPage(`""`), `"page":"",`, ``, 1)
	for name, tc := range map[string]struct {
		row      string
		declared bool
		own      string // the kept row's page
		problem  string // "" for none
	}{
		"no page, undeclared":      {noPage, false, "", `row with key "/v1/Events/7" has inline_detail and no page, and its listing does not set no_meeting_page, so nothing checks the row against a meeting page`},
		"no page, declared":        {noPage, true, "", ""},
		"page, undeclared":         {inlineWithPage(`"/v1/Events/7"`), false, "/v1/Events/7", ""},
		"page, declared":           {inlineWithPage(`"/v1/Events/7"`), true, "/v1/Events/7", `row with key "/v1/Events/7" names page "/v1/Events/7", but its listing sets no_meeting_page`},
		"detail, declared":         {linked("/m/1", "2026-12-17"), true, "", `row linking "/m/1" links detail "/m/1", but its listing sets no_meeting_page`},
		"detail and key, declared": {`{"title":"Council","key":"k","detail":"/m/1"}`, true, "", `row with key "k" links detail "/m/1", but its listing sets no_meeting_page`},
	} {
		c, s := walk(t, town(catalog.Listing{URL: "/list", Body: "Council", NoMeetingPage: tc.declared}),
			map[string]string{"/list": listingOf(tc.row), "/m/1": samePage})
		rows, err := c.Discover(t.Context(), year2026)
		problems := problemsOf(t, err)
		if len(rows) != 1 || RowPage(rows[0]) != tc.own {
			t.Errorf("%s: rows %+v; want the row, with page %q", name, rows, tc.own)
			continue
		}
		if tc.problem == "" {
			if len(problems) != 0 {
				t.Errorf("%s: problems %+v", name, problems)
			}
			continue
		}
		if len(problems) != 1 || problems[0].Retryable || problems[0].Scope != origin+"/list meeting 1" || !strings.Contains(problems[0].Detail, tc.problem) {
			t.Errorf("%s: problems %+v; want one, not retryable, containing %q", name, problems, tc.problem)
		}
		// A linked row's page is read as any linked row's is.
		if _, isInline := rows[0].Detail.(inlineRecord); !isInline {
			if m, err := c.Hydrate(t.Context(), rows[0]); err != nil || len(m.Artifacts) != 1 || !slices.Contains(s.hits, origin+"/m/1") {
				t.Errorf("%s: hydrated %+v, %v, requests %v", name, m, err, s.hits)
			}
		}
	}
}

// A row on a no_meeting_page listing that names a page is checked against it
// like any other row.
func TestContradictedRowIsChecked(t *testing.T) {
	cfg := town(catalog.Listing{URL: "/list", Body: "Council", NoMeetingPage: true})
	c, s := auditWalkOf(t, cfg, auditLead, map[string]string{"/list": listingOf(pageRow("k", "2026-03-11T06:00:00", "/p")),
		"/p": `{"version":1,"detail":{"location":"Annex","documents":[{"key":"a","href":"/a.pdf"}]}}`})
	headers, err := c.Discover(t.Context(), auditWindow)
	if problems := problemsOf(t, err); len(headers) != 1 || len(problems) != 1 || headers[0].NoFetch {
		t.Fatalf("rows %+v, problems %+v", headers, problems)
	}
	_, err = c.Hydrate(t.Context(), headers[0])
	if problems := problemsOf(t, err); len(problems) != 1 || !strings.Contains(problems[0].Detail, `has location "Annex"`) || !slices.Contains(s.hits, origin+"/p") {
		t.Errorf("problems %+v, requests %v", problems, s.hits)
	}
}

// A row that breaks the rule costs no other row, no other page of its listing
// and no other listing.
func TestRowThatBreaksTheRuleKeepsTheRest(t *testing.T) {
	cfg := town(catalog.Listing{URL: "/list?page={page}", Body: "Council"}, catalog.Listing{URL: "/other", Body: "Council"})
	pageOf := func(more bool, rows ...string) string {
		return fmt.Sprintf(`{"version":1,"listing":{"has_next":%t,"meetings":[%s]}}`, more, strings.Join(rows, ","))
	}
	c, _ := walk(t, cfg, map[string]string{
		"/list?page=0": pageOf(true, linked("/m/a", "2026-03-01"), linked("/m/b", "2026-03-02")),
		"/list?page=1": pageOf(true, linked("/m/c", "2026-03-03"), pageRow("bad", "2026-03-04", ""), linked("/m/d", "2026-03-05")),
		"/list?page=2": pageOf(false, linked("/m/e", "2026-03-06")),
		"/other":       listingOf(linked("/m/z", "2026-03-07")),
	})
	rows, err := c.Discover(t.Context(), year2026)
	problems := problemsOf(t, err)
	var keys []string
	for _, h := range rows {
		keys = append(keys, h.SourceKey)
	}
	if strings.Join(keys, " ") != "/m/a /m/b /m/c bad /m/d /m/e /m/z" {
		t.Errorf("rows %v", keys)
	}
	if len(problems) != 1 || problems[0].Retryable || problems[0].Scope != origin+"/list?page=1 meeting 2" || !strings.Contains(problems[0].Detail, `row with key "bad"`) {
		t.Errorf("problems %+v; want one, not retryable, naming bad", problems)
	}
}

// pageRow is a complete row for key at start ("" for none) that names page
// ("" for none). Its record has a location and one document.
func pageRow(key, start, page string) string {
	row := fmt.Sprintf(`{"title":"Council","key":%q`, key)
	if start != "" {
		row += fmt.Sprintf(`,"local_start":%q`, start)
	}
	if page != "" {
		row += fmt.Sprintf(`,"page":%q`, page)
	}
	return row + `,"inline_detail":{"location":"Hall","documents":[{"key":"a","href":"/a.pdf"}]}}`
}

// samePage is a meeting page that shows exactly what pageRow does.
const samePage = `{"version":1,"detail":{"location":"Hall","documents":[{"key":"a","href":"/a.pdf"}]}}`

// auditWindow starts at midnight on March 10 in Los Angeles. With a lead of
// 36 hours a row is checked when it leaves the window before noon on March 11.
var auditWindow = meeting.Window{From: at("2026-03-10T08:00:00Z"), To: at("2027-01-01T08:00:00Z")}

const auditLead = 36 * time.Hour

func auditWalk(t *testing.T, lead time.Duration, pages map[string]string) (*Adapter, *scripted) {
	t.Helper()
	return auditWalkOf(t, town(catalog.Listing{URL: "/list", Body: "Council"}), lead, pages)
}

func auditWalkOf(t *testing.T, cfg catalog.Resolved, lead time.Duration, pages map[string]string) (*Adapter, *scripted) {
	t.Helper()
	s := &scripted{pages: map[string]string{}}
	for route, response := range pages {
		s.pages[origin+route] = response
	}
	c, err := New(cfg, s, s, Options{AuditLead: lead})
	if err != nil {
		t.Fatal(err)
	}
	return c, s
}

// A complete row is checked against its page when it has a start and leaves
// the window within the lead, and NoFetch says so. A row that gives a day
// leaves at the end of it.
func TestWhichRowsAreChecked(t *testing.T) {
	rows := []struct {
		key, start, page string
		checked          bool
	}{
		{"timed, leaves within the lead", "2026-03-11T06:00:00", "/p/1", true},
		{"timed, leaves after the lead", "2026-03-11T18:00:00", "/p/2", false},
		{"a day that ends after the lead", "2026-03-11", "/p/3", false},
		{"a day that ends within the lead", "2026-03-10", "/p/4", true},
		{"undated", "", "/p/6", false},
		{"no page", "2026-03-10T18:00:00", "", false},
	}
	pages := map[string]string{}
	var listed, bare []string
	for _, r := range rows {
		if r.page == "" {
			bare = append(bare, pageRow(r.key, r.start, r.page))
			continue
		}
		listed = append(listed, pageRow(r.key, r.start, r.page))
		pages[r.page] = samePage
	}
	pages["/list"], pages["/bare"] = listingOf(listed...), listingOf(bare...)
	// The row without page is on a listing whose meetings have no page.
	cfg := town(catalog.Listing{URL: "/list", Body: "Council"}, catalog.Listing{URL: "/bare", Body: "Council", NoMeetingPage: true})
	for _, lead := range []time.Duration{0, auditLead} {
		c, s := auditWalkOf(t, cfg, lead, pages)
		headers, err := c.Discover(t.Context(), auditWindow)
		if err != nil || len(headers) != len(rows) {
			t.Fatalf("lead %s: rows %+v, %v", lead, headers, err)
		}
		for i, h := range headers {
			want := rows[i].checked && lead > 0
			if h.NoFetch == want {
				t.Errorf("lead %s, %s: NoFetch %t, want %t", lead, rows[i].key, h.NoFetch, !want)
			}
			before := len(s.hits)
			if _, err := c.Hydrate(t.Context(), h); err != nil {
				t.Fatalf("lead %s, %s: %v", lead, rows[i].key, err)
			}
			if read := len(s.hits) > before; read != want {
				t.Errorf("lead %s, %s: read the meeting page %t, want %t (requests %v)", lead, rows[i].key, read, want, s.hits[before:])
			}
		}
	}
}

// Reading a checked row adds each document its page has and the row lacks,
// keeps everything else the row gave, and reports every difference. A page
// that cannot be checked leaves the row's meeting with a retryable problem.
func TestCheckedRowAgainstItsPage(t *testing.T) {
	page := func(fields string) string {
		return `{"version":1,"detail":{` + fields + `}}`
	}
	const doc = `"documents":[{"key":"a","href":"/a.pdf"}]`
	for name, tc := range map[string]struct {
		page      string // the meeting page's parser response; "" for no page
		docs      map[string]string
		detail    string // the one difference's text; "" for none
		retryable bool
		also      string // the text of a problem with one of the page's documents; "" for none
	}{
		"same":              {page: samePage},
		"another document":  {page: page(`"location":"Hall","documents":[{"key":"a","href":"/a.pdf"},{"key":"b","href":"/b.pdf"}]`), docs: map[string]string{"b": origin + "/b.pdf"}, detail: `has document "b" at ` + origin + `/b.pdf (other) and the row does not`},
		"a document's url":  {page: page(`"location":"Hall","documents":[{"key":"a","href":"/a2.pdf"}]`), detail: `has document "a" at ` + origin + `/a2.pdf (other) and the row at ` + origin + `/a.pdf (other); the row's is kept`},
		"a document's kind": {page: page(`"location":"Hall","documents":[{"key":"a","href":"/a.pdf","kind":"minutes"}]`), detail: `has document "a" at ` + origin + `/a.pdf (minutes) and the row at ` + origin + `/a.pdf (other)`},
		"title":             {page: page(`"title":"Special","location":"Hall",` + doc), detail: `has title "Special" and the row "Council"`},
		"start":             {page: page(`"local_start":"2026-03-11T07:00:00","location":"Hall",` + doc), detail: `starts at 2026-03-11 07:00 and the row at 2026-03-11 06:00`},
		"cancelled":         {page: page(`"cancelled":true,"location":"Hall",` + doc), detail: `has status cancelled and the row scheduled`},
		"location":          {page: page(`"location":"Annex",` + doc), detail: `has location "Annex" and the row "Hall"`},
		"attachments page":  {page: page(`"location":"Hall","attachments_url":"/files",` + doc), detail: `names attachments page ` + origin + `/files and the row does not; it is not read`},
		"page not fetched":  {detail: "its meeting page was not checked: no page at " + origin + "/p", retryable: true},
		// The same page gives the same answer, so only a page not fetched
		// is retryable.
		"page refused":    {page: `{"version":1,"structure_error":"Missing h1"}`, detail: "its meeting page was not checked: detail " + origin + "/p: detail page missing expected structure"},
		"page unresolved": {page: page(`"key":"other",` + doc), detail: "its meeting page was not checked: " + origin + `/p: meeting key mismatch`},
		// A document the page gives unusably is the page's own problem: the
		// page is still checked, and shows no document the row lacks.
		"a document's kind unknown": {page: page(`"location":"Hall","documents":[{"key":"a","href":"/a.pdf","kind":"made_up"},{"key":"b","href":"/b.pdf"}]`), docs: map[string]string{"b": origin + "/b.pdf"},
			detail: `has document "b" at ` + origin + `/b.pdf (other) and the row does not`, also: `document "a": unknown kind "made_up" on ` + origin + `/p; dropped`},
		"a document's href bad": {page: page(`"location":"Hall","documents":[{"key":"a","href":"javascript:void(0)"}]`),
			also: `invalid document "a" with href "javascript:void(0)" on ` + origin + `/p; dropped`},
	} {
		pages := map[string]string{"/list": listingOf(pageRow("k", "2026-03-11T06:00:00", "/p"))}
		if tc.page != "" {
			pages["/p"] = tc.page
		}
		c, s := auditWalk(t, auditLead, pages)
		headers, err := c.Discover(t.Context(), auditWindow)
		if err != nil || len(headers) != 1 {
			t.Fatalf("%s: rows %+v, %v", name, headers, err)
		}
		m, err := c.Hydrate(t.Context(), headers[0])
		problems := problemsOf(t, err)
		// The row's meeting, whatever its page says.
		wantDocs := map[string]string{"a": origin + "/a.pdf"}
		for key, u := range tc.docs {
			wantDocs[key] = u
		}
		if m.Title != "Council" || m.Status != "scheduled" || m.Location != "Hall" || m.StartUTC.In(c.loc).Format("2006-01-02 15:04") != "2026-03-11 06:00" ||
			!sameStrings(artifactURLs(m), wantDocs) || m.Artifacts[0].Kind != meeting.KindOther {
			t.Errorf("%s: meeting %+v with artifacts %+v; want the row's, with %v", name, m.Header, m.Artifacts, wantDocs)
		}
		if tc.also != "" {
			if len(problems) == 0 || problems[len(problems)-1].Scope != "k document a" || problems[len(problems)-1].Retryable ||
				problems[len(problems)-1].Detail != tc.also {
				t.Errorf("%s: problems %+v; want the last, not retryable, to be %q", name, problems, tc.also)
				continue
			}
			problems = problems[:len(problems)-1]
		}
		if tc.detail == "" {
			if len(problems) != 0 {
				t.Errorf("%s: problems %+v", name, problems)
			}
		} else if len(problems) != 1 || problems[0].Retryable != tc.retryable || !strings.HasPrefix(problems[0].Detail, "the row was returned as complete") ||
			!strings.Contains(problems[0].Detail, tc.detail) {
			t.Errorf("%s: problems %+v; want one, retryable %t, containing %q", name, problems, tc.retryable, tc.detail)
		}
		// One request, for the meeting page; never its attachments page.
		if !slices.Equal(s.hits, []string{origin + "/list", origin + "/p"}) {
			t.Errorf("%s: requests %v", name, s.hits)
		}
	}
}

// failing runs the parser of every page but the meeting page, where it calls
// fail instead.
type failing struct {
	*scripted
	fail func(ctx context.Context) ([]byte, error)
}

func (f failing) Run(ctx context.Context, scraper string, request []byte) ([]byte, error) {
	if strings.Contains(string(request), `"url":"`+origin+`/p"`) {
		return f.fail(ctx)
	}
	return f.scripted.Run(ctx, scraper, request)
}

// A meeting page that was fetched and then could not be parsed for a reason
// a later read may not meet again is retryable: the parser crashed, ran out
// of time or was cancelled, or the page could not be handed to it.
func TestUncheckedPageIsRetryable(t *testing.T) {
	for name, tc := range map[string]struct {
		fail    func(ctx context.Context) ([]byte, error)
		scratch bool // the scratch directory is gone
		detail  string
	}{
		"parser crash":   {fail: func(context.Context) ([]byte, error) { return nil, errors.New("exit status 1") }, detail: "exit status 1"},
		"parser timeout": {fail: func(context.Context) ([]byte, error) { return nil, context.DeadlineExceeded }, detail: "deadline exceeded"},
		"output too large": {fail: func(context.Context) ([]byte, error) { return make([]byte, MaxParserOutput+1), nil },
			detail: "parser output exceeds"},
		"scratch file": {scratch: true, detail: "no such file or directory"},
	} {
		s := &scripted{pages: map[string]string{origin + "/list": listingOf(pageRow("k", "2026-03-11T06:00:00", "/p")), origin + "/p": samePage}}
		var run Runner = s
		if tc.fail != nil {
			run = failing{s, tc.fail}
		}
		c, err := New(town(catalog.Listing{URL: "/list", Body: "Council"}), run, s, Options{AuditLead: auditLead, Scratch: t.TempDir()})
		if err != nil {
			t.Fatal(err)
		}
		headers, err := c.Discover(t.Context(), auditWindow)
		if err != nil || len(headers) != 1 {
			t.Fatalf("%s: rows %+v, %v", name, headers, err)
		}
		if tc.scratch {
			c.scratch = filepath.Join(t.TempDir(), "gone")
		}
		m, err := c.Hydrate(t.Context(), headers[0])
		problems := problemsOf(t, err)
		if len(problems) != 1 || !problems[0].Retryable || !strings.Contains(problems[0].Detail, tc.detail) || len(m.Artifacts) != 1 {
			t.Errorf("%s: meeting %+v, problems %+v; want the row's meeting and one retryable problem containing %q", name, m.Header, problems, tc.detail)
		}
	}

	// A pass cancelled while the parser reads the meeting page.
	ctx, cancel := context.WithCancel(t.Context())
	s := &scripted{pages: map[string]string{origin + "/list": listingOf(pageRow("k", "2026-03-11T06:00:00", "/p")), origin + "/p": samePage}}
	run := failing{s, func(context.Context) ([]byte, error) { cancel(); return []byte(samePage), nil }}
	c, err := New(town(catalog.Listing{URL: "/list", Body: "Council"}), run, s, Options{AuditLead: auditLead})
	if err != nil {
		t.Fatal(err)
	}
	headers, err := c.Discover(t.Context(), auditWindow)
	if err != nil || len(headers) != 1 {
		t.Fatalf("cancelled: rows %+v, %v", headers, err)
	}
	_, err = c.Hydrate(ctx, headers[0])
	if problems := problemsOf(t, err); len(problems) != 1 || !problems[0].Retryable || !strings.Contains(problems[0].Detail, "context canceled") {
		t.Errorf("cancelled: problems %+v; want one retryable", problems)
	}
}

// The check read is a follow-up page: at the limit it is not made, and the
// meeting is the row's.
func TestCheckCountsAgainstFollowUps(t *testing.T) {
	c, s := auditWalk(t, auditLead, map[string]string{"/list": listingOf(pageRow("k", "2026-03-11T06:00:00", "/p")), "/p": samePage})
	headers, err := c.Discover(t.Context(), auditWindow)
	if err != nil || len(headers) != 1 {
		t.Fatalf("rows %+v, %v", headers, err)
	}
	c.followUps.Store(MaxFollowUps)
	m, err := c.Hydrate(t.Context(), headers[0])
	problems := problemsOf(t, err)
	if len(problems) != 1 || !problems[0].Retryable || !strings.Contains(problems[0].Detail, "follow-up page limit") || len(m.Artifacts) != 1 || len(s.hits) != 1 {
		t.Errorf("meeting %+v, problems %+v, requests %v", m.Header, problems, s.hits)
	}
}

func TestNegativeAuditLead(t *testing.T) {
	if _, err := New(town(catalog.Listing{URL: "/list", Body: "Council"}), &scripted{}, &scripted{}, Options{AuditLead: -time.Hour}); err == nil {
		t.Error("accepted a negative audit lead")
	}
}

// Two rows for one meeting cannot name two meeting pages. A row that names
// the page and one that names none are one meeting, and the merged row keeps
// the page, whichever row is kept. When the row without page is on a listing
// that sets no_meeting_page, the listings disagree, and that is reported once.
// The merged row's evidence does not depend on which listing comes first.
func TestTwoRowsNameThePage(t *testing.T) {
	evidences := map[string]string{}
	for name, tc := range map[string]struct {
		upcoming, archive string // each row's page, "" for none
		declared          bool   // a listing whose row names no page sets no_meeting_page
		rows              int
		problem           string // the one problem's scope and text; "" for none
	}{
		"one page":        {"/p", "/p", true, 1, ""},
		"two pages":       {"/p", "/q", true, 0, ""},
		"a page and none": {"/p", "", true, 1, "k: the meeting's row on " + origin + "/archive names no page, as the row or listing sets no_meeting_page, and its row on another listing names page /p"},
		"none and a page": {"", "/p", true, 1, "k: the meeting's row on " + origin + "/upcoming names no page, as the row or listing sets no_meeting_page, and its row on another listing names page /p"},
		// The row without page was reported on its own, and is not reported
		// again.
		"a page and none, undeclared": {"/p", "", false, 1, origin + "/archive meeting 1: row with key \"k\" has inline_detail and no page"},
	} {
		cfg := town(catalog.Listing{URL: "/upcoming", Body: "Council", NoMeetingPage: tc.declared && tc.upcoming == ""},
			catalog.Listing{URL: "/archive", Body: "Council", NewestFirst: true, NoMeetingPage: tc.declared && tc.archive == ""})
		c, _ := walk(t, cfg, map[string]string{"/upcoming": listingOf(pageRow("k", "2026-12-17", tc.upcoming)),
			"/archive": listingOf(pageRow("k", "2026-12-17T19:00:00", tc.archive))})
		rows, err := c.Discover(t.Context(), year2026)
		if len(rows) != tc.rows || (tc.rows == 0) != (err != nil && strings.Contains(err.Error(), "conflicting meetings")) {
			t.Errorf("%s: rows %+v, err %v", name, rows, err)
			continue
		}
		if tc.rows == 0 {
			if !strings.Contains(err.Error(), "with meeting page /p and Council at 2026-12-17 19:00 with meeting page /q") {
				t.Errorf("%s: the problem does not name both pages: %v", name, err)
			}
			continue
		}
		if RowPage(rows[0]) != "/p" || rows[0].StartUTC.In(c.loc).Hour() != 19 {
			t.Errorf("%s: kept page %q at %s", name, RowPage(rows[0]), rows[0].StartUTC)
		}
		problems := problemsOf(t, err)
		if tc.problem == "" {
			if len(problems) != 0 {
				t.Errorf("%s: problems %+v", name, problems)
			}
		} else if len(problems) != 1 || problems[0].Retryable || !strings.HasPrefix(problems[0].Scope+": "+problems[0].Detail, tc.problem) {
			t.Errorf("%s: problems %+v; want one, not retryable, starting %q", name, problems, tc.problem)
		}
		evidences[name] = rows[0].Evidence
	}
	if evidences["a page and none"] != evidences["none and a page"] {
		t.Error("the merged row's evidence depends on which listing names the page")
	}
}

// Rows of one meeting on two listings, of which only one names the page,
// give the same evidence and the same problem in either order of the
// listings.
func TestDisagreeingListingsInEitherOrder(t *testing.T) {
	named := catalog.Listing{URL: "/named", Body: "Council"}
	bare := catalog.Listing{URL: "/bare", Body: "Council", NoMeetingPage: true}
	pages := map[string]string{"/named": listingOf(pageRow("k", "2026-12-17", "/p")), "/bare": listingOf(pageRow("k", "2026-12-17", ""))}
	var evidences, details []string
	for _, cfg := range []catalog.Resolved{town(named, bare), town(bare, named)} {
		c, _ := walk(t, cfg, pages)
		rows, err := c.Discover(t.Context(), year2026)
		problems := problemsOf(t, err)
		if len(rows) != 1 || RowPage(rows[0]) != "/p" || len(problems) != 1 {
			t.Fatalf("rows %+v, problems %+v", rows, problems)
		}
		evidences, details = append(evidences, rows[0].Evidence), append(details, problems[0].Detail)
	}
	if evidences[0] != evidences[1] || details[0] != details[1] {
		t.Errorf("evidence %q, problems %q: they depend on the order of the listings", evidences, details)
	}
}

// The check compares the page with the meeting the row gives, which includes
// the documents of the row's attachments page. Reading the meeting reads the
// attachments page once.
func TestCheckWithAttachmentsPage(t *testing.T) {
	const row = `{"title":"Council","key":"k","local_start":"2026-03-11T06:00:00","page":"/p",` +
		`"inline_detail":{"location":"Hall","attachments_url":"/files","documents":[{"key":"a","href":"/a.pdf"}]}}`
	page := func(attachments, docs string) string {
		return `{"version":1,"detail":{"location":"Hall","attachments_url":"` + attachments + `","documents":[` + docs + `]}}`
	}
	const a, b = `{"key":"a","href":"/a.pdf"}`, `{"key":"b","href":"/b.pdf"}`
	both := map[string]string{"a": origin + "/a.pdf", "b": origin + "/b.pdf"}
	for name, tc := range map[string]struct {
		files    string // the attachments page's documents
		page     string
		docs     map[string]string
		problems []string // one substring per problem
	}{
		"a document from the attachments page": {b, page("/files", a+","+b), both, nil},
		"at another address": {b, page("/files", `{"key":"b","href":"/b2.pdf"}`), both, []string{
			`has document "b" at ` + origin + `/b2.pdf (other) and the row's attachments page ` + origin + `/files at ` + origin + `/b.pdf (other); the attachments page's is kept`}},
		"on neither": {b, page("/files", `{"key":"c","href":"/c.pdf"}`), map[string]string{"a": origin + "/a.pdf", "b": origin + "/b.pdf", "c": origin + "/c.pdf"}, []string{
			`has document "c" at ` + origin + `/c.pdf (other) and neither the row nor its attachments page does`}},
		// The attachments page names a with another file: the meeting drops
		// a, and the page cannot bring it back or report it missing.
		"in conflict": {`{"key":"a","href":"/a2.pdf"},` + b, page("/files", `{"key":"a","href":"/a3.pdf"}`), map[string]string{"b": origin + "/b.pdf"}, []string{
			`key "a" is ` + origin + `/a.pdf`}},
		"another attachments page": {b, page("/files2", a), both, []string{
			`names attachments page ` + origin + `/files2 and the row ` + origin + `/files; the row's is read`}},
		"no attachments page": {b, page("", a), both, nil},
	} {
		c, s := auditWalk(t, auditLead, map[string]string{"/list": listingOf(row), "/p": tc.page,
			"/files": `{"version":1,"attachments":[` + tc.files + `]}`})
		headers, err := c.Discover(t.Context(), auditWindow)
		if err != nil || len(headers) != 1 {
			t.Fatalf("%s: rows %+v, %v", name, headers, err)
		}
		m, err := c.Hydrate(t.Context(), headers[0])
		problems := problemsOf(t, err)
		if !sameStrings(artifactURLs(m), tc.docs) {
			t.Errorf("%s: artifacts %v, want %v", name, artifactURLs(m), tc.docs)
		}
		if len(problems) != len(tc.problems) {
			t.Errorf("%s: problems %+v, want %q", name, problems, tc.problems)
		} else {
			for i, p := range problems {
				if p.Retryable || !strings.Contains(p.Detail, tc.problems[i]) {
					t.Errorf("%s: problem %+v, want one not retryable containing %q", name, p, tc.problems[i])
				}
			}
		}
		if !slices.Equal(s.hits, []string{origin + "/list", origin + "/files", origin + "/p"}) {
			t.Errorf("%s: requests %v", name, s.hits)
		}
		// CheckRowPage, as replay calls it, reads the attachments page itself
		// and reaches the same answer.
		check, err := c.CheckRowPage(t.Context(), headers[0])
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var want []string
		for _, p := range problems {
			if !strings.Contains(p.Detail, "both dropped") {
				want = append(want, p.Detail)
			}
		}
		var got []string
		for _, p := range check.Problems {
			got = append(got, p.Detail)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: CheckRowPage problems %q, Hydrate's %q", name, got, want)
		}
	}
}

// The page claims to show nothing the row lacks, so a field is reported only
// when the page shows it: a title, start or location the page gives and the
// row does not match, or a cancellation the row does not have. A page that
// leaves a field out, or is not marked cancelled, shows less.
func TestCheckReportsOnlyWhatThePageShows(t *testing.T) {
	for name, tc := range map[string]struct {
		row, page string // fields of the row's inline_detail and of the page
		detail    string // the one problem's text; "" for none
	}{
		"title on the page":           {``, `"title":"Special",`, `has title "Special" and the row "Council"`},
		"the row's title on the page": {``, `"title":"Council",`, ""},
		"no title on the page":        {`"title":"Council",`, ``, ""},
		"start on the page":           {``, `"local_start":"2026-03-11T07:00:00",`, `starts at 2026-03-11 07:00 and the row at 2026-03-11 06:00`},
		"no start on the page":        {``, ``, ""},
		"the row's day on the page":   {``, `"local_start":"2026-03-11",`, ""},
		"another day on the page":     {``, `"local_start":"2026-03-12",`, `starts at 2026-03-12 and the row at 2026-03-11 06:00`},
		"location on the page":        {`"location":"Hall",`, `"location":"Annex",`, `has location "Annex" and the row "Hall"`},
		"location on the page only":   {``, `"location":"Hall",`, `has location "Hall" and the row ""`},
		"no location on the page":     {`"location":"Hall",`, ``, ""},
		"cancelled on the page":       {``, `"cancelled":true,`, `has status cancelled and the row scheduled`},
		"cancelled on the row":        {`"cancelled":true,`, ``, ""},
		"cancelled on both":           {`"cancelled":true,`, `"cancelled":true,`, ""},
	} {
		row := `{"title":"Council","key":"k","local_start":"2026-03-11T06:00:00","page":"/p","inline_detail":{` + tc.row + `"documents":[]}}`
		c, _ := auditWalk(t, auditLead, map[string]string{"/list": listingOf(row), "/p": `{"version":1,"detail":{` + tc.page + `"documents":[]}}`})
		headers, err := c.Discover(t.Context(), auditWindow)
		if err != nil || len(headers) != 1 {
			t.Fatalf("%s: rows %+v, %v", name, headers, err)
		}
		_, err = c.Hydrate(t.Context(), headers[0])
		problems := problemsOf(t, err)
		if tc.detail == "" {
			if len(problems) != 0 {
				t.Errorf("%s: problems %+v", name, problems)
			}
		} else if len(problems) != 1 || !strings.Contains(problems[0].Detail, tc.detail) {
			t.Errorf("%s: problems %+v; want one containing %q", name, problems, tc.detail)
		}
	}
}

// A start difference prints a start that gives only the day as the day.
func TestStartDifferencePrintsADay(t *testing.T) {
	for name, tc := range map[string]struct{ row, page, detail string }{
		"a day on the row":  {"2026-03-10", `"local_start":"2026-03-12T07:00:00",`, "starts at 2026-03-12 07:00 and the row at 2026-03-10;"},
		"days on both":      {"2026-03-10", `"local_start":"2026-03-12",`, "starts at 2026-03-12 and the row at 2026-03-10;"},
		"a time on the row": {"2026-03-10T06:00:00", `"local_start":"2026-03-12",`, "starts at 2026-03-12 and the row at 2026-03-10 06:00;"},
	} {
		row := `{"title":"Council","key":"k","local_start":"` + tc.row + `","page":"/p","inline_detail":{"documents":[]}}`
		c, _ := auditWalk(t, auditLead, map[string]string{"/list": listingOf(row), "/p": `{"version":1,"detail":{` + tc.page + `"documents":[]}}`})
		headers, err := c.Discover(t.Context(), auditWindow)
		if err != nil || len(headers) != 1 {
			t.Fatalf("%s: rows %+v, %v", name, headers, err)
		}
		_, err = c.Hydrate(t.Context(), headers[0])
		if problems := problemsOf(t, err); len(problems) != 1 || !strings.Contains(problems[0].Detail, tc.detail) {
			t.Errorf("%s: problems %+v; want one containing %q", name, problems, tc.detail)
		}
	}
}

// A key dropped for naming two files, on the page or in the meeting, stays
// dropped: the check neither reports it nor brings it back.
func TestCheckLeavesConflictedKeysOut(t *testing.T) {
	const pageOf = `{"version":1,"detail":{"documents":[%s]}}`
	for name, tc := range map[string]struct {
		row  string // the row's documents
		page string // the page's documents
		docs map[string]string
	}{
		// The page's first z is a file the meeting lacks.
		"twice on the page": {`{"key":"a","href":"/a.pdf"}`, `{"key":"a","href":"/a.pdf"},{"key":"z","href":"/z.pdf"},{"key":"z","href":"/z2.pdf"}`,
			map[string]string{"a": origin + "/a.pdf"}},
		// The page's first a is another file than the row's.
		"twice on the page, once on the row": {`{"key":"a","href":"/a.pdf"}`, `{"key":"a","href":"/a2.pdf"},{"key":"a","href":"/a.pdf"}`, map[string]string{"a": origin + "/a.pdf"}},
		// The row's first a is another file than the page's.
		"twice on the row": {`{"key":"a","href":"/a.pdf"},{"key":"a","href":"/a2.pdf"}`, `{"key":"a","href":"/a2.pdf"}`, nil},
	} {
		row := `{"title":"Council","key":"k","local_start":"2026-03-11T06:00:00","page":"/p","inline_detail":{"documents":[` + tc.row + `]}}`
		c, _ := auditWalk(t, auditLead, map[string]string{"/list": listingOf(row), "/p": fmt.Sprintf(pageOf, tc.page)})
		headers, err := c.Discover(t.Context(), auditWindow)
		if err != nil || len(headers) != 1 {
			t.Fatalf("%s: rows %+v, %v", name, headers, err)
		}
		m, err := c.Hydrate(t.Context(), headers[0])
		problems := problemsOf(t, err)
		if !sameStrings(artifactURLs(m), tc.docs) {
			t.Errorf("%s: artifacts %v, want %v", name, artifactURLs(m), tc.docs)
		}
		// One problem: the key conflict, on the page or on the row.
		if len(problems) != 1 || !strings.Contains(problems[0].Detail, "both dropped") {
			t.Errorf("%s: problems %+v", name, problems)
		}
	}

	// A key two listing rows disagree on is dropped from the merged row.
	row := func(start, href string) string {
		return `{"title":"Council","key":"k","local_start":"` + start + `","page":"/p","inline_detail":{"documents":[{"key":"a","href":"` + href + `"}]}}`
	}
	cfg := town(catalog.Listing{URL: "/upcoming", Body: "Council"}, catalog.Listing{URL: "/archive", Body: "Council"})
	c, _ := auditWalkOf(t, cfg, auditLead, map[string]string{"/upcoming": listingOf(row("2026-03-11T06:00:00", "/a.pdf")),
		"/archive": listingOf(row("2026-03-11T06:00:00", "/a2.pdf")), "/p": fmt.Sprintf(pageOf, `{"key":"a","href":"/a.pdf"}`)})
	headers, err := c.Discover(t.Context(), auditWindow)
	if problems := problemsOf(t, err); len(headers) != 1 || len(problems) != 1 {
		t.Fatalf("rows %+v, problems %+v", headers, problems)
	}
	m, err := c.Hydrate(t.Context(), headers[0])
	if problems := problemsOf(t, err); len(m.Artifacts) != 0 || len(problems) != 0 {
		t.Errorf("a key dropped on the rows: artifacts %+v, problems %+v", m.Artifacts, problems)
	}
}

// The page is read as the row's meeting: a start or title it leaves out is
// the row's record's, not the listing row's.
func TestCheckReadsThePageAsTheRowsMeeting(t *testing.T) {
	// The listing row gives the day and title; its record the time and
	// another title. The page gives the day alone.
	const row = `{"title":"Council","key":"k","local_start":"2026-03-11","page":"/p","inline_detail":{"title":"Special","local_start":"2026-03-11T06:00:00","documents":[]}}`
	for name, page := range map[string]string{
		"the day":  `{"version":1,"detail":{"local_start":"2026-03-11","documents":[]}}`,
		"no title": `{"version":1,"detail":{"local_start":"2026-03-11T06:00:00","documents":[]}}`,
	} {
		c, _ := walk(t, town(catalog.Listing{URL: "/list", Body: "Council"}), map[string]string{"/list": listingOf(row), "/p": page})
		headers, err := c.Discover(t.Context(), year2026)
		if err != nil || len(headers) != 1 {
			t.Fatalf("%s: rows %+v, %v", name, headers, err)
		}
		check, err := c.CheckRowPage(t.Context(), headers[0])
		if err != nil || len(check.Problems) != 0 {
			t.Errorf("%s: problems %+v, %v", name, check.Problems, err)
		}
	}
}

// When the row's attachments page was not read, or gave a document the
// meeting dropped, the meeting lacks what it lists for that reason alone.
// The page's document is still added, and the failure or the drop is the one
// problem: the row's claim is not reported wrong.
func TestCheckWhenTheAttachmentsPageFailed(t *testing.T) {
	const row = `{"title":"Council","key":"k","local_start":"2026-03-11T06:00:00","page":"/p",` +
		`"inline_detail":{"location":"Hall","attachments_url":"/files","documents":[{"key":"a","href":"/a.pdf"}]}}`
	const page = `{"version":1,"detail":{"location":"Hall","attachments_url":"/files","documents":[{"key":"a","href":"/a.pdf"},{"key":"b","href":"/b.pdf"}]}}`
	for name, tc := range map[string]struct {
		files     string // the attachments page's parser response; "" for a failed fetch
		scope     string
		detail    string
		retryable bool
	}{
		"not fetched": {"", origin + "/files", "no page at " + origin + "/files", true},
		"a document unusable": {`{"version":1,"attachments":[{"key":"b","href":"javascript:void(0)"}]}`, "k document b",
			`invalid document "b" with href "javascript:void(0)" on ` + origin + `/files; dropped`, false},
	} {
		pages := map[string]string{"/list": listingOf(row), "/p": page}
		if tc.files != "" {
			pages["/files"] = tc.files
		}
		c, _ := auditWalk(t, auditLead, pages)
		headers, err := c.Discover(t.Context(), auditWindow)
		if err != nil || len(headers) != 1 {
			t.Fatalf("%s: rows %+v, %v", name, headers, err)
		}
		m, err := c.Hydrate(t.Context(), headers[0])
		problems := problemsOf(t, err)
		if want := map[string]string{"a": origin + "/a.pdf", "b": origin + "/b.pdf"}; !sameStrings(artifactURLs(m), want) {
			t.Errorf("%s: artifacts %v, want %v", name, artifactURLs(m), want)
		}
		if len(problems) != 1 || problems[0].Scope != tc.scope || problems[0].Retryable != tc.retryable || !strings.Contains(problems[0].Detail, tc.detail) {
			t.Errorf("%s: problems %+v; want one for %s, retryable %t, containing %q", name, problems, tc.scope, tc.retryable, tc.detail)
		}
	}
}

// A document the row gave unusably is reported once, when the row is read;
// its meeting page giving the key usably adds it, and is no difference.
func TestCheckWhenTheRowsDocumentWasDropped(t *testing.T) {
	const row = `{"title":"Council","key":"k","local_start":"2026-03-11T06:00:00","page":"/p",` +
		`"inline_detail":{"location":"Hall","documents":[{"key":"a","href":"javascript:void(0)"}]}}`
	c, _ := auditWalk(t, auditLead, map[string]string{"/list": listingOf(row), "/p": samePage})
	headers, err := c.Discover(t.Context(), auditWindow)
	problems := problemsOf(t, err)
	if len(headers) != 1 || len(problems) != 1 || problems[0].Scope != "k document a" || problems[0].Retryable {
		t.Fatalf("rows %+v, problems %+v", headers, problems)
	}
	m, err := c.Hydrate(t.Context(), headers[0])
	if problems := problemsOf(t, err); len(problems) != 0 || !sameStrings(artifactURLs(m), map[string]string{"a": origin + "/a.pdf"}) {
		t.Errorf("artifacts %v, problems %+v", artifactURLs(m), problems)
	}
}
