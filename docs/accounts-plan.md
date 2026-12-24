# Accounts: test plan and implementation issues

**Status: part of the approved [design for accounts and report ownership](accounts-design.md). It is not implemented.** D1 to D11 are the [decisions](accounts-design.md#decisions) there.

## Test plan

Synthetic data only: `TEST0000000000001`, and `TEST0000000010001` with the same ending. All tests run on SQLite and PostgreSQL, except the tests of files and old SQLite schemas.

| Case | Check |
| --- | --- |
| A and B with the same VIN | Each list, page, PDF, trend, comparison, test and profile default contains only its own canary text. Each ID of the other account gives the same 404 as an unknown ID, for `GET` and `POST` |
| Owner in every statement | Call each store method with the vehicle of A and the owner B, with the vehicle of A and no owner, and with a VIN history and the owner A. Each read is empty, and each write changes nothing. A new method without a case fails, as in `allWrites` |
| Foreign keys | On both databases, a report with the vehicle of another owner, and a confirmation, reading, capture date, test or profile with another owner than its report or vehicle, fails at the commit. A deletion of an account that still owns a row fails |
| Consistency of the owner | After each kind of write, after an assignment and after the deletion of an account, the [consistency check](accounts-rollout.md#backup-and-restore) finds nothing. It finds each difference that a test creates on purpose, also a child without an owner. `backup`, `restore` and the copy then fail |
| Second VIN with the same ending, several vehicles per account | Add `TEST0000000000001` and `TEST0000000010001` to one account on the same day, without names. The labels differ by their number in the list, the filter and the selection for an upload, and no page shows a full VIN. The filter for each one shows only its reports and tests. Upload one TXT and one CSV to each, also a CSV in a ZIP archive: every report is in the selected vehicle and shows its label. Without a selection, nothing is saved. The same with two equal names |
| Vehicle number and name | Two vehicles added at the same time get different numbers. A VIN that exists uses none. Remove the vehicle with the highest number and add one: the old number does not come back, also not after a restart, a copy and a restore of the present state. An assignment to an account without the VIN uses its next number. Another account cannot read or change the name (404). PDFs and log lines contain neither |
| Same recording from A and B | Two reports, two stored files, no "already saved" for B. The second upload by A finds the report of A. The same for a CSV in a ZIP archive (`Upload.Once`) |
| A deletes the report | The rows, the files, the PDF and the recalculation of B are unchanged |
| Every route | `webWrites` and `vehicleAnswers` also run with an account session. A new route without a case fails in `TestEveryChangingRouteIsKnown` and `TestEveryAnswerIsKnown` |
| Remember me | Off by default. Without it, the cookie has no `Max-Age` and the stored end is after 12 hours. With it, both are 30 days. A request never changes the stored end or the cookie. A session that has ended is refused also if the browser still sends the cookie. A sign-in deletes ended rows of all accounts and no others. A password change in a remembered browser gives a session of 12 hours |
| Stale sessions | Each event of the table in [Sessions](accounts-design.md#sessions), and expiry, at three points: before the first check of the request, before the write in its transaction, and before the first byte of the answer. Always 401, no data, no change. Each case with a normal and a remembered session, and with a second session of the same account that must also end or must stay |
| Write methods and locks | `allWrites` contains the new methods. One test for each row of [Simultaneous requests](accounts-design.md#simultaneous-requests) |
| First admin | Start with each account mode, with defaults and with both variables. Only the chosen credentials work. Incomplete or invalid variables stop the start, and the message contains no value. The mode `vin` creates no admin. Concurrent starts, also with different variables, create exactly one. A failure before the commit leaves none |
| Default password | A sign-in with it opens a normal admin session. The ordinary password change works, ends all other sessions of the account, normal and remembered, and the default then fails. The warning appears at each start while an admin has the default password, also after a new login, and not after the change. It contains no login and no password. Invalid variables after the first start do not stop the server |
| Admin changes | Change the username and password, restart with other or without variables and switch modes. Only the new credentials work, the ID stays the same and no extra admin appears. The recovery rejects unknown and non-admin logins |
| One-time codes | One test for each row of the code table: replaced, used, expired during the wait, deleted by a password change or a new role, kept after a wrong code and after a rollback. An outstanding code fails after the password change, and the two at the same time give exactly one winner |
| Checks in one transaction | A password change, a code or a deletion between the slow check and the transaction: no session, no change |
| Login changes during the slow check | Stop a sign-in of A after the password check and before the transaction. Then rename A, or rename A and give the old login to B, and continue. The same with a code of A, stopped after the check of the code. Each case on both databases: generic failure, no session, and the rows of `accounts`, `account_codes` and `account_sessions` of A and B are as after the rename. Also with the same password for A and B, and with an active code for each. Afterwards the new login and the code of A work. Sessions of A from before the rename stay valid. `admin-code` for a login that moved gives the code only to the admin who has it at the commit, and refuses it for a user |
| Limits | Parallel attempts for one login do not exceed 5, for known and unknown logins with equal answers. More than 1,000 different logins do not grow the counter. A full line for Argon2id answers 503 at once, keeps places for requests with a session, and frees them after errors and cancelled requests. A wrong code causes no Argon2id work. A changed `X-Forwarded-For` changes no limit |
| Account and report IDs | All save and import paths use UUIDv7 for reports, and no token does. An equal ID never replaces a row. A reused login gets a new ID. Upper case, other UUID forms and old IDs in an address give 404. PostgreSQL columns are `uuid`. IDs stay the same on edits, assignment, copy and restore |
| Admin | Sees all reports and tests, cannot edit or delete those of others, sees own reports separately. Nobody can remove the last admin. A user gets 404 on each admin route |
| Protected VIN history | In `both`, it opens with its password only, and shows no report of an account with the same VIN. Its password neither opens nor blocks reports of an account. In `accounts`, its routes do not exist |
| Assignment | From a VIN history, a deleted account and another account, to an account without the VIN, with the VIN, and with the VIN and an equal recording. The report and its confirmations, readings and capture date have the new owner. Both report IDs and the bytes of both files stay. Every row that was not selected, `vehicles.owner` and both remembered profiles are equal before and after, except a profile whose last report left. A failure after each step, a wrong VIN or an entry that has moved changes nothing. The previous owner gets 404 for the report and must sign in again |
| Deleted account | All seven tables with an owner have `NULL` in its rows. Reports and files stay for admins. A reused login sees nothing |
| Archives and held uploads | Mixed VINs save nothing. A selection that differs from the VIN in the file saves nothing. B cannot see a held upload of A, and it ends with the session |
| Migration count and version | Present tests compare the lengths of `migrations` and `pgMigrations` (`TestBothBackendsHaveTheSameVersion`), the stored version with `len(migrations)` (`TestUpgradeFromOriginalSchema` for SQLite, `TestPostgresReady` for PostgreSQL), and the version after each SQLite script (`TestRestoreUpgradesOlderBackup`). Both upgrade tests use databases with reports, which schema 11 refuses, so keep their version checks in a test with empty databases. Add for both databases, without a fixed number: run the scripts one by one. Each one raises the stored version by exactly one, except `pg010.sql`, which starts PostgreSQL at `pgFirst`. The number of applied scripts is `len(migrations)` for SQLite and `len(migrations)-pgFirst+1` for PostgreSQL. A second start applies none. The numbered files in `internal/store` have no gap, and each one is in its list. A refused database keeps its version |
| Failed migration | On both databases, let the new script fail at its start, in the middle and at its end, and interrupt it before the commit. The old tables, the version and all rows are as before, no new table exists, and the next start completes the migration. Two starts at the same time run it once |
| Migration, copy, backup | New database and upgrade of an empty schema 10 on both databases. A database with a row in an old table is refused before any change, with the instruction for the operator. Equal tables, keys and indexes on both databases, refusal by an older schema version, and complete copy and restore of reports with all rows that refer to them, with equal IDs, owners and SHA-256 of all columns, without account sessions and codes |
| Access log | Unmodified log lines. `account` and `username` are in each line of an account session and in the line of a successful sign-in. They are absent in a VIN session, without a session and after a failed sign-in, also if the typed login exists. After a rename, new lines have the new name and the same account ID. A forged `X-Forwarded-For` or `X-Real-IP` appears only in its own field and never changes `remote_ip`. `session` stays the same at the sign-in and changes at the sign-out. No line has the VIN of an account vehicle, a code, a password, a vehicle name or a file name |
| Chart, with helm-unittest | By default no Secret and no variable. `generateSecret` creates one Secret with `keep` and 32 characters, and the pod refers to it. With a simulated existing Secret the value stays. `existingSecret` creates none and uses its name and key. Both together are refused. A missing `admin` map renders like the default |

## Implementation issues

One PR for each row, with the tests that its row names and the changes of the docs. The account routes exist only in the tests until number 18. Until then, a release has the access of today, with new report IDs.

**Number 1 needs a new database.** After its merge, each running deployment with data refuses to start until the operator replaces its database. Agree on the time with the maintainer, and say it in the release notes.

| # | Content | Needs | Main tests |
| --- | --- | --- | --- |
| 1 | Schema 11 on both databases with `foreign_keys(on)`, refusal of old data, UUIDv7 report IDs, check of IDs in addresses, new tables in the lists of the copy | – | Migration count and version, failed migration, foreign keys, IDs |
| 2 | Consistency check, summary and removal of sessions and codes in backup, restore and copy | 1 | Consistency, migration, copy, backup |
| 3 | `Vehicle.Owner` and the owner condition in every statement, still without accounts | 1 | Owner in every statement |
| 4 | Store: accounts, first admin, sign-in, both kinds of sessions, clean-up, warning for the default password | 1 | First admin, remember me, login changes during the slow check |
| 5 | Store: codes, password, login, role, last admin, deletion of an account | 3, 4 | One-time codes, checks in one transaction, login changes during the slow check, deleted account |
| 6 | Store: `vehicles` with number and name, `inSession` for accounts | 3, 4 | A and B with the same VIN, vehicle number |
| 7 | Server: limits of the counters and of the line for Argon2id, also for the VIN routes | – | Limits |
| 8 | Server: sign-in with **Remember me**, sign-out, session gate, access log | 4, 7 | Remember me, stale sessions, access log |
| 9 | Server: page **Account** with password, login and **Sign out everywhere**, page for codes | 5, 8 | One-time codes, stale sessions |
| 10 | Server: vehicle page, reports, PDFs, tests, trend and profile with an account session | 6, 8 | Every route, A and B with the same VIN |
| 11 | Server: uploads, `.brc`, ZIP and held uploads with an account session | 10 | Same recording, archives and held uploads |
| 12 | My reports with label, filter and pages | 10 | Same ending |
| 13 | Upload from My reports with the selection of a vehicle | 11, 12 | Same ending, archives |
| 14 | Deletion of own reports and empty vehicles | 10 | A deletes the report, vehicle number |
| 15 | Admin: manage accounts. Command `packtrace admin-code` | 9 | Admin, admin changes |
| 16 | Admin: all reports and the list without owner, read only. Numbers in `stats` | 10, 15 | Admin |
| 17 | Admin: assignment of single reports and tests, deletion of reports without an owner | 16 | Assignment |
| 18 | `--access`, variables and creation of the first admin at the start, runbook, README and docs pages | 2, 13, 14, 17 | First admin, protected VIN history |
| 19 | Chart: access setting, `admin` values, generated and existing Secret, schema, chart README | 18 | Chart |
| 20 | After at least one release with `accounts` (D8): schema 12, removal of vehicle passwords and VIN routes | 19 | Migration count and version |

**In parallel:** 7 at any time. After 1: 2, 3 and 4. After 3 and 4: 5 and 6. After 10: 11, 12 and 14. Number 15 can run beside 10 to 14. The numbers 10 to 17 change `index.html` and the route tests, so two open PRs there need a rebase after each merge. The longest chain is 1, 4, 5, 9, 15, 16, 17, 18, 19.
