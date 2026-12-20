package replay

import (
	"strings"
	"testing"
)

func TestReadSuite(t *testing.T) {
	const minimal = "from: 2026-01-01\nnow: 2026-01-02\nmeetings: 0\nrequests: {listings: 1, per_meeting: 0}\n"
	for _, valid := range []string{minimal, minimal + "accept: {listing: [{file: a.html, meetings: 0}, {file: b.html, meetings: 3, problems: 1}]}"} {
		if _, err := readSuite(strings.NewReader(valid)); err != nil {
			t.Fatal(err)
		}
	}
	for _, invalid := range []string{
		strings.ReplaceAll(minimal, "meetings: 0", ""),
		strings.ReplaceAll(minimal, "now: 2026-01-02\n", ""),
		strings.ReplaceAll(minimal, "requests: {listings: 1, per_meeting: 0}\n", ""),
		strings.ReplaceAll(minimal, "listings: 1, ", ""),
		strings.ReplaceAll(minimal, ", per_meeting: 0", ""),
		strings.ReplaceAll(minimal, "per_meeting: 0", "per_meeting: -1"),
		strings.ReplaceAll(minimal, "per_meeting: 0", "per_meting: 0"),
		minimal + "to: 2025-01-01",
		minimal + "pagination: {list.json: {}}",
		minimal + "details: {/event: {}}",
		minimal + "details: {sample: {inline: true, documents: 0}}",
		minimal + "details: {sample: {listed_start: 2026-01-02, inline: true, documents: 0}}",
		minimal + "details: {/event: {documents: 0, statsu: scheduled}}",
		minimal + "details: {/event: {artifacts: {a: {knid: agenda}}}}",
		minimal + "details: {/event: {artifacts: {a: {kind: minutes, covers: 2026-01-01}}}}",
		minimal + "---\nmeetings: 1",
		// Saved pages live in fixtures/; the directory is not configurable.
		minimal + "fixture_dir: snapshots",
		minimal + "accept: {listing: [{file: a.html}]}",
		minimal + "accept: {listing: [{meetings: 1}]}",
		minimal + "accept: {listing: [{file: a.html, meetings: 1, problems: -1}]}",
		minimal + "accept: {detail: [{file: a.html, meetings: 1}]}",
		minimal + "accept: {listing: [{file: a.html, meetings: 1, rows: 2}]}",
	} {
		if _, err := readSuite(strings.NewReader(invalid)); err == nil {
			t.Errorf("accepted invalid fixture suite:\n%s", invalid)
		}
	}
}
