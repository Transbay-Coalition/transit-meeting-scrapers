package replay

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/catalog"
	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/meeting"
	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/walker"
)

// echoParser answers a listing request with the saved page itself, which
// holds the listing.
type echoParser struct{}

func (echoParser) Run(_ context.Context, _ string, request []byte) ([]byte, error) {
	var req struct{ File string }
	if err := json.Unmarshal(request, &req); err != nil {
		return nil, err
	}
	page, err := os.ReadFile(req.File)
	return []byte(`{"version":1,"listing":` + string(page) + `}`), err
}

// A host's own test walks a source's saved pages with its own runner and
// checks the result against fixtures.yaml, through the exported transport
// and expectations alone.
func TestOpenSiteAndExpectations(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{
		"inventory.yaml": "pages:\n  /search?from=03%2F01%2F2099&to=03%2F26%2F2099: list.json\n",
		"fixtures.yaml": `from: 2099-03-02T05:00:00Z
to: 2099-03-27T06:30:00Z
now: 2099-03-02T05:00:00Z
meetings: 1
requests: {listings: 1, per_meeting: 1}
problems:
  - {scope: "row 2", detail: no date}
`,
		"fixtures/list.json": `{"has_next": false, "meetings": [{"title": "Council", "body": "Council", "local_start": "2099-03-10", "detail": "/meeting/1"}],
			"problems": [{"row": 2, "detail": "no date"}]}`,
	})
	cfg := catalog.Resolved{ID: "test", Timezone: "America/Los_Angeles", Scraper: "test", Runtime: catalog.Go,
		BaseURL: "https://example.invalid", Format: "json",
		Listings: []catalog.Listing{{URL: "/search?from={from}&to={to}", DateFormat: "MM/DD/YYYY"}}}

	site, err := OpenSite(dir, cfg.BaseURL)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := site.Fetch(t.Context(), "https://example.invalid/other"); err == nil || !strings.Contains(err.Error(), "unexpected GET") {
		t.Errorf("a page not in the inventory: %v", err)
	}
	want, err := LoadExpectations(dir)
	if err != nil {
		t.Fatal(err)
	}
	if want.Meetings != 1 || want.Sample || !want.Window.From.Equal(time.Date(2099, 3, 2, 5, 0, 0, 0, time.UTC)) ||
		want.Options.Forward != 25*24*time.Hour+90*time.Minute || len(want.Problems) != 1 {
		t.Errorf("expectations %+v", want)
	}
	c, err := walker.New(cfg, echoParser{}, site, want.Options)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := c.Discover(t.Context(), want.Window)
	problems := problemsOf(t, err)
	if len(rows) != want.Meetings || rows[0].SourceKey != "/meeting/1" {
		t.Errorf("rows %+v", rows)
	}
	if failures := want.CheckProblems(problems); len(failures) != 0 {
		t.Errorf("problems %+v: %v", problems, failures)
	}
	extra := append(slices.Clone(problems), meeting.Problem{Scope: "elsewhere", Detail: "gone"})
	if failures := want.CheckProblems(extra); len(failures) != 1 || !strings.Contains(failures[0], "unexpected problem elsewhere: gone") {
		t.Errorf("an unexpected problem: %v", failures)
	}
	if failures := want.CheckProblems(nil); len(failures) != 1 || !strings.Contains(failures[0], `expected scope "row 2"`) {
		t.Errorf("a missing problem: %v", failures)
	}

	for name, files := range map[string]map[string]string{
		"no such file":      {"inventory.yaml": "pages:\n  /a: missing.json\n"},
		"at least one page": {"inventory.yaml": "pages: {}\n"},
	} {
		broken := t.TempDir()
		write(t, broken, files)
		if _, err := OpenSite(broken, cfg.BaseURL); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := OpenSite(dir, "/relative"); err == nil {
		t.Error("opened a site without a base_url host")
	}
	if _, err := LoadExpectations(filepath.Join(dir, "fixtures")); err == nil {
		t.Error("loaded expectations from a directory without fixtures.yaml")
	}
}

func problemsOf(t *testing.T, err error) []meeting.Problem {
	t.Helper()
	if err == nil {
		return nil
	}
	partial, ok := err.(*meeting.PartialError)
	if !ok {
		t.Fatalf("want a partial result, got %v", err)
	}
	return partial.Problems
}
