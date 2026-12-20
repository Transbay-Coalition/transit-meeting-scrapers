# Berkeley

Reads the City of Berkeley website, `berkeleyca.gov`, for one source:
[sources/berkeley](../../sources/berkeley/README.md), which holds the site notes, the
identity rules and the fixtures.

| Listing | Parser | Rows |
| --- | --- | --- |
| City Council agendas, one page | `council` | Link each meeting's page, read by `detail`. That page's eAgenda link is its attachments page, read by `attachments` |
| Transportation and Infrastructure Commission archive, paged | `commission` | Complete rows from an accordion; the meetings have no page of their own (`no_meeting_page`) |

Documents without a kind are classified by label, with `minutes: current`.
