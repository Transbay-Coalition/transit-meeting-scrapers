# Saratoga

The City of Saratoga's website is a CivicPlus site, and its [Agenda Center](https://www.saratoga.ca.us/AgendaCenter) holds the agendas and minutes of the City Council and the city's commissions and committees. The source uses the [agendacenter scraper](../../scrapers/agendacenter/README.md) and covers every body the Agenda Center lists. The search form names eleven: City Council, Disaster Council, Finance Advisory Committee, Heritage Preservation Commission, Library & Public Art Commission, Parks and Recreation Commission, PEBTAC (Trails Advisory Committee), Planning Commission, Public Art Commission, Traffic Safety Commission and Youth Commission.

`www.saratoga.ca.us` answers without a redirect. Its `robots.txt` asks every agent for a crawl delay of 10 seconds. It disallows `/Search`, the site search, and nothing under `/AgendaCenter`.

## Fixtures

The window is December 10, 2026 to January 31, 2027. It crosses New Year, so the replay asks once for each year, as the host does; [inventory.yaml](inventory.yaml) records both requests, made on December 18, 2026. Capture retrieved HTML only.

- `search-2026-12.html`: December 10 to 31, 2026. Three rows of three bodies, so three meetings. One is a notice of cancellation, and one links earlier versions of a replaced agenda.
- `search-2027-01.html`: January 1 to 31, 2027. No body had posted a January agenda, so it says "No results found".

The files are trimmed. They keep the "Back to all agendas" link, the results paragraph and each body's section with its heading, list of years and table. Scripts, styles, navigation, the search form, the page's introduction, the footer, contact details and HTML comments were removed.

The other files in `fixtures/` are copies of an earlier capture, November 17, 2026 to January 7, 2027, with one part broken by hand, listed under `reject` in [fixtures.yaml](fixtures.yaml). The parser must refuse each. The scraper's [testdata](../../scrapers/agendacenter/testdata) holds Saratoga's search for June 1 to 2, 2030, which finds nothing.

Run `make verify SOURCE=saratoga` from the repository root.

## Known gaps

- Meetings have a date and no start time: the page gives none.
- No body in the capture has two rows on one day, so the joining of same-day rows is tested with San Bruno's pages.
- No body had posted a January agenda, so neither capture has a body with rows in both years.
- The Agenda Center's introduction says older records are in a separate archive at `lfonline.saratoga.ca.us` and that videos are on other pages of the site. Neither is covered.
- See the [scraper's README](../../scrapers/agendacenter/README.md) for what the parser does not return.
