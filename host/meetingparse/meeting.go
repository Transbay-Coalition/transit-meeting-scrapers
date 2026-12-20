// Package meetingparse provides opt-in conventions for normalizing meeting
// metadata after a caller has extracted it from a page.
package meetingparse

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/meeting"
)

var monthDateRe = regexp.MustCompile(
	`(?i)(january|february|march|april|may|june|july|august|september|october|november|december)\s+(\d{1,2}),\s+(\d{4})`)

var monthByName = map[string]time.Month{
	"january": time.January, "february": time.February, "march": time.March,
	"april": time.April, "may": time.May, "june": time.June,
	"july": time.July, "august": time.August, "september": time.September,
	"october": time.October, "november": time.November, "december": time.December,
}

// TitleDate returns midnight in loc as a UTC instant, or zero if the title
// contains no full English month, day and year. Ignore any time in the title.
func TitleDate(title string, loc *time.Location) time.Time {
	y, m, d, _ := splitDate(title)
	if m == 0 {
		return time.Time{}
	}
	return time.Date(y, m, d, 0, 0, 0, 0, loc).UTC()
}

// DateTime parses text such as "Tuesday, May 19, 2026 - 1:00pm" in loc.
// A missing or unreadable clock yields local midnight with hasTime false.
// A missing date is an error so callers can fall back to the listing.
func DateTime(text string, loc *time.Location) (t time.Time, hasTime bool, err error) {
	y, m, d, rest := splitDate(text)
	if m == 0 {
		return time.Time{}, false, fmt.Errorf("no date in %q", text)
	}
	hour, min, hasTime := parseTimeOfDay(rest)
	return time.Date(y, m, d, hour, min, 0, 0, loc).UTC(), hasTime, nil
}

// splitDate returns the calendar date and the trailing text that may name a
// time. A zero month means the text has no recognized date.
func splitDate(text string) (year int, month time.Month, day int, rest string) {
	norm := normalizeDashes(text)
	m := monthDateRe.FindStringSubmatchIndex(norm)
	if m == nil {
		return 0, 0, 0, ""
	}
	name := strings.ToLower(norm[m[2]:m[3]])
	day, _ = strconv.Atoi(norm[m[4]:m[5]])
	year, _ = strconv.Atoi(norm[m[6]:m[7]])
	return year, monthByName[name], day, norm[m[1]:]
}

// normalizeDashes replaces en/em dashes with a plain hyphen and collapses
// runs of whitespace to single spaces.
func normalizeDashes(s string) string {
	s = strings.NewReplacer("–", "-", "—", "-", "−", "-").Replace(s)
	return strings.Join(strings.Fields(s), " ")
}

var clockRe = regexp.MustCompile(`(?i)\d{1,2}(:\d{2})?\s*[ap]\.?m\.?`)

// parseTimeOfDay extracts an hour/minute from the portion of the datetime text
// following the date. It handles "1:00pm", "9:00 am", "noon", "12 noon".
func parseTimeOfDay(s string) (hour, min int, ok bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.TrimLeft(s, "-:  ")
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, 0, false
	}
	if strings.Contains(s, "noon") {
		return 12, 0, true
	}
	if strings.Contains(s, "midnight") {
		return 0, 0, true
	}
	tok := clockRe.FindString(s)
	if tok == "" {
		return 0, 0, false
	}
	compact := strings.ReplaceAll(strings.ReplaceAll(tok, " ", ""), ".", "")
	for _, layout := range []string{"3:04pm", "3pm"} {
		if tt, perr := time.Parse(layout, compact); perr == nil {
			return tt.Hour(), tt.Minute(), true
		}
	}
	return 0, 0, false
}

// bodyDateCutRe finds where a title's trailing date begins, together with the
// separator in front of it: ", May 19, 2026", " - April 3rd 2025". Cutting at
// the date rather than at the first comma is the difference between
// "Engineering, Maintenance, and Safety Committee (EMSC)" and a body called
// "Engineering". The trailing \d{1,2} is required, so a body
// whose name contains a month word — "March Joint Committee" — is not cut.
var bodyDateCutRe = regexp.MustCompile(
	`(?i)[\s,–—-]*\b(january|february|march|april|may|june|july|august|september|october|november|december)\b\s+\d{1,2}`)

// meetingKindRe matches the trailing meeting-type phrase on a title stem:
// "… Meeting", "… regular meeting", "… Special Meeting". Only regular and
// special occur in the corpus. An unseen adjective survives into the body name
// and yields a separate, visible body — the safe direction, since the failure
// is a body a reader can see rather than meetings filed under the wrong one.
var meetingKindRe = regexp.MustCompile(`(?i)\s+(regular\s+|special\s+)?meetings?$`)

// BodyFromTitle removes the date and regular/special meeting suffix from
// titles like "Board of Directors Meeting, May 19, 2026". This convention
// also folds straight and curly apostrophes to preserve one body identity.
func BodyFromTitle(title string) string {
	name := title
	if loc := bodyDateCutRe.FindStringIndex(name); loc != nil {
		name = name[:loc[0]]
	} else if i := strings.Index(name, " - "); i >= 0 {
		// No month-name date to cut at; " - " still separates one, and unlike a
		// bare comma it does not occur inside a body's own name.
		name = name[:i]
	}
	name = apostrophes.Replace(name)
	name = meeting.DisplayBodyName(name)
	// Trim before cutting the suffix too: "Town Council Meeting:" and "Town
	// Council:" name one body.
	name = strings.Trim(name, " -–—:,.")
	name = meetingKindRe.ReplaceAllString(name, "")
	name = strings.Trim(name, " -–—:,.")
	if name == "" {
		// A title that is nothing but a date leaves no stem. Fall back to the
		// whole title so the meeting still lands under something nameable.
		return meeting.DisplayBodyName(apostrophes.Replace(title))
	}
	return name
}

var apostrophes = strings.NewReplacer("'", "", "’", "", "ʼ", "")
