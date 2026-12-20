# Directed scrapers

Use a directed scraper when the next request depends on earlier responses
in ways the [page parser](page-parsers.md) cannot describe. A typical case is
a public search form that needs a token and a session cookie. Pagination,
detail links and attachment pages alone usually fit a page parser.

## Try a saved run

After [setup](../README.md#verify), replay the SamTrans search from the
repository root. This uses local files for every exchange.

```sh
make verify SOURCE=samtrans
```

Follow the [Hyland scraper](../scrapers/hyland/main.go) alongside the
[SamTrans trace](../sources/samtrans/directed.json).

1. The scraper requests the form and reads a verification token. The host
   handles the session cookie. The saved form uses a synthetic token.
2. The scraper submits a read-only search for the requested dates and meeting
   types. It gets agenda and packet links from the listing.
3. It checks minutes for meetings that have started. The trace covers a PDF
   prefix, an absent file and a temporary error. The error belongs to one
   meeting, so discovery can still be complete.

## Configure the scraper

Follow the [common layout](../README.md#write-a-scraper). In
[`scraper.yaml`](../scrapers/hyland/scraper.yaml), set `mode: directed`,
declare `base_url`, any `params` and additional `document_hosts`. Leave out
page parser settings such as `listings` and `format`. The
[source file](../sources/samtrans/source.yaml) supplies parameter values
and the timezone.

The host starts one process per pass. Use the SDK for every request and keep
the work within the supplied date range and request budget. Request a document
only when you need it. Send diagnostic logs to stderr.

## SDK entry points

Go uses `directed.Main` from `github.com/Transbay-Coalition/transit-meeting-scrapers/sdk/go/directed`.
Python uses `parser.py` with a top-level `run(client, start)` function. The
runner calls that function with the directed SDK client.

```go
package main

import (
    "strings"

    "github.com/Transbay-Coalition/transit-meeting-scrapers/sdk/go/directed"
)

func main() {
    directed.Main(func(client *directed.Client, start directed.Start) (directed.Result, error) {
        response, err := client.Get(start.BaseURL + "/calendar")
        if err != nil {
            return directed.Result{}, err
        }
        complete := response.Status == 200 && strings.Contains(string(response.Body), "No meetings scheduled")
        if complete {
            return directed.Result{Complete: true}, nil
        }
        return directed.Result{Problems: []directed.Problem{{
            Scope: "calendar", Detail: "Expected empty-calendar notice", Retryable: true,
        }}}, nil
    })
}
```

```python
def run(client, start):
    page = client.get(start["base_url"] + "/calendar")
    if page["status"] == 200 and b"No meetings scheduled" in page["body"]:
        return {"complete": True}
    return {"complete": False, "problems": [
        {"scope": "calendar", "detail": "Expected empty-calendar notice", "retryable": True}
    ]}
```

Use `Get` or `get` for ordinary reads. Use `PostForm` or `post_form` for
read-only searches that require URL-encoded form data. Supply a `url.Values`
in Go or a dictionary of string lists in Python. Use `Capture` or `capture`
to ask the host to retain a GET response as a document candidate and return its
opaque capture reference. Send that reference back on the corresponding
document with the original request URL. The capture response body contains
up to the first 512 bytes so the scraper can check the format. The host manages origin policy, session cookies, budgets and
document retention. Pass URLs to the SDK and keep credentials and site
session state out of fixtures and results. The host limits each run to 512
`Set-Cookie` lines and 1 MiB of cookie header data, and caps the outgoing
`Cookie` header at 8 KiB. Directed request logs suppress URL paths and queries.

A host response can carry a recoverable failure, returned as a Go error or
raised as `directed.FetchError` in Python. The Go response and Python
exception's `response` carry the HTTP status if available. Non-2xx and
partial-content (206) responses carry both an error and a status. Handle these cases according to what can still
be established about the calendar.

## Run input and result

The start message provides the source ID, base URL, timezone, resolved
parameters, inclusive discovery endpoints `from` and `through`, and the
host's `now` clock. Dates on the wire use RFC3339. Treat the supplied clock
as the current time when interpreting relative dates. The request budget
`max_requests` covers SDK calls for this invocation. The host defaults to 300
requests. A cold run supplies an empty `hints` object.

Use stable source-local meeting and document keys. This result records one
meeting and one positively observed meeting whose details were skipped. A
follow-up request left part of the calendar unverified.

```json
{
  "complete": false,
  "meetings": [
    {
      "key": "board-173",
      "body": "Board of Directors",
      "title": "Regular meeting",
      "start": "2026-02-04T14:00:00-08:00",
      "documents": [
        {"key": "agenda", "kind": "agenda", "url": "https://example.org/173/agenda.pdf"}
      ]
    }
  ],
  "seen": ["board-172"],
  "problems": [
    {"scope": "calendar-page-2", "detail": "Calendar response was incomplete", "retryable": true}
  ]
}
```

- `complete` is a required boolean. Set it to true once the whole requested
  discovery range is covered, including an empty range confirmed by the site.
  A complete result has no top-level problems.
- `meetings` contains meeting facts and document references. A meeting's
  `key` identifies it across runs, `body` names the governing body, `title`
  is the published meeting title, and `start` is the RFC3339 start time.
  Document entries use a stable meeting-local `key`, a `kind`, and the
  published `url`. A meeting can carry its own `problems` in a complete or
  incomplete result when a detail or document check fails.
- `seen` contains stable keys for positively observed meetings whose details
  were skipped using prior state. Hints can include evidence, last check time,
  retry and due flags, and prior document keys. Check details when hints are
  absent.
- Top-level `problems` describe discovery coverage failures. An incomplete
  result includes at least one problem. Set `scope` to the affected part of
  discovery, `detail` to the failure description, and `retryable` to whether
  a later run can try again.

Version 1 uses one newline-terminated JSON object per frame. The runner
writes `{"start": ...}`, accepts sequential `{"request": ...}` and answers
each with `{"response": ...}`. IDs start at 1 and increase by 1. The process
ends with exactly one `{"result": ...}` and exits successfully. JSON byte
bodies use base64. Keep stdout for the SDK protocol. Request frames are
bounded to 64 KiB, host frames to 24 MiB, and the final frame to 1 MiB.

## Offline verification

The CLI's `capture` and `inspect` commands are for page parsers. To test a
directed scraper, use a saved or synthetic trace. For example, use a short
synthetic PDF prefix for a successful minutes check and a simulated HTTP 503
for a temporary failure. No media download is needed. Document which responses
are synthetic in the source README. See the [SamTrans example](../sources/samtrans/README.md).

Add `sources/<source>/directed.json` with RFC3339 `from`, `through` and
`now`, optional `hints` and `max_requests`, ordered `exchanges` and the expected
`result`. Omit `max_requests` to use the host default of 300. Set a nonnegative
integer to test another budget, including zero to test a run without requests.
Each exchange has a `request` (including ID and method) and a `response`
with the captured status, effective URL, error or capture reference as
applicable. Set `file` on an exchange to supply its body from a saved file
such as `fixtures/search.html`. Use the request URL exactly as the scraper
passes it to the SDK. Omit cookies and replace real tokens with the
same placeholder in the saved page and the corresponding form fields.

Run `make verify SOURCE=<source>`. Verification checks each request against
the ordered trace, consumes every recorded exchange and compares the full
final result. The trace runner uses saved fixtures for every request.
