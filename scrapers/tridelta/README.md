# Tri Delta Transit

The [board page](https://www.trideltatransit.com/about/board-meetings-agendas/)
includes a Board Packets tab in the initial HTML. Each list item links a PDF
directly. The link text gives the date and says Agenda or Packet. The category
beside it can be misleading. For example, the April 22, 2026 agenda is filed
under Board Materials.

## Identity and document ownership

Each file gives one inline row. The host joins rows with the same
`board-YYYY-MM-DD` key, even when files for another meeting appear in
between. Two board meetings on the same day would merge. There is no
meeting ID or time on a file row.

The keys `agenda` and `packet` distinguish two agenda documents and stay
stable when a clerk replaces a PDF. The upload directory can be months
earlier than the meeting. When the filename itself gives a different date
from the label, report the row and keep other files for that day.

## Scope

This is a single-page view of published board files. The archive pager
uses a JavaScript form submission. The first page mixes years and the
files are out of meeting order, so a date on one row cannot tell us when
to stop paging. The scraper reads only the initial HTML. It makes no
search submissions or per-meeting requests.

A missing list, an empty list without a known empty state or a list with
no readable files is a structure error. A new label format, a missing
link or a date disagreement on one row is a reported problem. This also
applies to malformed rows outside the requested window.
