package walker

import (
	"context"
	"errors"
	"net/url"
	"testing"
	"time"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/catalog"
	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/meeting"
)

// check runs pager.advance for its error alone.
func check(p *pager, hasNext bool, next string) error {
	_, _, err := p.advance(0, hasNext, next)
	return err
}

func TestFixedListing(t *testing.T) {
	p := pager{pattern: "/archive"}
	if check(&p, true, "") == nil {
		t.Fatal("a fixed URL must not silently truncate a paginated archive")
	}
	if err := check(&p, false, ""); err != nil {
		t.Fatal(err)
	}
}

type unavailable struct{ hits []string }

func (u *unavailable) Fetch(_ context.Context, url string) ([]byte, error) {
	u.hits = append(u.hits, url)
	return nil, errors.New("offline")
}

func TestInlineAndUnavailableFollowUp(t *testing.T) {
	listing, err := url.Parse("https://example.invalid/archive/list")
	if err != nil {
		t.Fatal(err)
	}
	site := &unavailable{}
	c := Adapter{base: listing, loc: time.UTC, fetcher: site, cfg: catalog.Resolved{Minutes: "current", ClassifyByLabel: true}}
	d := &detail{Title: "Example", Documents: []document{
		{Key: "agenda", Href: "packet.pdf", Label: "Agenda"},
		{Key: "bundle", Href: "minutes.pdf", Label: "Minutes", Kind: meeting.KindPriorMinutes},
		{Key: "audio", Href: "meeting.mp3", External: true, Kind: meeting.KindOther},
	}}
	h := meeting.Header{SourceKey: "event-42", Detail: inlineRecord{page: listing, data: d}}
	m, err := c.Hydrate(t.Context(), h)
	if err != nil || len(site.hits) != 0 || len(m.Artifacts) != 3 || m.Artifacts[0].URL != "https://example.invalid/archive/packet.pdf" ||
		m.Artifacts[1].Kind != meeting.KindPriorMinutes || m.Artifacts[2].Kind != meeting.KindOther || !m.Artifacts[2].External {
		t.Fatalf("inline result %+v, requests %v, err %v", m, site.hits, err)
	}
	d.AttachmentsURL = "/items"
	m, err = c.Hydrate(t.Context(), h)
	var partial *meeting.PartialError
	if !errors.As(err, &partial) || len(partial.Problems) != 1 || !partial.Problems[0].Retryable || len(m.Artifacts) != 3 ||
		len(site.hits) != 1 || site.hits[0] != "https://example.invalid/items" {
		t.Fatalf("expected usable meeting and a retryable gap, got %v, %v, %v", m.Artifacts, site.hits, err)
	}
	d.AttachmentsURL = "https://elsewhere.invalid/items"
	if _, err = c.Hydrate(t.Context(), h); err == nil || len(site.hits) != 1 {
		t.Fatal("cross-origin follow-up was allowed")
	}
}

func TestCursorWalk(t *testing.T) {
	p := pager{pattern: "/feed?after={cursor}", cursor: "0", used: make(map[string]bool)}
	if path, err := p.path(0); err != nil || path != "/feed?after=0" {
		t.Fatalf("first request %q, %v", path, err)
	}
	if err := check(&p, true, "12+3"); err != nil {
		t.Fatal(err)
	}
	if path, err := p.path(1); err != nil || path != "/feed?after=12%2B3" {
		t.Fatalf("second request %q, %v", path, err)
	}
	if check(&p, true, "0") == nil || check(&p, true, "12+3") == nil {
		t.Fatal("accepted a repeated cursor")
	}
	if check(&p, true, "") == nil || check(&p, false, "123") == nil {
		t.Fatal("accepted a cursor inconsistent with has_next")
	}
	if err := check(&p, false, ""); err != nil {
		t.Fatal(err)
	}
}

func TestLocalStart(t *testing.T) {
	loc, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Fatal(err)
	}
	c := Adapter{loc: loc}
	for local, utc := range map[string]string{
		"2026-01-06T18:00:00": "2026-01-07T02:00:00Z",
		"2026-07-21T18:00:00": "2026-07-22T01:00:00Z",
	} {
		if got, err := c.localStart(local); err != nil || got.Format(time.RFC3339) != utc {
			t.Errorf("%q: got %s, %v, want %s", local, got, err, utc)
		}
	}
	if _, err := c.localStart("2026-07-21T18:00:00Z"); err == nil {
		t.Fatal("accepted a UTC instant as local wall time")
	}
}

func TestDetailDayPreservesListingClock(t *testing.T) {
	loc, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Fatal(err)
	}
	c := Adapter{loc: loc}
	u, _ := url.Parse("https://example.invalid/meetings/1")
	h := meeting.Header{StartUTC: time.Date(2026, 12, 17, 19, 0, 0, 0, loc).UTC(), StartLocal: "Dec 17 at 7 pm"}
	got, err := c.resolveDetail(h, u, &detail{LocalStart: "2026-12-17", TimeText: "December 17, 2026"})
	if err != nil || !got.StartUTC.Equal(h.StartUTC) || got.StartLocal != h.StartLocal {
		t.Fatalf("lost precise listing clock: %+v, %v", got.Header, err)
	}
	got, err = c.resolveDetail(h, u, &detail{LocalStart: "2026-12-17T00:00:00"})
	if err != nil || got.StartUTC.In(loc).Hour() != 0 {
		t.Fatalf("explicit midnight ignored: %+v, %v", got.Header, err)
	}
}

// A detail's time_text is a label: it never sets a start, whether or not the
// row gave one.
func TestTimeTextAloneSetsNoStart(t *testing.T) {
	loc, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse("https://example.invalid/meetings/1")
	d := detail{TimeText: "December 18, 2026 at 6:00 pm", Documents: []document{}}
	for _, listed := range []time.Time{time.Date(2026, 12, 17, 19, 0, 0, 0, loc).UTC(), {}} {
		got, err := (&Adapter{loc: loc}).resolveDetail(meeting.Header{StartUTC: listed}, u, &d)
		if err != nil || !got.StartUTC.Equal(listed) || got.confirmedDate || got.StartLocal != d.TimeText {
			t.Errorf("row start %s: got start %s, confirmed %t, label %q, %v; want the row's start, unconfirmed, labelled %q",
				listed, got.StartUTC, got.confirmedDate, got.StartLocal, err, d.TimeText)
		}
	}
}

func TestExplicitItem(t *testing.T) {
	c := Adapter{cfg: catalog.Resolved{ClassifyByLabel: true, Minutes: "current"}}
	page, _ := url.Parse("https://example.invalid")
	for _, kind := range []meeting.Kind{"", meeting.KindStaffReport, meeting.KindVideo} {
		a, err := c.artifact(document{Key: "k", Href: "/file", Title: "See Item 7", Item: "12A", Kind: kind}, page, time.Time{})
		if err != nil || a.ItemLabel != "Item 12A" {
			t.Errorf("explicit alphanumeric item lost: %+v, %v", a, err)
		}
	}
}
