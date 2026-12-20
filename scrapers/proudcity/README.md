# ProudCity

ProudCity is a WordPress service for city websites. A city on it publishes each meeting as
its own page and shows lists of those pages wherever an editor places a meeting list.

## Recognising a ProudCity site

- The footer says "Powered by ProudCity".
- The page source loads `wp-content/themes/wp-proud-theme`, and `<body>` has the class
  `proudcity-theme`.
- A meeting's address is `/meetings/<slug>/`.
- Uploaded files are at `https://storage.googleapis.com/proudcity/<storage>/<year>/<month>/`.

## The pages

**A meeting list** is the element with class `widget_proud_meeting_teaser_list`. An editor
picks one of two layouts:

- a table, one row per meeting: the linked title, an optional time, then labels for the
  agenda, packet, minutes and video. It has no date column, so the parser reads the day
  from the title, which clerks write as `City Council: November 16, 2026`. Each label
  links a tab of the meeting page (`#tab-agenda-packet`) and appears once that tab has
  content. The parser returns the sorted tab names as the row's `stamp`
  (`agenda,agenda-packet,video`), so the stamp changes when the meeting page gains a tab.
  A label that links anything other than a tab, such as a file, is returned as a row
  document keyed by the label's text, and is not in the stamp. Like a tab's file, it is
  downloaded only from the site or its own `storage` folder, and is `external` otherwise.
- a stack of entries, each with the linked title, a date box, a time and a location. It
  prints no labels.

The parser returns the time a row prints, and the day alone where it prints none.

A list with no meetings says "Sorry no content could be found.".

A long list has a pager under it. Its "Next" link ends in `?tlpage=<n>`, counting from 1.

A page may hold several lists, each in its own layout: a body's page with its coming
meetings and one list per year, for example. The parser reads every list on the page, in
page order. Each list must show rows or the empty message, so one list whose markup
changed is a structure error and not an empty list.

**A meeting page** has the title, a date box, a start time, a location and a row of tabs:
Agenda, Agenda Packet, Minutes, Video and Contact Information. Only the tabs with content
are printed. A file tab holds one uploaded file behind a Download button, and may hold
text the clerk typed. The video tab holds an embedded player.

A site can also list events (class `widget_proud_event_teaser_list`, addresses under
`/event/`). Those are calendar entries without files. The parser refuses such a list.

## Params

| Param | Meaning |
| --- | --- |
| `host` | the site's hostname, as it answers without a redirect |
| `upcoming` | the path of the page that lists coming meetings, without a leading or trailing slash: `upcoming-public-meetings`, `government/meetings` |
| `archives` | the paths of the pages that list past meetings. One page, or one per body |
| `storage` | the site's folder in the shared file bucket: the path segment after `/proudcity/` in a file's address |

A city that keeps one list of past meetings per body names each of them:

```yaml
with:
  host: example.gov
  upcoming: government/meetings
  archives: [town-council/past-meetings, planning-commission/past-meetings]
  storage: example
```

The host requests the first page of every list on every pass, and a source has at most
`catalog.MaxListings` lists; see "Repeated listings" in the
[contract](../../docs/contract.md#scraperyaml).

## Adding a city

1. Request `https://<host>/robots.txt` once and check that it allows the pages below.
2. Find the list pages. Open each with `?tlpage=1` added and confirm the meeting list is
   there. An event list will not work. `scraper capture -n` prints the address it would
   request, and `capture` does not follow a redirect: name the path the site answers on.
3. Open one meeting page and copy `storage` from a Download link.
4. Write `sources/<id>/source.yaml`; see [sources/sanrafael](../../sources/sanrafael/source.yaml).
5. Capture the first page of each list and one or two meeting pages, trim them, and write
   `fixtures.yaml`. Check a start time against the city's published schedule.

## Tests

`main_test.go` runs the parsers on the pages under `testdata/` with `emb.NewPage` and
`emb.Call`. The San Rafael fixtures cover the rest through `scraper verify`.

## Identity

A meeting is identified by the address of its own page. An edit to the page's title, time
or files leaves the address alone, so it stays the same meeting. A page the clerk
publishes under a new address, for example a revised agenda entered as a new meeting, is
a new meeting.

A document is identified by its tab: `agenda`, `agenda-packet`, `minutes` or `video`. A
file's address ends in eight characters that look generated per upload, so a replaced
file is expected to get a new address. Keyed by tab, it arrives as a new version of
`agenda` and not as a second document.

## Known gaps

- Links inside the typed agenda text (staff reports, correspondence, earlier minutes) are
  not returned. Only the file behind a tab's Download button is.
- An agenda that is only typed text gives no document.
- A label shows that a tab has content, not that it holds a file: a typed agenda labels
  its tab and gives no document. A file replaced within a tab leaves the labels, and so
  the stamp, unchanged.
- A table row whose title has no date is undated until its page is read.
- The table layout's day comes from the title and the entry layout's from the date box.
  A meeting held today is on the upcoming list and an archive. If a clerk changes its
  date and leaves the old one in the title, the two rows disagree, and the host drops the
  meeting for that day and reports it.
- The governing body is the part of the title before the date. Titles that word one
  body two ways ("Zoning Administrator", "Zoning Administrator Hearing") give two bodies.
- A title that says "moved to" another day is not treated as cancelled.
- The street address under the location is not returned.
- `upcoming` names one page. A city with one list of coming meetings per body cannot be
  configured yet.
- Which list `?tlpage=` pages on a page of several lists is not known, so a pager on such
  a page is a structure error.
- `host` accepts `.gov` names only.
- Not seen yet, so each is a structure error until someone captures one: the pager on its
  last page if it differs from the disabled first-page "Previous", a tab other than the
  five above, a tab with two files.
- A time that does not read as `7:00 pm` gives the day alone; the meeting page supplies
  the time.
