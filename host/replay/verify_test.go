package replay

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/catalog"
	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/meeting"
	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/runner"
	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/walker"
)

type testLog struct{ t *testing.T }

func (l testLog) Write(p []byte) (int, error) {
	if line := strings.TrimSpace(string(p)); line != "" {
		l.t.Log(line)
	}
	return len(p), nil
}

// Every source in the repository that runs on a contributed scraper replays
// against its own expectations.
func TestSources(t *testing.T) {
	root := repoRoot(t)
	c, err := catalog.Load(os.DirFS(root))
	if err != nil {
		t.Fatal(err)
	}
	run := runner.Local{Root: root, Python: python(t), BinDir: t.TempDir()}
	replayed := 0
	for _, id := range c.SourceIDs() {
		cfg, err := c.Resolve(id)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Native {
			continue
		}
		if cfg.Runtime == catalog.Go {
			if err := runner.Build(t.Context(), root, run.BinDir, cfg.Scraper); err != nil {
				t.Fatal(err)
			}
		}
		replayed++
		t.Run(id, func(t *testing.T) {
			dir := filepath.Join(root, "sources", id)
			if cfg.Mode == catalog.ModeDirected {
				if _, err := VerifyDirected(t.Context(), cfg, dir, run); err != nil {
					t.Fatal(err)
				}
				return
			}
			report := Verify(t.Context(), Options{Source: cfg, Dir: dir, Runner: run, Log: testLog{t}})
			for _, failure := range report.Failures {
				t.Error(failure)
			}
			if report.Err() == nil && report.Meetings == 0 && report.Records == 0 {
				t.Error("replay checked no meeting")
			}
		})
	}
	if replayed == 0 {
		t.Fatal("no source to replay under sources/")
	}
}

const townScraper = `base_url: https://example.invalid
format: json
listings:
  - url: /list?page={page}
    body: Council
    newest_first: true
classify_by_label: true
minutes: current
`

const townParser = `
from emb import Document, Listing, Meeting, StructureError

def listing(page):
    if not isinstance(page, dict):
        raise StructureError("Expected an object")
    return Listing([Meeting(title=row["title"], start=row["start"], detail=row["path"]) for row in page["rows"]],
                   has_next=page["more"])

def detail(page):
    if "files" not in page:
        raise StructureError("Missing files")
    return Meeting(documents=[Document(name, f"/files/{name}.pdf", label) for name, label in page["files"]],
                   location=page.get("where", ""))
`

// town writes a source that replays cleanly and returns the options to
// verify it and its directory, so a test can break one thing.
func town(t *testing.T) (Options, string) {
	t.Helper()
	root, cfg, run := synthetic(t, "America/Los_Angeles", townScraper, townParser)
	dir := filepath.Join(root, "sources", "test")
	write(t, dir, map[string]string{
		"inventory.yaml": "pages:\n  /list?page=0: p0.json\n  /list?page=1: p1.json\n  /meeting/2: m2.json\n",
		"fixtures.yaml": `from: 2026-01-01
now: 2026-01-01
meetings: 2
requests: {listings: 2, per_meeting: 1}
pagination:
  p0.json: {has_next: true}
  p1.json: {has_next: false}
headers:
  /meeting/1: {title: First, body: Council, start: 2026-02-03T18:00:00-08:00}
details:
  /meeting/2:
    title: Second
    status: scheduled
    location_contains: Hall
    documents: 2
    external: 0
    artifacts:
      agenda: {kind: agenda, url: /files/agenda.pdf}
      minutes: {kind: minutes}
reject:
  listing: [bad.json]
  detail: [bad.json]
accept:
  listing:
    - {file: empty.json, meetings: 0}
    - {file: p1.json, meetings: 1}
`,
		"fixtures/empty.json": `{"rows": [], "more": false}`,
		"fixtures/p0.json":    `{"rows": [{"title": "Second", "start": "2026-03-03T18:00:00", "path": "/meeting/2"}], "more": true}`,
		"fixtures/p1.json":    `{"rows": [{"title": "First", "start": "2026-02-03T18:00:00", "path": "/meeting/1"}], "more": false}`,
		"fixtures/m2.json":    `{"files": [["agenda", "Agenda"], ["minutes", "Minutes"]], "where": "Town Hall"}`,
		"fixtures/bad.json":   `[]`,
	})
	return Options{Source: cfg, Dir: dir, Runner: run}, dir
}

func TestVerifyPasses(t *testing.T) {
	opts, _ := town(t)
	var log strings.Builder
	opts.Log = &log
	report := Verify(t.Context(), opts)
	if err := report.Err(); err != nil {
		t.Fatal(err)
	}
	want := Report{Source: "test", Meetings: 2, Records: 1, Rejected: 2, Accepted: 2}
	if report.Meetings != want.Meetings || report.Records != want.Records || report.Inline != 0 || report.Rejected != want.Rejected || report.Accepted != want.Accepted {
		t.Errorf("report %+v, want %+v", report, want)
	}
	if !strings.Contains(log.String(), "2 meetings · 1 records verified") || !strings.Contains(log.String(), "agenda") {
		t.Errorf("log lacks the summary or the checked documents:\n%s", log.String())
	}
}

// override answers one page for the parser and passes the rest through.
type override struct {
	walker.Runner
	url, response string
}

func (o override) Run(ctx context.Context, scraper string, request []byte) ([]byte, error) {
	var req struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(request, &req); err != nil {
		return nil, err
	}
	if req.URL == o.url {
		return []byte(o.response), nil
	}
	return o.Runner.Run(ctx, scraper, request)
}

// unreadableRow makes the first listing page report its second row as a
// problem while keeping the row the expectations rely on.
func unreadableRow(o *Options) {
	o.Runner = override{o.Runner, "https://example.invalid/list?page=0", `{"version":1,"listing":{"has_next":true,
		"meetings":[{"title":"Second","local_start":"2026-03-03T18:00:00","detail":"/meeting/2"}],
		"problems":[{"row":2,"detail":"Missing a[href]"}]}}`}
}

func TestVerifyExpectedProblems(t *testing.T) {
	opts, dir := town(t)
	unreadableRow(&opts)
	path := filepath.Join(dir, "fixtures.yaml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, "problems:\n  - {scope: '/list?page=0 row 2', detail: Missing}\n"...)
	if err := os.WriteFile(path, data, 0644); err != nil {
		t.Fatal(err)
	}
	var log strings.Builder
	opts.Log = &log
	report := Verify(t.Context(), opts)
	if err := report.Err(); err != nil {
		t.Fatal(err)
	}
	want := meeting.Problem{Scope: "https://example.invalid/list?page=0 row 2", Detail: "Missing a[href]", Retryable: true}
	if len(report.Problems) != 1 || report.Problems[0] != want {
		t.Errorf("report.Problems %+v, want %+v", report.Problems, want)
	}
	if !strings.Contains(log.String(), "problem: https://example.invalid/list?page=0 row 2: Missing a[href]") {
		t.Errorf("log lacks the problem:\n%s", log.String())
	}
}

// Each case breaks the passing source in one way. A replay that still
// passed would mean the check it names no longer runs.
func TestVerifyReportsFailures(t *testing.T) {
	edit := func(name, old, new string) func(*testing.T, *Options, string) {
		return func(t *testing.T, _ *Options, dir string) {
			t.Helper()
			path := filepath.Join(dir, name)
			data, err := os.ReadFile(path)
			if err != nil || !strings.Contains(string(data), old) {
				t.Fatalf("cannot edit %s: %q not found (%v)", name, old, err)
			}
			if err := os.WriteFile(path, []byte(strings.Replace(string(data), old, new, 1)), 0644); err != nil {
				t.Fatal(err)
			}
		}
	}
	const expectations, inventory = "fixtures.yaml", "inventory.yaml"
	for _, tc := range []struct {
		name, failure string
		change        func(*testing.T, *Options, string)
	}{
		{"meeting count", "meetings: got 2, want 3", edit(expectations, "meetings: 2", "meetings: 3")},
		{"more listing pages than pinned", "Discover fetched 2 listing pages; requests.listings pins 1", edit(expectations, "listings: 2", "listings: 1")},
		{"fewer listing pages than pinned", "Discover fetched 2 listing pages; requests.listings pins 50", edit(expectations, "listings: 2", "listings: 50")},
		{"more requests per meeting than pinned", "the costliest meeting read had 1 follow-up uses; requests.per_meeting pins 0", edit(expectations, "per_meeting: 1", "per_meeting: 0")},
		{"fewer requests per meeting than pinned", "the costliest meeting read had 1 follow-up uses; requests.per_meeting pins 50", edit(expectations, "per_meeting: 1", "per_meeting: 50")},
		{"pagination flag", "p0.json has_next: got true, want false", edit(expectations, "p0.json: {has_next: true}", "p0.json: {has_next: false}")},
		{"listing never walked", `listing "m2.json" not replayed`, edit(expectations, "p1.json: {has_next: false}", "m2.json: {has_next: false}")},
		{"header title", `title: got "First", want "Frist"`, edit(expectations, "title: First", "title: Frist")},
		{"header start", "/meeting/1 start", edit(expectations, "2026-02-03T18:00:00-08:00", "2026-02-03T19:00:00-08:00")},
		{"header missing", "headers: missing /meeting/9", edit(expectations, "/meeting/1:", "/meeting/9:")},
		{"detail without a saved page", `details: missing "/meeting/1"`, edit(expectations, "  /meeting/2:", "  /meeting/1:")},
		{"detail status", `status: got "scheduled", want "cancelled"`, edit(expectations, "status: scheduled", "status: cancelled")},
		{"detail location", `missing "Library"`, edit(expectations, "Hall", "Library")},
		{"document count", "documents: got 2, want 3", edit(expectations, "documents: 2", "documents: 3")},
		{"external count", "external: got 0, want 1", edit(expectations, "external: 0", "external: 1")},
		{"artifact kind", `kind: got "minutes", want "prior_minutes"`, edit(expectations, "{kind: minutes}", "{kind: prior_minutes}")},
		{"artifact url", "artifact agenda url", edit(expectations, "/files/agenda.pdf", "/files/packet.pdf")},
		{"artifact missing", `missing artifact "video"`, edit(expectations, "minutes: {kind: minutes}", "video: {kind: video}")},
		{"page not in the inventory", "unexpected GET https://example.invalid/list?page=1", edit(inventory, "  /list?page=1: p1.json\n", "")},
		{"saved page never requested", "/meeting/7: got 0 requests, want at least 1", edit(inventory, "/meeting/2: m2.json", "/meeting/2: m2.json\n  /meeting/7: m2.json")},
		{"inventory names a missing file", "no such file", edit(inventory, "p1.json", "p9.json")},
		{"negative example that parses", "should report missing structure", edit(expectations, "listing: [bad.json]", "listing: [p1.json]")},
		// A parser that crashes on the page has not recognized missing structure.
		{"negative example that crashes the parser", "crash.json should report missing structure", func(t *testing.T, o *Options, dir string) {
			write(t, dir, map[string]string{"fixtures/crash.json": `{"more": false}`})
			edit(expectations, "listing: [bad.json]", "listing: [crash.json]")(t, o, dir)
		}},
		{"negative example that is missing", "no such file", edit(expectations, "detail: [bad.json]", "detail: [absent.json]")},
		{"accepted page with another meeting count", "accept listing/p1.json meetings: got 1, want 2", edit(expectations, "{file: p1.json, meetings: 1}", "{file: p1.json, meetings: 2}")},
		{"accepted page without the problems stated", "accept listing/p1.json problems: got 0, want 1", edit(expectations, "{file: p1.json, meetings: 1}", "{file: p1.json, meetings: 1, problems: 1}")},
		{"accepted page the parser refuses", "accept listing/bad.json", edit(expectations, "{file: empty.json, meetings: 0}", "{file: bad.json, meetings: 0}")},
		{"accepted page that is missing", "no such file", edit(expectations, "{file: empty.json, meetings: 0}", "{file: absent.json, meetings: 0}")},
		{"accept under an unknown listing parser", `unknown listing parser "search"`, edit(expectations, "accept:\n  listing:", "accept:\n  search:")},
		{"unknown expectation key", "field statsu not found", edit(expectations, "status: scheduled", "statsu: scheduled")},
		{"parser crash", "exit status 1", edit(filepath.Join("..", "..", "scrapers", "test", "parser.py"), `row["title"]`, `row["titel"]`)},
		{"parser output differs between runs", "changed on repeat", edit(filepath.Join("..", "..", "scrapers", "test", "parser.py"),
			`location=page.get("where", "")`, `location=str(__import__("os").getpid())`)},
		// The walker treats the video feed as optional and carries on without
		// it, so only the transport can report that the request was made.
		{"optional request without a saved page", "unexpected GET https://video.example.invalid/rss", func(t *testing.T, o *Options, dir string) {
			o.Source.GranicusByDate = "https://video.example.invalid/rss"
			o.Source.DocumentHosts = []string{"video.example.invalid"}
			edit(expectations, "now: 2026-01-01", "now: 2026-12-01")(t, o, dir)
			edit(filepath.Join("..", "..", "scrapers", "test", "parser.py"), `location=page.get("where", "")`,
				`location=page.get("where", ""), start="2026-03-03T18:00:00"`)(t, o, dir)
		}},
		{"unexpected problem", "unexpected problem https://example.invalid/list?page=0 row 2: Missing a[href]", func(_ *testing.T, o *Options, _ string) { unreadableRow(o) }},
		{"expected problem not reported", `expected scope "row 2" detail "", not reported`, edit(expectations, "reject:", "problems: [{scope: row 2}]\nreject:")},
		{"problem with the wrong detail", "unexpected problem", func(t *testing.T, o *Options, dir string) {
			unreadableRow(o)
			edit(expectations, "reject:", "problems: [{scope: row 2, detail: Missing time}]\nreject:")(t, o, dir)
		}},
		{"problem with the wrong scope", "unexpected problem", func(t *testing.T, o *Options, dir string) {
			unreadableRow(o)
			edit(expectations, "reject:", "problems: [{scope: row 3, detail: Missing}]\nreject:")(t, o, dir)
		}},
		// A problem found while reading one meeting counts like a listing's.
		{"unexpected document problem", "unexpected problem /meeting/2 document map: https://elsewhere.invalid/map.pdf is not on base_url's host", func(_ *testing.T, o *Options, _ string) {
			o.Runner = override{o.Runner, "https://example.invalid/meeting/2", `{"version":1,"detail":{"location":"Town Hall","documents":[
				{"key":"map","href":"https://elsewhere.invalid/map.pdf"}]}}`}
		}},
		// A row's stamp shows only in its evidence.
		{"row evidence differs between runs", "/meeting/2: evidence changed on repeat", edit(filepath.Join("..", "..", "scrapers", "test", "parser.py"),
			`detail=row["path"])`, `detail=row["path"], stamp=str(__import__("os").getpid()))`)},
		// The listing row and the meeting's own page name one key for two files.
		{"row and detail name two files for one key", "unexpected problem /meeting/2 document agenda", func(_ *testing.T, o *Options, _ string) {
			o.Runner = override{o.Runner, "https://example.invalid/list?page=0", `{"version":1,"listing":{"has_next":true,
				"meetings":[{"title":"Second","local_start":"2026-03-03T18:00:00","detail":"/meeting/2","documents":[{"key":"agenda","href":"/files/agenda-v2.pdf"}]}]}}`}
		}},
		{"problem without a scope", "needs a scope", edit(expectations, "reject:", "problems: [{detail: Missing}]\nreject:")},
		{"no expectations", "fixtures.yaml", func(t *testing.T, _ *Options, dir string) { os.Remove(filepath.Join(dir, expectations)) }},
		{"no inventory", "inventory.yaml", func(t *testing.T, _ *Options, dir string) { os.Remove(filepath.Join(dir, inventory)) }},
		{"no runner", "needs a runner", func(_ *testing.T, o *Options, _ string) { o.Runner = nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			opts, dir := town(t)
			tc.change(t, &opts, dir)
			report := Verify(t.Context(), opts)
			if err := report.Err(); err == nil || !strings.Contains(err.Error(), tc.failure) {
				t.Errorf("want a failure mentioning %q, got %v", tc.failure, err)
			}
		})
	}
}

// A listing with {from} and {to} replays against the days of the fixture
// window, whatever day the test runs on. The window is in the future, where
// the wall clock plus any forward limit would ask for an earlier day.
func TestVerifyWindowListing(t *testing.T) {
	root, cfg, run := synthetic(t, "America/Los_Angeles", `base_url: https://example.invalid
format: json
listings:
  - url: /search?from={from}&to={to}
    date_format: MM/DD/YYYY
    body: Council
`, `
from emb import Listing, Meeting

def listing(page):
    return Listing([Meeting(title=row["title"], start=row["start"], detail=row["path"]) for row in page])
`)
	dir := filepath.Join(root, "sources", "test")
	// 05:00 UTC on March 2 is still March 1 in Los Angeles, and 06:30 UTC on
	// March 27 is still March 26.
	const window = "from: 2099-03-02T05:00:00Z\nto: 2099-03-27T06:30:00Z\nnow: 2099-03-02T05:00:00Z\nrequests: {listings: 1, per_meeting: 0}\n"
	files := map[string]string{
		"inventory.yaml":     "pages:\n  /search?from=03%2F01%2F2099&to=03%2F26%2F2099: list.json\n",
		"fixtures.yaml":      window + "meetings: 1\n",
		"fixtures/list.json": `[{"title": "Council", "start": "2099-03-10T18:00:00", "path": "/meeting/1"}]`,
	}
	write(t, dir, files)
	opts := Options{Source: cfg, Dir: dir, Runner: run}
	if err := Verify(t.Context(), opts).Err(); err != nil {
		t.Fatal(err)
	}

	// Without an end there is no day to ask up to.
	write(t, dir, map[string]string{"fixtures.yaml": "from: 2099-03-02T05:00:00Z\nnow: 2099-03-02T05:00:00Z\nmeetings: 1\nrequests: {listings: 1, per_meeting: 0}\n"})
	if err := Verify(t.Context(), opts).Err(); err == nil || !strings.Contains(err.Error(), "needs 'to'") {
		t.Errorf("replay of a {to} listing without 'to': %v", err)
	}
	// The saved page is for the days the window rounds out to, not the UTC days.
	write(t, dir, map[string]string{
		"fixtures.yaml":  files["fixtures.yaml"],
		"inventory.yaml": "pages:\n  /search?from=03%2F02%2F2099&to=03%2F27%2F2099: list.json\n",
	})
	if err := Verify(t.Context(), opts).Err(); err == nil || !strings.Contains(err.Error(), "unexpected GET https://example.invalid/search?from=03%2F01%2F2099&to=03%2F26%2F2099") {
		t.Errorf("replay against the wrong days: %v", err)
	}
}

// A listing with range_limit: calendar_year replays one saved page per
// calendar year of the fixture window, through the walker's own requests.
func TestVerifyRangeLimitCalendarYear(t *testing.T) {
	root, cfg, run := synthetic(t, "America/Los_Angeles", `base_url: https://example.invalid
format: json
listings:
  - url: /search?from={from}&to={to}
    date_format: MM/DD/YYYY
    range_limit: calendar_year
    body: Council
`, `
from emb import Listing, Meeting

def listing(page):
    return Listing([Meeting(title=row["title"], start=row["start"], detail=row["path"]) for row in page])
`)
	dir := filepath.Join(root, "sources", "test")
	files := map[string]string{
		"inventory.yaml": "pages:\n" +
			"  /search?from=12%2F10%2F2098&to=12%2F31%2F2098: december.json\n" +
			"  /search?from=01%2F01%2F2099&to=01%2F07%2F2099: january.json\n",
		"fixtures.yaml":          "from: 2098-12-10T00:00:00-08:00\nto: 2099-01-07T00:00:00-08:00\nnow: 2098-12-10T00:00:00-08:00\nmeetings: 2\nrequests: {listings: 2, per_meeting: 0}\n",
		"fixtures/december.json": `[{"title": "Council", "start": "2098-12-15T18:00:00", "path": "/meeting/1"}]`,
		"fixtures/january.json":  `[{"title": "Council", "start": "2099-01-05T18:00:00", "path": "/meeting/2"}]`,
	}
	write(t, dir, files)
	opts := Options{Source: cfg, Dir: dir, Runner: run}
	if err := Verify(t.Context(), opts).Err(); err != nil {
		t.Fatal(err)
	}
	write(t, dir, map[string]string{"inventory.yaml": "pages:\n  /search?from=12%2F10%2F2098&to=12%2F31%2F2098: december.json\n"})
	if err := Verify(t.Context(), opts).Err(); err == nil || !strings.Contains(err.Error(), "unexpected GET https://example.invalid/search?from=01%2F01%2F2099&to=01%2F07%2F2099") {
		t.Errorf("replay without the January page: %v", err)
	}
}

// acceptOnly replaces the reject checks of the town source's fixtures.yaml, and
// any accept entry written before, with one accept entry.
func acceptOnly(t *testing.T, dir, entry string) {
	t.Helper()
	path := filepath.Join(dir, "fixtures.yaml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	head, _, _ := strings.Cut(string(data), "reject:")
	head, _, _ = strings.Cut(head, "accept:")
	if err := os.WriteFile(path, []byte(head+"accept:\n  listing: ["+entry+"]\n"), 0644); err != nil {
		t.Fatal(err)
	}
}

// A page whose rows are read but for one is pinned by its counts.
func TestVerifyAcceptedProblems(t *testing.T) {
	opts, dir := town(t)
	// Every parser call on the page's own address answers with one row and
	// one problem. Only the accept and reject checks parse at that address.
	opts.Runner = override{opts.Runner, "https://example.invalid", `{"version":1,"listing":{"has_next":false,
		"meetings":[{"title":"Second","local_start":"2026-03-03T18:00:00","detail":"/meeting/2"}],
		"problems":[{"row":2,"detail":"Missing a[href]"}]}}`}
	acceptOnly(t, dir, "{file: p1.json, meetings: 1, problems: 1}")
	report := Verify(t.Context(), opts)
	if err := report.Err(); err != nil || report.Accepted != 1 {
		t.Fatalf("accepted %d, %v", report.Accepted, err)
	}
}

// A saved page under accept counts a row that breaks the meeting-page rule
// among its problems: the town's listing does not set no_meeting_page, and
// the page's one complete row names no page.
func TestVerifyAcceptedMeetingPageRule(t *testing.T) {
	opts, dir := town(t)
	opts.Runner = override{opts.Runner, "https://example.invalid", `{"version":1,"listing":{"has_next":false,
		"meetings":[{"title":"Second","key":"ev-2","local_start":"2026-03-03T18:00:00","inline_detail":{"documents":[]}}]}}`}
	acceptOnly(t, dir, "{file: p1.json, meetings: 1, problems: 1}")
	report := Verify(t.Context(), opts)
	if err := report.Err(); err != nil || report.Accepted != 1 {
		t.Fatalf("accepted %d, %v", report.Accepted, err)
	}
	acceptOnly(t, dir, "{file: p1.json, meetings: 1}")
	if err := Verify(t.Context(), opts).Err(); err == nil || !strings.Contains(err.Error(), "accept listing/p1.json problems: got 1, want 0") {
		t.Errorf("a row that breaks the rule, not counted: %v", err)
	}
}

// A complete row that names its meeting page is checked against each saved
// copy of that page: the page must show nothing the row lacks. The check read
// is no request of the meeting's read.
func TestVerifyRowPage(t *testing.T) {
	root, cfg, run := synthetic(t, "America/Los_Angeles", `base_url: https://example.invalid
format: json
listings: [{url: /events, body: Council}]
`, `
from emb import Document, Listing, Meeting

def listing(page):
    return Listing([Meeting(title=row["title"], start=row["start"], key=row["key"], page=row["page"],
                            documents=[Document(key, href) for key, href in row["files"]]) for row in page])

def detail(page):
    return Meeting(title=page["title"], start=page["start"], key=page["key"],
                   documents=[Document(key, href) for key, href in page["files"]])
`)
	dir := filepath.Join(root, "sources", "test")
	files := map[string]string{
		"inventory.yaml": "pages:\n  /events: events.json\n  /events/1: event-1.json\n",
		"fixtures.yaml":  "from: 2026-01-01\nnow: 2026-01-01\nmeetings: 2\nrequests: {listings: 1, per_meeting: 0}\n",
		// The second meeting's page is not saved, so it is not checked.
		"fixtures/events.json": `[{"title": "Council", "start": "2026-03-03T18:00:00", "key": "ev-1", "page": "/events/1",
			"files": [["agenda", "/files/agenda.pdf"], ["minutes", "/files/minutes.pdf"]]},
			{"title": "Council", "start": "2026-03-17T18:00:00", "key": "ev-2", "page": "/events/2", "files": []}]`,
		"fixtures/event-1.json": `{"title": "Council", "start": "2026-03-03T18:00:00", "key": "ev-1",
			"files": [["agenda", "/files/agenda.pdf"]]}`,
	}
	opts := Options{Source: cfg, Dir: dir, Runner: run}
	write(t, dir, files)
	report := Verify(t.Context(), opts)
	if err := report.Err(); err != nil {
		t.Fatal(err)
	}
	if report.PerMeeting != 0 || report.Inline != 2 {
		t.Errorf("report %+v: the saved meeting page is no request of the read", report)
	}
	noPage := "pages:\n  /events: events.json\n"
	for name, tc := range map[string]struct{ file, old, new, failure string }{
		"a document the row lacks": {"fixtures/events.json", `["agenda", "/files/agenda.pdf"], `, ``,
			`ev-1 document agenda: the row was returned as complete, but its meeting page https://example.invalid/events/1 has document "agenda"`},
		"a document at another address": {"fixtures/event-1.json", `/files/agenda.pdf`, `/files/agenda-v2.pdf`,
			`has document "agenda" at https://example.invalid/files/agenda-v2.pdf (other) and the row at https://example.invalid/files/agenda.pdf (other)`},
		"another start":           {"fixtures/event-1.json", `18:00:00`, `19:00:00`, "starts at 2026-03-03 19:00 and the row at 2026-03-03 18:00"},
		"another title":           {"fixtures/event-1.json", `"title": "Council"`, `"title": "Special"`, `has title "Special" and the row "Council"`},
		"a page it cannot read":   {"fixtures/event-1.json", `"title": "Council", `, ``, "ev-1: its meeting page /events/1 could not be checked"},
		"a key twice on a page":   {"fixtures/event-1.json", `["agenda", "/files/agenda.pdf"]`, `["agenda", "/files/agenda.pdf"], ["agenda", "/files/other.pdf"]`, `key "agenda" is`},
		"no saved meeting page":   {"inventory.yaml", files["inventory.yaml"], noPage, "no saved meeting page with a document was checked"},
		"a page with no document": {"fixtures/event-1.json", `[["agenda", "/files/agenda.pdf"]]`, `[]`, "no saved meeting page with a document was checked"},
	} {
		write(t, dir, files)
		data := files[tc.file]
		if !strings.Contains(data, tc.old) {
			t.Fatalf("%s: %q not in %s", name, tc.old, tc.file)
		}
		write(t, dir, map[string]string{tc.file: strings.Replace(data, tc.old, tc.new, 1)})
		if err := Verify(t.Context(), opts).Err(); err == nil || !strings.Contains(err.Error(), tc.failure) {
			t.Errorf("%s: want a failure mentioning %q, got %v", name, tc.failure, err)
		}
	}
	// Rows without page are reported unless their listing says its meetings
	// have no page, and replay fails on each until fixtures.yaml lists it. A
	// source whose rows name no page needs no saved meeting page.
	listed := "problems:\n  - {scope: events meeting 1, detail: no_meeting_page}\n  - {scope: events meeting 2, detail: no_meeting_page}\n"
	write(t, dir, files)
	write(t, dir, map[string]string{"inventory.yaml": noPage,
		"fixtures/events.json": strings.ReplaceAll(files["fixtures/events.json"], `"page": "/events/`, `"page": "", "x": "`)})
	if err := Verify(t.Context(), opts).Err(); err == nil || !strings.Contains(err.Error(), `unexpected problem https://example.invalid/events meeting 1: row with key "ev-1" has inline_detail and no page`) {
		t.Errorf("rows without page on a listing that does not set no_meeting_page: %v", err)
	}
	write(t, dir, map[string]string{"fixtures.yaml": files["fixtures.yaml"] + listed})
	if report := Verify(t.Context(), opts); report.Err() != nil || report.Meetings != 2 || len(report.Problems) != 2 {
		t.Errorf("rows without page, with the problems listed: %+v, %v", report, report.Err())
	}
	write(t, dir, map[string]string{"fixtures.yaml": files["fixtures.yaml"]})
	declared := opts
	declared.Source.Listings = []catalog.Listing{cfg.Listings[0]}
	declared.Source.Listings[0].NoMeetingPage = true
	if err := Verify(t.Context(), declared).Err(); err != nil {
		t.Errorf("rows without page on a listing that sets no_meeting_page: %v", err)
	}
	write(t, dir, files)
	if err := Verify(t.Context(), declared).Err(); err == nil || !strings.Contains(err.Error(), `row with key "ev-1" names page "/events/1", but its listing sets no_meeting_page`) {
		t.Errorf("rows with page on a listing that sets no_meeting_page: %v", err)
	}
	write(t, dir, map[string]string{"fixtures.yaml": files["fixtures.yaml"] + listed})
	if err := Verify(t.Context(), declared).Err(); err != nil {
		t.Errorf("rows with page on a listing that sets no_meeting_page, with the problems listed: %v", err)
	}
}

// A document the meeting page shares with the row's attachments page is no
// difference. The check's second read of the attachments page is not counted.
func TestVerifyRowPageWithAttachments(t *testing.T) {
	root, cfg, run := synthetic(t, "America/Los_Angeles", `base_url: https://example.invalid
format: json
listings: [{url: /events, body: Council}]
`, `
from emb import Document, Listing, Meeting

def listing(page):
    return Listing([Meeting(title=row["title"], start=row["start"], key=row["key"], page=row["page"],
                            attachments_url=row["more"], documents=[]) for row in page])

def detail(page):
    return Meeting(key=page["key"], documents=[Document(key, href) for key, href in page["files"]])

def attachments(page):
    return [Document(key, href) for key, href in page]
`)
	dir := filepath.Join(root, "sources", "test")
	files := map[string]string{
		"inventory.yaml": "pages:\n  /events: events.json\n  /events/1: event-1.json\n  /events/1/files: files-1.json\n",
		"fixtures.yaml":  "from: 2026-01-01\nnow: 2026-01-01\nmeetings: 1\nrequests: {listings: 1, per_meeting: 1}\n",
		"fixtures/events.json": `[{"title": "Council", "start": "2026-03-03T18:00:00", "key": "ev-1", "page": "/events/1",
			"more": "/events/1/files"}]`,
		"fixtures/event-1.json": `{"key": "ev-1", "files": [["agenda", "/files/agenda.pdf"]]}`,
		"fixtures/files-1.json": `[["agenda", "/files/agenda.pdf"]]`,
	}
	write(t, dir, files)
	opts := Options{Source: cfg, Dir: dir, Runner: run}
	if err := Verify(t.Context(), opts).Err(); err != nil {
		t.Fatal(err)
	}
	write(t, dir, map[string]string{"fixtures/files-1.json": `[]`})
	if err := Verify(t.Context(), opts).Err(); err == nil || !strings.Contains(err.Error(),
		`has document "agenda" at https://example.invalid/files/agenda.pdf (other) and neither the row nor its attachments page does`) {
		t.Errorf("a document on neither the row nor its attachments page: %v", err)
	}
}

// Two rows may name one saved meeting page. The page is checked against each
// row but counts as one request, and a saved page nothing requests still fails.
func TestVerifyRowsSharingAMeetingPage(t *testing.T) {
	root, cfg, run := synthetic(t, "America/Los_Angeles", `base_url: https://example.invalid
format: json
listings: [{url: /events, body: Council}]
`, `
from emb import Document, Listing, Meeting

def listing(page):
    return Listing([Meeting(title=row["title"], start=row["start"], key=row["key"], page=row["page"],
                            documents=[Document(key, href) for key, href in row["files"]]) for row in page])

def detail(page):
    return Meeting(title=page["title"], start=page["start"],
                   documents=[Document(key, href) for key, href in page["files"]])
`)
	dir := filepath.Join(root, "sources", "test")
	files := map[string]string{
		"inventory.yaml": "pages:\n  /events: events.json\n  /events/1: event-1.json\n",
		"fixtures.yaml":  "from: 2026-01-01\nnow: 2026-01-01\nmeetings: 2\nrequests: {listings: 1, per_meeting: 0}\n",
		"fixtures/events.json": `[{"title": "Council", "start": "2026-03-03T18:00:00", "key": "ev-1", "page": "/events/1",
			"files": [["agenda", "/files/agenda.pdf"]]},
			{"title": "Council", "start": "2026-03-03T18:00:00", "key": "ev-2", "page": "/events/1",
			"files": [["agenda", "/files/agenda.pdf"]]}]`,
		"fixtures/event-1.json": `{"title": "Council", "start": "2026-03-03T18:00:00", "files": [["agenda", "/files/agenda.pdf"]]}`,
	}
	opts := Options{Source: cfg, Dir: dir, Runner: run}
	write(t, dir, files)
	report := Verify(t.Context(), opts)
	if err := report.Err(); err != nil {
		t.Fatalf("two rows naming one page it matches: %v", err)
	}
	if report.PhysicalRequests != 2 || report.FollowUpUses != 2 || report.PerMeeting != 0 || report.PhysicalPerMeeting != 0 {
		t.Fatalf("shared audit accounting: %+v", report)
	}
	// The page is still compared with each row: the second row lacks a
	// document the page has.
	write(t, dir, map[string]string{"fixtures/events.json": strings.Replace(files["fixtures/events.json"],
		`"key": "ev-2", "page": "/events/1",
			"files": [["agenda", "/files/agenda.pdf"]]`, `"key": "ev-2", "page": "/events/1",
			"files": []`, 1)})
	err := Verify(t.Context(), opts).Err()
	if err == nil || !strings.Contains(err.Error(), `ev-2 document agenda: the row was returned as complete, but its meeting page https://example.invalid/events/1 has document "agenda"`) {
		t.Errorf("the page compared with the second row only: %v", err)
	}
	if err != nil && strings.Contains(err.Error(), "ev-1 document") {
		t.Errorf("the first row matches the page: %v", err)
	}
	// A saved page no row names is still a failure.
	write(t, dir, files)
	write(t, dir, map[string]string{
		"inventory.yaml":       files["inventory.yaml"] + "  /events/2: event-1.json\n",
		"fixtures/events.json": strings.Replace(files["fixtures/events.json"], `"key": "ev-2", "page": "/events/1"`, `"key": "ev-2", "page": "/events/3"`, 1),
	})
	if err := Verify(t.Context(), opts).Err(); err == nil || !strings.Contains(err.Error(), "https://example.invalid/events/2: got 0 requests, want at least 1 per replay") {
		t.Errorf("a saved page nothing requests: %v", err)
	}
}

// A CivicClerk listing row that lacks a file its event page has fails replay.
func TestCivicClerkRowLackingAFile(t *testing.T) {
	root := repoRoot(t)
	c, err := catalog.Load(os.DirFS(root))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := c.Resolve("dalycity")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(filepath.Join(root, "sources", "dalycity"))); err != nil {
		t.Fatal(err)
	}
	list := filepath.Join(dir, "fixtures", "list-0.json")
	data, err := os.ReadFile(list)
	if err != nil {
		t.Fatal(err)
	}
	var page map[string]any
	if err := json.Unmarshal(data, &page); err != nil {
		t.Fatal(err)
	}
	dropped := false
	for _, item := range page["items"].([]any) {
		if row := item.(map[string]any); row["id"] == float64(2506) {
			files := row["publishedFiles"].([]any)
			row["publishedFiles"], dropped = files[1:], len(files) == 2
		}
	}
	if !dropped {
		t.Fatal("event 2506 no longer has two files on its row")
	}
	if data, err = json.Marshal(page); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(list, data, 0o644); err != nil {
		t.Fatal(err)
	}
	run := runner.Local{Root: root, Python: python(t)}
	err = Verify(t.Context(), Options{Source: cfg, Dir: dir, Runner: run}).Err()
	if err == nil || !strings.Contains(err.Error(), `/v1/Events/2506 document 6628: the row was returned as complete, but its meeting page https://dalycityca.api.civicclerk.com/v1/Events/2506 has document "6628"`) {
		t.Errorf("want a failure for file 6628, got %v", err)
	}
}
