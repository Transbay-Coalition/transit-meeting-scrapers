# Go scraper library

Use `emb` for page parsers and [`directed`](../../docs/directed.md#sdk-entry-points)
for whole runs. The page parser wire protocol, the fields
and what the host does with them are in [docs/contract.md](../../docs/contract.md). Each
function is documented in the source: `go doc ./sdk/go/emb`.

## A complete scraper

`main.go`, for a site with one HTML listing and a page per meeting:

```go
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
```

`emb.Run` reads the host's request, calls `listing` or `detail` with the saved page and
writes the response. The scraper never opens a URL.

## Reporting a page you cannot read

Return a `*emb.StructureError` when the page lacks what the parser expects. Every helper
that reads page content returns one: `Require`, `RequireText`, `LocalTime`, `Field` and the
rest. Write your own with `emb.StructureErrorf("Missing commission heading")`.

Do not return an empty result for a page you do not recognize. An empty listing reads as an
agency with no meetings.

`emb.Must(value, err)` returns the value, or ends the parser with `err` as if the parser had
returned it. `emb.Check(err)` does the same for a call that returns only an error. The row
parser above, without them:

```go
func row(li *emb.Selection) (emb.Meeting, error) {
	link, err := emb.Require(li, "a[href]")
	if err != nil {
		return emb.Meeting{}, err
	}
	date, err := emb.RequireText(li, ".date")
	if err != nil {
		return emb.Meeting{}, err
	}
	meeting := emb.MeetingFromLink(link)
	meeting.Start, err = emb.LocalTime(date, "January 2, 2006")
	return meeting, err
}
```

Any other error, and any panic, fails the page with a non-zero exit and the message on
standard error. Printing is safe: `Run` sends everything the scraper prints to standard
error.

## Listings

`HTMLListing` and `CursorListing` call your row parser once per row.

| The row parser returns | Result |
| --- | --- |
| a `Meeting` | the row is kept |
| `emb.SkipRow` | the row is counted as skipped: another body's meeting |
| a `*StructureError` | the row is reported as a problem, the other rows are kept |
| another error | the page fails |

If no row is kept or skipped and at least one fails, the page is a structure error. So is
an HTML page with no rows and no match for `Rows.Empty`.

A row that needs a follow-up sets `Detail`. It can supply `Cancelled` and `Location`.
A cancellation on either page wins. A nonempty detail location takes precedence and the
host reports a disagreement. These fields on linked rows and the `NoMeetingPage` marker
require a walker advertising `row_facts`.

Set `Documents` for files linked on the row. The host merges them with the detail
page's documents by `Key`. A complete row sets `Key` and everything else, including
`Documents`. Set `Page` to the meeting's own page when it shows nothing the row lacks.
If the meeting has no page, set `NoMeetingPage` on the row or `no_meeting_page` on
the listing. See [`page`](../../docs/contract.md#page-a-complete-rows-meeting-page).
Only one of `Detail`, `Page` and `NoMeetingPage` may be set. Detail parsers omit all three.

A row sets `Stamp` to text it prints that changes when the meeting's page changes, such as
a posted date or the set of document tabs; see
[Row evidence](../../docs/contract.md#row-evidence). Only a listing row sets it: a detail
parser that returns a `Meeting` with `Stamp` fails with a structure error.

`HasNext` is whether `Rows.Next` matches. A listing whose URL has `{cursor}` also sets
`Rows.Cursor`, which is called with the element `Rows.Next` matched and returns the value
for the next request. A blank value is a structure error.

```go
rows := emb.Rows{
	Select: "ul.meetings > li",
	Next:   "li.next a[href]",
	Cursor: func(next *emb.Selection) (string, error) {
		link, err := url.Parse(next.AttrOr("href", ""))
		if err != nil {
			return "", emb.StructureErrorf("Next link: %v", err)
		}
		return link.Query().Get("page"), nil
	},
}
```

A listing with more than one parser names them:

```go
emb.Run(emb.Scraper{
	Listings: map[string]emb.ListingFunc{"council": council, "commission": commission},
	Detail:   detail,
})
```

## Documents

`Meeting.Documents` must be set by a detail parser and by a row without `Detail`. `nil`
means "not set" and is an error. A meeting with no files has `[]emb.Document{}`.
`DocumentLinks` and `PDFLinks` never return `nil`. If you build the slice yourself, start
with `docs := []emb.Document{}`, not `var docs []emb.Document`.

## Start times

`LocalTime(label, layout)` takes a Go time layout, written as the reference time
`Monday, January 2, 2006 at 3:04:05 PM`. Use `1`, `2` and `3` for the month, day and hour:
they also accept `01`, `02` and `03`, and the padded forms accept only two digits. A layout
without a clock gives a date-only start, which the host treats differently from midnight.

`LocalISO` reads `2026-12-01T18:30:00`. Neither accepts a UTC offset. If the site prints
one, decide what it means and remove it first.

## JSON pages and params

```go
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
```

`Field` fails on a missing key, a null and a value of another type. Decoding into your own
struct with `p.JSON(&v)` also works, but encoding/json leaves a missing field at its zero
value, so a missing `hasMore` reads as the last page.

`p.Param("tenant")`, `p.ParamInt`, `p.ParamStrings` and `p.ParamInts` read the source's
`with` values. `p.URL` is the page's URL.

## HTML parsing

`p.HTML()`, the helpers and the row callbacks all use `*emb.Selection`: a set of HTML
elements. It is the [goquery](https://pkg.go.dev/github.com/PuerkitoBio/goquery) selection
type under the SDK's name, so every goquery method works on it (`Find`, `AttrOr`,
`EachIter`, `HasClass`) and a scraper does not import goquery.

The page is parsed as a browser parses it, so every table has a `<tbody>` whether or not
the source wrote one. A CSS selector that does not compile stops the scraper. `emb.Text`
and `emb.TextOf` return words joined by single spaces.

## Testing a parser

A source's fixtures test the scraper through the host: see
[Verify](../../README.md#verify). A scraper may also test its parser functions directly,
for page shapes its sources' fixtures do not hold.

`emb.NewPage(body, url, format, params)` builds the page a parser is given. `params` are
the source's `with` values, or `nil`. `emb.Call(parser, page)` runs a listing, detail or
attachments function as `Run` does and returns its result or its error. A parser that uses
`Must` or `Check` must be called through `Call`. A structure error comes back as a
`*emb.StructureError`, and so does a result `Run` would refuse, such as a detail with `nil`
documents.

`main_test.go`, beside the `main.go` above:

```go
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
```

Read a saved page with `os.ReadFile("testdata/listing.html")`. `go test ./scrapers/<name>`
runs the tests, and so does `make test`.
