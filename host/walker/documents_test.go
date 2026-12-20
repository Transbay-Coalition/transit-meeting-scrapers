package walker

import (
	"strings"
	"testing"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/catalog"
	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/meeting"
)

func artifactURLs(m meeting.Meeting) map[string]string {
	out := map[string]string{}
	for _, a := range m.Artifacts {
		out[a.Key] = a.URL
	}
	return out
}

func sameStrings(got, want map[string]string) bool {
	if len(got) != len(want) {
		return false
	}
	for key, value := range want {
		if got[key] != value {
			return false
		}
	}
	return true
}

// The listing row, the detail page and the attachments page each name
// documents. One key is one document; two different answers for a key drop
// that document only.
func TestDocumentsMergeAcrossPages(t *testing.T) {
	c, _ := walk(t, town(catalog.Listing{URL: "/archive/list", Body: "Council"}), map[string]string{
		"/archive/list": `{"version":1,"listing":{"has_next":false,"meetings":[
			{"title":"Council","detail":"/m/1","local_start":"2026-03-03","documents":[
				{"key":"agenda","href":"files/agenda.pdf","kind":"agenda"},
				{"key":"packet","href":"/files/packet-v1.pdf","kind":"agenda"},
				{"key":"notice","href":"notice.pdf","kind":"other"}]},
			{"title":"Council","detail":"/m/2","local_start":"2026-03-10"}]}}`,
		"/m/1": `{"version":1,"detail":{"attachments_url":"/m/1/files/","documents":[
			{"key":"agenda","href":"/archive/files/agenda.pdf","kind":"agenda"},
			{"key":"packet","href":"/files/packet-v2.pdf","kind":"agenda"},
			{"key":"minutes","href":"minutes.pdf","kind":"minutes"}]}}`,
		"/m/1/files/": `{"version":1,"attachments":[
			{"key":"minutes","href":"/m/minutes.pdf","kind":"prior_minutes"},
			{"key":"packet","href":"/files/packet-v3.pdf","kind":"agenda"},
			{"key":"report","href":"report.pdf","kind":"staff_report"}]}`,
		"/m/2": `{"version":1,"detail":{"documents":[{"key":"agenda","href":"a.pdf","kind":"agenda"}]}}`,
	})
	rows, err := c.Discover(t.Context(), year2026)
	if err != nil || len(rows) != 2 {
		t.Fatalf("rows %+v, %v", rows, err)
	}
	m, err := c.Hydrate(t.Context(), rows[0])
	problems := problemsOf(t, err)
	// Each href resolves against the page it appeared on.
	want := map[string]string{
		"agenda": origin + "/archive/files/agenda.pdf",
		"notice": origin + "/archive/notice.pdf",
		"report": origin + "/m/1/files/report.pdf",
	}
	if got := artifactURLs(m); !sameStrings(got, want) {
		t.Errorf("artifacts %v, want %v", got, want)
	}
	if m.SourceKey != "/m/1" || m.Status != "scheduled" {
		t.Errorf("the meeting must survive its dropped documents: %+v", m.Header)
	}
	if len(problems) != 2 {
		t.Fatalf("problems %+v", problems)
	}
	for i, want := range []struct{ scope, detail string }{
		{"/m/1 document packet", "packet-v1.pdf"},
		{"/m/1 document minutes", "prior_minutes"},
	} {
		p := problems[i]
		if p.Scope != want.scope || !strings.Contains(p.Detail, want.detail) || !strings.Contains(p.Detail, "dropped") || p.Retryable {
			t.Errorf("problem %d: %+v, want scope %q mentioning %q, not retryable", i, p, want.scope, want.detail)
		}
	}

	// A row without documents hydrates from its detail page alone.
	m, err = c.Hydrate(t.Context(), rows[1])
	if err != nil || !sameStrings(artifactURLs(m), map[string]string{"agenda": origin + "/m/a.pdf"}) {
		t.Errorf("second meeting %v, %v", artifactURLs(m), err)
	}
}

// One page naming a key twice is the same conflict.
func TestDocumentKeyConflictOnOnePage(t *testing.T) {
	c, _ := walk(t, town(catalog.Listing{URL: "/list", Body: "Council"}), map[string]string{
		"/list": `{"version":1,"listing":{"has_next":false,"meetings":[{"title":"Council","detail":"/m/1"}]}}`,
		"/m/1": `{"version":1,"detail":{"documents":[
			{"key":"a","href":"/a.pdf"},{"key":"a","href":"/a.pdf"},{"key":"b","href":"/b1.pdf"},{"key":"b","href":"/b2.pdf"}]}}`,
	})
	rows, _ := c.Discover(t.Context(), meeting.Window{})
	m, err := c.Hydrate(t.Context(), rows[0])
	problems := problemsOf(t, err)
	if !sameStrings(artifactURLs(m), map[string]string{"a": origin + "/a.pdf"}) || len(problems) != 1 || problems[0].Scope != "/m/1 document b" {
		t.Errorf("artifacts %v, problems %+v", artifactURLs(m), problems)
	}
}

// Rows of one meeting on two listings union their documents by key. A key
// with two URLs drops that document, and only that one, with a problem that
// retrying cannot heal. The meeting is kept, and its own page cannot bring
// the dropped document back.
func TestRowDocumentsOnTwoListings(t *testing.T) {
	for name, tc := range map[string]struct {
		archive  string
		want     map[string]string
		problems []string
	}{
		"union": {`{"key":"a","href":"/a.pdf"},{"key":"c","href":"c.pdf"}`,
			map[string]string{"a": origin + "/a.pdf", "b": origin + "/b.pdf", "c": origin + "/archive/c.pdf", "d": origin + "/d.pdf"}, nil},
		"same file twice": {`{"key":"a","href":"https://example.invalid/a.pdf"}`,
			map[string]string{"a": origin + "/a.pdf", "b": origin + "/b.pdf", "d": origin + "/d.pdf"}, nil},
		"one key, two files": {`{"key":"b","href":"/b2.pdf"}`,
			map[string]string{"a": origin + "/a.pdf", "d": origin + "/d.pdf"}, []string{"/m/1 document b"}},
		"one key, two kinds": {`{"key":"b","href":"/b.pdf","kind":"minutes"}`,
			map[string]string{"a": origin + "/a.pdf", "d": origin + "/d.pdf"}, []string{"/m/1 document b"}},
	} {
		c, _ := walk(t, town(catalog.Listing{URL: "/upcoming/list", Body: "Council"}, catalog.Listing{URL: "/archive/list", Body: "Council"}), map[string]string{
			"/upcoming/list": listingOf(`{"title":"Council","detail":"/m/1","local_start":"2026-12-17","documents":[{"key":"a","href":"/a.pdf"},{"key":"b","href":"/b.pdf"}]}`),
			"/archive/list":  listingOf(`{"title":"Council","detail":"/m/1","local_start":"2026-12-17T19:00:00","documents":[` + tc.archive + `]}`),
			"/m/1":           `{"version":1,"detail":{"documents":[{"key":"b","href":"/b.pdf"},{"key":"d","href":"/d.pdf"}]}}`,
		})
		rows, err := c.Discover(t.Context(), year2026)
		problems := problemsOf(t, err)
		if len(rows) != 1 || rows[0].StartUTC.In(c.loc).Hour() != 19 {
			t.Fatalf("%s: rows %+v, %v", name, rows, err)
		}
		var scopes []string
		for _, p := range problems {
			scopes = append(scopes, p.Scope)
			if p.Retryable || !strings.Contains(p.Detail, "/b.pdf") || !strings.Contains(p.Detail, "dropped") {
				t.Errorf("%s: problem %+v", name, p)
			}
		}
		if strings.Join(scopes, ",") != strings.Join(tc.problems, ",") {
			t.Errorf("%s: problems %v, want %v", name, scopes, tc.problems)
		}
		m, err := c.Hydrate(t.Context(), rows[0])
		if err != nil || !sameStrings(artifactURLs(m), tc.want) {
			t.Errorf("%s: artifacts %v, %v; want %v", name, artifactURLs(m), err, tc.want)
		}
	}
}

// Inline rows on two listings union their documents too, each href resolved
// against the listing it was on, whichever row is kept.
func TestInlineRowDocumentsOnTwoListings(t *testing.T) {
	row := func(start, docs string) string {
		return `{"title":"Council","key":"k","local_start":"` + start + `","inline_detail":{"documents":[` + docs + `]}}`
	}
	for name, archiveStart := range map[string]string{
		"first row kept":  "2026-12-17",
		"second row kept": "2026-12-17T18:00:00", // the row with the time is kept
	} {
		c, s := walk(t, town(catalog.Listing{URL: "/upcoming/list", Body: "Council", NoMeetingPage: true}, catalog.Listing{URL: "/archive/list", Body: "Council", NoMeetingPage: true}), map[string]string{
			"/upcoming/list": listingOf(row("2026-12-17", `{"key":"a","href":"a.pdf"}`)),
			"/archive/list":  listingOf(row(archiveStart, `{"key":"a","href":"/upcoming/a.pdf"},{"key":"c","href":"c.pdf"}`)),
		})
		rows, err := c.Discover(t.Context(), year2026)
		if err != nil || len(rows) != 1 {
			t.Fatalf("%s: rows %+v, %v", name, rows, err)
		}
		m, err := c.Hydrate(t.Context(), rows[0])
		want := map[string]string{"a": origin + "/upcoming/a.pdf", "c": origin + "/archive/c.pdf"}
		if err != nil || !sameStrings(artifactURLs(m), want) || len(s.hits) != 2 {
			t.Errorf("%s: artifacts %v, requests %v, %v; want %v", name, artifactURLs(m), s.hits, err, want)
		}
	}
}

// An inline row's own documents and its inline_detail's are one page's
// documents.
func TestInlineRowDocuments(t *testing.T) {
	c, s := walk(t, town(catalog.Listing{URL: "/archive/list", Body: "Council", NoMeetingPage: true}), map[string]string{
		"/archive/list": `{"version":1,"listing":{"has_next":false,"meetings":[
			{"title":"Council","key":"2026-03-03","documents":[{"key":"agenda","href":"agenda.pdf"},{"key":"video","href":"https://video.invalid/1","external":true}],
			 "inline_detail":{"documents":[{"key":"agenda","href":"/archive/agenda.pdf"},{"key":"minutes","href":"minutes.pdf"}]}}]}}`,
	})
	rows, err := c.Discover(t.Context(), meeting.Window{})
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows %+v, %v", rows, err)
	}
	m, err := c.Hydrate(t.Context(), rows[0])
	want := map[string]string{"agenda": origin + "/archive/agenda.pdf", "video": "https://video.invalid/1", "minutes": origin + "/archive/minutes.pdf"}
	if err != nil || !sameStrings(artifactURLs(m), want) || len(s.hits) != 1 {
		t.Errorf("artifacts %v, requests %v, %v", artifactURLs(m), s.hits, err)
	}
	if !strings.Contains(string(m.Raw), "video") {
		t.Errorf("the stored row lost a document: %s", m.Raw)
	}
}

// A document that cannot be recorded at all is dropped with a problem that
// names it and that retrying cannot heal, on whichever page it is. The
// meeting and the page's other documents are kept.
func TestUnusableDocumentCostsOnlyItself(t *testing.T) {
	const good = `{"key":"g","href":"/g.pdf"}`
	for _, tc := range []struct{ doc, scope string }{
		{`{"key":"a","href":"/a","kind":"made_up"}`, "document a"},
		{`{"key":"a","href":"javascript:void(0)"}`, "document a"},
		{`{"key":" ","href":"/a"}`, `document with href "/a"`},
		{`{"key":"a","href":"https://user@example.invalid/a"}`, "document a"},
	} {
		for where, pages := range map[string]map[string]string{
			"a detail page": {
				"/list": listingOf(`{"title":"Council","detail":"/m/1","local_start":"2026-03-03"}`),
				"/m/1":  `{"version":1,"detail":{"documents":[` + tc.doc + `,` + good + `]}}`,
			},
			"a linked listing row": {
				"/list": listingOf(`{"title":"Council","detail":"/m/1","local_start":"2026-03-03","documents":[` + tc.doc + `,` + good + `]}`),
				"/m/1":  `{"version":1,"detail":{"documents":[]}}`,
			},
			"an attachments page": {
				"/list":      listingOf(`{"title":"Council","detail":"/m/1","local_start":"2026-03-03"}`),
				"/m/1":       `{"version":1,"detail":{"attachments_url":"/m/1/files","documents":[]}}`,
				"/m/1/files": `{"version":1,"attachments":[` + tc.doc + `,` + good + `]}`,
			},
			"a complete row": {
				"/list": listingOf(`{"title":"Council","key":"/m/1","local_start":"2026-03-03","inline_detail":{"documents":[` + tc.doc + `,` + good + `]}}`),
			},
		} {
			cfg := town(catalog.Listing{URL: "/list", Body: "Council", NoMeetingPage: where == "a complete row"})
			c, _ := walk(t, cfg, pages)
			rows, err := c.Discover(t.Context(), year2026)
			problems := problemsOf(t, err)
			if len(rows) != 1 {
				t.Fatalf("%s on %s: rows %+v, %v", tc.doc, where, rows, err)
			}
			m, err := c.Hydrate(t.Context(), rows[0])
			problems = append(problems, problemsOf(t, err)...)
			if !sameStrings(artifactURLs(m), map[string]string{"g": origin + "/g.pdf"}) {
				t.Errorf("%s on %s: artifacts %v", tc.doc, where, artifactURLs(m))
			}
			if len(problems) != 1 || problems[0].Scope != "/m/1 "+tc.scope || problems[0].Retryable || !strings.Contains(problems[0].Detail, "dropped") {
				t.Errorf("%s on %s: problems %+v; want one for %q, not retryable", tc.doc, where, problems, tc.scope)
			}
		}
	}
}

// A listing row's unusable document is reported only while the meeting is
// in the window, as any of the row's problems is; another page that gives
// the key with a usable document supplies it.
func TestUnusableRowDocumentOutsideTheWindow(t *testing.T) {
	c, _ := walk(t, town(catalog.Listing{URL: "/list", Body: "Council"}), map[string]string{
		"/list": listingOf(`{"title":"Council","detail":"/m/1","local_start":"2026-03-03","documents":[{"key":"a","href":"javascript:void(0)"}]}`,
			`{"title":"Council","detail":"/m/0","local_start":"2025-03-03","documents":[{"key":"a","href":"javascript:void(0)"}]}`),
		"/m/1": `{"version":1,"detail":{"documents":[{"key":"a","href":"/a.pdf"}]}}`,
	})
	rows, err := c.Discover(t.Context(), year2026)
	problems := problemsOf(t, err)
	if len(rows) != 1 || len(problems) != 1 || problems[0].Scope != "/m/1 document a" {
		t.Fatalf("rows %+v, problems %+v", rows, problems)
	}
	m, err := c.Hydrate(t.Context(), rows[0])
	if err != nil || !sameStrings(artifactURLs(m), map[string]string{"a": origin + "/a.pdf"}) {
		t.Errorf("artifacts %v, %v", artifactURLs(m), err)
	}
}

// Only base_url's host and document_hosts may serve a document the host
// downloads. Anything else is recorded only if the scraper marks it external.
func TestDocumentHosts(t *testing.T) {
	cfg := town(catalog.Listing{URL: "/list", Body: "Council"})
	cfg.DocumentHosts = []string{"files.example.invalid"}
	c, _ := walk(t, cfg, map[string]string{
		"/list": `{"version":1,"listing":{"has_next":false,"meetings":[{"title":"Council","detail":"/m/1",
			"documents":[{"key":"row-elsewhere","href":"https://cdn.invalid/row.pdf"}]}]}}`,
		"/m/1": `{"version":1,"detail":{"documents":[
			{"key":"base","href":"/a.pdf"},
			{"key":"base-http","href":"http://example.invalid/a.pdf"},
			{"key":"listed","href":"HTTPS://FILES.EXAMPLE.INVALID/b.pdf"},
			{"key":"elsewhere","href":"https://cdn.invalid/c.pdf"},
			{"key":"subdomain","href":"https://www.example.invalid/d.pdf"},
			{"key":"port","href":"https://example.invalid:8443/e.pdf"},
			{"key":"linked","href":"https://cdn.invalid/f.mp3","external":true},
			{"key":"video","href":"https://video.invalid/watch?v=1","kind":"video"}]}}`,
	})
	rows, _ := c.Discover(t.Context(), meeting.Window{})
	m, err := c.Hydrate(t.Context(), rows[0])
	problems := problemsOf(t, err)
	want := map[string]string{
		"base": origin + "/a.pdf", "base-http": "http://example.invalid/a.pdf", "listed": "https://FILES.EXAMPLE.INVALID/b.pdf",
		"linked": "https://cdn.invalid/f.mp3", "video": "https://video.invalid/watch?v=1",
	}
	if got := artifactURLs(m); !sameStrings(got, want) {
		t.Errorf("artifacts %v, want %v", got, want)
	}
	var scopes []string
	for _, p := range problems {
		scopes = append(scopes, p.Scope)
		// Retrying cannot list a host.
		if !strings.Contains(p.Detail, "document_hosts") || p.Retryable {
			t.Errorf("problem %+v", p)
		}
	}
	if got, want := strings.Join(scopes, ", "), "/m/1 document row-elsewhere, /m/1 document elsewhere, /m/1 document subdomain, /m/1 document port"; got != want {
		t.Errorf("dropped %s, want %s", got, want)
	}
}

// A meeting on two listings keeps the unusable row documents of both rows,
// whichever row is kept, each reported with the listing it was on. The
// archive row gives a time, so it is the row kept.
func TestUnusableRowDocumentOnTwoListings(t *testing.T) {
	const bad = `{"key":"a","href":"javascript:void(0)"}`
	for name, tc := range map[string]struct {
		upcoming, archive string
		on                []string // the listings the problems name
	}{
		"on the row kept":     {`[]`, `[` + bad + `]`, []string{"archive"}},
		"on the row not kept": {`[` + bad + `]`, `[]`, []string{"upcoming"}},
		"on both":             {`[` + bad + `]`, `[` + bad + `]`, []string{"upcoming", "archive"}},
	} {
		c, _ := walk(t, town(catalog.Listing{URL: "/upcoming/list", Body: "Council"}, catalog.Listing{URL: "/archive/list", Body: "Council"}), map[string]string{
			"/upcoming/list": listingOf(`{"title":"Council","detail":"/m/1","local_start":"2026-12-17","documents":` + tc.upcoming + `}`),
			"/archive/list":  listingOf(`{"title":"Council","detail":"/m/1","local_start":"2026-12-17T19:00:00","documents":` + tc.archive + `}`),
		})
		rows, err := c.Discover(t.Context(), year2026)
		problems := problemsOf(t, err)
		if len(rows) != 1 || len(problems) != len(tc.on) {
			t.Errorf("%s: rows %+v, problems %+v", name, rows, problems)
			continue
		}
		for i, p := range problems {
			if p.Scope != "/m/1 document a" || p.Retryable || !strings.Contains(p.Detail, origin+"/"+tc.on[i]+"/list") {
				t.Errorf("%s: problem %+v, want one for the row on %s", name, p, tc.on[i])
			}
		}
	}
}

// A complete row's unusable document is dropped before the meeting's rows
// are merged, so it is not a second answer for its key: another listing's
// row gives the document.
func TestUnusableCompleteRowDocumentOnTwoListings(t *testing.T) {
	row := func(doc string) string {
		return `{"title":"Council","key":"k","local_start":"2026-12-17","inline_detail":{"documents":[` + doc + `]}}`
	}
	c, _ := walk(t, town(catalog.Listing{URL: "/upcoming/list", Body: "Council", NoMeetingPage: true}, catalog.Listing{URL: "/archive/list", Body: "Council", NoMeetingPage: true}), map[string]string{
		"/upcoming/list": listingOf(row(`{"key":"a","href":"javascript:void(0)"}`)),
		"/archive/list":  listingOf(row(`{"key":"a","href":"/a.pdf"}`)),
	})
	rows, err := c.Discover(t.Context(), year2026)
	problems := problemsOf(t, err)
	if len(rows) != 1 || len(problems) != 1 || problems[0].Scope != "k document a" || !strings.Contains(problems[0].Detail, "invalid document") {
		t.Fatalf("rows %+v, problems %+v", rows, problems)
	}
	m, err := c.Hydrate(t.Context(), rows[0])
	if err != nil || !sameStrings(artifactURLs(m), map[string]string{"a": origin + "/a.pdf"}) {
		t.Errorf("artifacts %v, %v", artifactURLs(m), err)
	}
}
