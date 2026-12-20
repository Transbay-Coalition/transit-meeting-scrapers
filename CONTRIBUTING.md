# Contributing

Start with the [agency and connector index](docs/coverage.md). It includes
agencies handled by the transit meeting scraper outside this repository.
Check the board or committee you care about, then
[choose a scraper](README.md#choose-a-scraper) if you need new code.

**Code must be reliable, well tested and reasonably legible to merge.**
Reviewers need to be able to follow how you find a meeting, associate its
documents and detect a change in the site. See the [review criteria](#what-we-expect-from-a-contribution).

## Coordinate a new connector

We recommend claiming the work before you start so two people don't build
the same connector independently.

1. Search [issues](https://github.com/Transbay-Coalition/transit-meeting-scrapers/issues)
   and [pull requests](https://github.com/Transbay-Coalition/transit-meeting-scrapers/pulls)
   for the agency name, platform and site domain. A connector for another
   city might work for yours too.
2. If an issue exists, comment there to coordinate. Otherwise,
   [open an issue](https://github.com/Transbay-Coalition/transit-meeting-scrapers/issues/new)
   with the public meetings URL, the bodies and documents you plan to cover,
   and any existing connector you could extend.
3. **Assign yourself the issue** when you take it on. If you can't, say you're
   working on it and ask a maintainer to assign you. Link the issue in your PR.
   If you stop working on it, leave a short update so someone else can pick it up.

## Respect the hosts

Most agency websites run on limited resources. Develop and test against
small saved responses. Both [page parsers](docs/page-parsers.md) and
[directed scrapers](docs/directed.md) can run offline. The production host
paces its requests, but you are responsible for requests you make while
developing.

- Check the site's `robots.txt` before making requests. Respect `Disallow`
  and wait at least five seconds between requests to the same host, longer
  if `Crawl-delay` requires it. This includes requests made with other tools.
- Use public pages only. Reading a page as an ordinary visitor is fine.
  Do not log in, crawl archives, make parallel requests or run load tests.
- For a page parser, try `inspect` on existing fixtures first. If necessary,
  [preview a capture](docs/page-parsers.md#capture-fixtures) with `-n`.
  Capture one listing and one or two representative details by hand.
  Never put `capture` in a loop or a script.
- For a directed scraper, build a [sanitized trace](docs/directed.md#offline-verification)
  from saved or synthetic responses. The CLI's `capture` and `inspect`
  commands only work with page parsers.
- Do not download PDFs, recordings or other media for development. Remove
  cookies, real form tokens and personal details of private individuals
  from fixtures, including commenters' names, phone numbers and email addresses.
- Stop on a 403, 429, CAPTCHA or bot challenge. Report it in your PR.
  Do not retry, fake a User-Agent, use a proxy or VPN to evade a block,
  or attempt to solve a CAPTCHA.

Keep recurring load low, too. For page parsers, review
[what a pass costs](docs/page-parsers.md#what-a-pass-costs). For directed
scrapers, check each exchange in the trace and use the supplied
[request budget and hints](docs/directed.md#run-input-and-result) to avoid
unnecessary follow-ups.

## What we expect from a contribution

- **Reliable.** Keep meeting IDs stable across document updates. Check local
  times, cancellations and document ownership against the public listing.
  An unreadable page must never silently turn into an empty calendar.
  Page parsers report a structure error for missing required data.
  Directed scrapers report gaps in discovery with `complete: false` and
  a problem. Report a failed detail check on the affected meeting.
- **Well tested.** Replay a representative success and test likely failure
  cases. For example, distinguish a real empty listing from a missing table,
  or show what happens when a form search succeeds but a minutes check fails.
  Use small fixtures and focused tests. Include a regression case for a bug
  fix. Run `make test` and `make verify` before submitting.
- **Reasonably legible.** Give parsing steps and fields meaningful names.
  Explain site-specific assumptions, identity rules and gaps in the scraper
  README. Keep the logic for matching documents to meetings easy to follow.

AI assistance is welcome. You must understand and be able to explain every
line you submit. Ask before adding dependencies by opening an issue and
waiting for a response.

### Pull request description

Keep the change small, usually one scraper or a few sources on one scraper.
Include the following in the description.

- Any related issue, the public meetings URL, covered bodies and document types,
  known gaps and assumptions.
- For a new source or connector, a proposed entry for the
  [coverage index](docs/coverage.md). A maintainer updates the index separately.
- The results of `make test` and `make verify`. Explain any increase in
  page request counts or extra steps in a directed trace.
- Any live requests you made, including each `capture`, relevant `robots.txt`
  rules and any block or challenge.

### Review

Scraper code and source configuration are reviewed separately from the rest of the
repository. A pull request that changes `scrapers/` or `sources/` must not change any other
path, and CI enforces this. If your change needs both, open two pull requests.

For a listing that sets `no_meeting_page`, the reviewer checks on the live site that its
meetings really have no page of their own. The host cannot check that statement.

For a scraper that returns `page`, compare a raw listing row with the meeting page it
names. Look for fields that neither parser reads. The host compares only what the
parsers return, so it cannot detect a field that both missed.

For `mode: directed`, check the order and purpose of the requests, how the scraper
handles incomplete results and whether a replay uses all the expected exchanges.
Reproduce the result with `make verify SOURCE=<source>`.
