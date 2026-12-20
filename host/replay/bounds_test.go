package replay

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/catalog"
	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/meeting"
	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/runner"
	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/walker"
)

// Run synthetic cases through the full process and fixture transport.
func calendar(t *testing.T, parser string, pages map[string]string) *site {
	t.Helper()
	_, cfg, run := synthetic(t, "America/Los_Angeles", `base_url: https://example.invalid
format: json
listings:
  - url: /list?page={page}
    body: Council
    newest_first: true
`, parser)
	return testSite(t, cfg, run, pages)
}

func TestFilteredPageAndLinkedKey(t *testing.T) {
	s := calendar(t, `
from emb import Meeting, Document, Listing
def listing(page):
    return Listing([Meeting(key="event-42", title="Council", detail="/renamed") for r in page if r=="council"],
                   has_next="other" in page, skipped=page.count("other"))
def detail(page):
    return Meeting(key=page["key"], documents=[
        Document("a", "agenda.pdf", "Agenda", change_token="rev2")
    ])
`, map[string]string{"/list?page=0": `["other"]`, "/list?page=1": `["council"]`, "/renamed": `{"key":"event-42"}`})
	c := s.external()
	rows, err := c.Discover(t.Context(), meeting.Window{})
	if err != nil || len(rows) != 1 || rows[0].SourceKey != "event-42" || walker.DetailPath(rows[0]) != "/renamed" {
		t.Fatalf("filtered walk returned %+v, %v", rows, err)
	}
	m := hydrate(t, c, rows[0])
	if m.SourceURL != s.resolve("/renamed") || len(m.Artifacts) != 1 || m.Artifacts[0].ChangeToken != "rev2" {
		t.Fatalf("wrong linked meeting or change token: %+v", m)
	}
}

func TestWrongCivicClerkDetail(t *testing.T) {
	root := repoRoot(t)
	c, err := catalog.Load(os.DirFS(root))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := c.Resolve("elcerrito")
	if err != nil {
		t.Fatal(err)
	}
	f := &findings{}
	s := loadSite(t.Context(), f, cfg, runner.Local{Root: root, Python: python(t)}, filepath.Join(root, "sources", "elcerrito"))
	const key = "/v1/Events/1206"
	s.pages[s.resolve(key)] = s.pages[s.resolve("/v1/Events/1412")]
	m, err := s.external().Hydrate(t.Context(), meeting.Header{SourceKey: key})
	if err == nil || !strings.Contains(err.Error(), "meeting key mismatch") || len(m.Artifacts) != 0 {
		t.Fatalf("wrong meeting accepted: %+v, %v", m, err)
	}
	if len(f.failures) != 0 {
		t.Error(f.failures)
	}
}

func TestLookbackDay(t *testing.T) {
	s := calendar(t, `
from emb import Listing, Meeting
def listing(page):
    return Listing([Meeting(title=title, start=start, detail=path) for title,start,path in page])
`, map[string]string{"/list?page=0": `[
["Council, May 19, 2026", "", "/title"],
["Council", "2026-05-19", "/date"],
["Council", "2026-05-19T00:00:00", "/midnight"],
["Council", "2026-05-19T13:00:00", "/afternoon"],
["Council", "2026-05-18", "/yesterday"]
]`})
	// Noon in California. Retain date-only meetings, exclude known midnight.
	from := time.Date(2026, 5, 19, 19, 0, 0, 0, time.UTC)
	rows, err := s.external().Discover(t.Context(), meeting.IncrementalWindow(from))
	if err != nil || len(rows) != 3 || rows[0].SourceKey != "/title" || rows[1].SourceKey != "/date" || rows[2].SourceKey != "/afternoon" {
		t.Fatalf("boundary records %+v, %v", rows, err)
	}
}

func TestUndatedLimitAndKeyConflicts(t *testing.T) {
	s := calendar(t, `
from emb import Listing, Meeting
def listing(page):
    rows = [Meeting(title="Council", detail=f"/unknown-{i}") for i in range(432)]
    rows += [
        Meeting(title="Current", detail="/ok", start="2026-12-17"),
        Meeting(title="Complete", key="inline", documents=[], page="/m/inline"),
        Meeting(title="Extra", key="follow", documents=[], attachments_url="/reports", page="/m/follow"),
        Meeting(title="Old A", key="old", documents=[], start="2020-01-01", page="/m/old"),
        Meeting(title="Old B", key="old", documents=[], start="2020-01-01", page="/m/old"),
        Meeting(title="A", detail="/ambiguous", start="2026-12-17"),
        Meeting(title="B", detail="/ambiguous", start="2026-12-17"),
    ]
    return Listing(rows)
`, map[string]string{"/list?page=0": "{}"})
	rows, err := s.external().Discover(t.Context(), meeting.IncrementalWindow(time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)))
	var partial *meeting.PartialError
	if !errors.As(err, &partial) || len(partial.Problems) != 3 || !strings.Contains(err.Error(), "skipped 423 meetings") {
		t.Fatalf("expected two conflicts and one budget gap, got %v", err)
	}
	if len(rows) != 12 || rows[10].SourceKey != "/ok" || rows[11].SourceKey != "inline" {
		t.Fatalf("unexpected retained rows: %v", rows)
	}
	for i, h := range rows[:10] {
		if h.SourceKey != fmt.Sprintf("/unknown-%d", i) {
			t.Errorf("unexpected row %s", h.SourceKey)
		}
	}
}

// The Python helpers and the walker agree end to end: an unreadable row is a
// problem beside the rows that were read, and a linked row's documents join
// its detail page's.
func TestRowProblemsAndRowDocuments(t *testing.T) {
	s := calendar(t, `
from emb import Document, Meeting, StructureError, cursor_listing

def row(r):
    if "title" not in r:
        raise StructureError("Missing title")
    documents = [Document("agenda", r["agenda"], "Agenda")] if "agenda" in r else None
    return Meeting(title=r["title"], detail=r["path"], start=r["start"], documents=documents)

def listing(page):
    return cursor_listing(page, row, more=False, cursor=None)

def detail(page):
    return Meeting(documents=[Document(*d) for d in page])
`, map[string]string{
		"/list?page=0": `[{"title": "A", "path": "/a", "start": "2026-01-06", "agenda": "files/a-agenda.pdf"},
			{"path": "/b"}, {"title": "C", "path": "/c", "start": "2026-01-05"}]`,
		"/a": `[["minutes", "a-minutes.pdf", "Minutes"], ["agenda", "/files/a-agenda.pdf", "Agenda"]]`,
	})
	c := s.external()
	rows, err := c.Discover(t.Context(), meeting.Window{})
	var partial *meeting.PartialError
	if !errors.As(err, &partial) || len(partial.Problems) != 1 || len(rows) != 2 || rows[0].SourceKey != "/a" || rows[1].SourceKey != "/c" {
		t.Fatalf("rows %+v, %v", rows, err)
	}
	if p := partial.Problems[0]; p.Scope != "https://example.invalid/list?page=0 row 2" || p.Detail != "Missing title" {
		t.Errorf("problem %+v", p)
	}
	m := hydrate(t, c, rows[0])
	if len(m.Artifacts) != 2 || m.Artifacts[0].URL != "https://example.invalid/files/a-agenda.pdf" || m.Artifacts[1].URL != "https://example.invalid/a-minutes.pdf" {
		t.Errorf("artifacts %+v", m.Artifacts)
	}
}
