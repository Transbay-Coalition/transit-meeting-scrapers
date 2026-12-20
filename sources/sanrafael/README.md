# San Rafael

The city's site runs on ProudCity. [Upcoming public meetings](https://sanrafael.gov/upcoming-public-meetings/) lists meetings from the current day onward, and the [public meeting archive](https://sanrafael.gov/public-meeting-archive/) lists past meetings of every board, newest first, 100 to a page. Both link to one page per meeting. Download links on [a meeting page](https://sanrafael.gov/meetings/city-council-november-16-2026/) show the storage folder `sanrafael`.

`www.sanrafael.gov` redirects to `sanrafael.gov`, so the source uses the name without `www`. The site's `robots.txt` asks for a one-second crawl delay and does not disallow these pages.

The source covers every board on the two lists, not only the City Council. The captured council meeting starts at 6:00 pm, and the agenda typed on its page says "Monday, November 16, 2026 at 6:00 P.M.".

## Fixtures

The fixture tool captured three pages on December 17, 2026: the first page of each list and the City Council meeting of November 16, 2026. [inventory.yaml](inventory.yaml) records the requests. Capture retrieved HTML only.

The files in `fixtures/` are trimmed. They keep the page's `<body>` classes and the markup the parser reads: the meeting list with all its rows and its pager, and the meeting's heading, date, tabs and file links. Scripts, styles, navigation, the footer, sharing buttons and contact details were removed, and so was most of the agenda text on the meeting page.

- `archive-1.html`: 100 meetings from June 16 to December 17, 2026, in the table layout, with a next page.
- `upcoming-1.html`: three meetings in the entry layout. Two of them, held on the day of the capture, are also on the archive.
- `meeting-city-council-november-16-2026.html`: an agenda, a packet, minutes and a video. The links to earlier minutes and a staff report inside its agenda text are deliberately not returned.

The other files are copies of those pages with one part broken by hand, listed under `reject` in [fixtures.yaml](fixtures.yaml). The parser must refuse each.

Run `make verify SOURCE=sanrafael` from the repository root.

## Known gaps

- Only the first archive page was captured, so the replay stops after the first page of each list.
- No cancelled meeting's page was captured. Cancellation is read from the word in the page title, as in "(cancelled)".
- A meeting the clerk moves keeps its page, titled "(moved to ...)". It is reported as scheduled on the original day unless the page's own date box was changed; no such page was captured.
- See the [scraper's README](../../scrapers/proudcity/README.md) for what the parser does not return.
