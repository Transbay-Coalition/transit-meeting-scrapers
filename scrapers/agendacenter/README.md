# AgendaCenter

AgendaCenter is the agenda module of city websites built by CivicPlus. A clerk uploads
files into it by governing body and meeting date. This scraper reads its search page,
which lists the files of every body between two dates.

## Recognising an AgendaCenter site

- The site has pages under `/AgendaCenter`. The search page is headed "Agenda Center" and
  its title ends in "CivicEngage".
- The footer says "Government Websites by CivicPlus".
- An agenda's address is `/AgendaCenter/ViewFile/Agenda/_MMDDYYYY-<number>`, and its
  minutes are at `/AgendaCenter/ViewFile/Minutes/_MMDDYYYY-<number>`.

## The search page

`/AgendaCenter/Search/?term=&CIDs=all&startDate=MM/DD/YYYY&endDate=MM/DD/YYYY&dateRange=&dateSelector=`
answers one request with every body's rows from the first day to the second. The host
fills in the days. There are no further pages and no page per meeting.

Each body that has rows in the range is a `div.listing` with the id `cat<number>`. It holds
the body's name in an `<h2>`, a list of years, and a table. A body without rows is left
out. Each table row (`tr.catAgendaRow`) is one uploaded file:

| Part of the row | Contents |
| --- | --- |
| Date | `<strong aria-label="Agenda for December 8, 2026">`, then when the file was posted or amended |
| Title | the clerk's name for the file, linked to it |
| Minutes column | an icon linked to the minutes, when the clerk has attached them |
| Media column | an icon linked to whatever address the clerk entered. Only some bodies have the column |
| Download menu | the file again, with the class `pdf` or `html`, and a "Previous Versions" page if the file was replaced |

A search that finds nothing has no body sections and says "No results found" in
`p.results`. That paragraph is on every search page, empty when there are rows. A page with
no rows and without that text is a structure error.

### One calendar year per request

Each body's table shows one year: the latest in which the body has rows in the range. Any
other year is a button that loads its rows with a POST, which the host cannot send. A
search across New Year therefore drops the earlier year's rows of every body with rows in
both. So `scraper.yaml` sets `range_limit: calendar_year`, and the host asks once per
calendar year the window covers: one request, or two across New Year.

A year button inside the dates the page asked for is still reported as one problem per
body, at the first row of its table, so the pass is marked incomplete. A button for a year
outside those dates is expected and ignored. A page whose address lacks the dates reports
every year button.

## Params

| Param | Meaning |
| --- | --- |
| `host` | the site's hostname, as it answers without a redirect |

## Adding a city

1. Request `https://<host>/robots.txt` once. The two cities here serve the same file. Its
   `Disallow: /Search` is the site search, a different page from `/AgendaCenter/Search`.
   Check that nothing disallows `/AgendaCenter`, and note the `Crawl-delay`.
2. Write `sources/<id>/source.yaml` with `with: {host: <host>}`; see
   [sources/saratoga](../../sources/saratoga/source.yaml).
3. Capture a search of a few weeks, one page per calendar year:
   `go run ./cmd/scraper capture <id> -listing 0 -from 2026-12-10 -to 2026-12-31`, and
   for a window across New Year `-from 2027-01-01 -to 2027-01-31` as well. Given days in
   two years, `capture` refuses and prints the `-from` and `-to` of each year's page.
4. Trim each saved page to the "Back to all agendas" link, `p.results` and the body
   sections, without their scripts.
5. Write `fixtures.yaml` with `from` at the start of the first day and `to` at the last
   second of the last, and run `make verify SOURCE=<id>`. Compare a few meetings with the
   city's page: the body, the day and each file.

If every row fails with "Unexpected link ... in the Download menu", the city offers a file
that no capture has shown yet, such as a packet beside the agenda. Add it to the parser
with that capture as the fixture.

## Identity

**A meeting is one body on one day.** Its key is the body's section id and the date:
`cat17-2026-01-27`.

The page lists files, not meetings. San Bruno's council has, for one day, a row for each
agenda packet and rows for the presentations and the public comment. A row names its body
and its date. Nothing in it names a meeting, and the title is free text. So the parser
cannot tell which meeting of a day a row belongs to, and it joins the rows of one body and
day.

What follows from that:

- A special and a regular meeting of one body on the same day are one meeting, with both
  agendas and both sets of minutes among its documents. The document titles tell them
  apart.
- The meeting has a date and no start time. Its title is the body's name.
- It is cancelled only when every row for the day says cancelled, canceled or
  cancellation in its title (the SDK's `emb.Cancelled`). A notice of cancellation beside
  the agenda of a special meeting leaves the day scheduled.
- If the clerk changes a row's date, its documents move to another meeting.

**A document is one link of one row.** Its key is the column and the row's number:
`agenda-2497`, `minutes-2497`, `media-2497`. The number is the one in the file's address.
A row whose file was replaced links a "Previous Versions" page under the same number, so
a replacement is taken to keep the row, its number and its address, and to arrive as a
new version of the same document. No change token is set. The date line is not one: of
the rows with previous versions, some say "Amended" and others still say "Posted".

Kinds: the Minutes column is `minutes`. The Media column is `video`, recorded as a link
and never downloaded. A file in the Agenda column has no kind from the page, because
clerks also put presentations, public comment and notices there. The host classifies it
by the words of its title, and as `other` when it knows none of them.

## Known gaps

- An agenda whose title lacks the word "agenda" ("Special Meeting", "Hearing - January
  22, 2026", "Special Meeting Packet") is classified as `other`.
- The Media link is called a video because the page marks that column as videos. What
  it points to was not opened.
- The "Previous Versions" page of a replaced file is not read.
- Bodies and years the city keeps outside AgendaCenter are not covered.
- Whether a table is cut short past some number of rows is not known. The longest one
  captured has ten rows.
- Whether the search includes its last day is not known: no capture has a row on it.
- Not seen yet, so each is a row problem or a structure error until someone captures
  one: a Download menu entry other than the agenda and "Previous Versions", a minutes
  link with another number than its row, a body section without a list of years.
