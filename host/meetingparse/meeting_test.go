package meetingparse

import (
	"strings"
	"testing"
	"time"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/meeting"
)

// Titles that differ only in the "Meeting" suffix and the punctuation after
// it name one body.
func TestBodyFromTitle(t *testing.T) {
	for title, want := range map[string]string{
		"Town Council Meeting: December 1, 2027":                        "Town Council",
		"Town Council: November 5, 2025":                                "Town Council",
		"Town Council  Meeting:  November 5, 2025":                      "Town Council",
		"Planning Commission Meeting: November 19, 2026 (Cancelled)":    "Planning Commission",
		"Board of Directors Meeting, May 19, 2026":                      "Board of Directors",
		"Special Town Council Meeting in Closed Session: June 11, 2026": "Special Town Council Meeting in Closed Session",
	} {
		if got := BodyFromTitle(title); got != want {
			t.Errorf("BodyFromTitle(%q) = %q, want %q", title, got, want)
		}
	}
}

// The source's midnight, clock time and video join must agree even when
// midnight in the source's time zone is on the previous UTC day.
func TestLocalMeetingDate(t *testing.T) {
	loc := time.FixedZone("UTC+10", 10*60*60)
	const title = "Board Meeting, May 19, 2026 - 9:00am"
	midnight := time.Date(2026, time.May, 18, 14, 0, 0, 0, time.UTC)
	if got := TitleDate(title, loc); got != midnight {
		t.Errorf("listing date = %v, want %v", got, midnight)
	}
	start, hasTime, err := DateTime(title, loc)
	if err != nil || !hasTime || start != midnight.Add(9*time.Hour) {
		t.Fatalf("DateTime = %v, %t, %v", start, hasTime, err)
	}

	// The first entry only has a publication time, the second one only a
	// title date. Both name the same local day.
	const feed = `<rss><channel>
		<item><pubDate>Mon, 18 May 2026 23:00:00 +0000</pubDate><link>https://example.org/video</link></item>
		<item><title>Board - May 19, 2026</title><link>https://example.org/video?clip_id=77</link></item>
	</channel></rss>`
	videos, err := ParseGranicusRSS(strings.NewReader(feed), loc)
	if err != nil || len(videos) != 2 {
		t.Fatalf("videos = %v, err = %v", videos, err)
	}
	for _, v := range videos {
		if v.Date != midnight || v.DateKey != "2026-05-19" {
			t.Errorf("unexpected video date in %+v", v)
		}
	}
	ref := IndexVideosByDate(videos)["2026-05-19"].Artifact()
	if ref.Key != "video-2026-05-19" || ref.URL != "https://example.org/video" || !ref.External || ref.Kind != meeting.KindVideo {
		t.Errorf("expected the first video with a date-derived key, got %+v", ref)
	}
}
