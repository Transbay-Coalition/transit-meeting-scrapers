# Shared SDK vectors

Each `*.json` file here is one case that every language SDK must encode the same way: a
value a parser returns, and the response the SDK writes for a host with `row_facts` support.

```json
{
  "name": "listing_start_date_only",
  "role": "listing",
  "input": {},
  "want": {"version": 1, "listing": {}}
}
```

| Field | Meaning |
| --- | --- |
| `name` | the file name without `.json` |
| `role` | the parser that returns `input`: `listing`, `detail` or `attachments` |
| `input` | the returned value, in the shapes below |
| `want` | the whole response, compared as JSON values: key order and whitespace do not matter, a missing key and an extra key do |
| `want_error` | instead of `want`: the response is a `structure_error` whose message contains this text |

## `input`

A field left out has the SDK's default: an empty string, `false`, `0` or no value.

| `role` | `input` |
| --- | --- |
| `listing` | `{"meetings": [Meeting], "has_next", "next_cursor", "skipped", "problems": [{"row", "detail"}]}` |
| `detail` | a Meeting |
| `attachments` | a list of Documents |

**Meeting**: `title`, `start`, `body`, `detail`, `key`, `documents`, `location`,
`cancelled`, `source_url`, `attachments_url`, `stamp`, `page`, `no_meeting_page`.

- `documents` left out means the parser did not supply documents (`None` in Python, a `nil`
  slice in Go). `[]` means it supplied none.
- `start` left out means no start and no label.
- `start` as an object is a parsed start: `{"local", "label"}`. `local` is `YYYY-MM-DD` for a
  date (a `date` in Python), `YYYY-MM-DDTHH:MM:SS` for a date and time (a `datetime`), or
  left out when only the printed label is known.
- `start` as a string is that string given as the start unparsed (`start="..."` in Python,
  `Start{Local: s, Label: s}` in Go). The error cases use it to reach the SDK's own check.

**Document**: `key`, `href`, `label`, `title`, `content_type`, `external`, `kind`, `item`,
`change_token`.

## Running them

Go: `go test ./sdk/go/emb -run TestSharedVectors`.

Python: `cd sdk/python && .venv/bin/python -m unittest test_vectors` after `make setup`.

## `helpers/`

`helpers/cancelled.json` lists label sets that `Cancelled` (Go) and `cancelled` (Python) must
read as cancelled, under `cancelled`, and must not, under `not_cancelled`. Each entry is the
list of labels passed in one call. A word boundary is between an ASCII letter, digit or
underscore and any other character, so `éCANCELLED` holds the word.
