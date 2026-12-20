package replay

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/meeting"
)

// Exercise validation through the same parser process used for real fixtures.
func TestInlineValidation(t *testing.T) {
	_, cfg, run := synthetic(t, "UTC", `base_url: https://example.invalid
format: json
listings: [{url: /meetings, body: Council, no_meeting_page: true}]
`, `
from emb import Listing, Meeting, Document, local_iso

def listing(page):
    return Listing([
        Meeting(key="same", title=title, start=local_iso("2026-01-01T12:00:00"),
                documents=[Document(*doc) for doc in docs])
        for title, docs in page
    ])
`)
	for _, tc := range []struct{ data, problem string }{
		{`[["Town",[]],["Town",[]]]`, ""},
		{`[["Town",[]],["Special",[]]]`, "conflicting meetings"},
		// Rows of one meeting union their documents.
		{`[["Town",[]],["Town",[["a","/a","Agenda"]]]]`, ""},
		{`[["Town",[["a","/a","Agenda","", "",false,"made_up"]]]]`, "unknown kind"},
	} {
		s := testSite(t, cfg, run, map[string]string{"/meetings": tc.data})
		w := meeting.Window{}
		if tc.problem != "" {
			// Even an out-of-window row must be validated locally.
			w.From = time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
		}
		rows, err := s.external().Discover(t.Context(), w)
		if tc.problem == "" {
			if err != nil || len(rows) != 1 || rows[0].Body != "Council" {
				t.Fatalf("identical rows should merge: %v %v", rows, err)
			}
		} else if err == nil || !strings.Contains(err.Error(), tc.problem) {
			t.Errorf("%s: want %q, got %v", tc.data, tc.problem, err)
		}
	}

	// A document whose href is not a link costs that document alone, with a
	// problem that is not retryable.
	c := testSite(t, cfg, run, map[string]string{"/meetings": `[["Town",[["a","javascript:void(0)","Agenda"],["c","/c","Report"]]]]`}).external()
	rows, err := c.Discover(t.Context(), meeting.Window{})
	var partial *meeting.PartialError
	if !errors.As(err, &partial) || len(rows) != 1 || len(partial.Problems) != 1 || partial.Problems[0].Scope != "same document a" ||
		partial.Problems[0].Retryable || !strings.Contains(partial.Problems[0].Detail, "invalid document") {
		t.Fatalf("rows %v, %v; want the row and one problem for a", rows, err)
	}
	m, err := c.Hydrate(t.Context(), rows[0])
	if err != nil || len(m.Artifacts) != 1 || m.Artifacts[0].Key != "c" {
		t.Errorf("artifacts %+v, %v; want c alone", m.Artifacts, err)
	}

	// One key with two URLs drops that document and keeps the meeting.
	c = testSite(t, cfg, run, map[string]string{"/meetings": `[["Town",[["a","/a","Agenda"],["a","/b","Minutes"],["c","/c","Report"]]]]`}).external()
	rows, err = c.Discover(t.Context(), meeting.Window{})
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows %v, %v", rows, err)
	}
	m, err = c.Hydrate(t.Context(), rows[0])
	if !errors.As(err, &partial) || len(partial.Problems) != 1 || partial.Problems[0].Scope != "same document a" ||
		len(m.Artifacts) != 1 || m.Artifacts[0].Key != "c" {
		t.Errorf("artifacts %+v, %v", m.Artifacts, err)
	}
}
