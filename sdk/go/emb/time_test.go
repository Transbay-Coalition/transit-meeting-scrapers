package emb

import (
	"os"
	"strings"
	"testing"
)

func TestLocalTime(t *testing.T) {
	for _, tc := range []struct{ label, layout, local string }{
		{"December 1, 2026 | 6:30pm", "January 2, 2006 | 3:04 PM", "2026-12-01T18:30:00"},
		{"December 1, 2026 | 6:30 PM", "January 2, 2006 | 3:04 PM", "2026-12-01T18:30:00"},
		{"December 1, 2026 | 6:30  am", "January 2, 2006 | 3:04 PM", "2026-12-01T06:30:00"},
		{"december 01, 2026 | 06:30 Pm", "January 2, 2006 | 3:04PM", "2026-12-01T18:30:00"},
		{"12/01/2026 - 06:30 PM", "1/2/2006 - 3:04 pm", "2026-12-01T18:30:00"},
		{"  Tuesday,\n December 1, 2026 - 12:00 AM ", "Monday, January 2, 2006 - 3:04 PM", "2026-12-01T00:00:00"},
		{"1/3/2026 00:00", "1/2/2006 15:04", "2026-01-03T00:00:00"},
		{"2026-01-03 18:30:15", "2006-01-02 15:04:05", "2026-01-03T18:30:15"},
		{"6:30 PM PST, Jan 3 2026", "3:04 PM MST, Jan 2 2006", "2026-01-03T18:30:00"},
		{"1/3/2026", "1/2/2006", "2026-01-03"},
		{"Saturday, January 3, 2026", "Monday, January 2, 2006", "2026-01-03"},
		{"3 Jan 26", "2 Jan 06", "2026-01-03"},
	} {
		got, err := LocalTime(tc.label, tc.layout)
		if err != nil || got.Local != tc.local || got.Label != tc.label {
			t.Errorf("LocalTime(%q, %q) = %+v, %v; want %s with the label kept", tc.label, tc.layout, got, err, tc.local)
		}
	}

	for _, label := range []string{"", "TBD", "13/45/2026", "2/30/2026", "1/3/2026 at noon"} {
		_, err := LocalTime(label, "1/2/2006")
		if got := structureMessage(t, err); got != `Expected "1/2/2006", got "`+label+`"` {
			t.Errorf("label %q: %s", label, got)
		}
	}

	// A layout that cannot yield a local date is a mistake in the code.
	for layout, want := range map[string]string{
		"January 2 3:04 PM":         "needs a year",
		"Monday, 2006 3:04 PM":      "needs a year",
		"January 2006":              "needs a year",
		"2, 2006 3:04 PM":           "needs a year",
		"3:04 PM":                   "needs a year",
		"2006-01-02T15:04:05Z07:00": "has a UTC offset",
		"2006-01-02 15:04 -0700":    "has a UTC offset",
	} {
		_, err := LocalTime("January 2 3:04 PM", layout)
		if err == nil || isStructureError(err) || !strings.Contains(err.Error(), want) {
			t.Errorf("layout %q: got %v, want a plain error containing %q", layout, err, want)
		}
	}
}

func TestLocalISO(t *testing.T) {
	for value, local := range map[string]string{
		"2026-12-01T18:30:00.001": "2026-12-01T18:30:00",
		"2026-12-01T18:30:00":     "2026-12-01T18:30:00",
		"2026-12-01T18:30":        "2026-12-01T18:30:00",
	} {
		got, err := LocalISO(value)
		if err != nil || got.Local != local || got.Label != "Tuesday, December 1, 2026 at 6:30 PM" {
			t.Errorf("LocalISO(%q) = %+v, %v", value, got, err)
		}
	}
	if got, _ := LocalISO("2026-01-03T00:05:00"); got.Label != "Saturday, January 3, 2026 at 12:05 AM" || got.Date() != "2026-01-03" {
		t.Errorf("midnight: %+v", got)
	}
	for _, value := range []string{
		"2026-12-01", "2026-12-01T18:30:00Z", "2026-12-01T18:30:00-08:00", "2026-12-01T18:30-0800",
		"2026-12-01T18:30Z", "2026-12-01T18:30:00.5+01",
	} {
		_, err := LocalISO(value)
		if got := structureMessage(t, err); got != `Expected a local date and time, got "`+value+`"` {
			t.Errorf("%s: %s", value, got)
		}
	}
	for _, value := range []string{"", "unknown", "1/2/2026", "2026-02-30T10:00:00", "2026-12-01T25:00", "2026-12-01 18:30", "T", "TZ"} {
		_, err := LocalISO(value)
		if got := structureMessage(t, err); got != `Invalid local timestamp "`+value+`"` {
			t.Errorf("%s: %s", value, got)
		}
	}
}

func TestStartDate(t *testing.T) {
	for local, want := range map[string]string{"": "", "2026-01-03": "2026-01-03", "2026-01-03T18:30:00": "2026-01-03"} {
		if got := (Start{Local: local}).Date(); got != want {
			t.Errorf("Start{%q}.Date() = %q", local, got)
		}
	}
}

// The labels are shared with the Python SDK's test, so both read the same
// labels as cancelled.
func TestCancelled(t *testing.T) {
	data, err := os.ReadFile("../../testdata/helpers/cancelled.json")
	if err != nil {
		t.Fatal(err)
	}
	var labels struct {
		Cancelled    [][]string `json:"cancelled"`
		NotCancelled [][]string `json:"not_cancelled"`
	}
	if err := strict(data, &labels); err != nil || len(labels.Cancelled) == 0 || len(labels.NotCancelled) == 0 {
		t.Fatalf("%+v, %v", labels, err)
	}
	for _, l := range labels.Cancelled {
		if !Cancelled(l...) {
			t.Errorf("%q is not read as cancelled", l)
		}
	}
	for _, l := range labels.NotCancelled {
		if Cancelled(l...) {
			t.Errorf("%q is read as cancelled", l)
		}
	}
}

func TestFilename(t *testing.T) {
	for href, want := range map[string]string{
		"/a%20b.PDF?q=1":                         "a b.PDF",
		"https://example.gov/files/agenda.pdf#2": "agenda.pdf",
		"/files/packet/":                         "packet",
		"/files/a%2Fb.pdf":                       "a/b.pdf",
		"report.pdf":                             "report.pdf",
		"/":                                      "",
		"":                                       "",
		"https://example.gov":                    "",
		"?page=2":                                "",
		"/bad%zz":                                "",
	} {
		if got := Filename(href); got != want {
			t.Errorf("Filename(%q) = %q, want %q", href, got, want)
		}
	}
}
