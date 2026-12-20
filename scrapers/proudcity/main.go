// Scraper for city websites built on ProudCity: meeting lists and the page of
// one meeting. README.md describes the pages.
package main

import (
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/sdk/go/emb"
)

func main() {
	emb.Run(emb.Scraper{Listing: listing, Detail: detail})
}

var (
	titleDate = regexp.MustCompile(`(January|February|March|April|May|June|July|August|September|October|November|December) \d{1,2}, \d{4}`)
	pageParam = regexp.MustCompile(`[?&]tlpage=(\d+)`)
)

// listing reads the meeting lists on a page. A site editor chooses each
// list's layout: a table with a row per meeting, or a stack of "teasers". A
// page may hold several lists, such as coming meetings and one per year.
func listing(p *emb.Page) (emb.Listing, error) {
	lists := p.HTML().Find(".widget_proud_meeting_teaser_list")
	if lists.Length() == 0 {
		return emb.Listing{}, emb.StructureErrorf("Expected a meeting list, found none")
	}
	rows := emb.Rows{
		Select: "tbody > tr, div.teaser",
		Empty:  `p:contains("Sorry no content could be found.")`,
		// The first page keeps its "previous" item, disabled and linking to
		// "#". The last page is assumed to treat "next" the same way.
		Next:   "ul.pager li.next:not(.disabled) a",
		Cursor: nextPage,
	}
	// A list must show its rows or say it has none, so that one list whose
	// markup changed is not read as a list without meetings.
	for _, list := range lists.EachIter() {
		if list.Find(rows.Select).Length() == 0 && list.Find(rows.Empty).Length() == 0 {
			return emb.Listing{}, emb.StructureErrorf("Meeting list %q has no rows and no empty state", emb.Text(list, ".proud-widget-title"))
		}
	}
	// Which list ?tlpage= turns on a page of several is not known.
	if lists.Length() > 1 && lists.Find("ul.pager").Length() > 0 {
		return emb.Listing{}, emb.StructureErrorf("Expected no pager on a page of %d meeting lists", lists.Length())
	}
	return emb.HTMLListing(lists, rows, func(entry *emb.Selection) (emb.Meeting, error) { return row(p, entry) })
}

// nextPage reads the number of the next page from the pager's "Next" link.
func nextPage(link *emb.Selection) (string, error) {
	href := link.AttrOr("href", "")
	match := pageParam.FindStringSubmatch(href)
	if match == nil {
		return "", emb.StructureErrorf("Next link %q has no tlpage", href)
	}
	return match[1], nil
}

// row reads one entry of a list: its day, the time where the layout prints
// one, and in the table layout its labels.
func row(p *emb.Page, entry *emb.Selection) (emb.Meeting, error) {
	m := emb.MeetingFromLink(emb.Must(emb.Require(entry, `a[rel="bookmark"]`)))
	if date := emb.Text(entry, ".date-box"); date != "" {
		m.Start = emb.Must(dayAndTime(date, "Jan 2 2006", emb.Text(entry, ".start-time")))
	} else if printed := titleDate.FindString(m.Title); printed != "" {
		// The table layout has no date column. Clerks put the date in the
		// title. The second column is the time, and may be blank.
		clock := emb.TextOf(entry.ChildrenFiltered("td").Eq(1))
		m.Start = emb.Must(dayAndTime(printed, "January 2, 2006", clock))
	}
	m.Stamp, m.Documents = labels(p, entry)
	return m, nil
}

// dayAndTime reads a day printed in layout, and the time on it if clock
// reads as one. A blank or other clock ("TBD", a range) gives the day only:
// the meeting's own page supplies the time.
func dayAndTime(day, layout, clock string) (emb.Start, error) {
	if clock != "" {
		if start, err := emb.LocalTime(day+" "+clock, layout+" 3:04 pm"); err == nil {
			return start, nil
		}
	}
	return emb.LocalTime(day, layout)
}

// labels reads a table row's labels. Most link a tab of the meeting page, and
// the stamp is those tabs, such as "agenda,agenda-packet,video": sorted and
// without repeats, so that the same tabs give the same text in any order or
// on any list. A label appears when its tab gains content, so the text
// changes when the meeting page does. A label that links anything else is a
// document keyed by its text. The entry layout prints no labels.
func labels(p *emb.Page, entry *emb.Selection) (string, []emb.Document) {
	var names []string
	var docs []emb.Document
	for _, label := range entry.Find("td a.label").EachIter() {
		href := label.AttrOr("href", "")
		_, fragment, _ := strings.Cut(href, "#")
		if name, ok := strings.CutPrefix(fragment, "tab-"); ok && name != "" {
			names = append(names, name)
			continue
		}
		doc := emb.DocumentFromLink(label, emb.TextOf(label))
		doc.External = !hosted(p, href)
		docs = append(docs, doc)
	}
	slices.Sort(names)
	return strings.Join(slices.Compact(names), ","), docs
}

// files are the tabs of a meeting page that hold one uploaded file each. The
// tab is the document's key, so a replaced file is a new version of the same
// document.
var files = map[string]emb.Document{
	"agenda":        {Label: "Agenda", Kind: emb.KindAgenda},
	"agenda-packet": {Label: "Agenda Packet", Kind: emb.KindAgenda},
	"minutes":       {Label: "Minutes", Kind: emb.KindMinutes},
}

func detail(p *emb.Page) (emb.Meeting, error) {
	page := emb.Must(emb.Require(p.HTML(), "body.single-meeting main"))
	title := emb.Must(emb.RequireText(page, "h1.entry-title"))
	when, layout := emb.Must(emb.RequireText(page, ".date-box")), "Jan 2 2006"
	if clock := emb.Text(page, ".start-time"); clock != "" {
		when, layout = when+" "+clock, "Jan 2 2006 3:04 pm"
	}
	m := emb.Meeting{
		Title:     title,
		Start:     emb.Must(emb.LocalTime(when, layout)),
		Location:  emb.Text(page, ".location"),
		Cancelled: emb.Cancelled(title),
		Documents: []emb.Document{},
	}
	// A meeting without files still has the tab area, for the contact tab.
	tabs := emb.Must(emb.Require(page, ".tab-content"))
	for _, pane := range tabs.Find(".tab-pane").EachIter() {
		tab := strings.TrimPrefix(pane.AttrOr("id", ""), "tab-")
		doc, isFile := files[tab]
		switch {
		case tab == "contact":
		case tab == "video":
			player := emb.Must(emb.Require(pane, "iframe[src]")).AttrOr("src", "")
			address, _, _ := strings.Cut(player, "?") // drop the player's settings
			m.Documents = append(m.Documents, emb.Video("video", address, ""))
		case isFile:
			// The download button is printed twice. A tab with only typed
			// text has none.
			hrefs := map[string]bool{}
			for _, link := range pane.Find("a[download][href]").EachIter() {
				hrefs[link.AttrOr("href", "")] = true
			}
			if len(hrefs) > 1 {
				return m, emb.StructureErrorf("Expected one file in the %s tab, found %d", tab, len(hrefs))
			}
			for href := range hrefs {
				doc.Key, doc.Href, doc.External = tab, href, !hosted(p, href)
				m.Documents = append(m.Documents, doc)
			}
		default:
			return m, emb.StructureErrorf("Unexpected tab %q", tab)
		}
	}
	return m, nil
}

// hosted reports whether a file is on the site itself or in the site's own
// folder of the storage bucket that all ProudCity sites share. The host may
// download those. Any other link is recorded and not fetched.
func hosted(p *emb.Page, href string) bool {
	site, err := url.Parse(p.URL)
	if err != nil {
		return false
	}
	file, err := site.Parse(href)
	if err != nil {
		return false
	}
	folder := "https://storage.googleapis.com/proudcity/" + p.Param("storage") + "/"
	return file.Host == site.Host || strings.HasPrefix(file.String(), folder)
}
