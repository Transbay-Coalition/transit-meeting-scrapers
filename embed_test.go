package meetingscrapers_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	meetingscrapers "github.com/Transbay-Coalition/transit-meeting-scrapers"
	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/catalog"
	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/runner"
	"github.com/Transbay-Coalition/transit-meeting-scrapers/sdk/go/directed"
)

func embedded(t *testing.T) []string {
	t.Helper()
	var files []string
	err := fs.WalkDir(meetingscrapers.FS, ".", func(name string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			files = append(files, name)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// What a host gets from a pinned version must be complete and lint-clean.
func TestEmbeddedCatalog(t *testing.T) {
	for _, p := range catalog.Lint(meetingscrapers.FS, catalog.Options{}) {
		t.Error(p)
	}
	for _, p := range catalog.Lint(os.DirFS("."), catalog.Options{Checkout: true}) {
		t.Errorf("checkout: %v", p)
	}
	embeddedCatalog, err := catalog.Load(meetingscrapers.FS)
	if err != nil {
		t.Fatal(err)
	}
	checkout, err := catalog.Load(os.DirFS("."))
	if err != nil {
		t.Fatal(err)
	}
	if len(checkout.Sources) == 0 || len(checkout.Scrapers) == 0 || len(checkout.Native) == 0 {
		t.Fatalf("checkout has %d sources, %d scrapers, %d native kinds", len(checkout.Sources), len(checkout.Scrapers), len(checkout.Native))
	}
	if !slices.Equal(embeddedCatalog.SourceIDs(), checkout.SourceIDs()) ||
		len(embeddedCatalog.Scrapers) != len(checkout.Scrapers) || len(embeddedCatalog.Native) != len(checkout.Native) {
		t.Errorf("embedded catalog differs from the checkout: sources %v and %v", embeddedCatalog.SourceIDs(), checkout.SourceIDs())
	}
	for _, id := range checkout.SourceIDs() {
		want, err := checkout.Resolve(id)
		if err != nil {
			t.Fatal(err)
		}
		got, err := embeddedCatalog.Resolve(id)
		if err != nil || got.Runtime != want.Runtime || got.BaseURL != want.BaseURL || got.Scraper != want.Scraper {
			t.Errorf("%s resolves to %+v from the embedded catalog and %+v from the checkout: %v", id, got, want, err)
		}
		// The host materializes these files to run the scraper.
		if want.Runtime == catalog.Python {
			if _, err := fs.Stat(meetingscrapers.FS, path.Join("scrapers", want.Scraper, "parser.py")); err != nil {
				t.Error(err)
			}
		}
	}
}

func TestEmbeddedFiles(t *testing.T) {
	files := embedded(t)
	for _, name := range files {
		base := path.Base(name)
		switch {
		case strings.Contains(name, "/fixtures/"), base == "inventory.yaml", base == "fixtures.yaml":
			t.Errorf("fixture file %s is embedded", name)
		case strings.HasPrefix(name, "sources/") && base != "source.yaml":
			t.Errorf("%s: only source.yaml is embedded from a source", name)
		case strings.HasPrefix(base, "test_") || strings.HasSuffix(base, "_test.go") || strings.Contains(name, "/testdata/"):
			t.Errorf("test file %s is embedded", name)
		}
	}
	// A host installs the SDK's packages from these.
	for _, name := range []string{"sdk/python/pyproject.toml", "sdk/python/uv.lock"} {
		if !slices.Contains(files, name) {
			t.Errorf("%s is not embedded", name)
		}
	}
	// The checkout has test files of each kind, so the check above has
	// something to keep out.
	for _, pattern := range []string{"scrapers/*/test_*.py", "scrapers/*/*_test.go", "sdk/python/test_*.py"} {
		if found, _ := filepath.Glob(pattern); len(found) == 0 {
			t.Errorf("no file in the checkout matches %s", pattern)
		}
	}
	// A new SDK module must be added to the embed list by hand.
	modules, err := filepath.Glob("sdk/python/*.py")
	if err != nil || len(modules) == 0 {
		t.Fatalf("no SDK modules found: %v", err)
	}
	for _, module := range modules {
		module = filepath.ToSlash(module)
		if !strings.HasPrefix(path.Base(module), "test_") && !slices.Contains(files, module) {
			t.Errorf("%s is not embedded: add it to embed.go", module)
		}
	}
}

// A host that loads only the embedded catalog learns from it how each
// contributed scraper is started. The runtime comes from the scraper's
// files, so those files must be embedded for it to be known.
func TestEmbeddedRuntimes(t *testing.T) {
	c, err := catalog.Load(meetingscrapers.FS)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[catalog.Runtime]bool{}
	for _, id := range c.SourceIDs() {
		r, err := c.Resolve(id)
		if err != nil {
			t.Errorf("%s: %v", id, err)
			continue
		}
		seen[r.Runtime] = true
		switch {
		case r.Native && r.Runtime != "":
			t.Errorf("%s: native kind %s has runtime %q", id, r.Scraper, r.Runtime)
		case !r.Native && r.Runtime != catalog.Python && r.Runtime != catalog.Go:
			t.Errorf("%s: scraper %s has runtime %q, want %q or %q", id, r.Scraper, r.Runtime, catalog.Python, catalog.Go)
		}
	}
	// Both kinds of scraper are in the catalog, so both embed patterns are tested.
	if !seen[catalog.Python] || !seen[catalog.Go] {
		t.Errorf("runtimes resolved: %v, want a Python and a Go scraper among them", seen)
	}
	if _, err := c.Resolve("no-such-source"); !errors.Is(err, catalog.ErrNoSource) {
		t.Errorf("unknown id: %v", err)
	}
}

// Materialize only the embedded SDK and one fixture scraper, as a host would.
func TestEmbeddedDirectedPython(t *testing.T) {
	python, err := runner.FindPython(".")
	if err != nil {
		t.Skip(err)
	}
	root := t.TempDir()
	write := func(name string, data []byte) {
		t.Helper()
		file := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"sdk/python/runner.py", "sdk/python/directed.py", "sdk/python/emb.py"} {
		data, err := meetingscrapers.FS.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		write(name, data)
	}
	write("scrapers/calendar/parser.py", []byte(`
def run(client, start):
    listing = client.get(start["base_url"] + "/calendar")
    token = listing["body"].decode()
    search = client.post_form(start["base_url"] + "/search", {"cursor": [token]})
    return {"complete": True, "seen": [search["body"].decode()]}
`))

	local := runner.Local{Root: root, Python: python}
	start := directed.Start{Source: "town", BaseURL: "https://example.org", MaxRequests: 2}
	requests := []directed.Request{
		{ID: 1, Method: "GET", URL: "https://example.org/calendar"},
		{ID: 2, Method: "POST", URL: "https://example.org/search", Form: map[string][]string{"cursor": {"next-token"}}},
	}
	replies := []string{"next-token", "known-meeting"}
	calls := 0
	got, err := local.RunDirected(t.Context(), "calendar", start, func(_ context.Context, req directed.Request) (directed.Response, error) {
		if calls >= len(requests) || !reflect.DeepEqual(req, requests[calls]) {
			t.Fatalf("unexpected request %d: %+v", calls+1, req)
		}
		body := replies[calls]
		calls++
		return directed.Response{Status: 200, URL: req.URL, Body: []byte(body)}, nil
	})
	want := directed.Result{Complete: true, Seen: []string{"known-meeting"}}
	if err != nil || !reflect.DeepEqual(got, want) || calls != len(requests) {
		t.Fatalf("got %+v with %d calls and error %v, want %+v and %d calls", got, calls, err, want, len(requests))
	}
}
