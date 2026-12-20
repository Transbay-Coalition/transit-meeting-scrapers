"""Read Berkeley's council archive and commission meeting accordion."""

import re
from urllib.parse import urlsplit

from emb import (Document, Meeting, StructureError, cancelled, filename,
                 html_listing, local_time, pdf_links, require, text)


COMMISSION = "Transportation and Infrastructure Commission"
COUNCIL_INDEX = ".council-meeting-results"
COMMISSION_INDEX = ".block-views-blockcontent-list-legislative-meeting"
COUNCIL_LOCATION = ".block-field-blocknodecity-council-meetingfield-location"


def location_after_label(paragraph, label):
    for heading in paragraph.find_all("strong", recursive=False):
        if heading.get_text(strip=True) != label:
            continue
        parts = []
        for sibling in heading.next_siblings:
            if sibling.name in ("br", "strong"):
                break
            part = sibling.get_text(" ", strip=True)
            if part:
                parts.append(part)
        return " ".join(" ".join(parts).split()).strip(", ")
    return ""


def council(page):
    return html_listing(
        require(page, COUNCIL_INDEX), rows="table > tbody > tr",
        parse=council_meeting, empty=".view-empty",
    )


def council_meeting(row):
    link = require(row, "td.council-meeting-name a[href]")
    date = text(row, "td.council-meeting-date time", required=True)
    # The row repeats the meeting page's document columns.
    return Meeting.from_link(link, start=local_time(date, "%m/%d/%Y - %I:%M %p"),
                             documents=council_documents(row))


def council_documents(cells):
    """Read the agenda packet, annotated agenda and media columns of a council
    index row or meeting page alike, so that both name a file the same way."""
    documents = []
    for role, key, label in (
        ("minutes", "agenda-packet", "Agenda Packet"),
        ("annotated", "annotated-agenda", "Annotated Agenda"),
    ):
        link = cells.select_one(f"td.council-meeting-{role} a[href]")
        if link:
            href = link["href"]
            name = filename(href)
            if role == "annotated" and re.search(r"\bminutes\b", name, re.I):
                key, label = "minutes", "Minutes"
            documents.append(Document(key, href, label, label, "application/pdf"))
    for link in cells.select("td.council-meeting-video a[href], td.council-meeting-audio a[href]"):
        href = link["href"]
        if urlsplit(href).path.endswith("/ViewPublisher.php"):
            continue  # Some historical rows link the general video library.
        media = link.get_text(strip=True)
        if media == "Stream":
            documents.append(Document.video("video-stream", href, "Video Stream"))
        elif media == "MP4":
            documents.append(Document.video("video-mp4", href, "Video Download (MP4)"))
        elif media == "MP3":
            documents.append(Document(
                "audio-mp3", href, "Audio Recording", "Audio Recording (MP3)", "audio/mpeg",
                external=True,
            ))
    return documents


def commission(page):
    if text(page, "h1") != COMMISSION:
        raise StructureError("Missing commission heading")
    return html_listing(
        require(page, COMMISSION_INDEX),
        rows="table.scroll > tbody > tr:not(.table-expand-row-content)",
        parse=commission_meeting, empty=".view-empty", next='a[rel="next"]',
    )


def commission_meeting(row):
    cell = require(row, "td.views-field-title")
    start = local_time(text(cell, "time", required=True), "%B %d, %Y | %I:%M %p")
    title = " ".join(list(cell.stripped_strings)[1:])
    expanded = require(row, "tr.table-expand-row-content td.table-expand-row-nested")
    location = location_after_label(require(expanded, "p"), "In-Person Location:")
    called_off = cancelled(title, location)
    return Meeting(
        key=f"commission-{start.local.date()}", title=title, start=start,
        location="" if called_off else location, cancelled=called_off,
        documents=[commission_file(a) for a in expanded.select("span.file a[href]")],
    )


def commission_file(link):
    if link.find_parent("p"):
        label = link.get_text(" ", strip=True)
        return Document.from_link(link, key=label.lower(), title=label)
    name = filename(link["href"])
    label = " ".join(part for part in link.stripped_strings
                     if not re.fullmatch(r"\([^()]+ [KMG]B\)", part)) or name
    return Document.from_link(link, key="attachment-" + name, title=label, label=label)


def detail(page):
    table = require(page, ".council-meeting-details table")
    title = text(page, ".page-intro h1", required=True)
    meeting_type = text(page, ".page-intro .label")
    date = text(page, ".field-name-field-daterange time", required=True)
    location = text(page, COUNCIL_LOCATION).removeprefix("Location:").strip()
    agenda = table.select_one("td.council-meeting-agenda a[href]")
    return Meeting(
        title=f"{title} - {meeting_type}" if meeting_type else title,
        # The detail's datetime attribute marks a local clock value as UTC.
        start=local_time(date, "%A, %B %d, %Y - %I:%M %p"),
        documents=council_documents(table),
        location=location,
        cancelled=cancelled(meeting_type),
        attachments_url=agenda["href"] if agenda else "",
    )


def attachments(page):
    title = text(page, "h1")
    if not title.startswith("City Council") or "eagenda" not in title.lower():
        raise StructureError("Missing Berkeley council eAgenda title")
    sections = ".block-field-blocknodepagefield-key-message, .block-field-blocknodepagebody"
    for link in pdf_links(page, sections):
        name = filename(link["href"])
        title = link.get_text(" ", strip=True).lstrip("- ") or name
        key, kind, item = "eagenda-" + name, "", ""
        paragraph = link.find_parent("p")
        if re.match(r"printer.friendly pdf agenda", title, re.I):
            key, kind = "agenda-pdf", "agenda"
        elif paragraph and (match := re.match(r"(\d+[A-Za-z]?)\.", paragraph.get_text(" ", strip=True))):
            item = match[1].zfill(2)
            if paragraph.find("a", href=True) is link:
                key = f"item-{item}"
                kind = "prior_minutes" if title.lower().startswith("minutes for ") else "staff_report"
            elif "agenda material" in title.lower():
                kind = "other"
        yield Document.from_link(link, key=key, title=title, label=title,
                                 content_type="application/pdf", kind=kind, item=item)
