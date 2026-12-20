# Fairfax

The Town of Fairfax's site runs on ProudCity. Three pages list its meetings, and each links
to one page per meeting:

- [Public Meetings](https://townoffairfaxca.gov/departments/meetings-agendas/) (`upcoming`)
  lists the next eight meetings of every body, soonest first, with no pager. It stops at
  eight: the Town Council page lists council meetings published past the eighth row that this
  page leaves out.
- [Town Council](https://townoffairfaxca.gov/agendas-town-council/) and
  [Planning Commission](https://townoffairfaxca.gov/planning-commission-meetings/)
  (`archives`) each hold several lists: the body's coming meetings, then one list per year,
  newest year first. None has a pager. The commission's page goes back to 2019, and its
  list for 2027 is empty.

`/meetings/` is a list of calendar events, not meetings, and the parser refuses it. Download
links on [a meeting page](https://townoffairfaxca.gov/meetings/planning-commission-meeting-december-17-2026/)
show the storage folder `fairfaxca`.

The site's `robots.txt` asks for a one-second crawl delay and does not disallow these pages.
It disallows `/*?pager=` and `/*?s=`, which the source does not use.

## Bodies covered

The Town Council and the Planning Commission, past and coming. Each other body is covered
only while one of its meetings is among the eight on the Public Meetings page: a meeting
found there and later changed, such as minutes added after it is held, is not read again
once it leaves that list. Those bodies are BPAC (bicycle and pedestrian committee), the
Climate Action Committee, the Open Space Committee, Parks & Recreation and the Tree
Committee. Each has its own page, linked from Public Meetings, which was not captured, so
its markup is unknown. Adding one costs one more listing request on every pass.

## Fixtures

The fixture tool captured the Town Council and Planning Commission pages on December 17,
2026, and the other pages, including `/meetings/`, earlier the same day. [inventory.yaml](inventory.yaml) records the requests. Capture
retrieved HTML only.

The files in `fixtures/` are trimmed. They keep the page's `<body>` classes and the markup
the parser reads: every meeting list with all its rows, and the meeting's heading, date,
tabs and file link. Scripts, styles, navigation, the footer and contact details were
removed, and so were the labels linking a meeting's tabs beside each table row of
`council-1.html` and `planning-1.html`. Those rows give no `stamp`; `upcoming-1.html` keeps
its labels. On the commission meeting
page the agenda item that names a private applicant was removed.

- `council-1.html`: 12 coming council meetings in a table, then 21 in the 2026 list and 24 in
  the 2025 list.
- `planning-1.html`: one coming meeting in the entry layout, an empty list for 2027, then
  tables for 2026 back to 2019.
- `upcoming-1.html`: the eight meetings of the Public Meetings page in a table.
- `meeting-planning-commission-december-17-2026.html`: an agenda packet and a typed agenda,
  which gives no document.
- `meeting-town-council-january-20-2027.html`: a meeting with no files yet.

The other files are listed under `reject` in [fixtures.yaml](fixtures.yaml), and the parser
must refuse each. `event-list.html` is the trimmed `/meetings/` page. `list-without-rows.html`
is the council page with the rows of its 2025 list removed. `lists-with-pager.html` is the
commission page with a pager added under its 2026 list.

Run `make verify SOURCE=fairfax` from the repository root.

## Known gaps

- The host derives the body from the title and keeps a "Meeting" that comes before the
  colon, so one body appears under several names: "Town Council Meeting", "Town Council",
  "Special Town Council Meeting" and "Special Town Council Meeting in Closed Session"; and
  "Planning Commission Meeting" and "Planning Commission".
- If more than eight meetings fall between today and the end of the scrape window, the
  Public Meetings page misses the later ones of bodies not covered above.
- A listing's day comes from the title. One title in the commission's 2023 list says
  November 29, 2024.
- See the [scraper's README](../../scrapers/proudcity/README.md) for what the parser does not
  return.
