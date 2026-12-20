# Transit meeting scrapers

These Go and Python scrapers collect meeting dates, agendas, minutes and
supporting documents from public agencies. A **source** describes an agency
and selects a **connector** that understands its website. A connector can be
a scraper in this repository or a built-in part of the service that runs it
(the **host**). One connector can serve many agencies.

**[Find an agency or connector](docs/coverage.md)** · [Choose a scraper](#choose-a-scraper) · [Run the checks](#verify) · [Contribute](CONTRIBUTING.md)

## Before you start

Check the [coverage index](docs/coverage.md#agencies) for the agency, the specific
board or committee, and the publishing platform. It includes connectors built
into the transit meeting scraper that have no source directory here.

Search [open issues](https://github.com/Transbay-Coalition/transit-meeting-scrapers/issues)
before writing a new connector. We recommend [opening an issue and assigning it
to yourself](CONTRIBUTING.md#coordinate-a-new-connector) so other contributors
know who is working on that site.

### Keep the load low

Develop against **fixtures**, small saved responses you can replay as often as
needed. Try the [offline examples](#verify) first. Before contacting an agency,
read [Respect the hosts](CONTRIBUTING.md#respect-the-hosts). Check `robots.txt`,
request only the public pages you need, wait at least five seconds between
requests to the same host and honor longer delays. Stop if blocked.

Think about the cost of every scheduled run, too. Prefer a date filter over
scanning an archive. Read all useful fields from the listing and avoid a
second request for information you already have. In both modes, the host
makes the network requests. Scrapers cannot log in or drive a browser.

## Check for an existing scraper

- **The agency is listed.** Check its scope. If only a committee or document type
  is missing, describe the gap and extend the existing source where possible.
- **The platform is [available here](docs/coverage.md#connectors-available-here).**
  [Add a source](#add-a-source) using the existing settings. For example, Daly City
  and El Cerrito use the same CivicClerk parser with different categories.
- **Only the [host supports this platform](docs/coverage.md#other-built-in-connectors).**
  Ask about adding the agency to that connector in an issue.
- **Nothing fits.** Choose a scraper below and include its first source in the
  same pull request.

## Choose a scraper

Can the host reach every meeting by following listing URLs and links? Start
with a page parser. Choose directed mode if your code needs to decide how
to make the next request. Both modes support Go and Python.

| Decision | [Page parser](docs/page-parsers.md) | [Directed scraper](docs/directed.md) |
| --- | --- | --- |
| Choose it when | Listing URLs, pagination and links to detail or attachment pages describe the site. | A public search requires a session, form POST or follow-up requests that depend on earlier responses. |
| Who chooses the next page? | The host follows `scraper.yaml` and links returned by your parser. | Your code asks the host for each request through the SDK. |
| What do you return? | Meetings and pagination for one listing, details for one meeting, or attachments. | One batch for the requested range, including any gaps in coverage. |
| How do you test it? | Saved pages, `inventory.yaml` and `fixtures.yaml`. | Ordered requests, saved responses and the expected result in `directed.json`. |
| Example | [Daly City](sources/dalycity/) reads a JSON calendar. | [SamTrans](sources/samtrans/) reads a form token, submits a search and checks minutes. |

Multiple pages can still fit a page parser. [Berkeley](scrapers/berkeley/)
follows links from a listing to a meeting and then to an eAgenda.

## Verify

You need Go (see [go.mod](go.mod)), Make and [uv](https://docs.astral.sh/uv/).
Run these commands from the repository root. Setup installs the locked Python
dependencies. The replays use local files and make no requests to agencies.
Scrapers run without a sandbox, so run only code you trust.

```sh
make setup
make verify SOURCE=dalycity
make verify SOURCE=samtrans
```

Use `make lint` to check the whole catalog, including required files and parser
entry points. Even with `SOURCE` set, `make verify` lints the whole catalog before
replaying the selected source. Run `make test` for Go and Python tests and
`make verify` for all sources. The local host and both SDKs are included.
Scheduling and live ingestion run separately.

## Add a source

Create `sources/<id>/`. Use a short, stable ID with lowercase letters, digits
and hyphens. Put the settings in `source.yaml`. In the source's `README.md`,
link the public meeting pages, explain the settings and describe which bodies
and documents the source covers. Note any known gaps.

For example, [Daly City's source](sources/dalycity/source.yaml) selects the
City Council category on its CivicClerk tenant.

```yaml
id: dalycity
name: City of Daly City
timezone: America/Los_Angeles
jurisdiction: {cities: [daly-city]}
scraper: civicclerk
with: {tenant: dalycityca, categories: [26]}
```

See the [source reference](docs/contract.md#sourceyaml) for all fields.
Use the city and county slugs in [host/geo/places.go](host/geo/places.go)
for `jurisdiction`. Open an issue if a place is missing. For `with`, use
the parameters in the connector's `scraper.yaml` or native settings schema.

| Source uses | What to include alongside `source.yaml` and `README.md` |
| --- | --- |
| Page parser | Trimmed responses in `fixtures/`, their URLs in `inventory.yaml` and expected results in `fixtures.yaml`. [Prepare fixtures](docs/page-parsers.md#capture-fixtures). |
| Directed scraper | A `directed.json` trace and any response files it names under `fixtures/`. [Build a trace](docs/directed.md#offline-verification). |
| Native Legistar connector | Link the public evidence for the client name in the README. [Cupertino](sources/cupertino/) shows the format. The host runs the connector separately, so verification here checks settings only. |

Run `make verify SOURCE=<id>` with your source ID. The operator sets the
schedule and date window and decides when to enable a merged source.

## Write a scraper

Create `scrapers/<name>/` with `scraper.yaml`, one entry point (`parser.py`
or `main.go`) and a `README.md`. Explain the site layout, how you identify
meetings across updates and what the scraper misses. [Add a source](#add-a-source)
that exercises it. Use `test_parser.py` or `main_test.go` for cases the
source fixtures don't cover.

### Page parsers

Declare the listing URLs and pagination in `scraper.yaml` and omit `mode`.
Parse one HTML or JSON response per call. Keep identities stable and report
unreadable rows so a layout change can't masquerade as an empty calendar.

[Page parser guide](docs/page-parsers.md) · [Python example](docs/page-parsers.md#python) · [Go example](docs/page-parsers.md#go) · [Page parser contract](docs/contract.md)

### Directed scrapers

Set `mode: directed`. Define `run(client, start)` in Python or pass your run
function to `directed.Main` in Go. Plan a bounded sequence of SDK requests
for the supplied date range. Return what you found and mark the run incomplete if part of the
calendar could not be checked.

[Directed scraper guide](docs/directed.md) · [Go and Python examples](docs/directed.md#sdk-entry-points) · [SamTrans trace](sources/samtrans/directed.json)

## Submit

Follow the [contribution guide](CONTRIBUTING.md#what-we-expect-from-a-contribution)
and link any related issue. Keep scraper and source changes in a separate pull request
from changes elsewhere. Suggest coverage index updates in the PR description
so a maintainer can apply them separately.

## License

[Apache-2.0](LICENSE).
