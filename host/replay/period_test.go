package replay

import (
	"path/filepath"
	"testing"
)

func TestVerifyPeriodListings(t *testing.T) {
	root, cfg, run := synthetic(t, "America/Los_Angeles", `base_url: https://example.invalid
format: json
listings:
  - url: /meetings?Year={year}
    body: Council
  - url: /calendar/-curm-{month}/-cury-{year}
    period: month
    body: Council
`, `
from emb import Listing, Meeting

def listing(page):
    meetings = [Meeting(title="Council", start=row["start"], detail=row["path"])
                for row in page if row["category"] == "Council"]
    return Listing(meetings, skipped=len(page)-len(meetings))

def detail(page):
    return Meeting(location=page["location"], documents=[])
`)
	dir := filepath.Join(root, "sources", "test")
	const grid = `[{"category":"Council","start":"2024-02-29T18:00:00","path":"/event/7"},{"category":"Sports"}]`
	write(t, dir, map[string]string{
		"inventory.yaml": `pages:
  /meetings?Year=2024: year.json
  /calendar/-curm-1/-cury-2024: jan.json
  /calendar/-curm-2/-cury-2024: feb.json
  /calendar/-curm-3/-cury-2024: mar.json
  /event/7: detail.json
`,
		"fixtures.yaml": `from: 2024-01-31T23:00:00-08:00
to: 2024-04-01T00:00:00-07:00
now: 2024-02-28T12:00:00-08:00
meetings: 1
requests: {listings: 4, per_meeting: 1}
details:
  /event/7: {location_contains: "City Hall"}
`,
		"fixtures/year.json":   grid,
		"fixtures/jan.json":    "[]",
		"fixtures/feb.json":    grid,
		"fixtures/mar.json":    grid,
		"fixtures/detail.json": `{"location":"City Hall"}`,
	})
	if err := Verify(t.Context(), Options{Source: cfg, Dir: dir, Runner: run}).Err(); err != nil {
		t.Fatal(err)
	}
}
