//go:build unix

package main

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"syscall"
	"testing"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/walker"
)

// The files capture writes are committed, so their mode does not follow the
// umask of the shell that ran it.
func TestCaptureFileModes(t *testing.T) {
	original := http.DefaultTransport
	defer func() { http.DefaultTransport = original }()
	http.DefaultTransport = recordTransport(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, "<html>")
	})
	repository(t, map[string]string{
		"scrapers/demo/scraper.yaml": "base_url: https://example.invalid\nlistings:\n  - url: /archive\n",
		"scrapers/demo/parser.py":    "",
		"sources/demo/source.yaml":   source("demo", "scraper: demo\n"),
	})
	defer syscall.Umask(syscall.Umask(0077))
	if err := run(t.Context(), []string{"capture", "demo", "-listing", "0", "-file", "archive.html"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	if pages, err := walker.LoadInventory("sources/demo"); err != nil || pages["/archive"] != "archive.html" {
		t.Fatalf("inventory %v: %v", pages, err)
	}
	for _, name := range []string{"sources/demo/inventory.yaml", "sources/demo/fixtures/archive.html"} {
		if info, err := os.Stat(name); err != nil || info.Mode().Perm() != 0644 {
			t.Errorf("%s: mode %v, want 0644: %v", name, info.Mode().Perm(), err)
		}
	}
}
