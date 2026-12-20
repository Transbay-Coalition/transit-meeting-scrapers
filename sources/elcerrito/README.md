# El Cerrito

The [city meeting page](https://www.elcerrito.gov/114/City-Council-Meetings) embeds CivicClerk for City Council (26) and Municipal Services Corporation (40). The saved JSON responses came from the public CivicClerk API. The request paths are recorded in [inventory.yaml](inventory.yaml).

The two listing pages, captured on December 18, 2026, are one range request and its second page. The second shows that `fromDate` includes its own day (two meetings on June 16) and the first that `toDate` does not (the December 15 meeting is absent).

The four event responses, captured on December 17, 2026, are the meetings' own pages, which the replay compares with their rows: a meeting with same-meeting minutes, two bodies meeting on the same date at different times, and a cancelled meeting with a notice. Minutes for event 1206 were published between the two captures, so its row has one more file than its page. Staff names and account IDs in the event responses are blanked. This replay checks the published file and recording URLs. It uses no PDF or video bytes. The two files named `missing-*.json` are synthetic.
