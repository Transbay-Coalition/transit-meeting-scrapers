# Page parsers

Use a page parser when the host can follow the site's listings, meeting pages
and attachment links. A parser reads one saved HTML or JSON response at a time.
The host handles pagination, the date window and downloads. If a search needs
a form token or a sequence of dependent requests beyond those steps, see
[directed scrapers](directed.md).

## Try a saved listing

After [setup](../README.md#verify), run these commands from the repository root.
Both use saved responses and leave the agency's site alone.

```sh
go run ./cmd/scraper inspect dalycity -listing 0 -from 2026-11-15 -to 2027-05-24
make verify SOURCE=dalycity
```

Compare the [CivicClerk listing settings](../scrapers/civicclerk/scraper.yaml)
and [parser](../scrapers/civicclerk/parser.py) with the
[saved responses](../sources/dalycity/inventory.yaml) and
[expected results](../sources/dalycity/fixtures.yaml). The listing supplies
meeting data and documents. The replay also checks saved meeting pages
against their listing rows.

## Configure the scraper

Follow the [common layout](../README.md#write-a-scraper). In `scraper.yaml`,
omit `mode` and give the `base_url` and `listings`. Choose the smallest
set of listings that covers the bodies you need.

For a search that only accepts one calendar year per request, set
`range_limit: calendar_year` on the listing and the host asks once per year
([`scraper.yaml`](contract.md#scraperyaml)).

If the URL names a year or month directly, use `/archive?year={year}` or
`period: month` with a URL such as `/events/-curm-{month}/-cury-{year}`.
The host chooses the periods and handles pagination. For a JSON listing with
HTML event pages, set `format: json` and `detail_format: html`. Each listing
can also override `format`, and `attachments_format` selects the file index format.

See the [configuration reference](contract.md#scraperyaml) for every key
and URL placeholder. [Add a source](../README.md#add-a-source) with the
settings for your agency, then [prepare fixtures](#capture-fixtures).

## What a page parser returns

The host runs the scraper once per page. The request tells you what to return.

| Request | The page | Return |
| --- | --- | --- |
| `listing` | A page that lists meetings | The meetings in page order, and whether another page follows |
| `detail` | One meeting's own page | Location, cancellation status and documents |
| `attachments` | A further page of documents, if the detail page named one | The documents |

[The page parser contract](contract.md) describes every field in detail.

- Give each meeting a stable identity that survives a document being replaced. Tell apart
  two meetings of one body on one day when the page does (by time, title or own link).
- If the page lists files and no row names its meeting, return one meeting per body and
  day. You can return one inline row per file with the same meeting key,
  title and start, and a distinct document key for each file. The host
  combines the documents. State in the scraper's README that same-day
  meetings of one body merge. See how
  [AgendaCenter](../scrapers/agendacenter/README.md#identity) groups files.
- Report times as local wall time, as the site prints them. Keep a date without a clock as a
  date. If the publisher gives no date, omit it so the host records an unknown
  start. The host extracts a date from other text only when `scraper.yaml` sets `date_from_title`.
- Raise a structure error when expected markup or fields are missing. An empty result means
  "this agency has no meetings", and the host records it as such.
- Do not filter by date. The host applies its operator's date window to the rows you
  return. Historical backfill is out of scope for scrapers.
- Read only the file named in the request. Do not open network connections or other files.
- Set a document's `change_token` only when the publisher supplies a value that changes
  whenever the file changes. It is the only way to tell the host that a file at an
  unchanged address was replaced. See [Row evidence](contract.md#row-evidence).

### Unreadable rows and listing documents

Raise a structure error if a required link is missing or a published date has
an unexpected format.
The SDK listing helpers record a **problem** for that row and keep the others.
The host reports the pass as incomplete with the row number and your
message. If no row can be read, the page fails with a structure error.
You can skip a row intentionally when it belongs to a different body.

A row that links to the meeting's own page also returns the documents the listing
publishes for it, such as an agenda link beside the title. Return any published
location and cancellation on the row too. Give one file the same `key` on
the row and on the meeting's page. How the host joins them is under
[Identity](contract.md#identity).

In `fixtures.yaml`, list each problem you expect under `problems`. A problem that is not
listed fails `make verify`.

## What a pass costs

A run spends requests on listings and individual meetings.

- **Listing pages.** Every listing is requested on every pass, at least one page each, and
  a listing with `{page}` or `{cursor}` continues page by page through the window. See
  the listing rules under [`scraper.yaml`](contract.md#scraperyaml).
- **Meeting reads.** Reading a meeting requests its own page, its attachments page if it
  names one, and the `granicus_by_date` feed for the first meeting of the pass that needs
  it. A pass can reuse a follow-up response across meetings that request the same URL.
  The host may read a meeting less often while its row is
  unchanged and read it sooner when the row changes. See
  [Row evidence](contract.md#row-evidence). An inline row with no attachments page is
  read with no request, unless it needs the feed or the check of its `page` is due.

In `fixtures.yaml`, set two counts under `requests`. The `listings` count
is the number of listing pages fetched in one replay. The `per_meeting`
count is the most follow-up pages used for any single meeting, including
reused pages. `make verify` reports physical requests separately and fails
when either expected count changes.

### Reduce requests

- Return every document link on a listing row. If the row has a `stamp`
  and reading its meeting costs a request, include the stamp so the host
  can detect changes from the listing alone.
- When the meeting's page adds nothing to its row, return the row inline and name the page
  with `page`. When the meetings have no page at all, set `no_meeting_page: true` on the
  listing in `scraper.yaml` and leave `page` out. When only some meetings
  have no page, set `no_meeting_page=True` (Go `NoMeetingPage: true`) on those
  complete rows instead. Inline rows avoid a request for details. The host
  still checks a linked [meeting page](contract.md#page-a-complete-rows-meeting-page)
  when the row is close to leaving the operator's window.
- When the site filters by date, use one listing with `{from}` and `{to}` instead of
  numbered pages.
- When one page lists several bodies, use it instead of one listing per body.

## Examples

- Python examples include [SFMTA](../scrapers/sfmta/) for HTML,
  [Berkeley](../scrapers/berkeley/) for multiple listings and an attachments
  page, and [CivicClerk](../scrapers/civicclerk/) for JSON with settings.
- Go examples include [ProudCity](../scrapers/proudcity/) for meeting pages
  and [AgendaCenter](../scrapers/agendacenter/) for file listings.

### Python

`parser.py` defines `listing(page)`, `detail(page)` if meetings have pages of their own, and
`attachments(page)` if the site needs it. `page` is a BeautifulSoup document when `format`
is `html`, or the decoded value when `format` is `json`. A listing with `parser: council`
in `scraper.yaml` calls `council(page)` instead of `listing(page)`.

```python
"""Read Example City council pages."""

from emb import Meeting, document_links, html_listing, local_time, require, text


def listing(page):
    return html_listing(page, rows="table.meetings tbody tr", parse=row,
                        empty=".no-meetings", next='a[rel="next"]')


def row(tr):
    when = text(tr, ".date", required=True)
    return Meeting.from_link(require(tr, "a.meeting"), body="City Council",
                             start=local_time(when, "%B %d, %Y %I:%M %p"))


def detail(page):
    main = require(page, "main.meeting")
    return Meeting(
        location=text(main, ".location"),
        documents=document_links(main, href=r"/files/(\d+)/download"),
    )
```

The [Python SDK guide](../sdk/python/README.md) covers types, fields, helpers,
errors and unit tests for parser functions.

Import only the standard library, BeautifulSoup and `emb`.

### Go

`scrapers/<name>/main.go` is a `package main` that is built into one executable. The host
starts it once per page with the same request and response as a Python scraper. `main` calls
`emb.Run` with your parser functions. `emb.Run` reads the request, calls the matching
function and writes the response.

```go
func main() {
	emb.Run(emb.Scraper{Listing: listing, Detail: detail})
}

func listing(p *emb.Page) (emb.Listing, error) {
	rows := emb.Rows{Select: "table.meetings tbody tr", Empty: ".no-meetings", Next: `a[rel="next"]`}
	return emb.HTMLListing(p.HTML(), rows, row)
}

func row(tr *emb.Selection) (emb.Meeting, error) {
	meeting := emb.MeetingFromLink(emb.Must(emb.Require(tr, "a.meeting")))
	meeting.Body = "City Council"
	when := emb.Must(emb.RequireText(tr, ".date"))
	meeting.Start = emb.Must(emb.LocalTime(when, "January 2, 2006 3:04 PM"))
	return meeting, nil
}
```

The helper package `sdk/go/emb` mirrors `emb.py`. [sdk/go/README.md](../sdk/go/README.md) has a
complete scraper, the API and how to test parser functions with `go test`.

Import only the standard library and Go SDK packages. HTML elements are `*emb.Selection`, so a
scraper imports no HTML library.

### Other languages

A page parser in any language is a program that reads one JSON request on stdin, reads the file
it names and writes one JSON response on stdout. [The page parser contract](contract.md) defines
both messages, and [docs/schema/](schema/) holds a JSON Schema for each.

The production host runs only the languages it has a runtime for, which are Python and Go.
Maintainers add a runtime. Open an issue before you write a scraper in another language.

## Capture fixtures

A **fixture** is a saved response. `capture` makes one request, saves the response under
`sources/<id>/fixtures/` and records its URL in `inventory.yaml`. Capture one listing page
and one or two representative detail pages per source. The limits are in
[the contribution guide](../CONTRIBUTING.md#respect-the-hosts).

For a new scraper, you can preview the first request as soon as you have
`scrapers/<name>/scraper.yaml` and `sources/<id>/source.yaml`. For an existing
scraper, just add the source file. Substitute your ID for `mycity` and supply
any dates or seed the listing requires. The `-n` preview runs offline.

```sh
go run ./cmd/scraper capture mycity -listing 0 -n
```

Use the hostname from the final public page, including `www` if present.
If the response is missing, check that host's `robots.txt` yourself. The CLI
doesn't check it. If allowed, remove `-n` to make one request. For a detail
page, use `-detail /meetings/2026-12-15` with the real path. Leave at least
five seconds between requests to the same host and honor longer crawl delays.
Stop on a block or challenge.

| Flag | Selects |
| --- | --- |
| `-listing INDEX` | One of the source's listings, counted from 0: the listings of `scraper.yaml` in order, a listing with `each` once per element. A wrong index prints them |
| `-page N` | With `-listing`: a page number, as it appears in the URL |
| `-cursor ID` | With `-listing`: a page by cursor value |
| `-seed ID` | With `-listing`: one of the scraper's `seeds` |
| `-from DAY`, `-to DAY` | With `-listing`, use `YYYY-MM-DD` in the source's timezone for `{from}` and `{to}`. Give the last wanted day even with `to_exclusive`. For `range_limit: calendar_year`, both days are in one year. For a year or month URL, give only `-from` with any day in the period |
| `-detail PATH` | A meeting's own page |
| `-attachments PATH` | A page of further documents |
| `-file NAME` | The fixture file to write, instead of the default name |
| `-o PATH` | Write the page to `PATH` instead, and leave `fixtures/` and `inventory.yaml` as they are: a page to look at, not a fixture |
| `-n` | Print the URL the capture would request, and request nothing |

`capture` does not follow a redirect. It prints the status and the `Location` it was sent
to. If the site answers on another origin, such as with or without `www`, make `base_url`
or the source's `with` values name that origin. If only the path differs, capture that
path.

A source whose rows name `page` saves at least one such page, of a meeting that has
documents. Replay compares each saved one with its row.

Keep the path and query in `inventory.yaml` as captured. If you rename a
fixture, update its filename there too.

Trim each saved file. Remove navigation, scripts and content the parser does not read. Keep
the markup and links it does read. Remove personal data about private individuals.

### Inspect

Once you have a `parser.py` or `main.go`, use `inspect` to try the parser before
writing `fixtures.yaml`. It runs on a saved response and prints the result. It takes the
flags that select a page, as `capture` does, and makes no request. A listing whose URL has
`{from}` and `{to}` needs the days of the saved page.

```sh
go run ./cmd/scraper inspect mycity -listing 0
go run ./cmd/scraper inspect mycity -listing 0 -from 2026-12-10 -to 2026-12-31 -expect
go run ./cmd/scraper inspect mycity -detail /meetings/2026-12-15 -expect
```

Use `-expect` to draft entries for `fixtures.yaml`. Review each value against
the saved response before copying it. Add the window, clock and counts yourself.

- A listing draft includes `pagination`, any row or meeting-page `problems`,
  and `headers` for the first row (title, body and start). A complete
  inline row also gets `details`. The draft describes that one row. During
  replay, the host [joins rows with the same key](contract.md#identity).
  If an agenda and a packet appear on separate rows for one meeting, expect
  two documents in `details` even if the draft shows one.
- A detail draft includes status, document kinds, titles and counts.
  The draft omits counts for a separate attachments page because `inspect`
  reads only one file. It omits `external` when `granicus_by_date` is set.

Use `-file` to select another file by name under the source's `fixtures/`
or give a path containing a slash. With `-file` the
page defaults to `-listing 0`, and `-seed`, `-from` and `-to` may be left out unless
`-expect` is given.

```sh
go run ./cmd/scraper inspect mycity -file broken-list.html
go run ./cmd/scraper inspect mycity -listing 1 -file /tmp/archive.html
```

### Write expectations

Start `sources/<id>/fixtures.yaml` with `from`, `now`, `meetings` and both request
counts. Include `to` for calendar periods and URLs with `{to}`. For example,
[Daly City](../sources/dalycity/fixtures.yaml) requests one listing. All 14
meetings are inline. The replay counts the two meeting page checks in the
total of three requests, but excludes them from `per_meeting`.

```yaml
from: 2026-11-15T00:00:00-08:00
to: 2027-05-24T23:59:59-07:00
now: 2026-12-18T12:00:00-08:00
meetings: 14
requests: {listings: 1, per_meeting: 0}
```

Add checks for individual meetings and documents below those counts. Use
`go run ./cmd/scraper verify -v dalycity` to see which records the full example
checks. Change `dalycity` to your source ID to debug your own replay. Every
file in `inventory.yaml` must be used during replay. Keep extra test cases
under `accept` or `reject` as described below. Unknown keys fail verification.

| Key | Meaning |
| --- | --- |
| `from` | A fixed date or timestamp. The replay window starts here |
| `to` | Optional end of the window, exclusive. Required for a calendar period or a listing URL with `{to}` |
| `now` | When the pages were captured. The replay's clock stands here, so it decides which meetings have had their day for `granicus_by_date` |
| `meetings` | The number of unique meetings in the window |
| `requests` | `{listings, per_meeting}`: the listing pages one replay fetches, and the most follow-up page uses in one meeting's read, including reused pages. The pins exclude separate checks of a row's `page`. See [What a pass costs](#what-a-pass-costs) |
| `sample` | `true` replays only the first page of each listing and the saved details |
| `pagination` | By fixture filename: the expected `has_next` and, for cursors, `next_cursor` |
| `headers` | By meeting identity: what the listing gave the meeting. Keys below |
| `details` | By meeting identity: the meeting the host recorded after reading it. Keys below |
| `problems` | A list of `{scope, detail}`: each problem the replay must report. Each value is matched as a part of the reported text. `inspect -listing N -expect` drafts the entries for a page's rows, and a failed `make verify` prints each unlisted problem |
| `reject` | By parser name: saved files that parser must refuse with a structure error |
| `accept` | By listing parser name: a list of `{file, meetings, problems}`. That parser must read each saved file without a structure error and return exactly `meetings` rows and `problems` problems (default 0): rows it could not read, and rows that break the [meeting-page rule](contract.md#page-a-complete-rows-meeting-page) of the first listing that uses the parser. Use it for a page the replay does not request, such as an empty search or a page with one broken row |

Under `headers` and `details`, each meeting takes any of these keys. A key left out is not
checked, and a text value must match exactly unless its name says otherwise.

| Key | In | Meaning |
| --- | --- | --- |
| `title` | both | The meeting's title |
| `body` | both | The governing body |
| `body_key` | both | The body's identity: its name in lowercase, with each run of characters other than `a`-`z` and `0`-`9` replaced by one `-` and none at either end |
| `start` | both | The start, as an instant, or `unknown` for a meeting without one. See below |
| `listed_start` | `details` | For a saved meeting page that no row in the window links: the replay reads the page as if a row with this start had linked it. The identity is then the page's path and query |
| `status` | `details` | `scheduled` or `cancelled` |
| `source_url` | `details` | The page shown to a person |
| `location_contains` | `details` | A part of the location |
| `documents` | `details` | How many documents are downloaded: those that are not `external` |
| `external` | `details` | How many documents are links only |
| `artifacts` | `details` | By document key: the checks of the next table |

| Key under `artifacts` | Meaning |
| --- | --- |
| `kind` | The kind the host recorded, after [classifying by label](contract.md#classifying-by-label) |
| `title` | The document's `title`, or its `label` when it has no `title` |
| `url` | The document's address |
| `item` | The agenda item as the host records it: `Item` and the number, such as `Item 10.1` |
| `covers` | For `prior_minutes`: the day of the meeting the minutes record, as `YYYY-MM-DD`, or `unknown` |
| `external` | `true` or `false` |
| `change_token` | The document's `change_token` |

A relative `url` or `source_url` is resolved against `base_url`, so write an address on
any other host in full.

Every expected `start` is an RFC 3339 instant with the UTC offset in force that day, such
as `2026-12-15T18:30:00-08:00`. A date-only meeting starts at local midnight, such as
`2026-12-16T00:00:00-08:00` in California. The check compares instants only, so it cannot
tell a date-only start from a meeting listed at midnight.

`from` and `to` are instants too. A bare date is midnight UTC, the previous
local day west of UTC. Specify the offset, as in
`from: 2026-03-01T00:00:00-08:00`. The window includes `from` and excludes `to`.

For a listing with `{from}` or `{to}`, the replay asks for the local day that contains
`from` and the local day that contains `to`, in the source's timezone (with `to_exclusive`,
the day after it). The replay's forward limit always reaches `to`, so neither `now` nor the
date the replay runs changes those days. To request through a saved page's last day and
keep that day's meetings in the window, use the last second of that day, such as
`to: 2027-01-31T23:59:59-08:00`. The saved page's URL in `inventory.yaml` must have exactly
those days. A listing with `range_limit: calendar_year` is requested once per calendar year
the days cover, so a window across New Year needs one saved page per year. Given days in
two years, `capture` prints the `-from` and `-to` of each year's page.

Pages under `accept` and `reject` are files in `fixtures/` that are not in
`inventory.yaml`, because the replay does not request them. The source's README says where
each one came from, such as a page saved with `capture -o` or a copy of a fixture changed
by hand. This example expects nine meetings and one unreadable row.

```yaml
accept:
  listing:
    - {file: one-broken-row.html, meetings: 9, problems: 1}
```

## Run the checks

```sh
make verify SOURCE=mycity
```

`make verify` lints the configuration and replays the fixtures against the expectations,
with no network access. Without `SOURCE` it checks every source. `make lint` checks
configuration, required files and parser entry points across the repository.
`make test` runs the tests of the SDKs, the scrapers and the host code.
