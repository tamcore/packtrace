# Proposal: test plan and implementation issues for accounts

**Status: part of the [proposal for accounts and report ownership](accounts-design.md). Nothing on this page is implemented.** D1 to D11 are the [open decisions](accounts-design.md#open-decisions) there.

## Test plan

Synthetic data only: `TEST0000000000001`, and `TEST0000000010001` with the same ending. All tests run on SQLite and PostgreSQL, except the tests of files and old SQLite schemas.

| Case | Check |
| --- | --- |
| A and B with the same VIN | Each list, page, PDF, trend, comparison, test and profile default contains only its own canary text. Each ID of the other account gives the same 404 as an unknown ID, for `GET` and `POST` |
| Second VIN with the same ending, several vehicles per account | Add `TEST0000000000001` and `TEST0000000010001` to one account on the same day, without names. The labels differ by their number in the list, the filter and the selection for an upload, and no page shows a full VIN. The filter for each one shows only its reports and tests. Upload one TXT and one CSV to each: every report is in the selected vehicle and shows its label. Without a selection, nothing is saved. The same with two equal names |
| Vehicle number and name | Two vehicles added at the same time get different numbers. A VIN that exists uses none. Remove the vehicle with the highest number and add one: the old number does not come back, also not after a restart, a copy and a restore of the present state. An assignment to an account without the VIN uses its next number. Another account cannot read or change the name (404). PDFs and log lines contain neither |
| Same recording from A and B | Two reports, two stored files, no "already saved" for B. The second upload by A finds the report of A |
| A deletes the report | The rows, the files, the PDF and the recalculation of B are unchanged |
| Every route | `webWrites` and `vehicleAnswers` also run with an account session. A new route without a case fails in `TestEveryChangingRouteIsKnown` and `TestEveryAnswerIsKnown` |
| Stale sessions | Each event of the table in [Accounts and sessions](accounts-design.md#accounts-and-sessions), and expiry, between the first check and the write or the first byte: 401, no data, no change |
| Write methods and locks | `allWrites` contains the new methods. One test for each row of [Simultaneous requests](accounts-design.md#simultaneous-requests) |
| First admin | Start with each account mode, with defaults and with both overrides. Only the chosen credentials work. Reject incomplete overrides without logging values. VIN-only mode creates no admin. Concurrent starts, also with different variables, create exactly one. A failure before the commit leaves none |
| Chart, with helm-unittest | By default no Secret and no variable. `generateSecret` creates one Secret with `keep` and 32 characters, and the pod refers to it. With a simulated existing Secret the value stays. `existingSecret` creates none and uses its name and key. Both together are refused. A missing `admin` map renders like the default |
| Default password (D11) | With the default, each account and admin route of the route inventory gives no data and changes nothing, except the password form and sign-out. The store refuses the writes too. The state survives a restart. Invalid variables after the first start do not stop the server. After the change, the default fails, all earlier sessions have ended, and all routes work. Two simultaneous first changes: one succeeds |
| One-time codes | One test for each row of the code table: replaced, used, expired during the wait, deleted by a password change or a new role, kept after a wrong code and after a rollback. An outstanding code fails after the password change, and the two at the same time give exactly one winner |
| Checks in one transaction | A password change, a code or a deletion between the slow check and the transaction: no session, no change |
| Limits | Parallel attempts for one login do not exceed 5, for known and unknown logins with equal answers. More than 1,000 different logins do not grow the counter. A full line for Argon2id answers 503 at once, keeps places for requests with a session, and frees them after errors and cancelled requests. A wrong code causes no Argon2id work. No test uses a proxy |
| Admin changes | Change the username and password, restart with different or absent overrides and switch modes. Only the new credentials work, the ID stays the same and no extra admin appears. Recovery rejects unknown and non-admin logins |
| Account and report IDs | Generate valid UUIDv7 IDs across concurrent writers; check canonical format, version/variant, timestamp ordering across distinct milliseconds with a controlled increasing clock, collisions never overwrite, login reuse gets a fresh ID, all save/import paths create them, malformed/old IDs give 404, and no token uses UUIDv7. Verify native PG UUID columns, SQLite text, all report child references, stable IDs on edits/transfers and copy/restore. In a PostgreSQL hash partition test, rows for one account route together and accounts sharing a partition remain isolated |
| Admin | Sees all reports and tests, cannot edit or delete those of others, sees own reports separately. Nobody can remove the last admin. A user gets 404 on each admin route |
| Old protected history | In `both`, it opens with its password only, and shows no report of an account with the same VIN. Its password neither opens nor blocks reports of an account. In `accounts`, its routes do not exist |
| Assignment | From an old history, a deleted account and another account, to an account without the VIN, with the VIN, and with the VIN and an equal recording. Both report IDs and the bytes of both files stay. Every row that was not selected, `vehicles.owner` and both remembered profiles are equal before and after, except a profile whose last report left. A wrong VIN or an entry that has moved changes nothing. Sessions of the previous owner and of the VIN end before the write or the first byte |
| Deleted account | Reports and files stay for admins. A reused login sees nothing |
| Archives and held uploads | Mixed VINs save nothing. B cannot see a held upload of A, and it ends with the session |
| Migration count and version | Present tests compare the lengths of `migrations` and `pgMigrations` (`TestBothBackendsHaveTheSameVersion`), the stored version with `len(migrations)` (`TestUpgradeFromOriginalSchema` for SQLite, `TestPostgresReady` for PostgreSQL), and the version after each SQLite script (`TestRestoreUpgradesOlderBackup`). Both upgrade tests use databases with reports, which schema 11 refuses, so keep their version checks in a test with empty databases. Add for both databases, without a fixed number: run the scripts one by one. Each one raises the stored version by exactly one, except `pg010.sql`, which starts PostgreSQL at `pgFirst`. The number of applied scripts is `len(migrations)` for SQLite and `len(migrations)-pgFirst+1` for PostgreSQL. A second start applies none. The numbered files in `internal/store` have no gap, and each one is in its list. A refused database keeps its version |
| Migration, copy, backup | Fresh initialization and empty schema-10 upgrade on both databases; incompatible nonempty upgrade fails before changes with reset guidance. Verify table types, keys, FKs/indexes, older-version refusal, and complete copy/restore of schema-11 reports and their children with unchanged IDs and source/result bytes, without sessions or codes. No lossless pre-schema-11 migration is required |
| Access log | Unmodified log lines of sign-in, failure, upload and admin actions contain no login, VIN, code or file name |

## Implementation issues

In this order, one PR each. `--access` comes with issue 12, so a release before it retains VIN access, but issue 1 introduces the breaking UUIDv7 report ID schema and the documented reset path.

| # | Content | Needs |
| --- | --- | --- |
| 1 | Schema 11 for both databases; UUIDv7 report IDs in every save/import path and report FK, route validation, explicit fresh/reset path, copy, backup and restore; schema comparison/copy must handle native `uuid` beside `TEXT` | – |
| 2 | Store: UUIDv7 account IDs using the common generator, first admin creation, `bootstrap`, codes, sign-in, sessions, last admin, locks | 1 |
| 3 | Store: `vehicles` with number and name, `Vehicle.Owner`, `inSession` for accounts, isolation tests with one VIN | 2 |
| 4 | Server: limits for counters and the line for Argon2id, also for the VIN routes | – |
| 5 | Server: sign-in, sign-out, session with the default password, code page, username and password changes, session gate, access log | 2, 4 |
| 6 | Server: vehicle page with label and name, reports, PDFs, tests, trend and profile with an account session | 3, 5 |
| 7 | Server: uploads, `.brc`, ZIP and held uploads with an account session | 6 |
| 8 | My reports with filter, pages and upload. Deletion of own reports and empty vehicles | 7 |
| 9 | Admin: manage accounts. Recovery for existing admins with `packtrace admin-code` | 5 |
| 10 | Admin: all reports and the list without owner, read only. Numbers in `stats` | 8, 9 |
| 11 | Admin: assignment of single reports and tests, deletion of reports without an owner | 10 |
| 12 | `--access` in the command, first admin variables and startup, runbook, updated README and docs pages | 11 |
| 13 | Chart: access setting, `admin` values, generated and existing Secret, schema, helm-unittest cases, chart README | 12 |
| 14 | After a separate decision: schema 12, removal of vehicle passwords and VIN routes | 12 and D8 |

#87 and #93 do not depend on this. They change the pages of the VIN access, which stay in `vin` and `both`.
