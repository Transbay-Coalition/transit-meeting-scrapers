package replay

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/catalog"
	"github.com/Transbay-Coalition/transit-meeting-scrapers/sdk/go/directed"
)

type testDirectedRun func(context.Context, string, directed.Start, directed.Fetch) (directed.Result, error)

func (f testDirectedRun) RunDirected(ctx context.Context, scraper string, start directed.Start, fetch directed.Fetch) (directed.Result, error) {
	return f(ctx, scraper, start, fetch)
}

func TestVerifyDirectedTrace(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "fixtures"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, contents := range map[string]string{
		"fixtures/list.html": "recorded body",
		"directed.json": `{
			"from": "2026-01-01T00:00:00Z",
			"through": "2026-01-31T00:00:00Z",
			"now": "2026-01-10T00:00:00Z",
			"exchanges": [
				{"request":{"id":1,"method":"GET","url":"/list"},"response":{"status":200},"file":"fixtures/list.html"}
			],
			"result": {"complete":true,"seen":["known"]}
		}`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cfg := catalog.Resolved{ID: "town", Scraper: "calendar", Mode: catalog.ModeDirected}
	for _, test := range []struct {
		url   string
		seen  string
		want  string
		extra bool
	}{
		{url: "/list", seen: "known"},
		{url: "/other", seen: "known", want: "directed request 1"},
		{url: "/list", seen: "different", want: "directed result differs"},
		{seen: "known", want: "used 0 of 1 recorded requests"},
		{url: "/list", seen: "known", extra: true, want: "unexpected directed request 2"},
	} {
		run := testDirectedRun(func(ctx context.Context, scraper string, start directed.Start, fetch directed.Fetch) (directed.Result, error) {
			if scraper != "calendar" || start.Source != "town" || start.Now.Day() != 10 || start.MaxRequests != directed.DefaultMaxRequests {
				t.Fatalf("unexpected start %+v for %q", start, scraper)
			}
			if test.url != "" {
				got, err := fetch(ctx, directed.Request{ID: 1, Method: "GET", URL: test.url})
				if err != nil {
					return directed.Result{}, err
				}
				if got.Status != 200 || string(got.Body) != "recorded body" {
					t.Fatalf("unexpected fixture response %+v", got)
				}
			}
			if test.extra {
				_, err := fetch(ctx, directed.Request{ID: 2, Method: "GET", URL: "/extra"})
				return directed.Result{}, err
			}
			return directed.Result{Complete: true, Seen: []string{test.seen}}, nil
		})
		_, err := VerifyDirected(t.Context(), cfg, dir, run)
		if test.want == "" && err != nil || test.want != "" && (err == nil || !strings.Contains(err.Error(), test.want)) {
			t.Errorf("%s %s: got %v, want %q", test.url, test.seen, err, test.want)
		}
	}
}

func TestVerifyDirectedPythonStart(t *testing.T) {
	for _, tc := range []struct {
		name, fields string
		budget       int
	}{
		{name: "default", budget: 300},
		{name: "overridden", fields: `"max_requests": 4,`, budget: 4},
		{name: "explicit zero and null hints", fields: `"max_requests": 0, "hints": null,`},
		{name: "negative", fields: `"max_requests": -1,`, budget: -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, cfg, local := synthetic(t, "UTC", "mode: directed\nbase_url: https://example.invalid\n", fmt.Sprintf(`
def run(client, start):
    assert start["max_requests"] == %d
    assert start["hints"].get("unknown") is None
    return {"complete": True}
`, tc.budget))
			dir := filepath.Join(root, "sources", "test")
			write(t, dir, map[string]string{"directed.json": `{
				"from": "2026-01-01T00:00:00Z",
				"through": "2026-01-31T00:00:00Z",
				"now": "2026-01-10T00:00:00Z",
				` + tc.fields + `
				"exchanges": [],
				"result": {"complete":true}
			}`})
			_, err := VerifyDirected(t.Context(), cfg, dir, local.(directed.Runner))
			if tc.budget < 0 {
				if err == nil || !strings.Contains(err.Error(), "max_requests must be nonnegative") {
					t.Fatalf("expected a negative budget error, got %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
		})
	}
}
