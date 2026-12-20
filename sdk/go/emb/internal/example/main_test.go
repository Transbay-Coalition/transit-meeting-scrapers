package main

import (
	"errors"
	"testing"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/sdk/go/emb"
)

const meetings = `<ul class="meetings">
	<li><a href="/meetings/7">Council</a> <span class="date">March 3, 2026</span></li>
	<li><a href="/meetings/8">Council</a> <span class="date">to be announced</span></li>
</ul>`

func parse(t *testing.T, markup string) (emb.Listing, error) {
	t.Helper()
	page, err := emb.NewPage([]byte(markup), "https://example.gov/meetings", "html", nil)
	if err != nil {
		t.Fatal(err)
	}
	return emb.Call(listing, page)
}

func TestListing(t *testing.T) {
	list, err := parse(t, meetings)
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Meetings) != 1 || list.Meetings[0].Start.Local != "2026-03-03" {
		t.Errorf("meetings: %+v", list.Meetings)
	}
	// The second row's date cannot be read, so it is reported, not dropped.
	if len(list.Problems) != 1 || list.Problems[0].Row != 2 {
		t.Errorf("problems: %+v", list.Problems)
	}
}

func TestPageWithoutTheList(t *testing.T) {
	_, err := parse(t, `<p>Down for maintenance</p>`)
	var missing *emb.StructureError
	if !errors.As(err, &missing) {
		t.Errorf("got %v, want a structure error", err)
	}
}
