// Scraper for the AgendaCenter of a CivicPlus city website: the search page
// that lists every body's agendas in a date range. README.md describes it.
package main

import (
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/sdk/go/emb"
)

func main() {
	emb.Run(emb.Scraper{Listing: listing})
}

var (
	categoryID = regexp.MustCompile(`^cat\d+$`)
	agendaFile = regexp.MustCompile(`^/AgendaCenter/ViewFile/Agenda/(_\d{8}-(\d+))$`)
)

func listing(p *emb.Page) (emb.Listing, error) {
	page := p.HTML()
	// The paragraph is on every search page. Only its text says that the
	// search found nothing.
	rows := emb.Rows{Select: "tr.catAgendaRow", Empty: `p.results:contains("No results found")`}
	list := emb.Must(emb.HTMLListing(page, rows, row))
	list.Meetings = merge(list.Meetings)

	// A body's table holds one year. When the dates asked for take in two,
	// the other year is a button that loads its rows with a POST, which the
	// host cannot send. The host asks for one year at a time (range_limit:
	// calendar_year), so a button is expected only for a year outside the
	// dates asked for. Any other year is reported as a problem at the first
	// row of its table. A table without rows gives row 0, which the SDK
	// refuses as a structure error.
	first, last, known := requestedYears(p.URL)
	all := page.Find(rows.Select)
	for _, year := range page.Find("ul.years li:not(.current) button").EachIter() {
		if y, err := strconv.Atoi(strings.TrimSpace(emb.TextOf(year))); known && err == nil && (y < first || y > last) {
			continue
		}
		section := year.Closest("div.listing")
		list.Problems = append(list.Problems, emb.Problem{
			Row: all.IndexOfSelection(section.Find(rows.Select)) + 1,
			Detail: fmt.Sprintf("%s: the page shows one year, so the agendas of %s in these dates were not read",
				emb.Text(section, "h2"), emb.TextOf(year)),
		})
	}
	return list, nil
}

// requestedYears returns the years of the startDate and endDate in the
// page's address. Without both, which years were asked for is not known.
func requestedYears(page string) (first, last int, known bool) {
	u, err := url.Parse(page)
	if err != nil {
		return 0, 0, false
	}
	start, err := time.Parse("01/02/2006", u.Query().Get("startDate"))
	if err != nil {
		return 0, 0, false
	}
	end, err := time.Parse("01/02/2006", u.Query().Get("endDate"))
	if err != nil {
		return 0, 0, false
	}
	return start.Year(), end.Year(), true
}

// row reads one row of a body's table: a file in the Agenda column and,
// beside it, its minutes and a media link. It returns a meeting that holds
// only that row's documents. merge joins the rows of one day.
func row(tr *emb.Selection) (emb.Meeting, error) {
	section := tr.Closest("div.listing")
	category := section.AttrOr("id", "")
	if !categoryID.MatchString(category) {
		return emb.Meeting{}, emb.StructureErrorf("Expected the row in a section with id cat<number>, got %q", category)
	}
	body := emb.Must(emb.RequireText(section, "h2"))
	// Without the list of years, a year that is not shown would go unnoticed.
	emb.Must(emb.Require(section, "ul.years li.current"))

	day := emb.Must(emb.Require(tr, "h3 strong[aria-label]")).AttrOr("aria-label", "")
	start := emb.Must(emb.LocalTime(strings.TrimPrefix(day, "Agenda for "), "January 2, 2006"))

	link := emb.Must(emb.Require(tr, "td:first-child a[href]"))
	href, title := link.AttrOr("href", ""), emb.TextOf(link)
	file := agendaFile.FindStringSubmatch(href)
	if file == nil || title == "" {
		return emb.Meeting{}, emb.StructureErrorf("Unexpected agenda link %q with text %q", href, title)
	}
	// The row's number stays the same when the clerk replaces the file.
	name, id := file[1], file[2]

	// The Download menu repeats the agenda and, for a replaced file, links a
	// page of its earlier versions. Any other entry would be a file that
	// this parser does not return.
	for _, download := range tr.Find("td.downloads a[href]").EachIter() {
		if download.AttrOr("href", "") != href && !download.HasClass("previous") {
			return emb.Meeting{}, emb.StructureErrorf("Unexpected link %q in the Download menu", emb.TextOf(download))
		}
	}
	m := emb.Meeting{
		Key:       category + "-" + start.Date(),
		Title:     body,
		Body:      body,
		Start:     start,
		Cancelled: emb.Cancelled(title),
		SourceURL: "/AgendaCenter", // the search page's own address changes with the dates
		// The title is the clerk's name for the file ("Regular Meeting
		// Agenda", "Public Comment"). No kind is set, so the host classifies
		// the document by its title.
		Documents: []emb.Document{{Key: "agenda-" + id, Href: href, Label: title}},
	}
	// The next two links are icons. Their label is the one for screen readers.
	for _, minutes := range tr.Find("td.minutes a[href]").EachIter() {
		target := minutes.AttrOr("href", "")
		if target != "/AgendaCenter/ViewFile/Minutes/"+name {
			return emb.Meeting{}, emb.StructureErrorf("Unexpected minutes link %q", target)
		}
		m.Documents = append(m.Documents, emb.Document{
			Key: "minutes-" + id, Href: target, Label: minutes.AttrOr("aria-label", ""), Kind: emb.KindMinutes,
		})
	}
	for _, media := range tr.Find("td.media a[href]").EachIter() {
		m.Documents = append(m.Documents, emb.Video("media-"+id, media.AttrOr("href", ""), media.AttrOr("aria-label", "")))
	}
	return m, nil
}

// merge joins the rows that share a body and a day into one meeting, in page
// order. The meeting is cancelled only when every one of its rows says so.
func merge(rows []emb.Meeting) []emb.Meeting {
	var meetings []emb.Meeting
	at := map[string]int{}
	for _, m := range rows {
		i, seen := at[m.Key]
		if !seen {
			at[m.Key] = len(meetings)
			meetings = append(meetings, m)
			continue
		}
		meetings[i].Documents = append(meetings[i].Documents, m.Documents...)
		meetings[i].Cancelled = meetings[i].Cancelled && m.Cancelled
	}
	return meetings
}
