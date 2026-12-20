# SFMTA

Reads the San Francisco Municipal Transportation Agency website, `www.sfmta.com`, for one
source: [sources/sfmta](../../sources/sfmta/README.md), which holds the site notes and the
fixtures.

- Listings: the upcoming and past meeting lists of each body in `seeds`, paged. Each row
  links the meeting's calendar page and prints a month and day without a year, so the
  start comes from the title (`date_from_title`) until `detail` reads the calendar page.
- `detail` reads the start, location, cancellation and documents from the calendar
  page.
- The body comes from the title (`body_from_title`). Documents without a kind are
  classified by label, with `minutes: prior_unless_matching_date`.
- Videos come from the Granicus RSS feed named in `granicus_by_date`.
