# Python scraper library

Page parsers import `emb` (`sdk/python/emb.py`) alongside the
standard library and BeautifulSoup. The wire protocol and field meanings are in
[docs/contract.md](../../docs/contract.md). A short scraper is under
[Python](../../docs/page-parsers.md#python) in the page parser guide. See
[SFMTA](../../scrapers/sfmta/parser.py) for a full example. For whole runs,
see the [directed SDK](../../docs/directed.md#sdk-entry-points).

`parser.py` defines `listing(page)`, `detail(page)` and `attachments(page)` as the site
needs, or the names its listings give under `parser` in `scraper.yaml`. `runner.py` loads
it, calls the function the request names and writes the response.

## Pages, params and errors

- `page` is a BeautifulSoup document for `format: html`, or the decoded value for
  `format: json`.
- `emb.params` is the source's `with` values, set before each call. Read it as
  `emb.params["tenant"]`; `from emb import params` keeps an earlier request's values.
- Raise `StructureError(message)` when the page lacks what the parser expects. Never return
  an empty result for a page you do not recognize: it reads as an agency with no meetings.
- Any other exception fails the page with a non-zero exit. `print` goes to stderr.

## Reading pages

| Name | Returns | Raises `StructureError` |
| --- | --- | --- |
| `require(parent, selector)` | First element matching the CSS selector | if none matches |
| `text(parent, selector, *, required=False)` | Text of the first match: `get_text(" ", strip=True)`; `""` if none | with `required=True`, if the text is missing or empty |
| `field(record, key, expected_type=str)` | `record[key]`, of exactly that type (`True` is not an `int`); a string is stripped | if `record` is not a dict, or the value is missing, `None`, another type or a blank string |
| `positive_id(record, key="id")` | `field(record, key, int)` | if not greater than 0 |
| `cancelled(*labels)` | Whether any label holds cancelled, canceled, cancellation or cancelation as a word, any case | never |
| `filename(href)` | Last segment of the URL path, percent-decoded | never |

Selectors are [Soup Sieve](https://facelessuser.github.io/soupsieve/), so
`:-soup-contains("text")` matches an element by its text.

## Start times

A `Meeting.start` is `""` (unknown, the default), an ISO string (`"2026-12-01"` or
`"2026-12-01T18:30:00"`, no offset), or a `Start`.

`Start(local, label)`: `local` is a `date` (date without a time), a naive `datetime`, or
`None` when the page prints something that is not a date ("To be determined"); `label` is
the printed text. The host treats a date without a time differently from midnight.

| Name | Returns | Raises `StructureError` |
| --- | --- | --- |
| `local_time(label, pattern)` | `Start` parsed with a [`strptime` pattern](https://docs.python.org/3/library/datetime.html#format-codes). Whitespace runs count as one space; with a pattern ending `" %p"`, `7:00pm` parses. A pattern without `%H`, `%I`, `%c` or `%X` gives a `date` | if the text does not match, or carries a UTC offset |
| `local_iso(value)` | `Start` from `2026-12-01T18:30:00`, with a generated label (`Tuesday, December 1, 2026 at 6:30 PM`) | for a date alone or a value with an offset |

## Meetings

`Meeting` is keyword-only.

| Field | Meaning |
| --- | --- |
| `title` | Required on a listing row |
| `start` | See [Start times](#start-times) |
| `body` | Listing rows only; required unless `scraper.yaml` supplies it |
| `detail` | Listing rows only: link to the meeting's own page |
| `key` | Identity; required on a row without `detail` |
| `documents` | List of `Document`. `None` (the default) means not set |
| `location`, `cancelled`, `source_url`, `attachments_url` | As in the contract's Detail |
| `stamp` | Listing rows only; see [Row evidence](../../docs/contract.md#row-evidence) |
| `page` | Complete rows only: link to the meeting's own page. Empty only when the row or listing sets `no_meeting_page` |
| `no_meeting_page` | Set to `True` for a complete row with no meeting page on a mixed listing |

`Meeting.from_link(link, **fields)` sets `detail` to the link's `href` and `title` to its
text.

| Returned as | Must | Must not |
| --- | --- | --- |
| Row with `detail` | set `title`; `documents` for files the row links, if any (joined with the detail page's by key). Identity is the link's path and query unless `key` is set | set `source_url`, `attachments_url`, `page`, `no_meeting_page` |
| Complete row (no `detail`) | set `title`, `key`, `documents` (`[]` if none) and everything the meeting has; set `page` unless the row or listing sets `no_meeting_page` ([`page`](../../docs/contract.md#page-a-complete-rows-meeting-page)) | |
| `detail(page)` result | set `documents` (`[]` if none); set `key` if the page identifies the meeting | set `detail`, `body`, `stamp`, `page`, `no_meeting_page` |

A linked row can supply `cancelled` and `location`. A cancellation on either page wins.
A nonempty detail location takes precedence. The host reports a disagreement.
These linked fields and the row marker require a walker advertising `row_facts`.

## Documents

`Document(key, href, label="", title="", content_type="", external=False, kind="", item="", change_token="")`.
`key` and `href` are required; the host resolves `href` against the page. `kind` is one of
`emb.KINDS`, or `""` to let the host [classify by label](../../docs/contract.md#classifying-by-label).
The other fields are the contract's [Document](../../docs/contract.md#response).
`attachments(page)` returns a list of `Document`.

| Name | Returns |
| --- | --- |
| `Document.from_link(link, *, key, label=None, title=None, content_type=None, **fields)` | `href` from the link, `label` from its text, `title` from its `title` attribute, `content_type` from its `type` attribute; any argument given replaces the value read |
| `Document.video(key, href, title="Video")` | External document of kind `video` |
| `document_links(parent, *, href, key=1, expected_if=None)` | A `Document` for each `a[href]` under `parent` whose `href` matches the regex `href`, keyed by match group `key` (number or name). `StructureError` if none matches and selector `expected_if` finds an element |
| `pdf_links(page, sections)` | Generator of `<a>` elements, not documents, whose URL path ends `.pdf`, under elements matching `sections`, each URL once. Its `StructureError` for no matching section is raised on first iteration |

## Listings

`Listing(meetings, has_next=False, next_cursor="", skipped=0, problems=[])`.
`problems` holds `Problem(row, detail)`, `row` counted from 1. `Listing([])` is a page with
no meetings; return it only when the page says so, such as a JSON response whose meeting
list is present and empty.

The helpers call `parse` once per row:

| `parse` | Result |
| --- | --- |
| returns a `Meeting` | row kept |
| raises `StructureError`, or returns a row the host would refuse | row reported as a problem; others kept |
| raises anything else | page fails |

A row for which `include(row)` is false is counted in `skipped` and not parsed; use it on a
calendar shared by several bodies. A page with no row kept or skipped and at least one
problem is a structure error.

| Helper | Notes |
| --- | --- |
| `html_listing(parent, *, rows, parse, empty=None, next=None, include=None)` | `rows` selects row elements. When none match, the page is empty if selector `empty` matches any element, else a structure error. `empty` tests presence only: for an element the site always renders, test its text (`p.results:-soup-contains("No results found")`). `has_next` is whether selector `next` matches |
| `cursor_listing(rows, parse, *, more, cursor, include=None)` | `rows` is a list of JSON values. With `more` true, `cursor(last_row)` returns the next cursor (string or int), called on the last row whether kept or not. A blank cursor, or `more` with no rows, is a structure error |

## Internals

`KINDS` is the set of valid kinds. `encode`, `encode_start`, `encode_documents` and
`encode_listing` produce the wire format; the runner and the listing helpers call them, a
scraper does not.

## Testing a parser

The source fixtures test a scraper through the host ([Verify](../../README.md#verify)).
`scrapers/<name>/test_parser.py` is optional, for parsing rules the fixtures cannot show.
`make test` runs it with `sdk/python` on the import path.

- `runner.load(script, params=None)` runs `parser.py` as the host does, with `params` as
  `emb.params`, and returns its globals: `load(path)["listing"]` is the listing function,
  returning Python objects.
- `runner.respond(name, produce)` returns the wire response for `produce()` as parser
  `name`, including the `structure_error` the host would see for a refused result.

```python
import unittest
from pathlib import Path

from bs4 import BeautifulSoup

from runner import load, respond

ROWS = """<table class="meetings"><tbody>
<tr><td class="date">March 3, 2026 6:00 PM</td><td><a class="meeting" href="/m/7">Council</a></td></tr>
<tr><td class="date">to be announced</td><td><a class="meeting" href="/m/8">Council</a></td></tr>
</tbody></table>"""


class ListingTest(unittest.TestCase):
    def setUp(self):
        self.listing = load(Path(__file__).with_name("parser.py"))["listing"]

    def test_unreadable_row_is_a_problem(self):
        page = BeautifulSoup(ROWS, "html.parser")
        response = respond("listing", lambda: self.listing(page))["listing"]
        self.assertEqual([m["detail"] for m in response["meetings"]], ["/m/7"])
        self.assertEqual(response["problems"][0]["row"], 2)
```
