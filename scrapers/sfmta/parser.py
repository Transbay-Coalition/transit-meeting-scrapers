"""Read SFMTA listings and calendar pages."""

import re
from datetime import date, datetime, time

from emb import Meeting, Start, document_links, html_listing, require, text

MONTHS = ("january", "february", "march", "april", "may", "june", "july", "august",
          "september", "october", "november", "december")
# A full English month, day and year: "May 19, 2026".
DATE = re.compile(r"\b(" + "|".join(MONTHS) + r")\s+(\d{1,2}),\s+(\d{4})", re.I)
# A clock, "noon" or "midnight". The clock reads "1:00pm", "1 pm" or "1:00 p.m.".
CLOCK = re.compile(r"\b(noon|midnight)\b|(\d{1,2})(?::(\d{2}))?\s*([ap])\.?m\b\.?", re.I)
# Digits followed by am or pm, whether or not CLOCK reads them: "9:00amPDT".
CLOCK_LIKE = re.compile(r"\d{1,2}(?::\d{2})?\s*[ap]\.?m", re.I)


def listing(page):
    return html_listing(
        page, rows=".views-row", parse=meeting,
        empty=".views-element-container:empty, .view-empty", next='a[rel="next"]',
    )


def meeting(row):
    link = require(row, 'a[href^="/calendar/"]')
    return Meeting.from_link(link, start=Start(None, text(row, ".calendar-icon")))


def detail(page):
    event = require(page, "article.node--type-event")
    title = text(page, "h1.title")
    flag = text(event, ".field--name-field-cancelled .field__item")
    location = [
        text(event, ".field--name-field-location .title"),
        text(event, ".field--name-field-location .field--name-field-address-text"),
        text(event, ".field--name-field-location-details .field__item"),
    ]
    return Meeting(
        title=title,
        start=start(text(event, ".field--name-field-start-and-end-date-local time")),
        location=", ".join(part for part in location if part),
        cancelled=bool(flag or re.search(r"cancel|reschedul", title, re.I)),
        documents=document_links(
            event, href=r"/media/(\d+)/download",
            expected_if=".field--name-field-reports-documents",
        ),
    )


def start(label):
    """The printed start, such as "Tuesday, May 19, 2026 - 1:00pm": the date,
    and the first clock, noon or midnight after it. A date with no clock that
    reads ("(All day)", "13:00") gives the day alone, which still confirms the
    meeting's date, and so does a date whose first clock-like text does not
    read ("9:00amPDT to 5:00pm"): a later clock is often the end. Text with no
    date, such as "To be determined", gives no start, and the meeting keeps its
    row's date."""
    # The clock is searched for after the date, so the separator between
    # them, a hyphen, a dash or "at", is never read.
    found = DATE.search(label)
    if not found:
        return Start(None, label)
    try:
        day = date(int(found[3]), MONTHS.index(found[1].lower()) + 1, int(found[2]))
    except ValueError:
        return Start(None, label)
    clock = CLOCK.search(label, found.end())
    like = CLOCK_LIKE.search(label, found.end())
    if not clock or (like and like.start() < clock.start()):
        return Start(day, label)
    if clock[1]:
        hour, minute = (12, 0) if clock[1].lower() == "noon" else (0, 0)
    else:
        hour, minute = int(clock[2]), int(clock[3] or 0)
        if not 1 <= hour <= 12 or minute > 59:
            return Start(day, label)
        hour = hour % 12 + (12 if clock[4].lower() == "p" else 0)
    return Start(datetime.combine(day, time(hour, minute)), label)
