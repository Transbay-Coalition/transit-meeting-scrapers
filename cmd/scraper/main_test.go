package main

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/walker"
)

// Keep verification socket-free, including the capture tests.
type recordTransport func(http.ResponseWriter, *http.Request)

func (serve recordTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	w := httptest.NewRecorder()
	serve(w, r)
	return w.Result(), nil
}

// repository changes to a new directory laid out like the repository root.
func repository(t *testing.T, files map[string]string) {
	t.Helper()
	t.Chdir(t.TempDir())
	write(t, files)
	cache := t.TempDir()
	original := cacheDir
	cacheDir = func() (string, error) { return cache, nil }
	t.Cleanup(func() { cacheDir = original })
}

func write(t *testing.T, files map[string]string) {
	t.Helper()
	for name, body := range files {
		if err := os.MkdirAll(filepath.Dir(name), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
}

func source(id, rest string) string {
	return "id: " + id + "\nname: Example\ntimezone: UTC\njurisdiction: {cities: [berkeley]}\n" + rest
}

func TestCaptureAndInspect(t *testing.T) {
	var hits int
	original := http.DefaultTransport
	defer func() { http.DefaultTransport = original }()
	http.DefaultTransport = recordTransport(func(w http.ResponseWriter, r *http.Request) {
		hits++
		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, "/follow", http.StatusFound)
		case "/elsewhere":
			http.Redirect(w, r, "https://www.example.invalid/elsewhere", http.StatusMovedPermanently)
		case "/document":
			w.Header().Set("Content-Type", "application/pdf")
			fmt.Fprint(w, "%PDF")
		case "/large":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, strings.Repeat("x", (8<<20)+1))
		case "/meetings/26":
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			fmt.Fprint(w, `{"hasMore":true,"next":999}`)
		default:
			t.Errorf("unexpected request %s", r.URL)
		}
	})
	const dir = "sources/demo"
	const route = "/meetings/26?after=a%2Bb"
	repository(t, map[string]string{
		"scrapers/demo/scraper.yaml": `base_url: https://example.invalid
seeds: [26]
format: json
listings:
  - url: /meetings/{seed}?after={cursor}
    first_cursor: "0"
    parser: council
`,
		"scrapers/demo/parser.py": "",
		dir + "/source.yaml":      source("demo", "scraper: demo\n"),
		// A stub process keeps these tests independent of Python and its
		// packages. It runs without PATH, so it uses shell builtins only.
		"sdk/python/runner.py": `
read -r request
case "$request" in *'"listing_parser":"council"'*'"params":{}'*) ;; *) exit 1 ;; esac
echo '{"version":1,"listing":{"meetings":[{"title":"Town meeting","detail":"/town"}],"has_next":true,"next_cursor":"999"}}'
`,
	})
	// Capture runs no parser, so it must work before Python is set up.
	t.Setenv("SCRAPER_PYTHON", filepath.Join(t.TempDir(), "absent"))
	args := []string{"capture", "demo", "-listing", "0", "-seed", "26", "-cursor", "a+b"}
	if err := run(t.Context(), args, io.Discard); err != nil {
		t.Fatal(err)
	}
	pages, err := walker.LoadInventory(dir)
	if err != nil || len(pages) != 1 || !strings.HasSuffix(pages[route], ".json") {
		t.Fatalf("inventory %v: %v", pages, err)
	}
	if got, err := os.ReadFile(dir + "/fixtures/" + pages[route]); err != nil || string(got) != `{"hasMore":true,"next":999}` {
		t.Fatalf("saved %s: %v", got, err)
	}
	if run(t.Context(), args, io.Discard) == nil {
		t.Fatal("duplicate capture accepted")
	}
	for _, name := range []string{dir + "/inventory.yaml", dir + "/fixtures/" + pages[route]} {
		if info, err := os.Stat(name); err != nil || info.Mode().Perm() != 0644 {
			t.Errorf("%s: mode %v, want 0644: %v", name, info.Mode().Perm(), err)
		}
	}
	for _, bad := range [][]string{
		{"-listing", "0"}, {"-listing", "0", "-seed", "26", "-page", "5"},
		{"-detail", "//other.invalid/page"}, {"-detail", "/a.pdf"},
		{"-attachments", "/another", "-file", pages[route]}, {"-attachments", "/a", "-file", "../out"},
		{"-detail", "/a", "-attachments", "/b"},
	} {
		if run(t.Context(), append([]string{"capture", "demo"}, bad...), io.Discard) == nil {
			t.Errorf("invalid capture accepted: %v", bad)
		}
	}
	args[0] = "inspect"
	if err := run(t.Context(), args, io.Discard); err == nil || !strings.Contains(err.Error(), "make setup") {
		t.Fatalf("inspect without a Python environment must say how to create one: %v", err)
	}
	t.Setenv("SCRAPER_PYTHON", "/bin/sh")
	var out bytes.Buffer
	if err := run(t.Context(), args, &out); err != nil || !strings.Contains(out.String(), `"next_cursor": "999"`) {
		t.Fatalf("inspect %s: %v", out.String(), err)
	}
	out.Reset()
	if err := run(t.Context(), append(args, "-expect"), &out); err != nil || !strings.Contains(out.String(), "headers:") || !strings.Contains(out.String(), "/town:") {
		t.Fatalf("expected headers, got %s: %v", out.String(), err)
	}
	if !strings.Contains(out.String(), pages[route]+":") || !strings.Contains(out.String(), "has_next: true") || !strings.Contains(out.String(), `next_cursor: "999"`) {
		t.Fatalf("missing pagination expectations: %s", out.String())
	}
	if hits != 1 {
		t.Fatalf("wanted one request, got %d", hits)
	}
	for _, path := range []string{"/redirect", "/elsewhere", "/document", "/large"} {
		if run(t.Context(), []string{"capture", "demo", "-detail", path}, io.Discard) == nil {
			t.Errorf("accepted %s", path)
		}
	}
	if hits != 5 {
		t.Fatalf("wanted five requests total, got %d", hits)
	}
	// A redirect is not followed. The error says where it points and what
	// to change.
	for path, location := range map[string]string{"/redirect": "https://example.invalid/follow", "/elsewhere": "https://www.example.invalid/elsewhere"} {
		err := run(t.Context(), []string{"capture", "demo", "-detail", path}, io.Discard)
		for _, want := range []string{"https://example.invalid" + path + ": 30", "Location: " + location, "does not follow redirects", "base_url or the source's params"} {
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("capture of %s: error lacks %q: %v", path, want, err)
			}
		}
	}
	hits = 5
	if pages, err = walker.LoadInventory(dir); err != nil || len(pages) != 1 {
		t.Fatalf("failed captures changed inventory %v: %v", pages, err)
	}
}

// capture names the days of a window listing itself: nothing is walked.
func TestCaptureWindowListing(t *testing.T) {
	var requested []string
	original := http.DefaultTransport
	defer func() { http.DefaultTransport = original }()
	http.DefaultTransport = recordTransport(func(w http.ResponseWriter, r *http.Request) {
		requested = append(requested, r.URL.RequestURI())
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, "<html>")
	})
	repository(t, map[string]string{
		"scrapers/demo/scraper.yaml": `base_url: https://example.invalid
listings:
  - url: /search?from={from}&to={to}
    date_format: MM/DD/YYYY
`,
		"scrapers/demo/parser.py":  "",
		"sources/demo/source.yaml": source("demo", "scraper: demo\n"),
	})
	const route = "/search?from=03%2F01%2F2026&to=03%2F26%2F2026"
	if err := run(t.Context(), []string{"capture", "demo", "-listing", "0", "-from", "2026-03-01", "-to", "2026-03-26"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	pages, err := walker.LoadInventory("sources/demo")
	if err != nil || len(pages) != 1 || pages[route] == "" || len(requested) != 1 || requested[0] != route {
		t.Fatalf("inventory %v, requests %v: %v", pages, requested, err)
	}
	// A capture keeps the pages captured before.
	if err := run(t.Context(), []string{"capture", "demo", "-detail", "/meeting/1"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	if inv, err := walker.ReadInventory("sources/demo"); err != nil || inv.Pages[route] != pages[route] || len(inv.Pages) != 2 {
		t.Fatalf("inventory after a capture %+v, %v", inv, err)
	}
	made := len(requested)
	for _, bad := range [][]string{
		{"-listing", "0"}, {"-listing", "0", "-from", "2026-03-01"}, {"-listing", "0", "-from", "3/1/2026", "-to", "2026-03-26"},
		{"-detail", "/meeting", "-from", "2026-03-01"},
	} {
		if run(t.Context(), append([]string{"capture", "demo"}, bad...), io.Discard) == nil {
			t.Errorf("invalid capture accepted: %v", bad)
		}
	}
	if len(requested) != made {
		t.Errorf("a refused capture made a request: %v", requested[made:])
	}
}

// A Go scraper that answers with the saved page itself: a listing page is
// the JSON array of rows and a detail page is the JSON detail record.
const goScraper = `package main

import (
	"encoding/json"
	"os"
)

func main() {
	var request struct {
		Parser string
		File   string
	}
	if err := json.NewDecoder(os.Stdin).Decode(&request); err != nil {
		panic(err)
	}
	page, err := os.ReadFile(request.File)
	if err != nil {
		panic(err)
	}
	if !json.Valid(page) {
		os.Stdout.WriteString(` + "`" + `{"version":1,"structure_error":"not JSON"}` + "`" + `)
		return
	}
	if request.Parser == "listing" {
		os.Stdout.WriteString(` + "`" + `{"version":1,"listing":{"has_next":false,"meetings":` + "`" + ` + string(page) + "}}")
		return
	}
	os.Stdout.WriteString(` + "`" + `{"version":1,"detail":` + "`" + ` + string(page) + "}")
}
`

func goRepository(t *testing.T) {
	t.Helper()
	repository(t, map[string]string{
		"go.mod":                      "module example.invalid/repository\n\ngo 1.21\n",
		"host/native/legistar.yaml":   "params:\n  client: {type: string, pattern: '^[a-z0-9-]+$'}\n",
		"scrapers/echo/scraper.yaml":  "base_url: https://example.invalid\nformat: json\nlistings: [{url: /list, body: Council}]\n",
		"scrapers/echo/main.go":       goScraper,
		"scrapers/echo/README.md":     "Echo\n",
		"sources/town/README.md":      "Town\n",
		"sources/town/source.yaml":    source("town", "scraper: echo\n"),
		"sources/town/inventory.yaml": "pages:\n  /list: list.json\n  /meeting/1: meeting.json\n",
		"sources/town/fixtures.yaml": `from: 2026-01-01
now: 2026-01-01
meetings: 1
requests: {listings: 1, per_meeting: 1}
headers:
  /meeting/1: {title: Regular meeting, start: 2026-03-03T18:00:00Z}
details:
  /meeting/1: {documents: 1}
reject:
  listing: [broken.html]
`,
		"sources/town/fixtures/list.json":    `[{"title": "Regular meeting", "local_start": "2026-03-03T18:00:00", "detail": "/meeting/1"}]`,
		"sources/town/fixtures/meeting.json": `{"documents": [{"key": "agenda", "href": "/agenda.pdf", "label": "Agenda"}]}`,
		"sources/town/fixtures/broken.html":  `<html>`,
		"sources/county/source.yaml":         source("county", "scraper: legistar\nwith: {client: example}\n"),
		"sources/county/README.md":           "The client name is in https://example.invalid/calendar\n",
	})
}

func TestLintAndVerify(t *testing.T) {
	goRepository(t)
	var out bytes.Buffer
	if err := run(t.Context(), []string{"lint"}, &out); err != nil || !strings.Contains(out.String(), "1 scrapers, 2 sources, no problems") {
		t.Fatalf("lint: %v\n%s", err, out.String())
	}
	out.Reset()
	if err := run(t.Context(), []string{"verify"}, &out); err != nil {
		t.Fatalf("verify: %v\n%s", err, out.String())
	}
	for _, want := range []string{"no problems", "replay is not available here", `native kind "legistar"`, "town         ok: 1 meetings, 1 records checked (0 inline), 1 rejections"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("verify output lacks %q:\n%s", want, out.String())
		}
	}
	// The scraper was built on demand, and inspect reuses the same path.
	out.Reset()
	if err := run(t.Context(), []string{"inspect", "town", "-detail", "/meeting/1"}, &out); err != nil || !strings.Contains(out.String(), `"key": "agenda"`) {
		t.Fatalf("inspect: %v\n%s", err, out.String())
	}
	out.Reset()
	if err := run(t.Context(), []string{"verify", "-v", "town"}, &out); err != nil || !strings.Contains(out.String(), "agenda") || strings.Contains(out.String(), "county") {
		t.Fatalf("verify -v town: %v\n%s", err, out.String())
	}
	for _, args := range [][]string{{"verify", "nowhere"}, {"lint", "town"}, {"inspect", "county", "-listing", "0"}, {"capture", "county", "-detail", "/x"}, {"replay"}, {}} {
		if run(t.Context(), args, io.Discard) == nil {
			t.Errorf("accepted %v", args)
		}
	}

	// A problem the expectations name passes, and the source's line counts it.
	original, err := os.ReadFile("sources/town/fixtures.yaml")
	if err != nil {
		t.Fatal(err)
	}
	write(t, map[string]string{
		"sources/town/fixtures.yaml": string(original) + "problems:\n  - {scope: /meeting/1 document map, detail: document_hosts}\n",
		"sources/town/fixtures/meeting.json": `{"documents": [{"key": "agenda", "href": "/agenda.pdf", "label": "Agenda"},
			{"key": "map", "href": "https://elsewhere.invalid/map.pdf"}]}`,
	})
	out.Reset()
	if err := run(t.Context(), []string{"verify", "town"}, &out); err != nil || !strings.Contains(out.String(), "1 rejections, 1 expected problems; requests: 1 listing pages, max 1 follow-ups per meeting, 2 total fetches including audits\n") {
		t.Fatalf("verify with an expected problem: %v\n%s", err, out.String())
	}
	write(t, map[string]string{"sources/town/fixtures.yaml": string(original)})

	// A failed expectation fails verify and names what differed.
	write(t, map[string]string{"sources/town/fixtures/meeting.json": `{"documents": []}`})
	out.Reset()
	err = run(t.Context(), []string{"verify"}, &out)
	if err == nil || !strings.Contains(err.Error(), "1 of 1 sources failed") || !strings.Contains(out.String(), "/meeting/1 documents: got 0, want 1") {
		t.Fatalf("verify with a wrong expectation: %v\n%s", err, out.String())
	}

	// A lint problem stops verify before any replay.
	write(t, map[string]string{"sources/town/source.yaml": source("town", "scraper: echo\npoll_interval: 1h\n")})
	out.Reset()
	err = run(t.Context(), []string{"verify"}, &out)
	if err == nil || !strings.Contains(err.Error(), "lint: 1 problems") || !strings.Contains(out.String(), "poll_interval") || strings.Contains(out.String(), "FAIL") {
		t.Fatalf("verify with a lint problem: %v\n%s", err, out.String())
	}
	if err = run(t.Context(), []string{"lint"}, &out); err == nil {
		t.Fatal("lint passed with an unknown key")
	}

	// A scraper that does not compile is reported with the compiler's output.
	write(t, map[string]string{
		"sources/town/source.yaml": source("town", "scraper: echo\n"),
		"scrapers/echo/main.go":    "package main\n\nfunc main() { undefined() }\n",
	})
	if err = run(t.Context(), []string{"verify"}, io.Discard); err == nil || !strings.Contains(err.Error(), "go build ./scrapers/echo") {
		t.Fatalf("verify with a scraper that does not build: %v", err)
	}
}

func TestMustRunFromRepositoryRoot(t *testing.T) {
	goRepository(t)
	t.Chdir("sources")
	for _, args := range [][]string{{"lint"}, {"verify"}, {"inspect", "town", "-listing", "0"}, {"capture", "town", "-listing", "0"}} {
		if err := run(t.Context(), args, io.Discard); err == nil || !strings.Contains(err.Error(), "repository root") {
			t.Errorf("%v outside the repository root: %v", args, err)
		}
	}
	if err := run(t.Context(), nil, io.Discard); err == nil || !strings.Contains(err.Error(), "repository root") {
		t.Errorf("usage must say where to run from: %v", err)
	}
}

// -n prints the address a capture would request and requests nothing.
func TestCaptureDryRun(t *testing.T) {
	original := http.DefaultTransport
	defer func() { http.DefaultTransport = original }()
	http.DefaultTransport = recordTransport(func(_ http.ResponseWriter, r *http.Request) {
		t.Errorf("a dry run requested %s", r.URL)
	})
	repository(t, map[string]string{
		"scrapers/demo/scraper.yaml": "base_url: https://example.invalid\nlistings:\n  - url: /archive?p={page}\n    first_page: 1\n",
		"scrapers/demo/parser.py":    "",
		"sources/demo/source.yaml":   source("demo", "scraper: demo\n"),
	})
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"-n", "-listing", "0"}, "GET https://example.invalid/archive?p=1\n"},
		{[]string{"-listing", "0", "-page", "3", "-n"}, "GET https://example.invalid/archive?p=3\n"},
		{[]string{"-n", "-detail", "/meetings/7"}, "GET https://example.invalid/meetings/7\n"},
	} {
		var out bytes.Buffer
		if err := run(t.Context(), append([]string{"capture", "demo"}, tc.args...), &out); err != nil || out.String() != tc.want {
			t.Errorf("%v: printed %q, %v; want %q", tc.args, out.String(), err, tc.want)
		}
	}
	if entries, err := os.ReadDir("sources/demo"); err != nil || len(entries) != 1 {
		t.Errorf("a dry run wrote files: %v, %v", entries, err)
	}
	// A page already saved is named, and a selection that is wrong still fails.
	write(t, map[string]string{"sources/demo/inventory.yaml": "pages:\n  /archive?p=1: first.html\n", "sources/demo/fixtures/first.html": "<html>"})
	var out bytes.Buffer
	if err := run(t.Context(), []string{"capture", "demo", "-n", "-listing", "0"}, &out); err != nil ||
		out.String() != "GET https://example.invalid/archive?p=1\nalready captured in sources/demo/fixtures/first.html\n" {
		t.Errorf("already captured: %q, %v", out.String(), err)
	}
	for _, bad := range [][]string{{"capture", "demo", "-n", "-listing", "0", "-page", "0"}, {"capture", "demo", "-n"}} {
		if run(t.Context(), bad, io.Discard) == nil {
			t.Errorf("accepted %v", bad)
		}
	}
	// inspect requests nothing to begin with.
	if err := run(t.Context(), []string{"inspect", "demo", "-n", "-listing", "0", "-file", "first.html"}, io.Discard); err == nil || !strings.Contains(err.Error(), "usage: scraper") {
		t.Errorf("inspect -n: %v", err)
	}
}

// inspect runs a listing parser on any file: a fixture by name or a file
// anywhere by path, without the flags that only spell out the page's URL.
func TestInspectAnyFile(t *testing.T) {
	repository(t, map[string]string{
		"scrapers/demo/scraper.yaml": `base_url: https://example.invalid
seeds: [26, 31]
listings:
  - url: /meetings/{seed}?from={from}&to={to}
  - url: /archive?p={page}
    first_page: 1
    parser: archive
`,
		"scrapers/demo/parser.py":  "",
		"sources/demo/source.yaml": source("demo", "scraper: demo\n"),
		// The stub answers with the first line of the page and the URL it
		// was given, using shell builtins only.
		"sdk/python/runner.py": `
read -r request
file=${request#*'"file":"'}; file=${file%%'"'*}
url=${request#*'"url":"'}; url=${url%%'"'*}
read -r line < "$file"
echo '{"version":1,"listing":{"meetings":[{"title":"'"$line at $url"'","body":"Council","detail":"/town"}],"has_next":false}}'
`,
		"sources/demo/fixtures/saved.html": "fixture by name\n",
		"elsewhere/page.html":              "file by path\n",
	})
	t.Setenv("SCRAPER_PYTHON", "/bin/sh")
	// Without -from and -to the URL has the day the command ran.
	century := time.Now().Format("2006")[:2]
	absolute, err := filepath.Abs("elsewhere/page.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"-file", "saved.html"}, "fixture by name at https://example.invalid/meetings/26?from=" + century},
		{[]string{"-file", "elsewhere/page.html"}, "file by path at https://example.invalid/meetings/26"},
		{[]string{"-file", absolute, "-listing", "0", "-seed", "31", "-from", "2026-03-01", "-to", "2026-03-26"},
			"file by path at https://example.invalid/meetings/31?from=2026-03-01&to=2026-03-26"},
		{[]string{"-listing", "1", "-file", "./elsewhere/page.html"}, "file by path at https://example.invalid/archive?p=1"},
		{[]string{"-detail", "/meetings/7", "-file", "saved.html"}, ""},
	} {
		var out bytes.Buffer
		err := run(t.Context(), append([]string{"inspect", "demo"}, tc.args...), &out)
		if tc.want == "" {
			// The stub answers every request with a listing.
			if err == nil || !strings.Contains(err.Error(), "detail https://example.invalid/meetings/7") {
				t.Errorf("%v: %v", tc.args, err)
			}
			continue
		}
		if err != nil || !strings.Contains(out.String(), tc.want) {
			t.Errorf("%v: printed %s, %v; want %q", tc.args, out.String(), err, tc.want)
		}
	}
	// A draft expectation names the page's URL, so there the URL is spelt out.
	if err := run(t.Context(), []string{"inspect", "demo", "-file", "saved.html", "-expect"}, io.Discard); err == nil || !strings.Contains(err.Error(), "-seed") {
		t.Errorf("-expect with stand-ins: %v", err)
	}
	var out bytes.Buffer
	if err := run(t.Context(), []string{"inspect", "demo", "-listing", "1", "-file", "saved.html", "-expect"}, &out); err != nil || !strings.Contains(out.String(), "saved.html:") {
		t.Errorf("-expect: %s, %v", out.String(), err)
	}
	// Without -file, the page must be one capture saved.
	if err := run(t.Context(), []string{"inspect", "demo", "-listing", "1"}, io.Discard); err == nil || !strings.Contains(err.Error(), "name a file with -file") {
		t.Errorf("no saved page: %v", err)
	}
	// A saved page is found by its URL, so nothing stands in for a flag.
	if err := run(t.Context(), []string{"inspect", "demo", "-listing", "0"}, io.Discard); err == nil || !strings.Contains(err.Error(), "-seed") {
		t.Errorf("a saved page without its flags: %v", err)
	}
	// A wrong index prints the listings to choose from.
	err = run(t.Context(), []string{"inspect", "demo", "-listing", "2", "-file", "saved.html"}, io.Discard)
	for _, want := range []string{"0 to 1", "0  /meetings/{seed}?from={from}&to={to}  (parser listing)", "1  /archive?p={page}  (parser archive)"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("wrong index: error lacks %q: %v", want, err)
		}
	}
	for _, bad := range [][]string{{"-file", "absent.html"}, {"-file", "elsewhere/absent.html"}, {}} {
		if run(t.Context(), append([]string{"inspect", "demo"}, bad...), io.Discard) == nil {
			t.Errorf("accepted %v", bad)
		}
	}
}

// A listing limited to a calendar year is captured one year at a time: days
// in two years are refused before any request, with the days of each year's
// page.
func TestCaptureCalendarYearListing(t *testing.T) {
	var requested []string
	original := http.DefaultTransport
	defer func() { http.DefaultTransport = original }()
	http.DefaultTransport = recordTransport(func(w http.ResponseWriter, r *http.Request) {
		requested = append(requested, r.URL.RequestURI())
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, "<html>")
	})
	repository(t, map[string]string{
		"scrapers/demo/scraper.yaml": `base_url: https://example.invalid
listings:
  - url: /search?from={from}&to={to}
    date_format: MM/DD/YYYY
    range_limit: calendar_year
`,
		"scrapers/demo/parser.py":  "",
		"sources/demo/source.yaml": source("demo", "scraper: demo\n"),
	})
	err := run(t.Context(), []string{"capture", "demo", "-listing", "0", "-n", "-from", "2026-12-10", "-to", "2027-01-07"}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "-from 2026-12-10 -to 2026-12-31") || !strings.Contains(err.Error(), "-from 2027-01-01 -to 2027-01-07") {
		t.Errorf("capture across New Year: %v", err)
	}
	if err := run(t.Context(), []string{"capture", "demo", "-listing", "0", "-from", "2027-01-01", "-to", "2027-01-07"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	if want := "/search?from=01%2F01%2F2027&to=01%2F07%2F2027"; len(requested) != 1 || requested[0] != want {
		t.Errorf("requests %v, want %s", requested, want)
	}
	// -to is the last day wanted; a site that leaves out {to}'s day is sent the next.
	write(t, map[string]string{"scrapers/demo/scraper.yaml": `base_url: https://example.invalid
listings:
  - url: /search?from={from}&to={to}
    date_format: MM/DD/YYYY
    to_exclusive: true
`})
	if err := run(t.Context(), []string{"capture", "demo", "-listing", "0", "-from", "2027-01-01", "-to", "2027-01-07"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	if want := "/search?from=01%2F01%2F2027&to=01%2F08%2F2027"; len(requested) != 2 || requested[1] != want {
		t.Errorf("requests %v, want %s", requested, want)
	}
}

// capture -o saves the page where it is told and records nothing: the
// source's fixtures and inventory are as they were.
func TestCaptureToPath(t *testing.T) {
	var requested []string
	original := http.DefaultTransport
	defer func() { http.DefaultTransport = original }()
	http.DefaultTransport = recordTransport(func(w http.ResponseWriter, r *http.Request) {
		requested = append(requested, r.URL.RequestURI())
		switch r.URL.Path {
		case "/missing":
			http.NotFound(w, r)
		default:
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, "<html>page</html>")
		}
	})
	repository(t, map[string]string{
		"scrapers/demo/scraper.yaml":       "base_url: https://example.invalid\nlistings:\n  - url: /archive\n",
		"scrapers/demo/parser.py":          "",
		"sources/demo/source.yaml":         source("demo", "scraper: demo\n"),
		"sources/demo/inventory.yaml":      "pages:\n  /archive: first.html\n",
		"sources/demo/fixtures/first.html": "<html>saved</html>",
	})
	out := filepath.Join(t.TempDir(), "page.html")
	var printed bytes.Buffer
	// A page already captured can be looked at again.
	if err := run(t.Context(), []string{"capture", "demo", "-listing", "0", "-o", out}, &printed); err != nil {
		t.Fatal(err)
	}
	if body, err := os.ReadFile(out); err != nil || string(body) != "<html>page</html>" || printed.String() != "/archive -> "+out+"\n" {
		t.Errorf("saved %q, printed %q: %v", body, printed.String(), err)
	}
	if body, err := os.ReadFile("sources/demo/inventory.yaml"); err != nil || string(body) != "pages:\n  /archive: first.html\n" {
		t.Errorf("inventory changed: %q, %v", body, err)
	}
	if entries, err := os.ReadDir("sources/demo/fixtures"); err != nil || len(entries) != 1 {
		t.Errorf("fixtures changed: %v, %v", entries, err)
	}
	// An existing file is not replaced, a failed request writes nothing,
	// and -o is for capture alone.
	if err := run(t.Context(), []string{"capture", "demo", "-listing", "0", "-o", out}, io.Discard); err == nil {
		t.Error("replaced an existing file")
	}
	failed := filepath.Join(t.TempDir(), "missing.html")
	if err := run(t.Context(), []string{"capture", "demo", "-detail", "/missing", "-o", failed}, io.Discard); err == nil {
		t.Error("a 404 was saved")
	}
	if _, err := os.Stat(failed); !os.IsNotExist(err) {
		t.Errorf("a failed capture left %s: %v", failed, err)
	}
	for _, bad := range [][]string{
		{"capture", "demo", "-listing", "0", "-o", out + ".2", "-file", "x.html"},
		{"inspect", "demo", "-listing", "0", "-o", out + ".2"},
	} {
		if run(t.Context(), bad, io.Discard) == nil {
			t.Errorf("accepted %v", bad)
		}
	}
	if len(requested) != 2 {
		t.Errorf("requests %v, want the two captures that were allowed", requested)
	}
}
