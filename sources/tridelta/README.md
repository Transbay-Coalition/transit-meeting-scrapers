# Tri Delta Transit

The Eastern Contra Costa Transit Authority publishes its Board of Directors
[meetings and agendas](https://www.trideltatransit.com/about/board-meetings-agendas/).
The source lists the four incorporated cities in its service area. The county
also has board seats, but a county-wide setting would include cities outside
the district.

## Replay

Run `make verify SOURCE=tridelta`. The [parser](../../scrapers/tridelta/)
uses the dates printed on the links. The [fixture](fixtures/board.html) keeps
all 30 PDF rows in order from the December 19, 2026 capture. It omits board
biographies, scripts, forms and navigation. No PDF was fetched.

The rows cover 18 dates. One link labeled February 28, 2024 points to
`2024_03_27_Board_Packet-1.pdf`. The replay expects a problem for that row
and checks that February still has its own agenda.

## Coverage limits

This source covers Board of Directors dates, agendas and packets on the
first Board Packets page. Those rows link to files directly. They supply
no start time, location, cancellation status or separate minutes. A date
without a time stays date-only. The default scheduled status does not
confirm that the board met.

The Board Meeting Schedule tab said “No Meetings Found!” for both
[upcoming](https://www.trideltatransit.com/about/board-meetings-agendas/)
and [past](https://www.trideltatransit.com/about/board-meetings-agendas/?status=past)
meetings when captured. The past view repeated the same 30 file rows, so
it is omitted from the source. This leaves gaps for meetings without a
published file, older archive pages and material loaded by the interactive
calendar. A saved nonempty schedule would help extend coverage.
