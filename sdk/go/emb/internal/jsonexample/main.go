// A scraper for a JSON API that pages by cursor.
package main

import (
	"strconv"
	"strings"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/sdk/go/emb"
)

func main() {
	emb.Run(emb.Scraper{Listing: listing})
}

func listing(p *emb.Page) (emb.Listing, error) {
	var page any
	emb.Check(p.JSON(&page))
	events := emb.Must(emb.Field[[]any](page, "items"))
	more := emb.Must(emb.Field[bool](page, "hasMore"))
	return emb.CursorListing(events, more, event, func(last any) (string, error) {
		id, err := emb.PositiveID(last, "id")
		return strconv.Itoa(id), err
	})
}

func event(row any) (emb.Meeting, error) {
	start := emb.Must(emb.Field[string](row, "startDateTime"))
	return emb.Meeting{
		Detail: "/v1/Events/" + strconv.Itoa(emb.Must(emb.PositiveID(row, "id"))),
		Title:  emb.Must(emb.Field[string](row, "eventName")),
		Body:   emb.Must(emb.Field[string](row, "categoryName")),
		Start:  emb.Must(emb.LocalISO(strings.TrimSuffix(start, "Z"))),
	}, nil
}
