package meetingparse

import (
	"encoding/xml"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/meeting"
)

// Video is one archived-video entry from the Granicus ViewPublisher RSS
// feed, suitable for calendar date matching.
type Video struct {
	Title   string    // verbatim item title
	Link    string    // MediaPlayer.php?...&clip_id=N
	ClipID  string    // Granicus clip id, parsed from Link
	Date    time.Time // meeting date at local midnight (UTC); zero if unparseable
	DateKey string    // "2006-01-02" local date key for joining; "" if unparseable
}

type rssFeed struct {
	Channel struct {
		Items []struct {
			Title   string `xml:"title"`
			Link    string `xml:"link"`
			PubDate string `xml:"pubDate"`
		} `xml:"item"`
	} `xml:"channel"`
}

var (
	clipIDRe   = regexp.MustCompile(`clip_id=(\d+)`)
	rssTitleRe = regexp.MustCompile(`([A-Za-z]{3,9})\s+(\d{1,2}),\s+(\d{4})\s*$`)
)

// ParseGranicusRSS parses a Granicus ViewPublisher feed into date-indexable
// entries. Item titles look like "Municipal Transportation Agency - Jun 16,
// 2026"; the trailing date is the meeting date used for the join, with the
// item pubDate as a fallback.
func ParseGranicusRSS(r io.Reader, loc *time.Location) ([]Video, error) {
	var feed rssFeed
	if err := xml.NewDecoder(r).Decode(&feed); err != nil {
		return nil, fmt.Errorf("parsing granicus RSS: %w", err)
	}
	vids := make([]Video, 0, len(feed.Channel.Items))
	for _, it := range feed.Channel.Items {
		v := Video{Title: strings.TrimSpace(it.Title), Link: strings.TrimSpace(it.Link)}
		if m := clipIDRe.FindStringSubmatch(v.Link); m != nil {
			v.ClipID = m[1]
		}
		v.Date = rssItemDate(v.Title, it.PubDate, loc)
		if !v.Date.IsZero() {
			v.DateKey = v.Date.In(loc).Format("2006-01-02")
		}
		vids = append(vids, v)
	}
	return vids, nil
}

// rssItemDate extracts the meeting date from the item title's trailing
// "Mon D, YYYY", falling back to the RFC1123Z pubDate.
func rssItemDate(title, pubDate string, loc *time.Location) time.Time {
	if m := rssTitleRe.FindStringSubmatch(title); m != nil {
		if t, err := time.ParseInLocation("Jan 2, 2006", m[0], loc); err == nil {
			return t.UTC()
		}
	}
	for _, layout := range []string{time.RFC1123Z, time.RFC1123} {
		if t, err := time.Parse(layout, strings.TrimSpace(pubDate)); err == nil {
			y, mo, d := t.In(loc).Date()
			return time.Date(y, mo, d, 0, 0, 0, 0, loc).UTC()
		}
	}
	return time.Time{}
}

// IndexVideosByDate builds a date-keyed lookup, first entry per date winning.
func IndexVideosByDate(vids []Video) map[string]Video {
	m := make(map[string]Video, len(vids))
	for _, v := range vids {
		if v.DateKey == "" {
			continue
		}
		if _, ok := m[v.DateKey]; !ok {
			m[v.DateKey] = v
		}
	}
	return m
}

// Artifact returns an external video reference. Callers should skip entries
// without a link.
func (v Video) Artifact() meeting.ArtifactRef {
	key := "video-" + v.ClipID
	if v.ClipID == "" {
		key = "video-" + v.DateKey
	}
	return meeting.ArtifactRef{
		Key:      key,
		Kind:     meeting.KindVideo,
		URL:      v.Link,
		Title:    v.Title,
		External: true,
	}
}
