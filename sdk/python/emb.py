"""Page-local helpers for HTML and JSON scrapers."""

import dataclasses
import re
from dataclasses import asdict, dataclass
from datetime import date, datetime
from pathlib import PurePosixPath
from urllib.parse import unquote, urlsplit


# The source's `with` values from source.yaml, set by the runner before the
# parser module is loaded. Read it as `emb.params`, not `from emb import params`,
# so that a later request's values are the ones seen.
params = {}


class StructureError(Exception):
    """The expected page structure is missing. An empty result would lose data."""


def require(parent, selector):
    element = parent.select_one(selector)
    if element is None:
        raise StructureError(f"Missing {selector}")
    return element


def text(parent, selector, *, required=False):
    element = parent.select_one(selector)
    value = element.get_text(" ", strip=True) if element else ""
    if required and not value:
        raise StructureError(f"Missing text in {selector}")
    return value


def field(record, key, expected_type=str):
    """Require a JSON value of the given type. Strings must have content."""
    value = record.get(key) if isinstance(record, dict) else None
    if type(value) is not expected_type or (isinstance(value, str) and not value.strip()):
        raise StructureError(f"Expected {key} to be {expected_type.__name__}")
    return value.strip() if isinstance(value, str) else value


def positive_id(record, key="id"):
    value = field(record, key, int)
    if value <= 0:
        raise StructureError(f"Expected a positive {key}")
    return value


def cancelled(*labels):
    """Whether any label holds the word cancelled, canceled, cancellation or
    cancelation, in any case."""
    return any(re.search(r"\bcancell?(ed|ation)\b", label, re.I | re.A) for label in labels)


@dataclass(frozen=True)
class Start:
    local: date | None
    label: str


def local_time(label, pattern):
    """Parse a printed local time while preserving its display text."""
    value = " ".join(label.split())
    if pattern.endswith(" %p"):
        value = re.sub(r"\s*([ap]m)$", r" \1", value, flags=re.I)
    try:
        local = datetime.strptime(value, pattern)
    except ValueError as error:
        raise StructureError(f"Expected {pattern!r}, got {label!r}") from error
    if local.tzinfo is not None:
        raise StructureError(f"Expected a local wall time, got {label!r}")
    # strptime supplies midnight when no clock was present.
    if not re.search(r"%[HIcX]", pattern):
        return Start(local.date(), label)
    return Start(local, label)


def local_iso(value):
    """Require an ISO wall time. The connector decides how to treat offsets."""
    try:
        local = datetime.fromisoformat(value)
    except ValueError as error:
        raise StructureError(f"Invalid local timestamp {value!r}") from error
    if "T" not in value or local.tzinfo is not None:
        raise StructureError(f"Expected a local date and time, got {value!r}")
    return Start(local, f"{local:%A, %B} {local.day}, {local:%Y} at "
                        f"{local.hour % 12 or 12}:{local:%M %p}")


def filename(href):
    return unquote(PurePosixPath(urlsplit(href).path).name)


@dataclass
class Document:
    key: str
    href: str
    label: str = ""
    title: str = ""
    content_type: str = ""
    external: bool = False
    kind: str = ""
    item: str = ""
    change_token: str = ""

    @classmethod
    def video(cls, key, href, title="Video"):
        return cls(key, href, title, title, external=True, kind="video")

    @classmethod
    def from_link(cls, link, *, key, label=None, title=None, content_type=None, **options):
        return cls(
            key=key,
            href=link["href"],
            label=link.get_text(" ", strip=True) if label is None else label,
            title=link.get("title", "").strip() if title is None else title,
            content_type=(link.get("type", "").split(";", 1)[0].strip()
                          if content_type is None else content_type),
            **options,
        )


def document_links(parent, *, href, key=1, expected_if=None):
    """Extract downloads keyed by a capture group in their URL."""
    pattern = re.compile(href)
    docs = []
    for link in parent.select("a[href]"):
        match = pattern.search(link["href"])
        if match:
            docs.append(Document.from_link(link, key=match[key]))
    if not docs and expected_if and parent.select_one(expected_if):
        raise StructureError(f"Found {expected_if} but no links matching {href}")
    return docs


def pdf_links(page, sections):
    """Yield each PDF link once, in source order, within required sections."""
    containers = page.select(sections)
    if not containers:
        raise StructureError(f"Missing {sections}")
    seen = set()
    for container in containers:
        for link in container.select("a[href]"):
            href = link["href"]
            if href not in seen and filename(href).lower().endswith(".pdf"):
                seen.add(href)
                yield link


@dataclass(kw_only=True)
class Meeting:
    title: str = ""
    start: Start | str = ""
    body: str = ""
    detail: str = ""
    key: str = ""
    documents: list[Document] | None = None
    location: str = ""
    cancelled: bool = False
    source_url: str = ""
    attachments_url: str = ""
    # Text the listing row prints that changes when the meeting's page
    # changes, such as a posted date or the set of document tabs. Rows only.
    stamp: str = ""
    # On a row with no detail link: a same-origin link to the meeting's own
    # page, claiming the page shows nothing the row lacks. The host checks it.
    page: str = ""
    # On a complete row whose meeting has no page of its own.
    no_meeting_page: bool = False

    @classmethod
    def from_link(cls, link, **options):
        return cls(detail=link["href"], title=link.get_text(" ", strip=True), **options)


@dataclass
class Problem:
    """A listing row that could not be parsed. `row` counts from 1 among the page's rows."""
    row: int
    detail: str


@dataclass
class Listing:
    meetings: list[Meeting]
    has_next: bool = False
    next_cursor: str = ""
    skipped: int = 0
    problems: list[Problem] = dataclasses.field(default_factory=list)


def _add_row(listing, n, row, parse, include):
    """File one row's outcome: kept, skipped, or a problem that keeps the other rows."""
    try:
        if include is not None and not include(row):
            listing.skipped += 1
            return
        meeting = parse(row)
        if not isinstance(meeting, Meeting):
            raise StructureError("Expected a Meeting")
        encode(meeting, listing=True)
    except StructureError as error:
        listing.problems.append(Problem(n, str(error).strip() or "structure error"))
        return
    listing.meetings.append(meeting)


def _unreadable(listing, what):
    """No row kept or skipped and some failed: the page changed, not one row."""
    if listing.meetings or listing.skipped or not listing.problems:
        return
    first = listing.problems[0]
    raise StructureError(f"{what}: none of {len(listing.problems)} rows could be parsed; "
                         f"row {first.row}: {first.detail}")


def html_listing(parent, *, rows, parse, empty=None, next=None, include=None):
    """Read one page of an HTML listing, calling parse for each element matching rows.

    A row for which include returns false is counted in skipped. A row whose
    parse (or include) raises StructureError, or returns something that is not
    a valid listing row, becomes a Problem and the other rows are kept. The
    page is a StructureError when no row matches and empty does not either, or
    when no row was kept or skipped and at least one failed.
    """
    matched = parent.select(rows)
    listing = Listing([])
    for n, row in enumerate(matched, 1):
        _add_row(listing, n, row, parse, include)
    if not matched and not (empty and parent.select_one(empty)):
        raise StructureError(f"No rows matching {rows} and no empty state")
    _unreadable(listing, rows)
    listing.has_next = bool(next and parent.select_one(next))
    return listing


def cursor_listing(rows, parse, *, more, cursor, include=None):
    """Read one page of a listing that pages by cursor. Rows are treated as html_listing treats them.

    With more set, cursor is called with the page's last row, kept or not.
    """
    listing = Listing([])
    for n, row in enumerate(rows, 1):
        _add_row(listing, n, row, parse, include)
    _unreadable(listing, "listing")
    if not more:
        return listing
    if not rows:
        raise StructureError("No cursor row on a nonfinal page")
    token = cursor(rows[-1])
    if type(token) not in (int, str) or not str(token).strip():
        raise StructureError("Missing next cursor")
    listing.has_next, listing.next_cursor = True, str(token)
    return listing


# Wire encoding, per docs/contract.md. The runner calls these, and the listing
# helpers use them to check a row. A scraper does not.

KINDS = frozenset(("agenda", "minutes", "prior_minutes", "staff_report", "presentation",
                   "resolution", "matter_attachment", "video", "other"))


def encode_start(start):
    """Return (label, local_start). Keep date-only values distinct from a known midnight."""
    if start == "":
        return "", ""
    if isinstance(start, str):
        if len(start) == 10:
            try:
                return start, date.fromisoformat(start).isoformat()
            except ValueError as error:
                raise StructureError(f"Invalid meeting date {start!r}") from error
        return start, local_iso(start).local.isoformat(timespec="seconds")
    if not isinstance(start, Start):
        raise StructureError("Expected a local ISO start or a parsed Start")
    if isinstance(start.local, datetime):
        if start.local.tzinfo is not None:
            raise StructureError("Expected a local wall time")
        return start.label, start.local.isoformat(timespec="seconds")
    return start.label, start.local.isoformat() if start.local else ""


def encode_documents(documents):
    out = []
    for doc in documents:
        if not isinstance(doc, Document):
            raise StructureError("Expected a Document")
        if not str(doc.key).strip() or not str(doc.href).strip():
            raise StructureError(f"Document needs a key and an href, got key {doc.key!r} and href {doc.href!r}")
        if doc.kind and doc.kind not in KINDS:
            raise StructureError(f"Document {doc.key!r} has unknown kind {doc.kind!r}")
        out.append(asdict(doc))
    return out


def _encode_detail(meeting, label, local):
    if meeting.documents is None:
        raise StructureError("Supply documents, using [] for a meeting without files")
    return dict(title=meeting.title, local_start=local, key=meeting.key, time_text=label,
                location=meeting.location, cancelled=meeting.cancelled,
                source_url=meeting.source_url, attachments_url=meeting.attachments_url,
                documents=encode_documents(meeting.documents))


def encode(meeting, *, listing):
    """Encode a Meeting as a listing row, or as a detail record."""
    label, local = encode_start(meeting.start)
    if not listing:
        if meeting.detail or meeting.body:
            raise StructureError("Set detail and body on the listing")
        if meeting.no_meeting_page:
            raise StructureError("Set no_meeting_page on the listing")
        if meeting.stamp:
            raise StructureError("Set stamp on the listing")
        if meeting.page:
            raise StructureError("Set page on the listing")
        return _encode_detail(meeting, label, local)
    linked = bool(meeting.detail.strip())
    if not meeting.title.strip() or not (linked or meeting.key.strip()):
        raise StructureError("Listing needs a title and a detail URL or key")
    row = dict(title=meeting.title, local_start=local, date_label=label, key=meeting.key,
               body=meeting.body, detail=meeting.detail)
    if meeting.stamp:
        row["stamp"] = meeting.stamp
    if not isinstance(meeting.no_meeting_page, bool):
        raise StructureError("no_meeting_page must be a boolean")
    if meeting.no_meeting_page:
        if meeting.detail or meeting.page:
            raise StructureError("no_meeting_page requires a row without detail or page")
        row["no_meeting_page"] = True
    if meeting.page:
        if linked:
            raise StructureError("Set page only on a row with no detail URL: a row with detail has its page read")
        row["page"] = meeting.page
    if not linked:
        return dict(row, inline_detail=_encode_detail(meeting, label, local))
    if meeting.location:
        row["location"] = meeting.location
    if meeting.cancelled:
        row["cancelled"] = meeting.cancelled
    if meeting.attachments_url or meeting.source_url:
        raise StructureError("Put detail fields in detail() or supply a key and no detail URL")
    # A linked row writes documents only when it has some.
    documents = encode_documents(meeting.documents or [])
    if documents:
        row["documents"] = documents
    return row


def encode_listing(listing):
    meetings = []
    for n, meeting in enumerate(listing.meetings, 1):
        try:
            meetings.append(encode(meeting, listing=True))
        except StructureError as error:
            raise StructureError(f"meeting {n}: {error}") from error
    problems = []
    for problem in listing.problems:
        if problem.row < 1:
            raise StructureError(f"Problem rows count from 1, got {problem.row}")
        problems.append(dict(row=problem.row, detail=problem.detail))
    if not meetings and not listing.skipped:
        if problems:
            raise StructureError(f"No row could be parsed; row {problems[0]['row']}: "
                                 f"{problems[0]['detail']}")
        if listing.has_next:
            raise StructureError("Empty listing with a next page")
    out = dict(meetings=meetings, has_next=listing.has_next, next_cursor=listing.next_cursor,
               skipped=listing.skipped)
    if problems:
        out["problems"] = problems
    return out
