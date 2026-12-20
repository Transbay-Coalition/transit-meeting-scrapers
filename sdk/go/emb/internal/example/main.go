// A complete scraper: one HTML listing and its detail pages.
package main

import (
	"regexp"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/sdk/go/emb"
)

func main() {
	emb.Run(emb.Scraper{Listing: listing, Detail: detail})
}

func listing(p *emb.Page) (emb.Listing, error) {
	rows := emb.Rows{Select: "ul.meetings > li", Empty: ".no-meetings", Next: `a[rel="next"]`}
	return emb.HTMLListing(p.HTML(), rows, row)
}

func row(li *emb.Selection) (emb.Meeting, error) {
	meeting := emb.MeetingFromLink(emb.Must(emb.Require(li, "a[href]")))
	date := emb.Must(emb.RequireText(li, ".date"))
	meeting.Start = emb.Must(emb.LocalTime(date, "January 2, 2006"))
	return meeting, nil
}

var file = regexp.MustCompile(`/files/(\d+)/`)

func detail(p *emb.Page) (emb.Meeting, error) {
	page := p.HTML()
	title := emb.Must(emb.RequireText(page, "h1"))
	when := emb.Must(emb.RequireText(page, ".when"))
	return emb.Meeting{
		Title:     title,
		Start:     emb.Must(emb.LocalTime(when, "January 2, 2006 at 3:04 PM")),
		Location:  emb.Text(page, ".where"),
		Cancelled: emb.Cancelled(title),
		Documents: emb.Must(emb.DocumentLinks(page, file, ".documents")),
	}, nil
}
