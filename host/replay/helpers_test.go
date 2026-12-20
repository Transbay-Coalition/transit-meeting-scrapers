package replay

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/catalog"
	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/meeting"
	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/runner"
	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/walker"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	return root
}

// python fails the test when the SDK's environment is missing. Skipping
// would let a suite that ran no parser look green.
func python(t *testing.T) string {
	t.Helper()
	path, err := runner.FindPython(repoRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func write(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
}

// synthetic lays out a one-scraper, one-source repository in a temporary
// directory and returns its root, the resolved source and a runner that
// starts the real Python runner on the test's parser.
func synthetic(t *testing.T, timezone, scraper, parser string) (string, catalog.Resolved, walker.Runner) {
	t.Helper()
	root := t.TempDir()
	write(t, root, map[string]string{
		"scrapers/test/scraper.yaml": scraper,
		"scrapers/test/parser.py":    parser,
		"sources/test/source.yaml": "id: test\nname: Test\ntimezone: " + timezone +
			"\njurisdiction: {cities: [berkeley]}\nscraper: test\n",
	})
	if err := os.MkdirAll(filepath.Join(root, "sdk"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(repoRoot(t), "sdk", "python"), filepath.Join(root, "sdk", "python")); err != nil {
		t.Fatal(err)
	}
	c, err := catalog.Load(os.DirFS(root))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := c.Resolve("test")
	if err != nil {
		t.Fatal(err)
	}
	return root, cfg, runner.Local{Root: root, Python: python(t)}
}

// testSite serves the given routes. Anything a walk records as a failed
// expectation, such as a request for a page that was not supplied, fails
// the test.
func testSite(t *testing.T, cfg catalog.Resolved, run walker.Runner, pages map[string]string) *site {
	t.Helper()
	f := &findings{}
	t.Cleanup(func() {
		for _, failure := range f.failures {
			t.Error(failure)
		}
	})
	s := newSite(t.Context(), f, cfg, run, "")
	for route, body := range pages {
		s.pages[s.resolve(route)] = []byte(body)
	}
	return s
}

func hydrate(t *testing.T, c *walker.Adapter, h meeting.Header) meeting.Meeting {
	t.Helper()
	m, err := c.Hydrate(t.Context(), h)
	if err != nil {
		t.Fatalf("%s: %v", h.SourceKey, err)
	}
	return m
}
