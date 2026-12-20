# Agency and connector coverage

Search this page for an agency, a board or a publishing platform before starting a
connector. It includes sources configured outside this repository. For example,
Caltrain has no source directory here, but the transit meeting scraper has a
Hyland connector for its board and committee meetings.

[Agencies](#agencies) · [Connectors available here](#connectors-available-here) · [Other built-in connectors](#other-built-in-connectors)

## Agencies

Each row is one source. A linked ID opens its files in this repository. The last
column shows where the source is configured as of December 2026.

- **Here** means there is a source in this repository.
- **Host** means the transit meeting scraper has a built-in connector configured
  for that source in production.
- **Both** means this repository and the host each have an implementation.
- **Example** means the host includes a connector and example configuration for
  that agency, but the agency is absent from the production configuration.

This is a configuration inventory. It does not track live runs or guarantee that
every committee or document is covered. If a listed agency is missing a body,
mention the specific gap in an [issue](https://github.com/Transbay-Coalition/transit-meeting-scrapers/issues).

| Agency | Source ID | Connector | Meetings covered | Where |
| --- | --- | --- | --- | --- |
| AC Transit | `actransit` | `legistar` | Board and committees | Host |
| Alameda County Transportation Commission (Alameda CTC) | `alamedactc` | `alamedactc` | Commission and committees | Host |
| BART | `bart` | `legistar` | Board, committees and task forces | Host |
| Berkeley | [`berkeley`](../sources/berkeley/) | `berkeley` | City Council and Transportation and Infrastructure Commission | Here |
| Caltrain | `caltrain` | `hyland` | Joint Powers Board (JPB) and committees | Host |
| Contra Costa Transportation Authority (CCTA) | `ccta` | `primegov` | Authority Board, Administration and Projects Committee, Planning Committee | Host |
| Cupertino | [`cupertino`](../sources/cupertino/) | `legistar` | All bodies returned by the city's Legistar API | Here |
| Daly City | [`dalycity`](../sources/dalycity/) | `civicclerk` | City Council | Here |
| El Cerrito | [`elcerrito`](../sources/elcerrito/) | `civicclerk` | City Council and Municipal Services Corporation | Here |
| Fairfax | [`fairfax`](../sources/fairfax/) | `proudcity` | Upcoming meetings plus Town Council and Planning Commission archives | Here |
| Golden Gate Transit | `goldengate` | `goldengate` | Board and committees | Host |
| Marin Transit | `marintransit` | `viewpublisher` | Board of Directors | Host |
| Metropolitan Transportation Commission (MTC) | `mtc` | `legistar` | MTC, ABAG, BATA, BAIFA and joint committees | Host |
| SamTrans (San Mateo County Transit District) | [`samtrans`](../sources/samtrans/) | `hyland` | Board of Directors | Both |
| San Bruno | [`sanbruno`](../sources/sanbruno/) | `agendacenter` | All bodies listed in Agenda Center | Here |
| San Francisco Bay Area Water Emergency Transportation Authority (WETA / San Francisco Bay Ferry) | `weta` | `weta` | Board of Directors | Example |
| San Francisco County Transportation Authority (SFCTA) | `sfcta` | `sfcta` | Board, advisory committee and other SFCTA bodies | Example |
| San Francisco Municipal Transportation Agency (SFMTA) | [`sfmta`](../sources/sfmta/) | `sfmta` | Board of Directors and Citizens' Advisory Council | Both |
| San Rafael | [`sanrafael`](../sources/sanrafael/) | `proudcity` | All boards on the upcoming and archive lists | Here |
| Santa Clara VTA | `vta` | `iqm2` | Board and committees | Host |
| Saratoga | [`saratoga`](../sources/saratoga/) | `agendacenter` | All bodies listed in Agenda Center | Here |
| Solano Transportation Authority (STA) | `sta` | `sta` | Board, Intercity Transit Consortium and committees | Host |
| Sonoma County Transportation Authority (SCTA) | `scta` | `scta` | Joint SCTA/RCPA board and committees | Host |
| Sonoma-Marin Area Rail Transit (SMART) | `smart` | `viewpublisher` | Board of Directors | Host |
| Transbay Joint Powers Authority (TJPA) | `tjpa` | `tjpa` | Board, committees and community meetings | Host |
| Treasure Island Mobility Management Agency (TIMMA) | `timma` | `sfcta` | Board and committee on the shared SFCTA calendar | Example |
| Tri Delta Transit (Eastern Contra Costa Transit Authority) | [`tridelta`](../sources/tridelta/) | `tridelta` | Board of Directors dates with agendas or packets on the first Board Packets page | Here |
| West Contra Costa Transportation Commission (WCCTC) | `wcctc` | `townsquare` | Board and Technical Advisory Committee | Host |

## Connectors available here

These are the values you can use for `scraper` in [a new source](../README.md#add-a-source).
Check the connector's settings and example before deciding whether it fits.
Use the site-specific parsers as examples when writing new code.

| Site or platform | Connector | Implementation | Example |
| --- | --- | --- | --- |
| CivicPlus site with an `/AgendaCenter` page | [`agendacenter`](../scrapers/agendacenter/) | Page parser, Go | [San Bruno](../sources/sanbruno/source.yaml) |
| Berkeley council and commission pages | [`berkeley`](../scrapers/berkeley/) | Site-specific page parser, Python | [Berkeley](../sources/berkeley/source.yaml) |
| CivicClerk portal at `<tenant>.portal.civicclerk.com` | [`civicclerk`](../scrapers/civicclerk/) | Page parser, Python | [Daly City](../sources/dalycity/source.yaml) |
| Hyland OnBase Agenda Online at `smctd.hylandcloud.com` | [`hyland`](../scrapers/hyland/) | Directed scraper, Go | [SamTrans](../sources/samtrans/source.yaml) |
| Granicus Legistar calendar at `<client>.legistar.com` | [`legistar`](../host/native/legistar.yaml) | Native connector, settings only | [Cupertino](../sources/cupertino/source.yaml) |
| ProudCity meeting lists and individual meeting pages | [`proudcity`](../scrapers/proudcity/) | Page parser, Go | [San Rafael](../sources/sanrafael/source.yaml) |
| SFMTA calendar | [`sfmta`](../scrapers/sfmta/) | Site-specific page parser, Python | [SFMTA](../sources/sfmta/source.yaml) |
| Tri Delta Transit board files | [`tridelta`](../scrapers/tridelta/) | Site-specific page parser, Python | [Tri Delta Transit](../sources/tridelta/source.yaml) |

The host also has built-in implementations of `hyland` and `sfmta`. For
`legistar`, the implementation lives entirely in the host. This repository
provides the settings schema and can validate a source like Cupertino.

## Other built-in connectors

These implementations run in the transit meeting scraper. They have no source
schema here. If your agency uses one of these platforms,
[coordinate with a maintainer](../CONTRIBUTING.md#coordinate-a-new-connector)
before writing a second implementation.

| Platform or site | Connector | Agencies |
| --- | --- | --- |
| Granicus IQM2 / MinuteTraq | `iqm2` | Santa Clara VTA |
| Granicus ViewPublisher RSS and meeting pages | `viewpublisher` | SMART, Marin Transit |
| Granicus ViewPublisher HTML listing | `alamedactc` | Alameda CTC |
| PrimeGov | `primegov` | CCTA |
| TownSquare by MIG | `townsquare` | WCCTC |
| Golden Gate meeting pages | `goldengate` | Golden Gate Transit |
| SFCTA events calendar | `sfcta` | SFCTA, TIMMA |
| Solano meeting calendar | `sta` | STA |
| The Events Calendar and Sonoma meeting pages | `scta` | SCTA |
| Transbay meeting pages | `tjpa` | TJPA |
| San Francisco Bay Ferry meeting pages | `weta` | WETA |

Maintainers update this index separately after source or connector changes merge.
Cross-check [sources](../sources/), [scrapers](../scrapers/), [native settings](../host/native/)
and the host's agency configuration when refreshing it.
