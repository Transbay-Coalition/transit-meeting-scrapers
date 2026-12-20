package emb

import (
	"strings"
	"testing"
)

// Rules this library checks that the shared vectors do not cover.

func TestDocumentRules(t *testing.T) {
	for name, tc := range map[string]struct {
		doc  Document
		want string
	}{
		"no key":       {Document{Href: "/a.pdf"}, "Document needs a key and an href"},
		"blank key":    {Document{Key: " ", Href: "/a.pdf"}, "Document needs a key and an href"},
		"no href":      {Document{Key: "a"}, "Document needs a key and an href"},
		"blank href":   {Document{Key: "a", Href: " "}, "Document needs a key and an href"},
		"unknown kind": {Document{Key: "a", Href: "/a.pdf", Kind: "Agenda"}, `Document "a" has unknown kind "Agenda"`},
	} {
		// Wherever documents are written.
		for place, s := range map[string]Scraper{
			"attachments": {Attachments: func(*Page) ([]Document, error) { return []Document{tc.doc}, nil }},
			"detail": {Detail: func(*Page) (Meeting, error) {
				return Meeting{Documents: []Document{tc.doc}}, nil
			}},
			"linked row": {Listing: func(*Page) (Listing, error) {
				return Listing{Meetings: []Meeting{{Title: "T", Detail: "/m", Documents: []Document{tc.doc}}}}, nil
			}},
			"inline row": {Listing: func(*Page) (Listing, error) {
				return Listing{Meetings: []Meeting{{Title: "T", Key: "k", Documents: []Document{tc.doc}}}}, nil
			}},
		} {
			parser := place
			if strings.HasSuffix(place, "row") {
				parser = "listing"
			}
			got := runPage(t, s, parser, "html", "")
			if got.status != 0 || !strings.Contains(got.response.StructureError, tc.want) {
				t.Errorf("%s in %s: got %d %s %s", name, place, got.status, got.stdout, got.stderr)
			}
		}
	}
	for kind := range kinds {
		if _, err := encodeDocuments([]Document{{Key: "a", Href: "/a", Kind: kind}}); err != nil {
			t.Errorf("kind %q: %v", kind, err)
		}
	}
	if len(kinds) != 9 {
		t.Errorf("%d kinds, the contract lists 9", len(kinds))
	}
	if doc := Video("video", "https://video.example.com/1", ""); doc != (Document{
		Key: "video", Href: "https://video.example.com/1", Label: "Video", Title: "Video", External: true, Kind: KindVideo,
	}) {
		t.Errorf("Video = %+v", doc)
	}
	if doc := Video("v", "/v", "Video Stream"); doc.Label != "Video Stream" || doc.Title != "Video Stream" {
		t.Errorf("Video with a title = %+v", doc)
	}
}

func TestListingRules(t *testing.T) {
	row := Meeting{Title: "T", Detail: "/m"}
	for name, tc := range map[string]struct {
		listing Listing
		want    string // "" means the listing is valid
	}{
		"empty with a next page":     {Listing{HasNext: true}, "Empty listing with a next page"},
		"empty with only problems":   {Listing{Problems: []Problem{{Row: 2, Detail: "Missing a"}}}, "No row could be parsed; row 2: Missing a"},
		"problem row zero":           {Listing{Meetings: []Meeting{row}, Problems: []Problem{{Row: 0, Detail: "x"}}}, "Problem rows count from 1"},
		"invalid second meeting":     {Listing{Meetings: []Meeting{row, {Detail: "/n"}}}, "meeting 2: Listing needs a title"},
		"blank key and no detail":    {Listing{Meetings: []Meeting{{Title: "T", Key: " ", Documents: []Document{}}}}, "Listing needs a title"},
		"blank title":                {Listing{Meetings: []Meeting{{Title: " ", Detail: "/m"}}}, "Listing needs a title"},
		"pageless on old walker":     {Listing{Meetings: []Meeting{{Title: "T", Key: "m", Documents: []Document{}, NoMeetingPage: true}}}, "row_facts"},
		"location on old walker":     {Listing{Meetings: []Meeting{{Title: "T", Detail: "/m", Location: "Hall"}}}, "row_facts"},
		"cancelled on old walker":    {Listing{Meetings: []Meeting{{Title: "T", Detail: "/m", Cancelled: true}}}, "row_facts"},
		"linked with a source URL":   {Listing{Meetings: []Meeting{{Title: "T", Detail: "/m", SourceURL: "/s"}}}, "Put detail fields"},
		"linked with attachments":    {Listing{Meetings: []Meeting{{Title: "T", Detail: "/m", AttachmentsURL: "/a"}}}, "Put detail fields"},
		"empty last page":            {Listing{}, ""},
		"skipped rows, next page":    {Listing{Skipped: 2, HasNext: true}, ""},
		"skipped rows and problems":  {Listing{Skipped: 1, Problems: []Problem{{Row: 1, Detail: "x"}}}, ""},
		"meetings and a next page":   {Listing{Meetings: []Meeting{row}, HasNext: true}, ""},
		"linked, empty documents":    {Listing{Meetings: []Meeting{{Title: "T", Detail: "/m", Documents: []Document{}}}}, ""},
		"linked with body and start": {Listing{Meetings: []Meeting{{Title: "T", Detail: "/m", Body: "B", Key: "k", Start: Start{Local: "2026-01-03"}}}}, ""},
	} {
		s := Scraper{Listing: func(*Page) (Listing, error) { return tc.listing, nil }}
		got := runPage(t, s, "listing", "html", "")
		if got.status != 0 || got.response.StructureError != "" != (tc.want != "") || !strings.Contains(got.response.StructureError, tc.want) {
			t.Errorf("%s: got %d %s %s", name, got.status, got.stdout, got.stderr)
		}
	}
	// A linked row writes documents only when it has some.
	s := Scraper{Listing: func(*Page) (Listing, error) {
		return Listing{Meetings: []Meeting{{Title: "T", Detail: "/m", Documents: []Document{}}}}, nil
	}}
	if got := runPage(t, s, "listing", "html", ""); strings.Contains(got.stdout, "documents") || strings.Contains(got.stdout, "problems") {
		t.Errorf("a linked row without documents wrote %s", got.stdout)
	}
}
