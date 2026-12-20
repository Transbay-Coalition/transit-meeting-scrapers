# Berkeley meeting sources

The city lists Council meetings newest first. Each index row links the agenda packet, annotated agenda and media that its meeting page shows, and the scraper returns them from both. The meeting pages also supply the location, meeting type and cancellation status. The linked eAgenda supplies the printer-friendly PDF agenda, numbered item reports and supplemental PDFs. The meeting pages display local wall times while their machine-readable timestamps carry a UTC suffix. The same day's regular and special meetings have distinct detail URLs. [City Council Agendas](https://berkeleyca.gov/your-government/city-council/city-council-agendas)

Some closed-session meeting pages put minutes in the Annotated Agenda column. The scraper recognizes those explicitly named files as current minutes. Regular meetings can use a later eAgenda item to bundle several earlier meeting minutes for approval. Those items are prior minutes with the coverage date omitted. The city also publishes standalone historical records and official Council minutes in a separate portal. The scraper keeps links to meeting-specific Granicus recordings and MP3s. [Records Online](https://records.cityofberkeley.info/)

The commission archive spans multiple pages. An accordion in each row includes the meeting's location, agenda, minutes and other attachments. The scraper uses the local meeting date as its identity and the containing archive page as its public link. The captured archive has one record per commission meeting date, including cancellations. The city keeps a separate archive for the predecessor body. [Transportation and Infrastructure Commission](https://berkeleyca.gov/your-government/boards-commissions/transportation-and-infrastructure-commission) and [former Transportation Commission](https://berkeleyca.gov/your-government/boards-commissions/transportation-commission)

## Replay fixtures

The City of Berkeley served the captured HTML on December 17, 2026. The [fixture inventory](inventory.yaml) records the requested URLs. Files in `fixtures/` are excerpts of those responses with shared navigation, Drupal debug comments and unused content removed. Contact details are removed: email addresses are replaced with `example.invalid` addresses, the names and direct phone numbers of staff contacts with placeholders, and the names of people who wrote to the Council with `Correspondent`. They preserve the source markup and links used by the parser. Fixture capture retrieved HTML only.

- `council_index.html` contains all 432 displayed City Council rows from January 19, 2021 through December 15, 2026.
- The five `council_*.html` detail fixtures and matching `eagenda_*.html` fixtures cover same-day regular and special sessions, a cancellation, a closed session with its own minutes, an annotated agenda, an approval bundle for prior minutes, supporting documents and recordings.
- The three `commission_p*.html` fixtures contain all 44 rows from July 27, 2022 through November 19, 2026, including two page transitions, both daylight and standard times, cancelled meetings and alternative agenda-packet placement under Attachments.
- Rejection checks pass valid responses to the wrong parser entry point to exercise structural validation.

Run `make verify SOURCE=berkeley` from the repository root.
