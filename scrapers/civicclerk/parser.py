"""Public CivicClerk events and published files, shared across tenants.

Params: `tenant` is the subdomain of the city's CivicClerk portal, and
`categories` are the event category IDs of the bodies to keep.

A listing row carries every field the event's own page has, so each row is
returned inline and names that page with `page`. `detail` reads the page;
the host uses it to check that the row shows all of it.
"""

import emb
from emb import (Document, Meeting, StructureError, cancelled, cursor_listing,
                 field, local_iso, positive_id)


def listing(page):
    return cursor_listing(
        field(page, "items", list), event,
        more=field(page, "hasMore", bool), cursor=lambda row: row["id"],
    )


def event_id(row):
    category = positive_id(row, "categoryId")
    if category not in emb.params["categories"]:
        raise StructureError(f"Unexpected CivicClerk category {category}")
    return positive_id(row)


def event(row):
    # A listing row's files have no streamUrl; the event page builds it from
    # the fileId this way.
    return meeting(
        row,
        lambda file: f"/v1/Meetings/GetMeetingFileStream(fileId={positive_id(file, 'fileId')},plainText=false)",
        body=field(row, "categoryName"),
        page=f"/v1/Events/{positive_id(row)}",
    )


def detail(page):
    return meeting(page, lambda file: field(file, "streamUrl"))


def meeting(record, file_url, **row):
    meeting_id = event_id(record)
    title = field(record, "eventName")
    documents = [
        Document(
            key=str(positive_id(file, "fileId")),
            href=file_url(file),
            label=field(file, "type"),
            title=field(file, "name"),
        )
        for file in field(record, "publishedFiles", list)
    ]
    public_url = f"https://{emb.params['tenant']}.portal.civicclerk.com/event/{meeting_id}"
    if field(record, "hasMedia", bool):
        playback_url = record.get("externalMediaUrl") or f"{public_url}/media"
        documents.append(Document.video(key="video", href=playback_url))

    return Meeting(
        key=f"/v1/Events/{meeting_id}",
        title=title,
        start=event_start(record),
        documents=documents,
        location=location(record.get("eventLocation")),
        cancelled=cancelled(title),
        source_url=f"{public_url}/overview",
        **row,
    )


def event_start(row):
    # The CivicClerk portal displays the published clock time despite the Z.
    return local_iso(field(row, "startDateTime").removesuffix("Z"))


def location(address):
    if address is None:
        return ""
    if not isinstance(address, dict):
        raise StructureError("Expected CivicClerk eventLocation to be an object")
    region = " ".join(part for part in (address.get("state"), address.get("zipCode")) if part)
    parts = (address.get("address1"), address.get("address2"), address.get("city"), region)
    return ", ".join(part for part in parts if part)
