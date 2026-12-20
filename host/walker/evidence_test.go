package walker

import (
	"strings"
	"testing"
	"time"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/catalog"
)

// evidenceOf discovers the one meeting of a listing page and returns its
// Evidence.
func evidenceOf(t *testing.T, cfg catalog.Resolved, pages map[string]string) string {
	t.Helper()
	c, _ := walk(t, cfg, pages)
	rows, err := c.Discover(t.Context(), year2026)
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows %+v, %v", rows, err)
	}
	if rows[0].ChangeHint != "" {
		t.Errorf("ChangeHint %q: the walker leaves it empty", rows[0].ChangeHint)
	}
	return rows[0].Evidence
}

// Evidence changes with each thing the row says about the meeting, and with
// nothing else.
func TestEvidence(t *testing.T) {
	one := func(row string) map[string]string { return map[string]string{"/list": listingOf(row)} }
	cfg := town(catalog.Listing{URL: "/list", Body: "Council"})
	const linkedRow = `{"title":"Council","detail":"/m/1","local_start":"2026-12-17T19:00:00","stamp":"Agenda","documents":[{"key":"a","href":"/a.pdf","label":"Agenda"},{"key":"b","href":"/b.pdf"}]}`
	const inlineRow = `{"title":"Council","key":"k","local_start":"2026-12-17","stamp":"Posted","inline_detail":{"location":"Hall","documents":[{"key":"a","href":"a.pdf"}]}}`
	base := evidenceOf(t, cfg, one(linkedRow))
	if !strings.HasPrefix(base, evidenceVersion+":") || len(base) < 40 {
		t.Fatalf("evidence %q", base)
	}
	if again := evidenceOf(t, cfg, one(linkedRow)); again != base {
		t.Errorf("evidence changed between two parses of one page: %q, %q", base, again)
	}
	changed := map[string]string{
		"title":             strings.Replace(linkedRow, `"title":"Council"`, `"title":"Council (revised)"`, 1),
		"start":             strings.Replace(linkedRow, "19:00:00", "18:00:00", 1),
		"a day, not a time": strings.Replace(linkedRow, "2026-12-17T19:00:00", "2026-12-17", 1),
		"body":              strings.Replace(linkedRow, `"title":"Council"`, `"title":"Council","body":"Board"`, 1),
		"stamp":             strings.Replace(linkedRow, `"stamp":"Agenda"`, `"stamp":"Agenda, Minutes"`, 1),
		"no stamp":          strings.Replace(linkedRow, `"stamp":"Agenda",`, ``, 1),
		"a document url":    strings.Replace(linkedRow, "/b.pdf", "/b2.pdf", 1),
		"a document label":  strings.Replace(linkedRow, `"label":"Agenda"`, `"label":"Agenda (revised)"`, 1),
		"a document kind":   strings.Replace(linkedRow, `{"key":"b","href":"/b.pdf"}`, `{"key":"b","href":"/b.pdf","kind":"minutes"}`, 1),
		"a new document":    strings.Replace(linkedRow, `{"key":"b","href":"/b.pdf"}`, `{"key":"b","href":"/b.pdf"},{"key":"c","href":"/c.pdf"}`, 1),
		"a token":           strings.Replace(linkedRow, `{"key":"b","href":"/b.pdf"}`, `{"key":"b","href":"/b.pdf","change_token":"2"}`, 1),
		"a document title":  strings.Replace(linkedRow, `{"key":"b","href":"/b.pdf"}`, `{"key":"b","href":"/b.pdf","title":"Staff report"}`, 1),
		"a content type":    strings.Replace(linkedRow, `{"key":"b","href":"/b.pdf"}`, `{"key":"b","href":"/b.pdf","content_type":"application/pdf"}`, 1),
		"an item":           strings.Replace(linkedRow, `{"key":"b","href":"/b.pdf"}`, `{"key":"b","href":"/b.pdf","item":"7"}`, 1),
		"external":          strings.Replace(linkedRow, `{"key":"b","href":"/b.pdf"}`, `{"key":"b","href":"/b.pdf","external":true}`, 1),
	}
	for name, row := range changed {
		if got := evidenceOf(t, cfg, one(row)); got == base {
			t.Errorf("%s: evidence unchanged", name)
		}
	}
	// One instant: a known midnight is not a day without a time.
	if evidenceOf(t, cfg, one(changed["a day, not a time"])) == evidenceOf(t, cfg, one(strings.Replace(linkedRow, "19:00:00", "00:00:00", 1))) {
		t.Error("a day and a known midnight have one evidence")
	}
	// The order of the documents is not news.
	reordered := strings.Replace(linkedRow, `{"key":"a","href":"/a.pdf","label":"Agenda"},{"key":"b","href":"/b.pdf"}`, `{"key":"b","href":"/b.pdf"},{"key":"a","href":"/a.pdf","label":"Agenda"}`, 1)
	if got := evidenceOf(t, cfg, one(reordered)); got != base {
		t.Error("evidence changed with the order of the documents")
	}

	// The meetings of an inline row without page have no page of their own.
	bare := town(catalog.Listing{URL: "/list", Body: "Council", NoMeetingPage: true})
	inline := evidenceOf(t, bare, one(inlineRow))
	if got := evidenceOf(t, cfg, one(strings.Replace(inlineRow, `"key":"k"`, `"key":"k","page":"/m/1"`, 1))); got == inline {
		t.Error("page: evidence unchanged")
	}
	for name, row := range map[string]string{
		"cancelled":       strings.Replace(inlineRow, `"location":"Hall"`, `"location":"Hall","cancelled":true`, 1),
		"inline document": strings.Replace(inlineRow, `"a.pdf"`, `"a2.pdf"`, 1),
		"location":        strings.Replace(inlineRow, `"location":"Hall"`, `"location":"Annex"`, 1),
		"time text":       strings.Replace(inlineRow, `"location":"Hall"`, `"location":"Hall","time_text":"6 PM"`, 1),
		"source url":      strings.Replace(inlineRow, `"location":"Hall"`, `"location":"Hall","source_url":"m/1"`, 1),
		"attachments url": strings.Replace(inlineRow, `"location":"Hall"`, `"location":"Hall","attachments_url":"m/1/files"`, 1),
		"record title":    strings.Replace(inlineRow, `"location":"Hall"`, `"location":"Hall","title":"Council (revised)"`, 1),
		"record start":    strings.Replace(inlineRow, `"location":"Hall"`, `"location":"Hall","local_start":"2026-12-17T19:00:00"`, 1),
	} {
		if got := evidenceOf(t, bare, one(row)); got == inline {
			t.Errorf("%s: evidence unchanged", name)
		}
	}
	// A relative link that resolves to the same file on another listing page
	// is the same evidence.
	moved := map[string]string{"/list2": listingOf(inlineRow)}
	if got := evidenceOf(t, town(catalog.Listing{URL: "/list2", Body: "Council", NoMeetingPage: true}), moved); got != inline {
		t.Error("evidence changed with the listing page's URL")
	}
	// Links on the row are compared resolved.
	linked := strings.Replace(inlineRow, `"location":"Hall"`, `"location":"Hall","source_url":"m/1","attachments_url":"m/1/files"`, 1)
	absolute := strings.Replace(inlineRow, `"location":"Hall"`, `"location":"Hall","source_url":"/m/1","attachments_url":"/m/1/files"`, 1)
	if evidenceOf(t, town(catalog.Listing{URL: "/sub/list", Body: "Council", NoMeetingPage: true}), map[string]string{"/sub/list": listingOf(linked)}) !=
		evidenceOf(t, town(catalog.Listing{URL: "/sub/list", Body: "Council", NoMeetingPage: true}), map[string]string{"/sub/list": listingOf(strings.Replace(absolute, `"/m/`, `"/sub/m/`, 2))}) {
		t.Error("evidence changed with how a row's own links are written")
	}
	// So is another relative link to the same file.
	nested := map[string]string{"/sub/list": listingOf(strings.Replace(inlineRow, `"a.pdf"`, `"../a.pdf"`, 1))}
	if got := evidenceOf(t, town(catalog.Listing{URL: "/sub/list", Body: "Council", NoMeetingPage: true}), nested); got != inline {
		t.Error("evidence changed with how a link to one file is written")
	}
}

// The merged row's evidence covers both rows' stamps and documents.
func TestEvidenceOfAMergedRow(t *testing.T) {
	cfg := town(catalog.Listing{URL: "/upcoming", Body: "Council"}, catalog.Listing{URL: "/archive", Body: "Council"})
	rows := func(archiveStamp string) map[string]string {
		return map[string]string{
			"/upcoming": listingOf(`{"title":"Council","detail":"/m/1","local_start":"2026-12-17","stamp":"Agenda"}`),
			"/archive":  listingOf(`{"title":"Council","detail":"/m/1","local_start":"2026-12-17","stamp":"` + archiveStamp + `"}`),
		}
	}
	if evidenceOf(t, cfg, rows("Agenda, Minutes")) == evidenceOf(t, cfg, rows("Agenda, Video")) {
		t.Error("the second listing's stamp is not in the evidence")
	}
	if evidenceOf(t, cfg, rows("Agenda")) == evidenceOf(t, cfg, rows("Agenda, Minutes")) {
		t.Error("a stamp both rows share hides the one they do not")
	}
	// The order in which the rows were read is not news.
	stamps := func(upcoming, archive string) map[string]string {
		return map[string]string{
			"/upcoming": listingOf(`{"title":"Council","detail":"/m/1","local_start":"2026-12-17","stamp":"` + upcoming + `"}`),
			"/archive":  listingOf(`{"title":"Council","detail":"/m/1","local_start":"2026-12-17","stamp":"` + archive + `"}`),
		}
	}
	if evidenceOf(t, cfg, stamps("Minutes", "Agenda")) != evidenceOf(t, cfg, stamps("Agenda", "Minutes")) {
		t.Error("evidence changed with the order of two stamps")
	}

	// A document dropped for naming two files is not in the merged row.
	docs := func(upcoming, archive string) map[string]string {
		return map[string]string{
			"/upcoming": listingOf(`{"title":"Council","detail":"/m/1","local_start":"2026-12-17","documents":[` + upcoming + `]}`),
			"/archive":  listingOf(`{"title":"Council","detail":"/m/1","local_start":"2026-12-17","documents":[` + archive + `]}`),
		}
	}
	const a = `{"key":"a","href":"/a.pdf"}`
	c, _ := walk(t, cfg, docs(a+`,{"key":"b","href":"/b.pdf"}`, `{"key":"b","href":"/b2.pdf"}`))
	merged, _ := c.Discover(t.Context(), year2026)
	if len(merged) != 1 || merged[0].Evidence != evidenceOf(t, cfg, docs(a, "")) {
		t.Errorf("the dropped document is in the evidence: %+v", merged)
	}
}

// NoFetch says the read makes no request: an inline row with no attachments
// page and no video feed to read.
func TestNoFetch(t *testing.T) {
	const inline = `{"title":"Council","key":"k","local_start":"2026-03-03T18:00:00","inline_detail":{"local_start":"2026-03-03T18:00:00","documents":[]}}`
	withAttachments := strings.Replace(inline, `"documents":[]`, `"attachments_url":"/files","documents":[]`, 1)
	future := strings.ReplaceAll(inline, "2026-03-03", "2026-03-10")
	plain := town(catalog.Listing{URL: "/list", Body: "Council", NoMeetingPage: true})
	linkedCfg := town(catalog.Listing{URL: "/list", Body: "Council"})
	feedCfg := plain
	feedCfg.GranicusByDate, feedCfg.DocumentHosts = feedURL, []string{"video.example.invalid"}
	now := func() time.Time { return at("2026-03-05T18:00:00Z") }
	for name, tc := range map[string]struct {
		cfg  catalog.Resolved
		row  string
		want bool
	}{
		"inline":                          {plain, inline, true},
		"inline with an attachments page": {plain, withAttachments, false},
		"linked":                          {linkedCfg, linked("/m/1", "2026-03-03"), false},
		"inline, past, with a feed":       {feedCfg, inline, false},
		"inline, future, with a feed":     {feedCfg, future, true},
	} {
		s := &scripted{pages: map[string]string{origin + "/list": listingOf(tc.row)}}
		c, err := New(tc.cfg, s, s, Options{Now: now})
		if err != nil {
			t.Fatal(err)
		}
		rows, err := c.Discover(t.Context(), year2026)
		if err != nil || len(rows) != 1 {
			t.Fatalf("%s: rows %+v, %v", name, rows, err)
		}
		if rows[0].NoFetch != tc.want {
			t.Errorf("%s: NoFetch %t, want %t", name, rows[0].NoFetch, tc.want)
		}
		// The claim holds: a NoFetch read makes no request.
		before := len(s.hits)
		c.fetcher = feed{scripted: s, rss: "<rss><channel></channel></rss>"}
		_, _ = c.Hydrate(t.Context(), rows[0])
		if made := len(s.hits) > before; tc.want && made {
			t.Errorf("%s: NoFetch, but the read requested %v", name, s.hits[before:])
		}
	}
}

// The evidence of one fixed row. Changing this literal, by changing what
// Evidence covers or evidenceVersion, makes every consumer that stored an
// evidence value re-read every meeting once: change it only on purpose.
func TestEvidenceGolden(t *testing.T) {
	const row = `{"title":"Council","key":"k","local_start":"2026-12-17T19:00:00","stamp":"Posted","page":"/m/1",` +
		`"documents":[{"key":"b","href":"b.pdf","label":"Minutes","kind":"minutes"}],` +
		`"inline_detail":{"title":"Council","local_start":"2026-12-17T19:00:00","time_text":"7 PM","location":"Hall",` +
		`"source_url":"m/1","attachments_url":"m/1/files","cancelled":true,"documents":[{"key":"a","href":"a.pdf","title":"Agenda","content_type":"application/pdf","item":"1","change_token":"r2","external":true}]}}`
	got := evidenceOf(t, town(catalog.Listing{URL: "/list", Body: "Council"}), map[string]string{"/list": listingOf(row)})
	if want := "2:31770d65a49eba07db4f20d49332729e68c89e6f51cba72d1413402a02fbd51a"; got != want {
		t.Errorf("evidence %q, want %q", got, want)
	}
}
