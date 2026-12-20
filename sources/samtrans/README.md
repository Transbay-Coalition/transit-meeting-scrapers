# SamTrans

The [SamTrans meetings portal](https://smctd.hylandcloud.com/SamTrans/Meetings)
serves the San Mateo County Transit District meetings in Hyland meeting type
`101`. The portal gives the board name, title, local date and time, and the
links for the published agenda and agenda packet. Approved minutes are
checked separately once the meeting starts. Meeting locations and structured
agenda items are absent from the listing.

The offline replay uses four rows from a SamTrans listing saved by the transit meeting scraper
through its Hyland connector. It retains the IDs, times, and document
links and trims the responsive layout. The form token and successful PDF
prefix are synthetic, and the temporary failure is simulated. The absent
minutes response is trimmed from the saved connector fixture. No live
requests were made for this contribution.
