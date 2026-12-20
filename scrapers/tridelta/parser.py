"""Read the dated PDFs in Tri Delta Transit's Board Packets tab."""

import re

from emb import Document, Meeting, StructureError, filename, html_listing, local_time


# Both "December_9_2026_Board_PACKET" and "April 23 2025 – Board Agenda"
# occur on the same page. The upload directory can predate the meeting.
BOARD_FILE = re.compile(
    r"(?P<day>[a-z]+ \d{1,2} \d{4}) board (?P<role>agenda|packet)", re.I
)


def listing(page):
    return html_listing(page, rows=".agenda_content .rp_content > ul > li", parse=board_file)


def board_file(row):
    links = row.select("a[href]")
    if len(links) != 1:
        raise StructureError("Expected one board file per row")
    link = links[0]
    label = link.get_text(" ", strip=True)
    normalized = re.sub(r"[\s_,–—-]+", " ", label)
    match = BOARD_FILE.fullmatch(normalized)
    if not match:
        raise StructureError(f"Unrecognized board file title {label!r}")
    day = local_time(match["day"], "%B %d %Y").local
    check_file_date(link["href"], day)
    role = match["role"].lower()
    # The host joins separate rows on the same day, including nonadjacent
    # files. Keep packet and agenda distinct even when both are agendas.
    return Meeting(
        key=f"board-{day}",
        title="Board Meeting",
        body="Board of Directors",
        start=day.isoformat(),
        source_url="/about/board-meetings-agendas/",
        documents=[Document.from_link(link, key=role, kind="agenda")],
    )


def check_file_date(href, day):
    """A February packet on the site links to a file named for March."""
    try:
        name = filename(href)
    except ValueError as error:
        raise StructureError(f"Invalid board file URL for {day}") from error
    if not name.lower().endswith(".pdf"):
        raise StructureError(f"Expected a board PDF for {day}")
    date_text = re.sub(r"[_-]+", " ", name)
    if match := re.match(r"\d{4} \d{1,2} \d{1,2}\b", date_text):
        file_day = local_time(match[0], "%Y %m %d").local
    elif match := re.match(r"[a-zA-Z]+ \d{1,2} \d{4}\b", date_text):
        file_day = local_time(match[0], "%B %d %Y").local
    else:
        return
    if day != file_day:
        raise StructureError(f"Board label says {day} but PDF filename says {file_day}")
