// Package main reads the Hyland OnBase Agenda Online search results.
package main

import (
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/sdk/go/directed"
	"github.com/Transbay-Coalition/transit-meeting-scrapers/sdk/go/emb"
)

// verificationTokenName is the hidden anti-forgery field on the Meetings form
// page and the matching field required on the search POST.
const verificationTokenName = "__RequestVerificationToken"

// parseVerificationToken extracts the hidden __RequestVerificationToken value
// from the GET /{slug}/Meetings form page. The token (~108 chars) must be
// echoed back on the search POST alongside the session's anti-forgery cookie.
func parseVerificationToken(r io.Reader) (string, error) {
	doc, err := emb.ParseHTML(r)
	if err != nil {
		return "", fmt.Errorf("hyland: parsing form page: %w", err)
	}
	var token string
	doc.Find(`input[name="` + verificationTokenName + `"]`).EachWithBreak(func(_ int, s *emb.Selection) bool {
		if v, ok := s.Attr("value"); ok && strings.TrimSpace(v) != "" {
			token = strings.TrimSpace(v)
			return false
		}
		return true
	})
	if token == "" {
		return "", fmt.Errorf("hyland: no %s hidden input found", verificationTokenName)
	}
	return token, nil
}

// meetingRow is one parsed meeting from the search-results table.
type meetingRow struct {
	MeetingID  int       // data-meeting-id
	Name       string    // td[data-sortable-type=mtgName] text (body + title)
	StartUTC   time.Time // from the mtgTime td's data-sortable-data (Unix epoch seconds)
	StartLocal string    // the mtgTime td's inner text, e.g. "7/8/2026 2:00:00 PM"
	Cancelled  bool      // row flagged cancelled (class or name marker)

	// AgendaHref and PacketHref are the row's Downloadfile links, verbatim and
	// possibly relative. EMPTY MEANS THE DOCUMENT DOES NOT EXIST: the portal
	// renders these anchors only for a meeting that has published that
	// document, which is the only existence signal the listing carries and the
	// reason the connector must not synthesise these URLs from the meeting id.
	AgendaHref string
	PacketHref string
}

// agendaDocLinkPrefix and packetLinkPrefix are the id prefixes the portal gives
// the two per-row document anchors ("lnkMeetingAgendaDoc_1663"). The sibling
// "lnkMeetingAgenda_{id}" is the HTML meeting page, not a document, so the
// agenda prefix carries the "Doc" suffix deliberately.
const (
	agendaDocLinkPrefix = "lnkMeetingAgendaDoc_"
	packetLinkPrefix    = "lnkAgendaPacket_"
)

// parseListing parses a search-results page into deduplicated meeting rows.
// Each meeting is one <tr class="meeting-row" data-meeting-id="{id}">. The
// responsive layout can repeat the same meeting id across breakpoint markup,
// so rows are deduplicated by meeting id, first occurrence winning.
func parseListing(r io.Reader) ([]meetingRow, []directed.Problem, error) {
	doc, err := emb.ParseHTML(r)
	if err != nil {
		return nil, nil, fmt.Errorf("hyland: parsing listing: %w", err)
	}

	var rows []meetingRow
	var gaps []directed.Problem
	bad := func(i int, reason string) {
		gaps = append(gaps, directed.Problem{Scope: fmt.Sprintf("listing row %d", i+1), Detail: reason})
	}
	seen := map[int]bool{}

	doc.Find("tr.meeting-row").Each(func(i int, tr *emb.Selection) {
		idStr, _ := tr.Attr("data-meeting-id")
		id, err := strconv.Atoi(strings.TrimSpace(idStr))
		if err != nil || id <= 0 {
			bad(i, "invalid meeting ID")
			return
		}
		if seen[id] {
			return
		}

		name := strings.TrimSpace(tr.Find(`td[data-sortable-type="mtgName"]`).First().Text())
		if name == "" {
			bad(i, "missing meeting name")
			return
		}

		timeTD := tr.Find(`td[data-sortable-type="mtgTime"]`).First()
		local := strings.TrimSpace(timeTD.Text())
		var start time.Time
		if epoch, ok := timeTD.Attr("data-sortable-data"); ok {
			if secs, err := strconv.ParseInt(strings.TrimSpace(epoch), 10, 64); err == nil && secs > 0 {
				start = time.Unix(secs, 0).UTC()
			}
		}

		if start.IsZero() {
			bad(i, "missing meeting start")
			return
		}
		seen[id] = true
		rows = append(rows, meetingRow{
			MeetingID:  id,
			Name:       name,
			StartUTC:   start,
			StartLocal: local,
			Cancelled:  isCancelled(tr, name),
			AgendaHref: firstHrefWithIDPrefix(tr, agendaDocLinkPrefix),
			PacketHref: firstHrefWithIDPrefix(tr, packetLinkPrefix),
		})
	})

	// A search that matches no meetings (the common quiet-window case for an
	// incremental pass) still renders the results shell, including the results
	// footer/message. Its absence means the response is not a Hyland search
	// results page — an auth wall, an error page, or a redesign served as 200 —
	// which must not be reported as an empty success.
	if len(rows) == 0 && doc.Find("#footer-results-message").Length() == 0 {
		return nil, nil, fmt.Errorf("hyland: search results shell (#footer-results-message) absent")
	}
	return rows, gaps, nil
}

// firstHrefWithIDPrefix returns the href of the first anchor in tr whose id
// starts with prefix, or "" when the row has none. The responsive layout
// repeats every anchor once per Bootstrap breakpoint, id and all, so the
// duplicates are identical and the first is as good as any.
func firstHrefWithIDPrefix(tr *emb.Selection, prefix string) string {
	var href string
	tr.Find(`a[id^="` + prefix + `"]`).EachWithBreak(func(_ int, a *emb.Selection) bool {
		if v, ok := a.Attr("href"); ok && strings.TrimSpace(v) != "" {
			href = strings.TrimSpace(v)
			return false
		}
		return true
	})
	return href
}

// isCancelled reports whether a meeting row is flagged cancelled, by either a
// "cancelled" CSS class on the row or a cancel marker in the meeting name.
func isCancelled(tr *emb.Selection, name string) bool {
	if cls, ok := tr.Attr("class"); ok && strings.Contains(strings.ToLower(cls), "cancel") {
		return true
	}
	return isCancelledName(name)
}

// isCancelledName reports whether a meeting name carries a cancellation marker.
func isCancelledName(name string) bool {
	return strings.Contains(strings.ToLower(name), "cancel")
}
