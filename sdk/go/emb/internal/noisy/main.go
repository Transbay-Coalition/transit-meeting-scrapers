// A scraper that writes to standard output in every way it can, for the
// end-to-end test of emb.Run.
package main

import (
	"errors"
	"fmt"
	"os"
	"syscall"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/sdk/go/emb"
)

// Captured before main runs, so before emb.Run replaces os.Stdout.
var early = os.Stdout

func noise() {
	fmt.Println("noise from fmt.Println")
	fmt.Fprintln(os.Stdout, `{"version":1,"structure_error":"noise shaped like a response"}`)
	// The test asks for these only where Run moves the descriptor itself.
	if os.Getenv("EMB_TEST_DESCRIPTOR_NOISE") != "" {
		fmt.Fprintln(early, "noise from a writer created before main")
		syscall.Write(1, []byte("noise written to descriptor 1\n"))
	}
}

func main() {
	emb.Run(emb.Scraper{
		Listing: func(p *emb.Page) (emb.Listing, error) {
			noise()
			return emb.Listing{Meetings: []emb.Meeting{{Title: p.Param("title"), Detail: "/meetings/1"}}}, nil
		},
		Listings: map[string]emb.ListingFunc{
			"missing": func(*emb.Page) (emb.Listing, error) {
				noise()
				return emb.Listing{}, emb.StructureErrorf("Missing table.meetings")
			},
		},
		Detail: func(*emb.Page) (emb.Meeting, error) {
			noise()
			return emb.Meeting{}, errors.New("detail failed for another reason")
		},
		Attachments: attachments,
	})
}

func attachments(*emb.Page) ([]emb.Document, error) {
	noise()
	var links []string
	return []emb.Document{{Key: "first", Href: links[0]}}, nil
}
