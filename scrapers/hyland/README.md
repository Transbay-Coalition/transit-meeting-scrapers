# Hyland OnBase Agenda Online

The scraper reads the verification token from the Meetings form and posts an
inclusive custom date range using Pacific calendar dates. The host retains
the session cookie between the GET and POST. The scraper then filters the
rows to the exact supplied instants.

Agenda and packet links come from the listing. Their public Downloadfile
URLs lead to a browser page, while ViewDocument URLs supply the PDF bytes.
The listing has no minutes link. For a meeting that has started, the scraper
asks the host to check and capture the minutes in the same request. The
portal returns an HTML body for absent minutes, sometimes labeled as a PDF.
A failed request leaves a retryable meeting problem.

When the host has already checked a meeting and its listing evidence is
unchanged, the scraper reports it as seen until a check is due, a check needs
a retry, or the meeting starts. The replay and Go tests exercise the
[SamTrans source](../../sources/samtrans/README.md).
