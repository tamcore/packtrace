# Public reports

With [`--access accounts`](accounts.md#access-setting), a visitor can upload one Car Scanner file on the start page without an account. Packtrace saves the report and opens it at its own address, `/r/` and 48 random characters. This address is permanent.

- **The link is the only key.** Everyone who has it can open the report, its recalculated preview and its PDFs. Nobody can change the report with it, and it does not give access to the original file.
- **Packtrace cannot show a link again.** The database stores only its digest. If you lose the link, only an admin can find the report.
- **One recording for each report.** The file is a `.brc` or CSV recording, one TXT snapshot, or a ZIP archive with exactly one recording. The limit is 16 MiB. Two uploads of the same file give two reports with two links.
- **No history.** A visitor cannot look up a VIN, compare reports or enter battery tests. For these, sign in.
- **If the vehicle profile is unclear**, Packtrace asks for it. The upload then waits in memory for at most 10 minutes, see [Review page](import.md#review-page).

## Privacy

- The report page and its PDFs do not show the VIN or a part of it. They show the readings, the import and capture times and the mileage. The [sanitized PDF](operations.md#sanitized-pdf) omits the times and the mileage.
- The server keeps the original file for the recalculation. A `.brc` file contains the VIN and possibly the location, see [Private data in the file](brc.md#private-data-in-the-file).
- The access log of Packtrace shows `/r/…` instead of the link. **A reverse proxy in front of it can log the full address.** Limit the access to these logs.
- Search engines are told not to list the report.

## For the operator

- Public reports are under **Admin**, **Reports without an account**, as **Public link** with the start of the digest. An admin can open and delete them. An assignment to an account is not possible, because the server does not know the VIN.
- To delete a report for a visitor, ask for the report ID. The page of the report shows it.
- [`packtrace retention`](operations.md) removes the original files of public reports like all others. The reports stay, without recalculation.
- Visitors use at most one of the two [upload slots](deployment.md), for uploads and for recalculated previews and PDFs together, so that accounts can always upload. If it is busy, they get 503. The saved report and its PDFs still open. There is no limit for the number of public reports. Packtrace refuses new ones when the storage has no space left except its reserve.
