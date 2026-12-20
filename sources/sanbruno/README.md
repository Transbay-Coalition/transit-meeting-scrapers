# San Bruno

The City of San Bruno's website is a CivicPlus site, and its [Agenda Center](https://www.sanbruno.ca.gov/AgendaCenter) holds the agendas and minutes of the City Council and the city's commissions, committees and boards. The source uses the [agendacenter scraper](../../scrapers/agendacenter/README.md) and covers every body the Agenda Center lists. The search form names nineteen.

`www.sanbruno.ca.gov` answers without a redirect. Its `robots.txt` asks every agent for a crawl delay of 10 seconds. It disallows `/Search`, the site search, and nothing under `/AgendaCenter`.

The clerk uploads more than agendas: the council's days also have rows for presentations and for public comment. The council's table has a Media column, whose links go to `sanbruno.primegov.com`. They are recorded as links and never downloaded.

## Fixtures

The window is December 10, 2026 to January 31, 2027. It crosses New Year, so the replay asks once for each year, as the host does; [inventory.yaml](inventory.yaml) records both requests, made on December 18, 2026. Capture retrieved HTML only.

- `search-2026-12.html`: December 10 to 31, 2026. Five rows of four bodies, which make four meetings. Two are notices of cancellation alone. The Senior Advisory Board's day has a special meeting's agenda beside a regular meeting marked cancelled, so it stays scheduled.
- `search-2027-01.html`: January 1 to 31, 2027. No body had posted a January agenda, so it says "No results found".

The files are trimmed. They keep the "Back to all agendas" link, the results paragraph and each body's section with its heading, list of years and table. Scripts, styles, navigation, the search form, the footer, contact details and HTML comments were removed.

Two earlier captures are in the scraper's [testdata](../../scrapers/agendacenter/testdata): `two-years.html`, December 1, 2025 to January 31, 2026, a search across New Year whose earlier year is hidden behind buttons, and `same-day-meetings.html`, where the council held special meetings at 6:00 pm and 7:00 pm on November 17, 2026. The other files in `fixtures/` are copies of `two-years.html`, cut down to the City Council and the Planning Commission, with one part broken by hand. They are listed under `reject` in [fixtures.yaml](fixtures.yaml). The parser must refuse each.

Run `make verify SOURCE=sanbruno` from the repository root.

## Known gaps

- Meetings have a date and no start time. A special and a regular meeting of one body on one day are one meeting; the scraper's tests pin the council's January 27, 2026.
- The Media links were not opened. They are recorded as videos because the column is the platform's video column. Their address reads like a page for a meeting's compiled documents.
- A special and a regular meeting of one day can share one Media link, as on January 27, 2026. It is then recorded twice, once for each row.
- No row in the current captures has minutes or a Media link; the scraper's tests cover both.
- See the [scraper's README](../../scrapers/agendacenter/README.md) for what the parser does not return.
