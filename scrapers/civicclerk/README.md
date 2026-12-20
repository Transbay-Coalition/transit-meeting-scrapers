# CivicClerk

Cities on CivicClerk publish meetings through a public JSON API at
`https://<tenant>.api.civicclerk.com`. One source per city sets two params:

| Param | Meaning |
| --- | --- |
| `tenant` | the subdomain of the city's portal, `<tenant>.portal.civicclerk.com` |
| `categories` | the event category IDs of the governing bodies to keep |

## Adding a city

Look for the tenant in the portal hostname or in the `clerkEmbedProps` of the city's own
meetings page. Category IDs vary by tenant. To identify the right governing body without
fetching meetings, substitute the tenant in this directory lookup.

```sh
tenant=dalycityca
curl -fsSL "https://${tenant}.api.civicclerk.com/v1/EventCategories" | jq '.value[] | {id, categoryDesc}'
```

Put the tenant and those IDs under `with` in the new source's `source.yaml`; see
[sources/dalycity](../../sources/dalycity/source.yaml). Check the local meeting time against
the city's published schedule. The parser treats CivicClerk's clock time as local even
when the timestamp carries a trailing `Z`.

## Listing

The listing asks for the window's days. The API returns events from `fromDate` up to,
but not including, `toDate`'s day, so the listing sets `to_exclusive` and the host sends
the day after the last one it wants.

Each row carries every field the event's page has: title, start, location, recording and
published files. The row has no file `streamUrl`; the parser builds the same URL from
`fileId`. Rows are returned inline and name the event page, `/v1/Events/{id}`, with
`page`. Reading a meeting makes no request except the host's check of that page; `detail`
parses the event page for that check and for replay's check of the saved event pages.

A row whose category is not listed, or that lacks `publishedFiles` or `hasMedia`, raises a
structure error instead of being skipped: the listing request already filters by
category, and every row carries those fields, so either means the request or the API
changed. The host reports that row as a problem and keeps the page's other rows.
