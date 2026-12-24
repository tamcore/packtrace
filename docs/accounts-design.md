# Proposal: accounts and report ownership

**Status: proposal for [#98](https://github.com/tamcore/packtrace/issues/98). Nothing on this page is implemented.** The current rules are in [Vehicle passwords](passwords.md). The [open decisions](#open-decisions) belong to the maintainer. Where the text needs one of them, it uses the recommended option and names the decision, for example (D3).

**The case to solve.** A uploads a report and sells the car. B later uploads a report for the same VIN. Each sees only their own report. The VIN describes the car and gives no access.

**The design in short.**

- An account has its own vehicles. Each one has a random ID, and `reports.vehicle` holds this ID instead of the digest of the VIN. All present statements for a vehicle already filter by `vehicle`, so they separate two owners of one VIN without a change.
- A VIN or an old vehicle password finds only the digest of the VIN. It can never find a report of an account, in any mode.
- One server setting, `--access`, selects the old access, both, or accounts only. Its default is the behavior of today.
- No new dependency. Passwords, codes, limits and sessions use the mechanisms that vehicles already have.

**Not included:** public signup, e-mail, sharing between accounts, more than two roles, identity from a proxy header.

## Access today

There is one kind of access: a session for one VIN. `VehicleFor` turns a VIN into `Vehicle.Key`, the SHA-256 digest of the VIN. `Unlock` opens a session for this key, with the password if `credentials` has one. Every query and write for a vehicle then filters by the key. `inSession` checks the session again in each write transaction (#80), and `sessionGate` before the first byte of each answer (#82).

These are the places where the VIN decides access or finds data:

| Route or function | Today | With an account session |
| --- | --- | --- |
| `appServer.vehicle`, `Store.Lookup`, used by the routes below | The session row names the VIN digest | The session names the account. The path names a report, a test or a vehicle, and the store returns its vehicle only if the account owns it. Otherwise 404, the same as for an unknown ID |
| `POST /open`: `VehicleFor`, `Credential`, `Unlock` | The VIN, and the password if there is one, opens the history | Not used. Sign-in replaces it |
| `POST /enroll`, `POST /password`: `Enroll`, `SetPassword` | A password for each VIN | Not used. An account has one password for all its vehicles |
| `GET /`: `List`, `Tests`, `Preference`, `Credential` | The history of the VIN | **My reports**, for all vehicles of the account. The present history page moves to `GET /vehicles/{vehicle}` |
| `GET /reports/{id}`, `/pdf`, `/latest`, `/latest/pdf`: `Get`, `Confirmed`, `Dashboard` | `WHERE vehicle=? AND id=?` | Same statements with the vehicle ID |
| `POST /reports/{id}/name`, `/intervals`, `/dashboard`, `/captured`: `writeReport`, `CorrectCapture` | `inSession` with the VIN digest | Same methods. `inSession` checks account and owner |
| `POST /reports`: `join`, `Import`, `imported` | Saves in the open history. `imported` searches it for the same recording | `POST /vehicles/{vehicle}/reports`. The search covers only this vehicle of this account |
| `POST /drop`: `identify`, `Credential`, `admit` | The VIN in the file finds and opens the history | The account comes from the session. The VIN in the file selects or creates a vehicle of this account. `Credential` is not read, so an old password cannot block the upload |
| `GET /drop`, `POST /drop/open`: `park`, `unlock` | A signed-out upload waits for a VIN or a password | Not used |
| `GET /import`, `POST /import`: `waiting`, `held`, `dropVehicle` | One held upload per session, compared with the VIN digest | The same, compared with the vehicle ID. The end of the session drops it |
| `GET /trend`: `Past`, `addConfirmed`, `addReadings`, `markCopies`, `Tests` | All reports of the VIN | `GET /vehicles/{vehicle}/trend`. Same statements with the vehicle ID |
| `/tests…`: `Test`, `Tests`, `AddTest`, `UpdateTest`, `RemoveTest`, `compare` | All tests of the VIN | Same methods. New tests start at `/vehicles/{vehicle}/tests` |
| `POST /profile`: `Remember`, `Forget`, `Preference` | One default per VIN | `POST /vehicles/{vehicle}/profile`. One default per vehicle of an account |
| `throttle.reserve`, `exclusive` | Limit and lock per VIN digest | Limit per login, lock per account |
| `annotate` | Full VIN in the access log | Account ID, see [Access log and privacy](#access-log-and-privacy) |
| `packtrace setup-code`, `packtrace delete` | Find the history by VIN | Reach only old histories. The web pages delete the reports of accounts |

`stats`, `retention`, `backup` and `restore` work on all reports and do not use a VIN. The result of an archive (`notices`) belongs to the session, today and with accounts.

## Data model

One migration, `011.sql` and `pg011.sql`. Schema 10 is the newest today. If another change takes 11 first, use the next number. The migration only adds tables. It does not change a row or a column of schema 10. This is the SQLite form:

```sql
CREATE TABLE accounts (
    id TEXT PRIMARY KEY NOT NULL,       -- UUIDv4, never reused
    login TEXT NOT NULL CHECK (login=lower(login) AND length(login) BETWEEN 3 AND 32),
    role TEXT NOT NULL CHECK (role IN ('admin','user')),
    hash TEXT NOT NULL,                 -- Argon2id, or '' until the first password is set
    created INTEGER NOT NULL
);
CREATE UNIQUE INDEX account_login ON accounts(login);
CREATE TABLE account_codes (            -- like setup_codes
    account TEXT PRIMARY KEY REFERENCES accounts(id),
    digest TEXT NOT NULL,
    expires INTEGER NOT NULL
);
CREATE TABLE account_sessions (
    digest TEXT PRIMARY KEY,
    account TEXT NOT NULL REFERENCES accounts(id),
    expires INTEGER NOT NULL
);
CREATE INDEX session_account ON account_sessions(account);
CREATE TABLE vehicles (
    id TEXT PRIMARY KEY,                -- randomID(), the value in reports.vehicle
    owner TEXT REFERENCES accounts(id), -- NULL after the account is deleted
    vin_digest TEXT NOT NULL,           -- VehicleFor(vin).Key
    suffix TEXT NOT NULL CHECK (length(suffix)=4),
    created INTEGER NOT NULL
);
CREATE UNIQUE INDEX owner_vehicle ON vehicles(owner, vin_digest);
PRAGMA user_version=11;
```

- **Owner of a report.** `reports.vehicle` → `vehicles.id` → `vehicles.owner`. The owner is the account ID, so a changed or reused login changes nothing. `independent_tests.vehicle` and `profile_preferences.vehicle` use the same ID, so one row decides about all data (D1).
- **Two owners, one VIN.** They have two rows in `vehicles`. The unique index covers one owner only. Both databases allow several rows with the owner `NULL`.
- **Old histories** have no row in `vehicles`. Their `reports.vehicle` is a digest of 64 characters. A vehicle ID has 48, so the two can never be equal.
- **Lost reference.** `reports.vehicle` cannot have a foreign key, because old histories have no row to refer to. If a row in `vehicles` is missing, only an admin sees the report. The error closes access and does not open it.
- **SQLite does not enforce foreign keys here**, PostgreSQL does. The statements must create and delete in the right order, and the tests must run on both.
- **Unchanged:** `result`, `first_export`, `second_export`, `profile` and `engine`. A new owner or a recalculation never writes them.
- **Copy to PostgreSQL:** `accounts` and `vehicles` go into `copiedTables`, `account_codes` and `account_sessions` into `grantTables`.

### Account IDs and PostgreSQL scale-out

Packtrace generates an immutable [UUIDv4](https://www.rfc-editor.org/rfc/rfc9562.html#section-5.4) for each account, including the first admin, using Go's `crypto/rand`. Independent writers need no shared sequence. The ID contains no login, VIN or shard number. A primary key collision must never attach a new account to an existing one.

Use canonical lowercase UUID text in SQLite and the native [`uuid` type](https://www.postgresql.org/docs/current/datatype-uuid.html) in PostgreSQL for `accounts.id`, `account_codes.account`, `account_sessions.account` and `vehicles.owner`. Preserve the same value through copy, backup, restore and rebalancing. Vehicle IDs and session tokens keep their existing formats.

Schema 11 runs on one database. The following changes would prepare PostgreSQL for multiple nodes.

- Keep a global account directory for unique logins, session lookup and the last-admin check. A table [partitioned by account ID](https://www.postgresql.org/docs/current/ddl-partitioning.html#DDL-PARTITIONING-DECLARATIVE-LIMITATIONS) cannot enforce `UNIQUE(login)` on its own.
- Distribute owned data by a hash of the full account UUID. Keep each account's vehicles, reports, tests and preferences together. Resolve the account from the session and include its ID in queries and joins. The database or router maps partitions to nodes. Moving a partition leaves IDs intact.
- Before distribution, add an account ID column to each table that needs one. Backfill it from the verified owner (D1). Include it in primary and unique keys and in foreign keys between those tables. Check counts and ownership before switching reads. Keep unassigned data separate and admin-only. Treat reassignment between accounts as a move that must preserve the report and revoke the previous owner's access.
- Plan cluster-wide coordination for admin changes and transfers before enabling multiple writers. PostgreSQL table partitioning alone does not distribute data across servers.

## Accounts and sessions

### First admin

On the first start with `--access both` or `--access accounts` and an empty accounts table, Packtrace creates one admin before accepting requests. No setup command or code is needed.

- With neither variable set, the initial credentials are `admin:admin`. Sign in with username `admin` and password `admin`. In **Account settings** you can change the username and password. Change the default password before exposing the service to other people. The default is the only exception to the 12 to 128 character rule for new passwords.
- To choose the credentials in advance, set both `PACKTRACE_ADMIN_USER` and `PACKTRACE_ADMIN_PASS` in the container environment before that first start. Supply the password through a secret. If either variable is set, both values must be present and valid. Otherwise startup fails with a configuration error. Never print the values or fall back to the default on error.

Check for an empty accounts table and insert the admin in one serialized transaction. Store only the Argon2id password hash. Once an account exists, ignore the variables. Restarting, switching modes or renaming the admin never resets credentials or creates a second admin. The operator can remove the variables after setup.

**Recovery.** If no admin can sign in, `packtrace admin-code --login NAME` on the host issues a one-time code valid for 24 hours for an existing admin only. It cannot create an account or promote a user.

### Account management and sessions

**Other accounts.** An admin creates an account with a login and a role. The page shows the one-time code once. The admin gives it to the person through a private channel. A forgotten password uses the same way. A new code replaces an old one, as in `IssueSetupCode`. The old password works until the code is used (D5).

**Sign-in.** It reuses `HashPassword`, `VerifyPassword`, the two Argon2id slots and `throttle` with 5 attempts per login and minute. An unknown login, or an account without a password, costs the same Argon2id work on a fixed hash and gets the same message. So the answer and its time do not show whether a login exists. The limit is per login only: a client that changes the login each time can keep both slots busy. The proxy must limit the sign-in route.

**Session.** A random token in the same cookie as today, so a browser has either a vehicle session or an account session, and the `binding` of the forms works unchanged. Sign-in always creates a new token. A session ends after 12 hours (D6), at sign-out, and at each change below. It is never extended.

| Event | Ends |
| --- | --- |
| Sign-out | This session |
| New password, by the user or with a code | All sessions of the account. The browser that made the change gets a new one |
| Changed role | All sessions of the account |
| Deleted account | All sessions and codes of the account |
| Report assigned to another account | All sessions of the previous owner |
| New login | Nothing. The ID stays |
| Restore | All account sessions and codes, see [Backup and restore](#backup-and-restore) |

**Last admin.** The app refuses to delete an admin or to remove the role if no other admin with a password remains. The check is in the same transaction as the change.

**Roles.** A user creates, views, changes and deletes their own reports, tests and vehicles. An admin does the same with their own data. In addition, an admin manages accounts, reads all reports, assigns a report to an account, and deletes reports without an owner. An admin cannot edit or delete a report of another account (D7). No route returns the original files, for any role.

### Checks inside the write transaction

`Vehicle` gets the field `Owner`. The signatures of the store methods stay the same. `inSession` accepts a write if one of these is true, in the transaction and with the time after the wait (`clock`):

```sql
SELECT EXISTS(SELECT 1 FROM sessions WHERE digest=?1 AND vehicle=?2 AND expires>?3)
    OR EXISTS(SELECT 1 FROM account_sessions s JOIN vehicles v ON v.owner=s.account
              WHERE s.digest=?1 AND v.id=?2 AND s.expires>?3)
```

A second function, `asAdmin`, does the same for the changes that only an admin can make. It needs a live session of an account that has the role `admin` now.

`sessionGate` stays as it is, and `SessionEnd` also looks into `account_sessions`. Each event above deletes the session, so an answer that is still in preparation gets 401 and no data. This includes a PDF, and a page of an admin who lost the role.

### Simultaneous requests

Writes of an account take the lock of the account in `exclusive`, not of the vehicle. SQLite has one writer anyway.

| Race | Lock | Result |
| --- | --- | --- |
| Write against sign-out or new password | Account | The write finishes first, or gets `ErrDenied` and changes nothing |
| Write against changed role, deleted account or assignment | `everything` | The same |
| Two admins remove the role from each other | `everything` | One succeeds. The other is refused, because its session ended with the role |
| Sign-in against new password or deletion | Account, `everything` | The session is created only if the checked hash is still stored, as in `Unlock` |
| One code used twice | Account | One succeeds, as in `Enroll` |
| Same recording uploaded twice by one account | Account | One report. The second upload opens it |
| Same recording uploaded by two accounts | None in common | Two reports |

`everything` also stops all other writes for a moment. This is acceptable, because these actions are rare.

## Isolation

The vehicle ID gives the separation. This is the result for A and B with the same VIN:

| Function | Result |
| --- | --- |
| Lists, filter, admin view | My reports selects by `vehicles.owner`. The filter accepts only vehicles of the account. The admin view of all reports is a separate page that names the owner of each report |
| Direct links, edits, deletion, recalculation, PDF | The answer for a report of another account is the 404 for an unknown ID |
| Original files | Each upload stores its own bytes. Accounts share nothing, so a deletion cannot remove the file of another account |
| Archives and held uploads | Bound to the session as today. The vehicle is one of the account. The save checks the owner again |
| Duplicate detection (`imported`, `markCopies`) | Compares only within one vehicle ID. B gets a new report and no hint that A has the same file |
| Trends, comparison, tests | Read one vehicle ID |
| Profile default | One row per vehicle ID. A new owner starts with the automatic selection |
| New vehicle | Works for each valid VIN. The app never says that another account has it |
| Old password of the VIN | Not read for an account |

**What stays shared.** The limits for held uploads and for Argon2id are for the whole server. A 503 shows that the server is busy, and nothing about whose upload it is.

**New access.** An admin sees all reports in the browser, also those of histories with a vehicle password. Today only a person with access to the host can do that. [Vehicle passwords](passwords.md) must say this when accounts are active.

### My reports

`GET /` after sign-in shows the reports and the entered battery tests of all vehicles of the account, newest first, 100 per page, with the upload at the top and a filter for one vehicle. A `.brc` or ZIP file selects its vehicle by its VIN. TXT and CSV files have no VIN, so the user selects a vehicle or adds one with its VIN. A recording without a valid VIN is imported on the page of the vehicle.

A vehicle is shown as "VIN ending 0001" with the date when it was added, because two vehicles of one account can have the same ending. Addresses contain the random ID, never the VIN.

The deletion of a report in the browser is new. It has a confirmation page like a battery test and uses `removeReport` in `inSession`. A vehicle without reports and tests can be removed. VIN sessions do not get this function, because everyone who knows the VIN of an unprotected vehicle can have one.

## Rollout

`serve --access` has three values. The Helm chart gets the same setting.

| Value | VIN and vehicle password | Accounts |
| --- | --- | --- |
| `vin` (default) | As today | No routes. Account sessions are ignored |
| `both` | As today, for old histories (D2) | Active |
| `accounts` | No routes. VIN sessions are ignored. Only admins see old histories | Active |

| Step | Action | Way back | Cost of the way back |
| --- | --- | --- | --- |
| 1 | `packtrace backup`, or `pg_dump`. Test the restore | – | – |
| 2 | Install the release with schema 11. Access stays `vin` | Older release and the backup from step 1 | All changes since the backup are lost, because older binaries refuse schema 11 in `migrate` and `upgradePostgres` (D9) |
| 3 | Choose [first admin](#first-admin) credentials, start with `--access both`, sign in and replace any default password before opening access | `--access vin` | No data is lost. Reports of accounts are hidden until accounts are active again. They never appear under the VIN |
| 4 | Assign or delete the old reports. `packtrace stats` shows how many are left | Assign the report to the correct account | An assigned report cannot go back to the VIN, because everyone who knows the VIN could then read it. A deleted one is only in the backup |
| 5 | `--access accounts` | `--access both` | None |
| 6 | Later release with schema 12: delete `credentials`, `setup_codes` and `sessions`, and remove the VIN routes (D8) | Older release and a new backup | All changes since that backup are lost |

Steps 1 to 5 delete no vehicle password. Step 6 needs its own decision.

### Reports without an owner

Two kinds exist: reports of old histories, and reports whose account was deleted. An admin sees both in one list and can assign or delete each report or battery test on its own. One old history can contain reports of a previous and of the present owner of the car. So the admin always selects the reports and never moves a whole history unseen.

- **No automatic claim.** No VIN, first sign-in, vehicle password or equal file gives an owner. The admin confirms the owner outside the app, as for a setup code today (D4).
- **Old histories** store only the digest of the VIN. The admin enters the VIN for the assignment, and the server compares the digest. This prevents a wrong selection and gives the last four characters for the new vehicle.
- **The assignment** runs under `everything`: check the admin and the target account, find or create the vehicle of the account, set `vehicle` of the selected reports and tests, and end the sessions of the VIN or of the previous owner. The report ID, the result, the files, confirmations, readings and the capture date stay. A remembered profile is not assigned. It is deleted when the last report leaves the history, like today with the last deletion.

### Deleted accounts

The confirmation page shows the number of reports and tests. The deletion removes the account, its sessions and its codes, and sets `vehicles.owner` to `NULL`. Only admins see the reports until one of them assigns or deletes them (D3). A new account with the same login has another ID and sees nothing of them. `retention` removes the original files of these reports like all others.

### Backup and restore

- `backup` and `restore` compare the new tables through `sameSchema` without more code. Their summary gets the number of accounts and of reports without an owner.
- A backup contains logins, password hashes and roles. The advice to encrypt it stays.
- A restore brings back accounts, roles and passwords that were changed or deleted after the backup. It therefore deletes all rows of `account_sessions` and `account_codes`, so that a deleted user has no open session. The admin must repeat later deletions and changes. After `pg_restore`, the operator deletes these rows with SQL before the start. The runbook must contain the statements.
- A backup from before schema 11 has no accounts. After its restore, start again with step 3.

## Access log and privacy

- A request in an account session logs `account` with the account ID. It logs no login and no VIN (D10). Vehicle sessions log `vin` as today, as decided in #40 and #69.
- A failed sign-in logs no login, because users sometimes type a password there. Codes, passwords, tokens, form values and file names are never logged.
- Admin actions are visible as method, path with the ID of the account or report, status and the ID of the admin. No second log is necessary.
- A login has 3 to 32 of the characters `a-z`, `0-9`, `.`, `_` and `-`. It needs no real name and no e-mail address, and the page must say so.
- The database links an account to digests of VINs. Somebody with the database can guess the VIN of a digest, so this is personal data. The deletion of an account removes the link.
- `no-store`, the content security policy, the check of the origin, `--secure-cookies` and the rule of one replica stay.

## Test plan

Synthetic data only: `TEST0000000000001`, and `TEST0000000010001` with the same ending. All tests run on SQLite and PostgreSQL, except the tests of files and old SQLite schemas.

| Case | Check |
| --- | --- |
| A and B with the same VIN | Each list, page, PDF, trend, comparison, test and profile default contains only its own canary text. Each ID of the other account gives the same 404 as an unknown ID, for `GET` and `POST` |
| Second VIN with the same ending, several vehicles per account | Lists, filter and uploads never mix them |
| Same recording from A and B | Two reports, two stored files, no "already saved" for B. The second upload by A finds the report of A |
| A deletes the report | The rows, the files, the PDF and the recalculation of B are unchanged |
| Every route | `webWrites` and `vehicleAnswers` also run with an account session. A new route without a case fails in `TestEveryChangingRouteIsKnown` and `TestEveryAnswerIsKnown` |
| Stale sessions | Each event of the table in [Accounts and sessions](#accounts-and-sessions), and expiry, between the first check and the write or the first byte: 401, no data, no change |
| Write methods and locks | `allWrites` contains the new methods. One test for each row of [Simultaneous requests](#simultaneous-requests) |
| First admin | Start with each account mode, with defaults and with both overrides. Only the chosen credentials work. Reject incomplete overrides without logging values. VIN-only mode creates no admin. Concurrent starts create exactly one |
| Admin changes | Change the username and password, restart with different or absent overrides and switch modes. Only the new credentials work, the ID stays the same and no extra admin appears. Recovery rejects unknown and non-admin logins |
| Account IDs | Generate UUIDv4 IDs independently. Verify login reuse gets a fresh ID and copy and restore preserve IDs and references. In a PostgreSQL hash partition test, verify rows for one account route together and different accounts can share a partition without sharing access |
| Admin | Sees all reports and tests, cannot edit or delete those of others, sees own reports separately. Nobody can remove the last admin. A user gets 404 on each admin route |
| Old protected history | In `both`, it opens with its password only, and shows no report of an account with the same VIN. Its password neither opens nor blocks reports of an account. In `accounts`, its routes do not exist |
| Assignment and deleted account | Only selected reports move. A wrong VIN is refused. Old sessions end. A reused login sees nothing |
| Archives and held uploads | Mixed VINs save nothing. B cannot see a held upload of A, and it ends with the session |
| Migration, copy, backup | For each old table the same number of rows and the same SHA-256 of all columns before and after. Equal schemas, refusal by an older schema version, complete copy without sessions and codes, restore without old account sessions |
| Access log | Unmodified log lines of sign-in, failure, upload and admin actions contain no login, VIN, code or file name |

## Implementation issues

In this order, one PR each. `--access` comes with issue 10, so a release before it behaves as today. But the first release after issue 1 has schema 11 and the cost of step 2.

| # | Content | Needs |
| --- | --- | --- |
| 1 | Schema 11 for both databases, copy, backup and restore, migration checks | – |
| 2 | Store: UUIDv4 account IDs, first admin creation, codes, sign-in, sessions, last admin, locks | 1 |
| 3 | Store: `vehicles`, `Vehicle.Owner`, `inSession` for accounts, isolation tests with one VIN | 2 |
| 4 | Server: sign-in, sign-out, code page, username and password changes, session gate, limits, access log | 2 |
| 5 | Server: vehicle page, reports, PDFs, tests, trend and profile with an account session | 3, 4 |
| 6 | Server: uploads, `.brc`, ZIP and held uploads with an account session | 5 |
| 7 | My reports with filter, pages and upload. Deletion of own reports and empty vehicles | 6 |
| 8 | Admin: manage accounts. Recovery for existing admins with `packtrace admin-code` | 4 |
| 9 | Admin: all reports, list without owner, assignment, deletion. Numbers in `stats` | 7, 8 |
| 10 | `--access` in the command and the chart, first admin environment variables and startup, runbook, updated README and docs pages | 9 |
| 11 | After a separate decision: schema 12, removal of vehicle passwords and VIN routes | 10 and D8 |

#87 and #93 do not depend on this. They change the pages of the VIN access, which stay in `vin` and `both`.

## Open decisions

None of these is decided. "Recommended" is the opinion of this proposal.

| | Question | Options and consequence | Recommended |
| --- | --- | --- | --- |
| D1 | Where is the owner stored? | **a)** Only in `vehicles.owner`, which each report refers to. One place, and no change to old tables. **b)** Also as a column `reports.owner`, which follows the text of #98 literally. Simpler queries for lists, but two values that must always agree, and a changed table. **c)** Only as a column on `reports`, `independent_tests` and `profile_preferences`, beside the VIN digest. Every statement then needs a second condition, and one that is forgotten shows data of another owner | a |
| D2 | What can VIN access do in `both`? | **a)** Everything as today. No user loses a function, but new reports without an owner can appear. **b)** Read only. The number of old reports only falls, but owners without an account cannot upload | a, with a short transition |
| D3 | What happens to the reports of a deleted account? | **a)** They stay for admins until assigned or deleted. Nothing is lost by mistake, but data of a former user stays until somebody acts. **b)** They are deleted with the account. Best for privacy, but final. **c)** The admin selects a or b at each deletion. One more path to test | a, as suggested in #98 |
| D4 | How does an old report get an owner? | **a)** Only an admin assigns it. Manual work for each history. **b)** Also a signed-in user who knows the vehicle password. Less work, but a previous owner can claim the reports of the present one, and open histories have no password | a |
| D5 | How do accounts after the first admin get their first password? | **a)** One-time code, valid for 24 hours. The admin never knows the password. **b)** The admin sets a password. One table less, but two people know it, and it can stay unchanged | a |
| D6 | How long does an account session last? | **a)** 30 minutes, as for a vehicle. Safe on shared devices, but many sign-ins. **b)** 12 hours, fixed. An open browser on a shared device stays signed in for that time. **c)** Extended with each request. Comfortable, but page views then write to the database | b |
| D7 | What can an admin do with reports of other accounts? | **a)** Read them, and assign them to another account. This corrects a wrong assignment, but moves a report without its owner. **b)** Read only. A wrong assignment can then be corrected only after the deletion of the account. **c)** Also edit and delete. Helps with support, but changes data without the owner | a |
| D8 | When do vehicle passwords end? | **a)** Never. The old code and its tests stay forever. **b)** With schema 12, after at least one release in which the maintainer runs `accounts` and `stats` shows no old history. **c)** Together with schema 11. No transition | b. Then `accounts` also becomes the only mode |
| D9 | How can the operator go back from schema 11 to an older release? | **a)** Only with the backup. This is the rule today, and changes since then are lost. **b)** Also with documented SQL that drops the four new tables and sets version 10. This keeps old histories without loss, because schema 11 changes no old table. But it deletes all accounts, their reports stay in the database without access, and it weakens the rule of forward-only migrations | a |
| D10 | What does the log contain for an account session? | **a)** The account ID, no VIN. **b)** Also the full VIN, as in #40. The database must then store the full VIN of each vehicle permanently. Today it does so only for sessions | a |
