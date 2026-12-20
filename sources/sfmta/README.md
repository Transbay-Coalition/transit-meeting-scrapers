# SFMTA

The saved pages are in `fixtures/`; [inventory.yaml](inventory.yaml) maps each request to its file.

Captured: 2026-07-07
Source host: `https://www.sfmta.com` (server-rendered HTML; Drupal)
Granicus RSS host: `https://sanfrancisco.granicus.com`
User-Agent used: the project's fixture-capture agent
Politeness: ~1s sleep between requests. The capture used `curl -sS --compressed -o`.
Webinar passwords were removed from `board_past_p0.html`.

## Files and their source URLs

| File | Source URL |
|------|-----------|
| `board_past_p0.html` | `https://www.sfmta.com/past-meetings-and-events/2625` (Board of Directors) |
| `board_upcoming_p0.html` | `https://www.sfmta.com/upcoming-meetings-and-events/2625` (Board of Directors) |
| `cac_past_p0.html` | `https://www.sfmta.com/past-meetings-and-events/2631` (Citizens' Advisory Council) |
| `calendar_board_regular.html` | `https://www.sfmta.com/calendar/board-directors-meeting-may-19-2026` |
| `calendar_cancelled.html` | `https://www.sfmta.com/calendar/vision-zero-committee-meeting-december-4-2025-cancelledrescheduled` |
| `calendar_upcoming.html` | `https://www.sfmta.com/calendar/board-directors-meeting-july-21-2026` |
| `calendar_time_unparseable.html` | synthetic — not captured; see below |
| `sfmta_granicus_rss.xml` | `https://sanfrancisco.granicus.com/ViewPublisherRSS.php?view_id=55` |

Calendar links were harvested from `board_past_p0.html` / `board_upcoming_p0.html`; every
meeting on those list pages links to `/calendar/{slug}`.

### What each calendar fixture demonstrates
- **`calendar_board_regular.html`** — a PAST regular board meeting (May 19, 2026) with a
  published **Agenda**, published **Minutes** — the 2026-05-05 meeting's minutes, approved
  as a consent item, not the May 19 meeting's own (the `5-5-26 MTAB Minutes` link below) —
  and per-item documents (Recommendation / Staff Report / Resolution / Slide Presentation).
  Its `field-cancelled` value is empty.
- **`calendar_cancelled.html`** — a cancelled/rescheduled meeting. Found for free in the
  Board past list; its title slug ends in `-cancelledrescheduled` and the
  `field--name-field-cancelled` field is populated (value: `To Be Rescheduled`).
- **`calendar_upcoming.html`** — an UPCOMING board meeting (July 21, 2026). Confirmed to
  have **no document links** (no agenda/minutes/item PDFs yet), as expected.
- **`calendar_time_unparseable.html`** — SYNTHETIC, built from `calendar_board_regular.html`'s
  markup shapes: the `<time>` text reads `To be determined` and the one document link is a
  dated minutes anchor. Every captured page has a parseable `<time>`, so this is the only
  fixture that exercises the fallback to the listing's start time (`listed_start` in
  [fixtures.yaml](fixtures.yaml)).

## IMPORTANT: datetime markup — it is a `<time>` element, NOT an `<h2>`

The meeting date/time is **not** rendered inside an `<h2>`. (The only `<h2>` elements on
these pages are site chrome: "Quick Links", "Language Assistance Disclaimer", footer menus,
etc. — none contain the meeting datetime.) The meeting datetime lives in a `<time>` element
inside the `field--name-field-start-and-end-date-local` field group:

```html
<div lang="en" class="field--type-daterange field--name-field-start-and-end-date-local">
    <div class="field__items">
        <div lang="en" class="notranslate field__item">
            <div class="calendar-icon notranslate past start">
                <span class="month">May</span>
                <span class="day">19</span>
            </div>
            <time datetime="--">Tuesday, May 19, 2026 - 1:00pm</time>
        </div>
    </div>
</div>
```

Exact datetime **text** format (inside `<time>`): `DayName, Month D, YYYY - h:mm{am|pm}`
- e.g. `Tuesday, May 19, 2026 - 1:00pm`
- e.g. `Thursday, December 4, 2025 - 9:00am`

Note: the `<time>` element's `datetime` **attribute** is the literal placeholder `"--"`,
so parsers must read the human-readable text node, not the attribute. Time uses lowercase
`am`/`pm` with no space. The `calendar-icon` div carries `past`/`upcoming` state classes.

The page's own meeting title appears in the breadcrumb and a `<span class="notranslate">`,
formatted `Board of Directors Meeting, May 19, 2026`, and in `<title>` as
`Board of Directors Meeting, May 19, 2026 | SFMTA`.

## Document-link markup

Each attached document is an `<a>` inside a `field--type-file field--name-field-media-file`
field, pointing at `/media/{id}/download?inline`, with a `type` attribute carrying the MIME
type and byte length and a `title` attribute holding the original filename. Representative
snippet (the agenda link from `calendar_board_regular.html`):

```html
<div lang="en" class="field--type-file field--name-field-media-file">
    <div class="field__items">
        <div lang="en" class="notranslate field__item">
            <a href="/media/45050/download?inline"
               type="application/pdf; length=966905"
               title="2026-05-19 MTAB Agenda.pdf"
               class="file file--mime-application-pdf file--application-pdf">Agenda PDF</a>
        </div>
    </div>
</div>
```

Observed link texts: `Agenda PDF`, `Minutes PDF`, `Recommendation PDF`, `Staff Report PDF`,
`Resolution PDF`, `Slide Presentation PDF`. The Agenda/Minutes also appear as human-titled
links to `/reports/{slug}` (e.g. text `5-19-26 MTAB Agenda` -> `/reports/5-19-26-mtab-agenda`,
text `5-5-26 MTAB Minutes` -> `/reports/5-5-26-mtab-minutes`) alongside the `/media/.../download`
link.

## Failures / notes
- No failed fetches; all 8 files captured on the first attempt.
- A cancelled meeting was easy to find (linked directly from the Board past list with a
  `-cancelledrescheduled` slug), so `calendar_cancelled.html` was captured as requested.
