package emb

import (
	"errors"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

func structureMessage(t *testing.T, err error) string {
	t.Helper()
	if err == nil {
		t.Fatal("got no error, want a *StructureError")
	}
	if !isStructureError(err) {
		t.Fatalf("got %T %v, want a *StructureError", err, err)
	}
	return err.Error()
}

func TestRequireAndText(t *testing.T) {
	root := page(t, `<div class="a"><b>First</b>,
		second&nbsp; <!-- hidden --><script>var x = "code";</script><style>p {}</style><br>third</div>
		<div class="a">Other</div><p class="blank"> &nbsp; </p>`)

	found, err := Require(root, "div.a")
	if err != nil || found.Length() != 1 {
		t.Fatalf("Require: %v %v", found, err)
	}
	if got := TextOf(found); got != "First , second third" {
		t.Errorf("TextOf = %q", got)
	}
	if got := Text(root, "div.a"); got != "First , second third" {
		t.Errorf("Text = %q", got)
	}
	if got := Text(root, "h1"); got != "" {
		t.Errorf("Text of a missing element = %q", got)
	}
	if got, err := RequireText(root, "div.a b"); got != "First" || err != nil {
		t.Errorf("RequireText = %q, %v", got, err)
	}

	if _, err := Require(root, "table.meetings"); structureMessage(t, err) != "Missing table.meetings" {
		t.Errorf("Require: %v", err)
	}
	for _, selector := range []string{"h1", "p.blank"} {
		if _, err := RequireText(root, selector); structureMessage(t, err) != "Missing text in "+selector {
			t.Errorf("RequireText(%s): %v", selector, err)
		}
	}
	if message := usageOf(func() { Text(root, "div[") }); !strings.Contains(message, `invalid CSS selector "div["`) {
		t.Errorf("an invalid selector stopped with %q", message)
	}
}

func TestLinks(t *testing.T) {
	root := page(t, `<section>
		<a href="/media/12/download" title=" Budget memo " type="application/pdf; charset=binary"> Budget <b>memo</b> </a>
		<a href="/media/13/download">Minutes</a>
		<a href="/calendar/2026-12-01">December 1</a>
		<a name="anchor">No link</a>
	</section><aside class="reports"></aside>`)

	meeting := MeetingFromLink(Must(Require(root, `a[href^="/calendar/"]`)))
	if meeting.Detail != "/calendar/2026-12-01" || meeting.Title != "December 1" {
		t.Errorf("MeetingFromLink = %+v", meeting)
	}

	media := regexp.MustCompile(`/media/(\d+)/download`)
	docs, err := DocumentLinks(root, media, "")
	want := []Document{
		{Key: "12", Href: "/media/12/download", Label: "Budget memo", Title: "Budget memo", ContentType: "application/pdf"},
		{Key: "13", Href: "/media/13/download", Label: "Minutes"},
	}
	if err != nil || !reflect.DeepEqual(docs, want) {
		t.Errorf("DocumentLinks = %+v, %v", docs, err)
	}
	if docs, _ := DocumentLinks(root, regexp.MustCompile(`/calendar/.*`), ""); len(docs) != 1 || docs[0].Key != "/calendar/2026-12-01" {
		t.Errorf("a pattern without a group keys by the whole match: %+v", docs)
	}

	none := regexp.MustCompile(`/files/(\d+)`)
	if docs, err := DocumentLinks(root, none, ""); err != nil || docs == nil || len(docs) != 0 {
		t.Errorf("no match: got %#v, %v; want an empty non-nil slice", docs, err)
	}
	if docs, err := DocumentLinks(root, none, ".missing"); err != nil || docs == nil {
		t.Errorf("no match and no container: got %#v, %v", docs, err)
	}
	if _, err := DocumentLinks(root, none, ".reports"); !strings.Contains(structureMessage(t, err), "Found .reports but no links") {
		t.Errorf("container without links: %v", err)
	}
	if _, err := DocumentLinks(root, media, ".reports"); err != nil {
		t.Errorf("container with links elsewhere: %v", err)
	}
}

func TestPDFLinks(t *testing.T) {
	link := `<a href="/a%20b.PDF?q=1">Report</a>`
	root := page(t, `<section>`+link+link+`<a href="/a">Other</a><div class="inner"><a href="/c.pdf">C</a></div></section>
		<a href="/outside.pdf">Outside</a>`)
	links, err := PDFLinks(root, "section, .inner")
	if err != nil || len(links) != 2 {
		t.Fatalf("PDFLinks = %d links, %v", len(links), err)
	}
	if got := Filename(links[0].AttrOr("href", "")); got != "a b.PDF" {
		t.Errorf("first link is %q", got)
	}
	if got := TextOf(links[1]); got != "C" {
		t.Errorf("second link is %q", got)
	}
	if _, err := PDFLinks(root, "article"); structureMessage(t, err) != "Missing article" {
		t.Errorf("missing sections: %v", err)
	}
	if links, err := PDFLinks(root, ".inner a"); err != nil || links == nil || len(links) != 0 {
		t.Errorf("sections without PDFs: %#v, %v", links, err)
	}
}

const listingPage = `<ul>
	<li><a href="/m/1">Council</a></li>
	<li class="other"><a href="/m/2">Library Board</a></li>
	<li>No link here</li>
	<li><a href="/m/4"> </a></li>
	<li><a href="/m/5">Council Special</a></li>
</ul><a rel="next" href="?page=1">Next</a><div class="none"></div>`

func linkRow(row *Selection) (Meeting, error) {
	if row.HasClass("other") {
		return Meeting{}, SkipRow
	}
	return MeetingFromLink(Must(Require(row, "a[href]"))), nil
}

func TestHTMLListing(t *testing.T) {
	root := page(t, listingPage)
	got, err := HTMLListing(root, Rows{Select: "li", Next: `a[rel="next"]`}, linkRow)
	want := Listing{
		Meetings: []Meeting{{Title: "Council", Detail: "/m/1"}, {Title: "Council Special", Detail: "/m/5"}},
		HasNext:  true,
		Skipped:  1,
		Problems: []Problem{
			{Row: 3, Detail: "Missing a[href]"},
			{Row: 4, Detail: "Listing needs a title and a detail URL or key"},
		},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("HTMLListing = %+v, %v\nwant %+v", got, err, want)
	}

	// A returned *StructureError is filed like one raised through Must.
	returned, err := HTMLListing(root, Rows{Select: "li"}, func(row *Selection) (Meeting, error) {
		link, err := Require(row, "a[href]")
		if err != nil {
			return Meeting{}, err
		}
		return MeetingFromLink(link), nil
	})
	if err != nil || len(returned.Meetings) != 3 || !reflect.DeepEqual(returned.Problems, want.Problems) || returned.HasNext {
		t.Errorf("returned errors: %+v, %v", returned, err)
	}

	// Any other error fails the page.
	broken := errors.New("broken")
	_, err = HTMLListing(root, Rows{Select: "li"}, func(*Selection) (Meeting, error) { return Meeting{}, broken })
	if !errors.Is(err, broken) || isStructureError(err) || !strings.Contains(err.Error(), "li row 1") {
		t.Errorf("another error: %v", err)
	}
}

func TestHTMLListingWithoutMeetings(t *testing.T) {
	root := page(t, listingPage)
	fail := func(*Selection) (Meeting, error) { return Meeting{}, StructureErrorf("Missing date") }
	skip := func(*Selection) (Meeting, error) { return Meeting{}, SkipRow }

	// Every row failed.
	_, err := HTMLListing(root, Rows{Select: "li"}, fail)
	if got := structureMessage(t, err); got != "li: none of 5 rows could be parsed; row 1: Missing date" {
		t.Errorf("every row failed: %s", got)
	}
	// Rows failed, but the page is recognized: some were skipped.
	mixed, err := HTMLListing(root, Rows{Select: "li"}, func(row *Selection) (Meeting, error) {
		if row.HasClass("other") {
			return Meeting{}, SkipRow
		}
		return fail(row)
	})
	if err != nil || len(mixed.Meetings) != 0 || mixed.Skipped != 1 || len(mixed.Problems) != 4 {
		t.Errorf("skipped and failed rows: %+v, %v", mixed, err)
	}
	// Every row skipped.
	skipped, err := HTMLListing(root, Rows{Select: "li", Next: "a[rel=next]"}, skip)
	if err != nil || skipped.Skipped != 5 || !skipped.HasNext {
		t.Errorf("every row skipped: %+v, %v", skipped, err)
	}

	// No rows: the empty state must be present.
	if _, err := HTMLListing(root, Rows{Select: "tr"}, fail); structureMessage(t, err) != "No rows matching tr and no empty state" {
		t.Errorf("no rows, no empty selector: %v", err)
	}
	if _, err := HTMLListing(root, Rows{Select: "tr", Empty: ".view-empty"}, fail); structureMessage(t, err) != "No rows matching tr and no empty state" {
		t.Errorf("no rows, empty state absent: %v", err)
	}
	empty, err := HTMLListing(root, Rows{Select: "tr", Empty: ".none"}, fail)
	if err != nil || len(empty.Meetings) != 0 || empty.HasNext || empty.Skipped != 0 {
		t.Errorf("empty state: %+v, %v", empty, err)
	}

	if message := usageOf(func() { HTMLListing(root, Rows{}, fail) }); !strings.Contains(message, "Rows.Select is required") {
		t.Errorf("missing Select stopped with %q", message)
	}
}

// A listing whose URL has {cursor} reads the next request's value from the
// element that marks the next page.
func TestHTMLListingCursor(t *testing.T) {
	root := page(t, listingPage)
	rows := Rows{Select: "li", Next: `a[rel="next"]`, Cursor: func(next *Selection) (string, error) {
		return strings.TrimPrefix(next.AttrOr("href", ""), "?page="), nil
	}}
	got, err := HTMLListing(root, rows, linkRow)
	if err != nil || !got.HasNext || got.NextCursor != "1" {
		t.Errorf("cursor from the next link: %+v, %v", got, err)
	}

	// On the last page there is no element to read, and Cursor is not called.
	rows.Next = "a.absent"
	rows.Cursor = func(*Selection) (string, error) { t.Error("Cursor called without a next element"); return "x", nil }
	if got, err = HTMLListing(root, rows, linkRow); err != nil || got.HasNext || got.NextCursor != "" {
		t.Errorf("last page: %+v, %v", got, err)
	}

	rows.Next = `a[rel="next"]`
	for name, tc := range map[string]struct {
		cursor func(*Selection) (string, error)
		want   string
	}{
		"blank":    {func(*Selection) (string, error) { return " ", nil }, `Missing next cursor in a[rel="next"]`},
		"returned": {func(*Selection) (string, error) { return "", StructureErrorf("Next link has no page") }, "Next link has no page"},
		"must": {func(next *Selection) (string, error) {
			return TextOf(Must(Require(next, "span.page"))), nil
		}, "Missing span.page"},
	} {
		rows.Cursor = tc.cursor
		if _, err := HTMLListing(root, rows, linkRow); structureMessage(t, err) != tc.want {
			t.Errorf("%s: %v", name, err)
		}
	}
	broken := errors.New("broken")
	rows.Cursor = func(*Selection) (string, error) { return "", broken }
	if _, err := HTMLListing(root, rows, linkRow); !errors.Is(err, broken) || isStructureError(err) {
		t.Errorf("another error: %v", err)
	}

	if message := usageOf(func() { HTMLListing(root, Rows{Select: "li", Cursor: rows.Cursor}, linkRow) }); !strings.Contains(message, "Rows.Cursor needs Rows.Next") {
		t.Errorf("Cursor without Next stopped with %q", message)
	}
}

// The host rejects a problem with a blank detail, so a row error without a
// message is reported under a fixed text.
func TestRowErrorWithoutAMessage(t *testing.T) {
	root := page(t, listingPage)
	for _, message := range []string{"", " \n"} {
		blank := func(row *Selection) (Meeting, error) {
			if row.HasClass("other") {
				return Meeting{}, &StructureError{Message: message}
			}
			return linkRow(row)
		}
		got, err := HTMLListing(root, Rows{Select: "li:nth-child(-n+2)"}, blank)
		if err != nil || len(got.Problems) != 1 || got.Problems[0] != (Problem{Row: 2, Detail: "structure error"}) {
			t.Errorf("message %q: %+v, %v", message, got, err)
		}
		if _, err := encodeListing(got); err != nil {
			t.Errorf("message %q: %v", message, err)
		}
		fromJSON, err := CursorListing([]int{1, 2}, false, func(n int) (Meeting, error) {
			if n == 2 {
				return Meeting{}, &StructureError{Message: message}
			}
			return Meeting{Title: "Council", Detail: "/m/1"}, nil
		}, nil)
		if err != nil || len(fromJSON.Problems) != 1 || fromJSON.Problems[0].Detail != "structure error" {
			t.Errorf("message %q in a cursor listing: %+v, %v", message, fromJSON, err)
		}
	}
}
