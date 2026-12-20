# Page parser contract, version 1

For a scraper that controls the sequence of requests, use the [directed contract](directed.md).

A **scraper** turns one saved response into meetings and documents. The **host** does
everything else: it fetches pages, paginates, applies the date window, removes duplicates
and downloads documents. Scraper code never makes a network request.

A **source** is one entity's configuration pointing at a scraper. Several sources may share
a scraper.

## Wire protocol

The host starts one process per page. It writes one JSON request to stdin and reads one
JSON response from stdout. Anything on stderr is diagnostics. A non-zero exit, a timeout or
output over the size limit fails the page.

### The process

The SDKs in `sdk/` implement this section. It matters to a scraper written without one.

- An executable is started with no arguments and an empty environment: no `PATH`, no
  `HOME`, no proxy settings. The working directory is unspecified.
- Stdin holds exactly one JSON object, the request. Read it to the end.
- Write exactly one JSON object, the response, to stdout and nothing else.
- Exit 0 after writing a response, including a `structure_error`. Any other exit status
  means the scraper itself failed: the host ignores stdout, fails the page and keeps stderr
  as the reason.
- Both messages are UTF-8 JSON.

### Request

```json
{
  "version": 1,
  "parser": "listing",
  "row_facts": true,
  "listing_parser": "council",
  "url": "https://example.gov/meetings?page=0",
  "file": "/tmp/page-123",
  "format": "html",
  "params": {"tenant": "example"}
}
```

| Field | Type | Meaning |
| --- | --- | --- |
| `version` | integer | always `1` |
| `parser` | string | `listing`, `detail` or `attachments` |
| `listing_parser` | string | for `listing`: the listing's `parser` name from `scraper.yaml`; absent means `listing` |
| `row_facts` | boolean | on listing calls, true when the host accepts linked cancellation, location and the row-level `no_meeting_page` flag |
| `url` | string | the page's absolute URL for resolving relative links, including a validated redirect when the transport reports one |
| `file` | string | path of a file holding the response body |
| `format` | string | `html` or `json`; always sent |
| `params` | object | the source's `with` values; always sent, `{}` when the source sets none |

A `params` value is a string, an integer, a list of strings or a list of integers.

`file` holds the body as fetched, not re-encoded, and exists only while the process runs.
Version 1 expects HTML and JSON in UTF-8, with or without a byte-order mark. Both SDKs
decode it that way, and the host converts no other encoding. Read no other file.

### Response

`version`, and exactly one of `listing`, `detail`, `attachments` or `structure_error`,
matching the request's `parser`.

```json
{"version": 1, "listing": {"meetings": [], "has_next": false}}
{"version": 1, "detail": {"documents": []}}
{"version": 1, "attachments": []}
{"version": 1, "structure_error": "Missing table.meetings"}
```

| Field | Type | Meaning |
| --- | --- | --- |
| `version` | integer | always `1` |
| `listing` | Listing | answer to `listing` |
| `detail` | Detail | answer to `detail` |
| `attachments` | list of Document | answer to `attachments`; `[]` when the page lists none |
| `structure_error` | string | the page lacks the structure the parser expects |

Return `structure_error` rather than an empty result: an empty result reads as a quiet
agency.

**Absent, empty and unknown fields**

- Omit an optional field that has no value. The host reads `""` in an optional string
  field as absent, so a scraper may also write every field, as the SDKs do.
- `null` is invalid anywhere in a response.
- A field this document does not define is invalid. The host rejects the whole response,
  so a misspelt field fails the page instead of being ignored. Names are case-sensitive:
  `Has_Next` is not `has_next`.

**Listing**

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `meetings` | list of Row | yes | rows in source order; `[]` only for a genuinely empty page |
| `has_next` | boolean | yes | another page exists |
| `next_cursor` | string | with `{cursor}` listings when `has_next` | value for the next request; invalid on any other page |
| `skipped` | integer, 0 or more | no | how many rows were recognized and deliberately excluded (another body's meetings) |
| `problems` | list of Problem | no | rows that could not be parsed |

**Problem** (an element of `problems`)

| Field | Type | Meaning |
| --- | --- | --- |
| `row` | integer, 1 or more | the row's position among the page's rows, counted from 1 |
| `detail` | string | what is wrong with it; required and not empty |

The host keeps the page's other rows and reports each problem beside the result. Use
`problems` for a row that is broken on a page that is otherwise intact, and
`structure_error` for a page whose structure is gone.

A page with no meetings, no skipped rows and at least one problem is a structure error.
A page with no meetings, no skipped rows and `has_next: true` is a structure error.

A response must first parse: a field of the wrong type, a `null` or an unknown field
anywhere in it rejects the whole response. Past that, a returned row that breaks a rule
of this document for a Row, or whose `inline_detail` breaks one for a Detail, is dropped. Two kinds of rule are exceptions: a row that breaks
only the meeting-page rule is kept (see [`page`](#page-a-complete-rows-meeting-page)), and
a document that breaks a rule of Document costs that document alone. The host keeps the
page's other rows and reports the dropped row when its start is in the date window or the
host could not read one. A page on which every returned row is dropped, no row was
skipped and at least one dropped row is reported is a structure error. On a page that does
not fail, a dropped row's start, when the host can read it, counts as a kept row's does
when the host decides whether to read the listing's next page; one without a readable
start keeps the host reading, as a row without `local_start` does.

**Row** (an element of `meetings`)

| Field | Type | Meaning |
| --- | --- | --- |
| `title` | string | required |
| `body` | string | governing body; required unless `scraper.yaml` supplies it |
| `local_start` | string | `YYYY-MM-DD` or `YYYY-MM-DDTHH:MM:SS`, local wall time, no offset; omit if unknown |
| `date_label` | string | the date text as printed; the host does not read a date from it |
| `detail` | string | link to the meeting's own page, same origin as `base_url` |
| `location` | string | with `detail`, the location printed on the listing |
| `cancelled` | boolean | with `detail`, true when the listing reports a cancellation |
| `no_meeting_page` | boolean | true on an inline row whose meeting has no separate page. Incompatible with `page` or `detail` |
| `key` | string | stable identity; required when there is no `detail` |
| `documents` | list of Document | documents published on the listing row itself |
| `inline_detail` | Detail | a complete detail record: the row shows everything the meeting has |
| `page` | string | with `inline_detail`, link to the meeting's own page on the same origin as `base_url`. Required unless the row or listing sets `no_meeting_page`. See [`page`](#page-a-complete-rows-meeting-page) |
| `stamp` | string | text the row prints that changes when the meeting's page changes, such as a posted or amended date or the set of document tabs. Rows only: a Detail has no `stamp`. See [Row evidence](#row-evidence) |

A row has `detail`, or `inline_detail` with a `key`, never both.
Set location and cancellation inside `inline_detail` for a complete row.
In both SDKs the author sets them on the same meeting value in either case.
The SDKs refuse a listing that needs the new row fields when the caller
does not advertise `row_facts`.

A row without `local_start` has an unknown start. The host keeps it in every date window,
up to `walker.MaxUndatedFollowUps` such rows per pass, and reads no date from the row's
other fields unless `scraper.yaml` sets `date_from_title`.

- A row with `detail` carries in `documents` every document link it shows; see
  [Row evidence](#row-evidence). The host merges them with the detail page's and the
  attachments page's by `key`; see [Identity](#identity). Omit `documents` when the row
  has none.
- On a row with `inline_detail`, `documents` and `inline_detail.documents` are the same
  page's documents and the host reads them as one list. The SDKs write them all in
  `inline_detail`.

**Detail** (also the shape of `inline_detail`)

| Field | Type | Meaning |
| --- | --- | --- |
| `documents` | list of Document | required; `[]` when none are published |
| `key` | string | if present, must equal the listing row's identity |
| `title` | string | replaces the listing row's title |
| `location` | string | where the meeting is held |
| `cancelled` | boolean | the meeting is cancelled |
| `source_url` | string | the page to show a person, when it is not the page parsed |
| `local_start` | string | as on a row |
| `time_text` | string | the date and time as printed; the host never reads a start from it |
| `attachments_url` | string | same-origin page listing further documents |

**Document**

| Field | Type | Meaning |
| --- | --- | --- |
| `key` | string | required; stable within the meeting and across revisions of the file |
| `href` | string | required; `http` or `https`, resolved against the page it appeared on |
| `label`, `title` | string | link text and attachment name |
| `kind` | string | `agenda`, `minutes`, `prior_minutes`, `staff_report`, `presentation`, `resolution`, `matter_attachment`, `video`, `other`; omit to let the host [classify by label](#classifying-by-label) |
| `content_type` | string | hint, if the page states it |
| `external` | boolean | link-only: recorded, never downloaded. A `video` always is |
| `item` | string | agenda item number, such as `7` or `12A` |
| `change_token` | string | only a publisher-supplied value that changes when the file changes |

A document that is not `external` must be on the `base_url` host or one of
`document_hosts`, on the default port. The host drops any other and reports it.

A document that parses and breaks a rule of the table above is dropped and reported. The page's
other documents are kept, and another page of the meeting may still give that key.

## Identity

- A meeting's identity is its `key`, or the path and query of its `detail` link.
  A redirect of the detail request does not rename the meeting. Resolve
  relative links on each response against its own final address.
- On linked rows, cancellation on any matching row or on the detail wins
  for this pass. Missing locations contribute nothing. Two nonempty,
  different listing locations conflict. A nonempty detail location wins
  over a different listing location with a reported problem.
- One meeting may be on more than one row: on two pages of an archive, or on an upcoming
  list and an archive. Rows with one identity that agree in every field but `documents`
  and `stamp` are one meeting; `source_url` and `attachments_url` are compared resolved
  against each row's page. The host keeps every row's `stamp` and joins their
  documents by `key`, each `href` resolved against its own page. A key with another URL or
  kind on another row is dropped with a problem, and stays dropped when the meeting's
  page names it too. The meeting is kept.
- Rows with one identity are also one meeting when they differ only in the start, one
  giving a day and the other a time on that same local day, in that one names a `page`
  and the other none, or in both. The host keeps the row with the time, and the kept row
  names the page. Rows that name two pages differ. When the row without `page`
  or its listing sets `no_meeting_page`, the listings disagree, and the host reports the
  meeting once.
- Rows with one identity that differ in any other way are two meetings sharing an
  identity, which must never happen. The host drops both and reports a problem.
- A detail's `key`, if present, must equal the identity of the row that led to it. Any
  other value makes the whole detail unusable. Keep the verified listing
  alone and report the mismatch as non-retryable.
- A document's identity is its `key`. The listing row, the detail page and the attachments
  page may each name documents, and each `href` is resolved against its own page. The same
  key with the same resolved URL and the same kind is one document. The same key with
  another URL or kind is a conflict: the host drops every document with that key, reports
  it and keeps the meeting.
- For matching keys, URLs and kinds, keep the sole nonempty `change_token`
  wherever it appeared. Conflicting nonempty tokens withhold that file and
  produce a problem. The next listing checks a row conflict again. A conflict
  during a meeting read makes that read retryable. Never choose a revision by
  page order.

Example. The listing page `https://example.gov/meetings?page=0` returns this row:

```json
{"title": "City Council", "detail": "council/2026-12-15?view=full"}
```

The link resolves to `https://example.gov/council/2026-12-15?view=full`, so the meeting's
identity is `/council/2026-12-15?view=full`: the path and query, without the origin. The
detail parser for that page either omits `key` or returns exactly
`"key": "/council/2026-12-15?view=full"`. Had the row also carried `"key": "event-1204"`,
the identity would be `event-1204`, and so would the only valid detail `key`.

## Row evidence

Beside each meeting it finds, the walker reports two fields of `meeting.Header`
(`host/meeting`). The host reads a meeting sooner when its `Evidence` changes; see
[What a pass costs](page-parsers.md#what-a-pass-costs).

**`Evidence`** is a hash of what the meeting's row shows, after the rows of one meeting
are joined (see [Identity](#identity)). It covers:

- the title, the body and the start, and whether the start is a date only
- on a linked row, the resolved detail path and query, location and cancellation.
  Linked evidence now uses prefix `3:`. The first comparison with old evidence
  can bring forward one read per eligible meeting. Inline evidence stays at `2:`
- on an inline row: the record's `title`, `local_start`, `cancelled`, `location` and
  `time_text`, `source_url` and `attachments_url` resolved, and `page`
- each row document's key, resolved URL, kind, label, title, content type, item,
  `change_token` and `external`
- every row's `stamp`

It does not cover the order of rows or documents, the page a row was on, `date_label`,
anything on the meeting's own page, or anything derived from the clock. An unchanged value does not show
that the meeting's page is unchanged. `make verify` parses each listing twice and fails if
a row's evidence differs. The code is `evidence` in `host/walker/evidence.go`.

So that a change on the listing shows in the evidence:

- A row returns every document link it shows.
- A row returns `stamp` when it prints something that changes with the meeting's page and
  is in no other field. Otherwise it leaves `stamp` out.
- `stamp` never holds text that changes on every fetch of an unchanged page, such as a
  session token, a view count or a relative date ("posted 3 days ago").

A `stamp` has an effect only on a row whose meeting costs a request to read: a row with
`detail`, or a row with `inline_detail` that gives an `attachments_url`. There a changed
stamp can make the host read the meeting sooner. A complete row without an attachments
page already gives the whole meeting, and the evidence covers each of its fields, so a
stamp on it changes nothing.

A document's `change_token` is the only way a scraper can tell the host that a file at an
unchanged address was replaced. Without one, the host decides when to check the file
again.

**`NoFetch`** is set when reading the meeting makes no request: an inline row with no
`attachments_url`, no check of its `page` due and no video feed to read for it (see
`granicus_by_date`). The walker leaves `ChangeHint` empty.

### `page`: a complete row's meeting page

A row with `inline_detail` is the meeting's whole record. The row names the meeting's own
page with `page`, which is validated as a `detail` link is. `page` claims that the page
shows nothing the row lacks.

A listing whose meetings have no page of their own says so in `scraper.yaml` with
`no_meeting_page: true`. On a mixed listing set it only on individual pageless
rows. A row-level true marker with a link is invalid. The host holds each row to
both sides of the listing-wide default when it reads a listing
page, and reports a row that breaks the rule as a problem that is not retryable: a row
with `inline_detail` and no `page` when neither row nor listing sets `no_meeting_page`, and
on a listing that sets it, a row with `page` or with `detail`. The row is kept as the
parser gave it, with the page's other rows and the listing's later pages: a row with
`page` is checked against its page, and a row with `detail` is read as any linked row is.
A complete row without `page` is never checked.

The host checks the claim by reading the page with the `detail` parser and comparing the
result with the meeting the row gives. A difference is:

- a title, start or location the page gives that differs from the row's. A page start
  that gives only the row's own day agrees with the row
- the page marked cancelled and the row not
- an `attachments_url` other than the row's
- a publisher revision token absent from the row or different from its token
- a document whose key the meeting lacks, or has with another URL or kind. The meeting's
  documents are the row's and those of the row's attachments page. A key the meeting lacks
  is no difference when the row's attachments page could not be read, or when the row or
  that page gave the key with a document that was dropped: that failure is reported on its
  own

A field the page leaves out, or a page not marked cancelled, is no difference. Replay and
the walker use one comparison, `CheckRowPage` in `host/walker/rowpage.go`.

- **Replay.** After its pass, `make verify` checks each saved page a row names, and fails
  on any difference and on a page it cannot read. A source whose rows name pages fails
  unless at least one saved page with a document is checked. The `requests` pins exclude
  these reads.
- **Each pass.** The operator sets a lead, `walker.Options.AuditLead`. A row with `page`
  and a start is checked when it leaves the window before the window's start plus the
  lead. It leaves at its start, or at the end of its local day for a row that gives only a
  day. Its `NoFetch` is false, and reading the meeting requests the page as a follow-up
  page. A document the page has and the meeting lacks is added to the meeting. Each difference
  is a non-retryable problem. The row's values are kept, except that a matching
  document gains a missing token and a conflict between two published tokens
  follows the retry rule under [Identity](#identity).
  A page that cannot be checked leaves the meeting as the
  row gave it, with a problem that says so. It is not retryable when the `detail` parser
  answered and the answer is wrong for good: a `structure_error`, a response the host
  rejects, or a meeting that does not resolve. Anything else, such as a failed fetch or a
  parser that crashed or ran out of time, is retryable.

The check on each pass has these limits:

- A row is checked only while its listing still shows it within the lead of the meeting
  leaving the window. A meeting that its listing drops earlier is never checked: name
  such a meeting's page with `detail` instead.
- A meeting on two listings, of which only one names its page, is checked only while a
  listing that names the page still shows it.
- A row without a start is never checked.
- A lead of zero checks no row.
- A meeting no pass reads within the lead leaves the window unchecked.
- Nothing records that a meeting left the window unchecked.
- The check reports only what the page gives, so a meeting page whose parser returns no
  documents is no difference.

The check compares only what the parsers return. A field the page shows that neither the
listing parser nor the `detail` parser reads is invisible to it.

## `scraper.yaml`

```yaml
description: CivicClerk public events API
params:
  tenant:     {type: string, pattern: '^[a-z0-9-]+$'}
  categories: {type: int_list, min_items: 1}
base_url: https://{tenant}.api.civicclerk.com
format: json
document_hosts: ['{tenant}.api.civicclerk.com']
listings:
  - url: /v1/Events/GetEventsList(fromDate='{from}',toDate='{to}',categoryIds=[{categories}],skip=0,sortDescending=true,cursorId={cursor})
    first_cursor: "0"
    newest_first: true
    to_exclusive: true
classify_by_label: true
minutes: current
```

| Key | Meaning |
| --- | --- |
| `description` | one line |
| `params` | name → `{type, pattern, min_items, required}`; see Params below |
| `base_url` | required. An origin only: `https`, a public hostname, no path, query or credentials, no port other than 443. Pages are fetched only from this origin |
| `format` | `html` (default) or `json` |
| `listings[].format` | optional `html` or `json` override. Listings that use the same parser must agree on format |
| `detail_format`, `attachments_format` | independent `html` or `json` overrides for those parsers. Each defaults to `format` |
| `listings[].period` | `year` or `month` for a URL naming one calendar period. See below |
| `document_hosts` | the other hostnames the host may contact for this scraper. The `base_url` host is always allowed. A document on any other host must be `external` |
| `seeds` | values substituted for `{seed}`, one walk per seed; distinct, made of letters, digits and `. _ ~ -` |
| `listings[].url` | path and query, starting with `/`. Placeholders below |
| `listings[].parser` | listing parser name; default `listing` |
| `listings[].body` | governing body for every row of this listing |
| `listings[].newest_first` | rows run from newest to oldest |
| `listings[].first_cursor` | required with `{cursor}` |
| `listings[].first_page` | with `{page}`: the number of the first page, `0` (default) or `1` |
| `listings[].each` | a list param: the listing is repeated once per element; see Repeated listings below |
| `listings[].date_format` | format of `{from}` and `{to}`: the tokens `YYYY`, `MM` and `DD` once each, separated by `-`, `/`, `.` or a space; default `YYYY-MM-DD` |
| `listings[].range_limit` | with `{from}` and `{to}`: the widest range the site answers in one request. `calendar_year` is the only value; see below |
| `listings[].to_exclusive` | with `{to}`: the site leaves out `{to}`'s own day, so `{to}` is the day after the last day wanted. Not with `range_limit` |
| `listings[].no_meeting_page` | the meetings on this listing have no page of their own: every row has `inline_detail` and no `page` or `detail`. See [`page`](#page-a-complete-rows-meeting-page) |
| `body_from_title` | derive the body from each title |
| `date_from_title` | read the day of a row that has no `local_start` from its title, when the title holds a full English month, day and year (`May 19, 2026`). Off by default: set it only when the listing prints the date nowhere else, because it also dates a row whose date the parser failed to read |
| `classify_by_label` | classify documents without a `kind` by their label; see [Classifying by label](#classifying-by-label) |
| `minutes` | with `classify_by_label`: `current` or `prior_unless_matching_date` |
| `granicus_by_date` | `https` URL of a Granicus RSS feed, joined to meetings by date for video links. It is the one page fetched from outside `base_url`, so its host must be the `base_url` host or listed in `document_hosts`. It is read at most once per pass, and only for a meeting whose local day is today or earlier and whose detail gave its start. If the feed cannot be read, those meetings are returned without video links and each one reports a problem |

**Params.** A source supplies each param under `with`.

| Key | Meaning |
| --- | --- |
| `type` | `string`, `int`, `path`, `string_list`, `int_list` or `path_list` |
| `pattern` | a regular expression that must match the whole value, not a part of it. For a list it is applied to each element, for an integer to its decimal form and for a path to each segment |
| `min_items` | for a list: the fewest elements allowed |
| `required` | defaults to true |

A string value is not empty, has no leading or trailing whitespace and no control
characters. The elements of a list are distinct. An integer is within ±2^53.

A `path` is one or more URL path segments separated by `/`, such as
`government/city-council/meetings`. It has no leading or trailing `/` and no empty, `.` or
`..` segment, whatever the pattern. The parser receives it as a string, and a `path_list`
as a list of strings.

**Placeholders** in `base_url`, `document_hosts` and `listings[].url`:

| Placeholder | Where | Value |
| --- | --- | --- |
| `{name}` | anywhere | a declared param; a list joins its elements with commas, except the param a listing is repeated over |
| `{page}` | listing URL | page number, from `first_page` |
| `{cursor}` | listing URL | `first_cursor`, then each response's `next_cursor` |
| `{seed}` | listing URL | each of `seeds` |
| `{from}`, `{to}` | listing URL | first and last local day to ask for, in `date_format` |
| `{year}` | listing URL | four-digit local calendar year |
| `{month}`, `{month02}` | monthly listing URL | local month number, unpadded or two digits |

A value is escaped for the position it lands in. In a query it is query-escaped
(`03/01/2026` becomes `03%2F01%2F2026`, a space becomes `+`). In a path it is escaped as
one path segment, so a `string` cannot add a `/`; a `path` keeps its `/` separators and
has each segment escaped. In a hostname nothing can be escaped, so the value must already
be hostname text, and only a required `string` param may appear there. An optional param
the source leaves out substitutes nothing.

**Repeated listings.** A listing with `each: <param>` stands for one listing per element
of that list param. `{<param>}` in its URL is the one element. A site that keeps one
archive page per body declares one listing, and each source names its pages:

```yaml
params:
  archives: {type: path_list, min_items: 1, pattern: '^[a-z0-9-]+$'}
listings:
  - url: /{archives}/?page={page}
    each: archives
    newest_first: true
```

With `archives: [city-council/meetings, boards/planning/meetings]` the host walks
`/city-council/meetings/?page=0` and `/boards/planning/meetings/?page=0`. A param the
source leaves out gives no listing.

The host requests every listing on every pass, at least one page each, so the number of
listings is the least a pass costs the site whether or not anything changed. A source
resolves to at most `catalog.MaxListings` listings, counting each repeat. A site with more
pages than that needs a page that lists several bodies, or more than one source. Two
listings of one source that come to the same URL are an error.

`{from}` and `{to}` are whole days in the source's `timezone`, rounded outward. `{from}` is
the local day that contains the start of the scrape window. `{to}` is the local day that
contains the earlier of two instants: the end of the window, if it has one, and the current
time plus the operator's forward limit, or with `to_exclusive` the day after it. An
open-ended window therefore asks up to now plus that limit. The server's filter only narrows the request: the host still applies the exact
window to the rows that come back.

A listing with `range_limit: calendar_year` is requested once per calendar year, in the
source's `timezone`, that its `{from}` and `{to}` days cover: from `{from}` to December
31, then from January 1 to `{to}`, with a full year for each year between. Days within one
year are one request. Set it for a site that answers a range across New Year with one year's rows.
The requests are the pages of one listing: they count against its page budget, and their
rows are deduplicated and filtered like any other pages'. A listing with `{page}` or
`{cursor}` pages through each year from its first page.

**Calendar periods.** A URL like `/archive?Year={year}` selects years
automatically. Explicit `period: year` has the same meaning. For months use
`period: month` with `{year}` and `{month}` or `{month02}`. Keep these
separate from `{from}`, `{to}`, and `range_limit`. The host visits each
intersecting period once in the source timezone. An exclusive end at local
midnight excludes the new day. An inclusive forward cutoff includes it.
Pagination restarts per period, including after an empty period. One page
budget covers the entire listing. Overlapping rows merge before detail reads.

Each selected URL is requested once unless it has `{page}` or `{cursor}`. A response with
`has_next: true` on a listing without either fails that listing.

A scraper directory holds exactly one of `parser.py` (run by the Python runner) or
`main.go` (built to an executable). Configuration cannot name a command.

### Classifying by label

A document without a `kind` is `other`, unless `scraper.yaml` sets `classify_by_label`.
Then the host reads the document's `label` and gives it the kind of the first row below
whose text the label contains, ignoring case. If that is `other`, it reads the document's
title the same way: its `title`, or its `label` when it has none.

| The text contains | Kind |
| --- | --- |
| `agenda` | `agenda` |
| `minutes` | `minutes` |
| `resolution` | `resolution` |
| `presentation` or `slide` | `presentation` |
| `staff report` | `staff_report` |
| none of these | `other` |

The rows are tried in order, so "Minutes and Agenda" is an `agenda`. The text may be part
of a longer word: "Slideshow" is a `presentation`. Classifying never gives
`matter_attachment` or `video`; set `kind` for those.

`minutes` decides what a document classified `minutes` becomes. With `current` it stays
`minutes`. With `prior_unless_matching_date` it stays `minutes` only when its title or the
last segment of its URL names the meeting's own date, with a year, and no earlier date.
Any other becomes `prior_minutes`, covering the one earlier date it names (the date rules
are in `host/docdate`), or an unknown date when it names none or several.

The rules are in `host/meetingparse/document.go`. Two commands print the kind the host
assigned: `inspect -expect` for the documents of one page (see
[Inspect](page-parsers.md#inspect)), and `go run ./cmd/scraper verify -v SOURCE` for each
meeting listed under `details` in `fixtures.yaml`.

## `source.yaml`

```yaml
id: dalycity
name: City of Daly City
timezone: America/Los_Angeles
jurisdiction: {cities: [daly-city]}
scraper: civicclerk
with: {tenant: dalycityca, categories: [26]}
```

| Key | Meaning |
| --- | --- |
| `id` | matches the directory name (63 characters maximum). Use lowercase letters and digits with optional single hyphens between groups |
| `name` | display name of the entity |
| `timezone` | IANA zone of the published times; also the zone of `{from}` and `{to}` |
| `jurisdiction` | `counties` and `cities` as slugs from [places.go](../host/geo/places.go). A county includes all its cities. For part of a county, list the individual cities instead |
| `scraper` | a directory under `scrapers/`, or a native kind (see `host/native/`) |
| `with` | values for the scraper's `params` |

Scheduling, windows and backfill are not configured here. Operators set them where the
host runs.

A source on a native kind is checked against that kind's schema only. It cannot be
replayed in this repository.

## Problems

A failed linked page fetch or parser crash leaves the validated listing facts
and files usable. `Meeting.ListingOnly` tells the host to retain earlier
detail fields and leave the read incomplete. The problem is retryable.
An explicit parser refusal or invalid wire answer still fails the page.
An invalid optional `source_url`, `attachments_url` or `local_start` on a
linked detail costs that field only and produces a non-retryable problem.
Host-designated stop errors, such as a parser service outage, propagate even
from an attachment or audit read.

A host reports what it could not complete beside what it could: `meeting.Problem` and
`meeting.PartialError` in `host/meeting`. The walker reports one problem for each of:

- a row in a listing response's `problems`
- a returned row the host dropped (see [Response](#response)), and a row that breaks the
  meeting-page rule (see [`page`](#page-a-complete-rows-meeting-page)). The scope of each
  is the listing page and `meeting <n>`, the row's position among the response's
  `meetings`, which is not the page row that a parser's own problem numbers
- a meeting whose row on a `no_meeting_page` listing names no page while its row on
  another listing names one (see [Identity](#identity))
- two meetings that share an identity (see [Identity](#identity)); both are dropped
- a listing that failed or stopped at a limit, when other listings returned rows
- an attachments page that could not be fetched or parsed
- a `granicus_by_date` feed that could not be read, once for each meeting read without it
- a document dropped for a key conflict, for its host or for breaking a rule of
  [Document](#response), including a key that names two files on two listing rows of one
  meeting
- a complete row whose meeting page shows something the row does not, or could not be
  checked; see [`page`](#page-a-complete-rows-meeting-page)

Besides the exceptions above, the following problems are non-retryable.
They include a returned row the host dropped, a row that breaks the meeting-page rule, listings
that disagree about a meeting's page, a document key conflict, a document on a host not
listed, a document that breaks a rule of Document, the document limit
(`walker.MaxDocuments`), a difference between a complete row and its meeting page, and a
meeting page whose `detail` parser answered with a `structure_error` or a response the host
rejects, or whose meeting does not resolve. A `granicus_by_date` feed that could not be read is retryable on each
meeting read without it.

## Host limits

The host can reuse the same follow-up GET within a pass, including an
unsuccessful response. The cache has a byte ceiling. Each use counts toward
the traversal limit and is interpreted in its own meeting's context. The
listing budget includes the forward span on an incremental walk.

The host enforces these regardless of configuration. Reaching one is an error or a
reported problem, never a shorter result alone. The walker's are constants in
`host/walker/limits.go`.

| Limit | Constant | On reaching it |
| --- | --- | --- |
| time for one parser call | `walker.ParserTimeout` | the page fails |
| size of one response | `walker.MaxParserOutput` | the page fails |
| size of one call's stderr | `runner.MaxStderr`, in `host/runner` | the page fails |
| listings of one source | `catalog.MaxListings`, in `host/catalog` | the source does not resolve, and lint reports it |
| pages of one listing per pass | `walker.MaxListingPages`, and a budget sized to the window from `MinListingPages` and `ListingDaysPerPage` | the listing fails; rows already read are kept |
| meetings per pass | `walker.MaxMeetings` | the rest are dropped and counted in a problem |
| undated meetings needing a follow-up page, per pass | `walker.MaxUndatedFollowUps` | the rest are dropped and counted in a problem |
| detail, attachments, feed and checked meeting pages per pass | `walker.MaxFollowUps` | the meeting fails, or loses its attachments page or its check with a problem |
| documents per meeting | `walker.MaxDocuments` | the rest are dropped and counted in a problem |

## Changing this contract

The parser and walker can roll out independently. Keep existing parsers
compatible with the previous walker and existing configurations compatible
with the previous parser. Use a new parser name or contract version for
incompatible changes. Deploy readers before enabling sources that need new
fields. Old SDKs ignore the new request flag. Updated SDKs refuse to emit
unreadable rows to an old host.

- An optional request field, record field or `scraper.yaml` key can be added without a new
  version. A scraper that does not use it behaves as before. A parser ignores request
  fields it does not know.
- A change that makes a passing scraper fail `make verify`, or changes what its output
  means, raises `version`.
- Until the first tagged release, version 1 can still change in any way.

## Not in version 1

POST requests, cookies, JavaScript rendering, formats other than HTML and JSON, and
historical backfill.

## Whole-run mode

A scraper can opt into a whole-run invocation with `mode: directed` in
`scraper.yaml`. It supplies its own discovery and follow-up requests through
the host and returns one final result. See the [directed contract and SDK
examples](directed.md) for settings, protocol and offline trace format.
