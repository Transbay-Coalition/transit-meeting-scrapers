package replay

import (
	"path/filepath"
	"testing"
)

func TestMixedFormatsAndRows(t *testing.T) {
	root, cfg, run := synthetic(t, "America/Los_Angeles", `base_url: https://example.invalid
detail_format: html
attachments_format: json
listings:
  - url: /calendar
    format: json
    body: Council
`, `
from emb import Listing, Meeting, Document, text

def listing(page):
    return Listing([
        Meeting(title="Special", key="one", start=page["day"], no_meeting_page=True, documents=[]),
        Meeting(title="Council", key="two", start=page["day"], detail="/event",
                cancelled=page["cancelled"], location="Hall"),
    ])

def detail(page):
    return Meeting(documents=[], attachments_url=text(page,"p",required=True))

def attachments(page):
    return [Document("agenda", page["agenda"])]
`)
	dir := filepath.Join(root, "sources", "test")
	write(t, dir, map[string]string{
		"inventory.yaml": `pages:
  /calendar: list.json
  /event: event.html
  /files: files.json
`,
		"fixtures.yaml": `from: 2026-01-01
now: 2026-01-25
meetings: 2
requests: {listings: 1, per_meeting: 2}
details:
  one: {documents: 0}
  two: {location_contains: Hall, status: cancelled, documents: 1}
`,
		"fixtures/list.json":  `{"day":"2026-01-28","cancelled":true}`,
		"fixtures/event.html": `<p>/files</p>`,
		"fixtures/files.json": `{"agenda":"/agenda.pdf"}`,
	})
	r := Verify(t.Context(), Options{Source: cfg, Dir: dir, Runner: run})
	if err := r.Err(); err != nil || r.PhysicalRequests != 3 || r.FollowUpUses != 2 {
		t.Fatalf("report %+v, err %v", r, err)
	}
}
