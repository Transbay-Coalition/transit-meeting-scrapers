package emb

import (
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"
)

const (
	dateLayout    = "2006-01-02"
	secondsLayout = "2006-01-02T15:04:05"
	labelLayout   = "Monday, January 2, 2006 at 3:04 PM"
)

var cancelledWord = regexp.MustCompile(`(?i)\bcancell?(ed|ation)\b`)

// Cancelled reports whether any label contains one of the words
// "cancelled", "canceled", "cancellation" or "cancelation", in any case.
func Cancelled(labels ...string) bool {
	for _, label := range labels {
		if cancelledWord.MatchString(label) {
			return true
		}
	}
	return false
}

// Reference instants for finding out which fields a layout prints. Each
// differs from layoutBase in one respect and shares its weekday.
var (
	layoutBase  = time.Date(2001, 2, 3, 4, 5, 6, 0, time.UTC)
	layoutClock = layoutBase.Add(13 * time.Hour)
	layoutYear  = time.Date(2029, 2, 3, 4, 5, 6, 0, time.UTC)
	layoutMonth = time.Date(2001, 3, 3, 4, 5, 6, 0, time.UTC)
	layoutDay   = time.Date(2001, 2, 10, 4, 5, 6, 0, time.UTC)
	layoutZone  = time.Date(2001, 2, 3, 4, 5, 6, 0, time.FixedZone("UTC", 3600))
)

func prints(layout string, other time.Time) bool {
	return layoutBase.Format(layout) != other.Format(layout)
}

var meridiem = regexp.MustCompile(`(?i)(\d)\s*([ap]m)\b`)

// LocalTime parses a printed local date or date and time. layout is a Go
// reference-time layout ("January 2, 2006 3:04 PM"); see the time package.
// The returned Start keeps label as printed and holds a date-only Local when
// layout has no clock.
//
// Before parsing, runs of whitespace in label become one space, and an am/pm
// marker after a digit is matched to the layout's case and spacing, so
// "6:30pm" parses with "3:04 PM".
//
// A label that does not match is a *StructureError. A layout without a year,
// month and day, or with a numeric UTC offset, is a mistake in the scraper
// and returns a plain error.
func LocalTime(label, layout string) (Start, error) {
	if !prints(layout, layoutYear) || !prints(layout, layoutMonth) || !prints(layout, layoutDay) {
		return Start{}, fmt.Errorf("emb.LocalTime: layout %q needs a year, a month and a day", layout)
	}
	if prints(layout, layoutZone) {
		return Start{}, fmt.Errorf("emb.LocalTime: layout %q has a UTC offset; a start is a local wall time", layout)
	}
	value := strings.Join(strings.Fields(label), " ")
	if at := strings.Index(strings.ToUpper(layout), "PM"); at >= 0 {
		upper := layout[at:at+2] == "PM"
		space := at > 0 && layout[at-1] == ' '
		value = meridiem.ReplaceAllStringFunc(value, func(found string) string {
			marker := found[len(found)-2:]
			if upper {
				marker = strings.ToUpper(marker)
			} else {
				marker = strings.ToLower(marker)
			}
			if space {
				marker = " " + marker
			}
			return found[:1] + marker
		})
	}
	t, err := time.Parse(layout, value)
	if err != nil {
		return Start{}, StructureErrorf("Expected %q, got %q", layout, label)
	}
	if prints(layout, layoutClock) {
		return Start{Local: t.Format(secondsLayout), Label: label}, nil
	}
	return Start{Local: t.Format(dateLayout), Label: label}, nil
}

var utcOffset = regexp.MustCompile(`(Z|[+-]\d{2}(:?\d{2})?)$`)

func parseLocalISO(value string) (time.Time, error) {
	// time.Parse accepts fractional seconds after a seconds field.
	for _, layout := range []string{secondsLayout, "2006-01-02T15:04"} {
		if t, err := time.Parse(layout, value); err == nil {
			return t, nil
		}
	}
	_, err := time.Parse(dateLayout, value)
	if bare := utcOffset.ReplaceAllString(value, ""); err != nil && bare != value && strings.Contains(bare, "T") {
		for _, layout := range []string{secondsLayout, "2006-01-02T15:04"} {
			if _, err = time.Parse(layout, bare); err == nil {
				break
			}
		}
	}
	if err == nil {
		return time.Time{}, StructureErrorf("Expected a local date and time, got %q", value)
	}
	return time.Time{}, StructureErrorf("Invalid local timestamp %q", value)
}

// LocalISO parses an ISO 8601 local date and time, "2006-01-02T15:04" with
// optional seconds and fraction. A value with a UTC offset or "Z" is a
// *StructureError: the scraper decides what an offset means and removes it.
// The Start's Label is the time written out ("Tuesday, December 1, 2026 at
// 6:30 PM").
func LocalISO(value string) (Start, error) {
	t, err := parseLocalISO(value)
	if err != nil {
		return Start{}, err
	}
	return Start{Local: t.Format(secondsLayout), Label: t.Format(labelLayout)}, nil
}

// Filename returns the unescaped last path segment of a link, or "" when
// there is none.
func Filename(href string) string {
	u, err := url.Parse(href)
	if err != nil {
		return ""
	}
	name := path.Base(u.EscapedPath())
	if name == "." || name == "/" {
		return ""
	}
	if plain, err := url.PathUnescape(name); err == nil {
		return plain
	}
	return name
}
