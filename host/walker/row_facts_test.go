package walker

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/catalog"
)

func TestMixedRowFacts(t *testing.T) {
	cfg := town(catalog.Listing{URL: "/list", Body: "Board"})
	const inline = `{"title":"Board","key":"one","local_start":"2026-03-01","no_meeting_page":true,"inline_detail":{"documents":[]}}`
	const link = `{"title":"Board","detail":"/two","local_start":"2026-03-02","cancelled":true,"location":"Hall"}`
	c, s := walk(t, cfg, map[string]string{"/list": listingOf(inline, link), "/two": `{"version":1,"detail":{"documents":[{"key":"agenda","href":"agenda.pdf"}]}}`})
	rows, err := c.Discover(t.Context(), year2026)
	if err != nil || len(rows) != 2 || !rows[0].NoFetch || rows[1].NoFetch {
		t.Fatalf("rows %+v, %v", rows, err)
	}
	if _, err := c.Hydrate(t.Context(), rows[0]); err != nil {
		t.Fatal(err)
	}
	m, err := c.Hydrate(t.Context(), rows[1])
	if err != nil || m.Status != "cancelled" || m.Location != "Hall" || len(m.Artifacts) != 1 || m.Artifacts[0].URL != origin+"/agenda.pdf" {
		t.Fatalf("meeting %+v, %v", m, err)
	}
	if !slices.Equal(s.hits, []string{origin + "/list", origin + "/two"}) {
		t.Fatal(s.hits)
	}
}

func TestLinkedRowMerging(t *testing.T) {
	const a = `{"title":"Board","detail":"/m","local_start":"2026-03-02","cancelled":true,"location":"Hall"}`
	b := linked("/m", "2026-03-02T19:30:00")
	b = strings.Replace(b, "Council", "Board", 1)
	for _, rows := range [][]string{{a, b}, {b, a}} {
		for _, loc := range []string{"", "Hall", "Library"} {
			c, _ := walk(t, twoLists(), map[string]string{"/upcoming": listingOf(rows[0]), "/archive": listingOf(rows[1]), "/m": fmt.Sprintf(`{"version":1,"detail":{"location":%q,"cancelled":false,"documents":[]}}`, loc)})
			headers, err := c.Discover(t.Context(), year2026)
			if err != nil || len(headers) != 1 {
				t.Fatalf("headers %+v, %v", headers, err)
			}
			m, err := c.Hydrate(t.Context(), headers[0])
			if m.Status != "cancelled" {
				t.Fatalf("lost listing cancellation: %+v", m)
			}
			if loc == "Library" {
				p := problemsOf(t, err)
				if len(p) != 1 || !strings.Contains(p[0].Detail, "Hall") || !strings.Contains(p[0].Detail, "Library") || m.Location != loc {
					t.Fatalf("meeting %+v, %v", m, err)
				}
			} else if err != nil || m.Location != "Hall" {
				t.Fatalf("meeting %+v, %v", m, err)
			}
		}
	}
	c, _ := walk(t, twoLists(), map[string]string{"/upcoming": listingOf(a), "/archive": listingOf(strings.Replace(a, "Hall", "Annex", 1))})
	if h, err := c.Discover(t.Context(), year2026); len(h) != 0 || err == nil || !strings.Contains(err.Error(), "location") {
		t.Fatalf("conflicting rows %+v, %v", h, err)
	}
}

func TestLinkedRowEvidence(t *testing.T) {
	cfg := town(catalog.Listing{URL: "/list", Body: "Board"})
	hash := func(path, fields string) string {
		row := fmt.Sprintf(`{"title":"Board","key":"stable","detail":%q,"local_start":"2026-03-02"%s}`, path, fields)
		return evidenceOf(t, cfg, map[string]string{"/list": listingOf(row)})
	}
	base := hash("m?a=1", "")
	if base != hash(origin+"/m?a=1#top", "") || !strings.HasPrefix(base, "3:") {
		t.Fatalf("equivalent detail links differ or version is wrong: %s", base)
	}
	for _, got := range []string{hash("/move?a=1", ""), hash("/m?a=2", ""), hash("m?a=1", `,"location":"Hall"`), hash("m?a=1", `,"cancelled":true`)} {
		if got == base {
			t.Fatal("unchanged linked evidence")
		}
	}
}

func TestInvalidRowFacts(t *testing.T) {
	spec := catalog.Listing{URL: "/list", Body: "Board"}
	c, _ := walk(t, town(spec), nil)
	inline := &detail{Documents: []document{}}
	for _, r := range []row{
		{Detail: "/m", NoMeetingPage: true},
		{Inline: inline, Page: "/m", NoMeetingPage: true},
		{Inline: inline, Location: "Hall"},
		{Inline: inline, Cancelled: true},
	} {
		r.Title, r.Key = "Board", "key"
		if _, err := c.rowEntry(spec, c.base, r); err == nil {
			t.Errorf("accepted %+v", r)
		}
	}
}
