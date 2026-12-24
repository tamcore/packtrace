# Accounts and report ownership

**Status: approved design for [#98](https://github.com/tamcore/packtrace/issues/98), decided by the maintainer on 2026-12-24. Only numbers 1 to 8 of the [implementation issues](accounts-plan.md#implementation-issues) are implemented: the tables, the report IDs, the checks in backup, restore and copy, the owner in every statement, the accounts and their vehicles in the store, and the sign-in with its limits and log fields. The server has no setting for them yet, so no account works.** The rules that apply today are in [Vehicle passwords](passwords.md). The [decisions](#decisions) are at the end, and the text refers to them, for example (D3). Two more pages belong to it: [rollout and operation](accounts-rollout.md), and the [test plan and implementation issues](accounts-plan.md).

**The case to solve.** A uploads a report and sells the car. B later uploads a report for the same VIN. Each sees only their own report. The VIN describes the car and gives no access.

**The design in short.**

- Every report has an owner, the ID of an account. The owner is also on every table that belongs to a report or a vehicle, and every statement on these tables checks it.
- An account has its own vehicles. Each one has a random ID, and `reports.vehicle` holds this ID instead of the digest of the VIN. So a statement needs the correct owner and the correct vehicle.
- A VIN or a vehicle password finds only the digest of the VIN. It can never find a report of an account, in any mode.
- One server setting, `--access`, selects the VIN access, both, or accounts only. Its default is the behavior of today.
- No new dependency. Passwords, codes, limits and sessions use the mechanisms that vehicles already have. The IDs come from the package `uuid` of the Go standard library.

**Not included:** public signup, e-mail, sharing between accounts, more than two roles, a lock for an account without its deletion, identity from a proxy header.

## Access today

There is one kind of access: a session for one VIN. `VehicleFor` turns a VIN into `Vehicle.Key`, the SHA-256 digest of the VIN. `Unlock` opens a session for this key, with the password if `credentials` has one. Every query and write for a vehicle then filters by the key. `inSession` checks the session again in each write transaction (#80), and `sessionGate` before the first byte of each answer (#82).

These are the places where the VIN decides access or finds data:

| Route or function | Today | With an account session |
| --- | --- | --- |
| `appServer.vehicle`, `Store.Lookup`, used by the routes below | The session row names the VIN digest | The session names the account. The path names a report, a test or a vehicle, and the store returns it only with the owner of the session. Otherwise 404, the same as for an unknown ID |
| `POST /open`: `VehicleFor`, `Credential`, `Unlock` | The VIN, and the password if there is one, opens the history | Not used. Sign-in replaces it |
| `POST /enroll`, `POST /password`: `Enroll`, `SetPassword` | A password for each VIN | Not used. An account has one password for all its vehicles |
| `GET /`: `List`, `Tests`, `Preference`, `Credential` | The history of the VIN | **My reports**, for all vehicles of the account. The present history page moves to `GET /vehicles/{vehicle}` |
| `GET /reports/{id}`, `/pdf`, `/latest`, `/latest/pdf`: `Get`, `Confirmed`, `Dashboard` | `WHERE vehicle=? AND id=?` | Owner, vehicle and ID |
| `POST /reports/{id}/name`, `/intervals`, `/dashboard`, `/captured`: `writeReport`, `CorrectCapture` | `inSession` with the VIN digest | Same methods. `inSession` checks the account and its vehicle, the statement checks the owner |
| `POST /reports`: `join`, `Import`, `imported` | Saves in the open history. `imported` searches it for the same recording | `POST /vehicles/{vehicle}/reports`. The search covers only this vehicle of this owner |
| `POST /drop`: `identify`, `Credential`, `admit` | The VIN in the file finds and opens the history | The account comes from the session. The VIN in the file selects or creates a vehicle of this account. `Credential` is not read, so an old password cannot block the upload |
| `GET /drop`, `POST /drop/open`: `park`, `unlock` | A signed-out upload waits for a VIN or a password | Not used |
| `GET /import`, `POST /import`: `waiting`, `held`, `dropVehicle` | One held upload per session, compared with the VIN digest | The same, compared with owner and vehicle ID. The end of the session drops it |
| `GET /trend`: `Past`, `addConfirmed`, `addReadings`, `markCopies`, `Tests` | All reports of the VIN | `GET /vehicles/{vehicle}/trend`, with owner and vehicle ID |
| `/tests…`: `Test`, `Tests`, `AddTest`, `UpdateTest`, `RemoveTest`, `compare` | All tests of the VIN | Same methods with the owner. New tests start at `/vehicles/{vehicle}/tests` |
| `POST /profile`: `Remember`, `Forget`, `Preference` | One default per VIN | `POST /vehicles/{vehicle}/profile`. One default per vehicle of an account |
| `throttle.reserve`, `exclusive` | Limit and lock per VIN digest | Limit per login, lock per account |
| `annotate` | Full VIN in the access log | Account ID and username, see [Access log and privacy](#access-log-and-privacy) |
| `packtrace setup-code`, `packtrace delete` | Find the history by VIN | Reach only VIN histories. The web pages delete the reports of accounts |

`stats`, `retention`, `backup` and `restore` work on all reports and do not use a VIN. The result of an archive (`notices`) belongs to the session, today and with accounts.

## Data model

One forward-only migration, `011.sql` and `pg011.sql`, or the next free number. It adds the account tables, and it creates the six tables with report or vehicle data again, with the owner and with UUIDv7 report IDs. Data from before schema 11 is not converted (D9). If one of the old tables has a row, the migration stops before any change, and the message tells the operator to start with a new database. This is the SQLite form:

```sql
CREATE TABLE accounts (
    id TEXT PRIMARY KEY NOT NULL,       -- UUIDv7, never reused
    login TEXT NOT NULL CHECK (login=lower(login) AND length(login) BETWEEN 3 AND 32),
    role TEXT NOT NULL CHECK (role IN ('admin','user')),
    hash TEXT NOT NULL,                 -- Argon2id, or '' until the first password is set
    last_vehicle INTEGER NOT NULL CHECK (last_vehicle >= 0), -- the last number given to a vehicle, never decreases
    created INTEGER NOT NULL
);
CREATE UNIQUE INDEX account_login ON accounts(login);
CREATE TABLE account_codes (            -- like setup_codes
    account TEXT PRIMARY KEY NOT NULL REFERENCES accounts(id),
    digest TEXT NOT NULL,
    expires INTEGER NOT NULL
);
CREATE TABLE account_sessions (
    digest TEXT PRIMARY KEY NOT NULL,
    account TEXT NOT NULL REFERENCES accounts(id),
    expires INTEGER NOT NULL            -- 12 hours or 30 days after the sign-in
);
CREATE INDEX session_account ON account_sessions(account);
CREATE TABLE vehicles (
    id TEXT PRIMARY KEY NOT NULL,       -- randomID()
    owner TEXT REFERENCES accounts(id), -- NULL after the account is deleted
    vin_digest TEXT NOT NULL,           -- VehicleFor(vin).Key
    suffix TEXT NOT NULL CHECK (length(suffix)=4),
    number INTEGER NOT NULL CHECK (number > 0), -- "Vehicle 2", see My reports
    name TEXT CHECK (name IS NULL OR length(name) BETWEEN 1 AND 80),
    created INTEGER NOT NULL
);
CREATE UNIQUE INDEX vehicle_owner ON vehicles(owner, id);
CREATE UNIQUE INDEX owner_vehicle ON vehicles(owner, vin_digest);
CREATE UNIQUE INDEX owner_number ON vehicles(owner, number);
CREATE TABLE reports (
    id TEXT PRIMARY KEY NOT NULL,       -- UUIDv7
    owner TEXT REFERENCES accounts(id), -- NULL in a VIN history and after the account is deleted
    vehicle TEXT NOT NULL,              -- vehicles.id, or the VIN digest in a VIN history
    created INTEGER NOT NULL,
    result BLOB NOT NULL,
    engine TEXT NOT NULL,
    first_export BLOB NOT NULL,
    second_export BLOB,
    name TEXT CHECK (name IS NULL OR length(name) BETWEEN 1 AND 80),
    inputs_expired INTEGER,
    profile TEXT NOT NULL CHECK (json_valid(profile)),
    FOREIGN KEY (owner, vehicle) REFERENCES vehicles(owner, id) DEFERRABLE INITIALLY DEFERRED
);
CREATE UNIQUE INDEX report_owner ON reports(owner, id);
CREATE INDEX owner_history ON reports(owner, created DESC);
CREATE INDEX vehicle_history ON reports(vehicle, created DESC);
CREATE TABLE captures (
    report TEXT PRIMARY KEY NOT NULL REFERENCES reports(id),
    owner TEXT REFERENCES accounts(id),
    captured TEXT NOT NULL CHECK (captured IS date(captured)),
    created INTEGER NOT NULL,
    FOREIGN KEY (owner, report) REFERENCES reports(owner, id) DEFERRABLE INITIALLY DEFERRED
);
```

The other tables keep their columns and get the same two parts. The script drops the six old empty tables first and ends with the new version.

| Table | Column after the key | Additional foreign key |
| --- | --- | --- |
| `confirmations`, `dashboards` | `owner`, nullable, refers to `accounts(id)` | `(owner, report)` to `reports(owner, id)`, deferred |
| `independent_tests`, `profile_preferences` | The same | `(owner, vehicle)` to `vehicles(owner, id)`, deferred |

- **PostgreSQL** has the same tables, with `BIGINT`, `BYTEA`, `DOUBLE PRECISION`, native `uuid` for all account and report IDs, and the checks for JSON and dates as in `pg010.sql`.
- **The database refuses a wrong owner.** A report of A cannot refer to a vehicle of B, and a confirmation of A cannot refer to a report of B. The keys are checked at the end of the transaction, so an assignment can change the rows in any order. SQLite checks them only with `foreign_keys(on)`, which the data source name of `Open` must set. This is possible now, because no old rows without a report exist.
- **One case remains.** A foreign key with `NULL` in one column is not checked. A child without an owner beside a report with an owner is therefore possible for the database. The user then misses an entry, and nobody else sees it. The store never writes this, and a [consistency check](accounts-rollout.md#backup-and-restore) finds it.
- **Two owners, one VIN.** They have two rows in `vehicles`. The unique indexes cover one owner only. Both databases allow several rows with the owner `NULL`.
- **VIN histories** have the owner `NULL` and no row in `vehicles`. Their `vehicle` is a digest of 64 characters. A vehicle ID has 48, so the two can never be equal.
- **Unchanged:** a new owner, a new name or a recalculation never writes `result`, `first_export`, `second_export`, `profile` or `engine`.
- **Copy to PostgreSQL:** `accounts` and `vehicles` come first in `copiedTables`. `account_codes` and `account_sessions` go into `grantTables`.

### Owner in every statement

`Vehicle` gets the field `Owner`, which is empty for a VIN history. The signatures of the store methods stay the same. Every statement on the seven tables with an owner has the condition `owner IS NOT DISTINCT FROM ?` beside its condition for the vehicle or the report. It is true for two equal IDs and for two `NULL`, on both databases. So a VIN session finds only rows without an owner, and an account only its own rows.

- `insert` writes the owner of the vehicle that `inSession` has just checked.
- A confirmation, a reading and a capture date copy the owner from their report with `INSERT … SELECT … FROM reports`, as `Confirm` and `SetDashboard` do today. `CorrectCapture` must change to this form.
- A deletion uses the same condition for the report and for its children.
- Lists of an account select by `owner` and read the IDs of one page from the index `owner_history` first. SQLite keeps a sort of complete reports in memory, see [Development](development.md).

### Account and report IDs

Every account and every report gets a UUIDv7 from `uuid.NewV7` of the Go standard library, also a report of a VIN history. The ID needs no shared counter, so several nodes can create IDs. New IDs are near each other in the index. The order is not exact between nodes, so lists still sort by `created`.

- The ID shows the approximate time of the upload or of the account, and nothing about the login or the VIN. It is no secret and gives no access. The page [Operator data lifecycle](operations.md) says today that a report ID is random, which must then change.
- An equal ID fails at the primary key. It never replaces a row.
- An ID from an address is parsed and must be in the canonical lower-case form. Any other text gets the 404 of an unknown report.
- The ID stays the same on edits, recalculation, assignment, copy, backup and restore.
- Vehicle IDs, test IDs, session tokens and codes keep their random format. Never use a UUIDv7 for a token.

**All data of an account stays together** (D1). Its vehicles, reports, confirmations, readings, capture dates, tests and profile defaults have the same owner. The search for duplicates, the PDFs, the trend and all lists read rows of one owner only. The unique indexes for the VIN and the number start with the owner. Copy, backup and restore keep the owner of each row and [check it](accounts-rollout.md#backup-and-restore). An assignment moves a report with all its rows in one transaction.

**Several PostgreSQL nodes** are not part of schema 11. The owner column prepares them: hash the complete account ID, so that all rows of an account are on one node. Before that, these steps are necessary: add the owner to the primary keys, keep reports without an owner in a separate place, keep one global table for logins, sessions and the check of the last admin, and coordinate assignments between nodes. Moving an account to another node changes no ID.

## Accounts and sessions

### First admin

On the first start with `--access both` or `accounts` and an empty accounts table, Packtrace creates one admin before it accepts requests.

- With no variable set, the credentials are `admin:admin`. This is the only exception to the rule of 12 to 128 characters for a password. It is only the built-in default: the variables with this password are refused.
- With `PACKTRACE_ADMIN_USER` and `PACKTRACE_ADMIN_PASS`, the operator selects both. If one is set, both must be present and valid. Otherwise the start fails with a message that names the variables and not their values.

**Risk of the default password.** While it is active, everyone who reaches the server can take it over completely. This person can sign in as admin, read all reports, also those of VIN histories with a password, manage accounts, and change the password so that you lose the access. A sign-in with the default password has all rights of an admin, and nothing enforces a change (D11). To change it is the responsibility of the user, at any time under **Account**. **Before the server can be reached from a network**, set both variables for the first start, or sign in locally and change the password. README, the runbook and the chart README must say this. At each start, the server compares the stored hashes of the admins with the default password and logs a warning if one matches. The warning contains no login.

| Case | Behavior on SQLite and PostgreSQL |
| --- | --- |
| Restart | The account and its hash stay. Nothing is reset |
| Variables added, changed, removed or invalid after an account exists | Ignored. They are not checked and do not stop the start |
| Two first starts at the same time | Each process computes its hash, then takes `everything`, and inserts the admin only if `accounts` is empty. Exactly one admin exists. If the variables differ, the first process decides |
| Failure before the commit | No account. The next start tries again |
| `--access vin` | Reads no variables and creates no admin |
| Restore of a backup without accounts | The next start with accounts creates the first admin again, by the same rules |

**Recovery.** `packtrace admin-code` on the host lists the logins of the admins. With `--login NAME` it issues a one-time code valid for 24 hours, for an existing admin only. It cannot create an account or promote a user. If somebody else has changed the password of the first admin, use it, and then check all accounts and assignments.

### Codes and passwords

**Other accounts.** An admin creates an account with a login and a role. The page shows a one-time code once. The admin gives it to the person through a private channel. A forgotten password uses the same way (D5). The code has 80 random bits, as in `IssueSetupCode`. Only its SHA-256 digest is stored, and an account has at most one.

| Event | Code |
| --- | --- |
| A new code is issued | Replaces the old one, which stops working at once. The password and the sessions stay until the new code is used |
| The code is used | Deleted in the transaction that stores the new password |
| The user changes the password | Deleted in the same transaction, as in `SetPassword` |
| The role changes, or the account is deleted | Deleted |
| 24 hours pass | Refused. The time is read after the wait for the lock |
| A wrong code, or a failed or interrupted change | Stays as it was |

**Checks in one transaction.** The slow password check runs before the transaction. The transaction then checks that nothing changed since:

| Request | Condition in the transaction | Then |
| --- | --- | --- |
| Sign-in | The submitted login still belongs to the same account ID, and its stored hash is still the one that was verified | Insert the session |
| New password or login under **Account**, both with the present password | The session is live, and the stored hash is still the one that was verified | For a password: store the hash, delete the code and all sessions, insert a new session of 12 hours |
| Use of a code | The submitted login still belongs to the same account ID. Delete exactly one row with this ID, this digest and an end in the future | The same as for a password |

A sign-in and a code find the account by its login before the slow work. Meanwhile the account can get another login, and the old login can go to another account. So both statements check ID and login together, and each must change exactly one row. The login is the submitted one in lower case:

```sql
INSERT INTO account_sessions SELECT ?1,id,?2 FROM accounts WHERE id=?3 AND login=?4 AND hash=?5;
DELETE FROM account_codes WHERE account=?1 AND digest=?2 AND expires>?3
    AND EXISTS(SELECT 1 FROM accounts WHERE id=?1 AND login=?4);
```

If a condition fails, nothing changes for any account: no session, no used or changed code, no new hash. The user gets the generic message. A change of only the username ends no session.

The other flows have no such gap. **Account** uses the ID from the session. The pages of an admin send the account ID, also for an assignment, never the login. The store creates an account and its first code in one transaction, and only for a session of an admin. `packtrace admin-code` finds the login, checks the role and stores the code in one transaction under `everything`. The first start searches no login, and the unique index refuses a login that exists.

The code is also checked before the new password is hashed, as in `claim`, so a wrong code causes no Argon2id work.

**Pages of an admin.** `GET /admin/accounts` lists the accounts, and its form adds one with `POST /admin/accounts`. `GET /admin/accounts/{id}` has the forms for a new code, a username and a role: `POST` to `/code`, `/username` and `/role` below this address. `GET` and `POST /admin/accounts/{id}/delete` ask and delete. A user gets the 404 of an unknown address, and a request without an account session gets 401. A code is only in the answer of the request that issued it. **The own account of an admin** gets no code and no username there, only on the page **Account** with the present password. Otherwise a stolen session of an admin could replace the password of this admin.

**Admin access needs the present password.** An admin enters the own present password to create an account with the role admin, to give this role to an account, and to issue a code for an account that is an admin. Otherwise a stolen session could create or take over a second admin, and with it the first account. The attempts have the limit of the page **Account**. The transaction of the write reads the role of the account and checks the hash of the password again. All other actions need no password: accounts and codes for users, a new username, the role user and the deletion. `packtrace admin-code` does not change. If the account already has the role, nothing changes, and its sessions and its code stay.

**Pages.** `GET /account` has three forms: `POST /account/password` and `POST /account/username` with the present password, and `POST /account/sign-out` for **Sign out everywhere**. A person with a code uses `GET` and `POST /code` with the username, the code and the new password. The page **Account** says if a username is taken or has a wrong form only after the check of the present password. Each form of an account is bound to its session, as the forms of a vehicle are. A form of another session gives 409 and changes nothing.

**Limits.** The app itself enforces them, without help from a proxy:

| Limit | Value | Reason |
| --- | --- | --- |
| Form | 4 KiB, and a login of the allowed form | Refuses other input before any work. A login that no account can have gets the same answer as an unknown one, and is not counted |
| Attempts per login | 5 per minute, one counter for passwords and one for codes, counted before the account is looked up | Known and unknown logins get the same answers. Parallel requests cannot exceed it |
| Present password under **Account** | 5 per minute and account | A stolen session cannot try passwords |
| Counted logins | 1,000 at a time in each counter. If it is full, a new login gets 429 until an entry ends, after at most one minute | Changing the login each time cannot fill the memory. It also bounds the number of passwords that can be tried on many logins |
| Waiting for an Argon2id slot | 16 requests, at most 8 of them without a session. Others get 503 at once | Today this line has no end. It also covers `/open`, `/drop/open`, `/enroll` and `/password`, because they use the same two slots |

An unknown login, or an account without a password, costs the same Argon2id work on a fixed hash and gets the same message. An account without a password has no sign-in, only its code, and the store refuses an empty hash itself. For codes, known and unknown logins use the same statement. So neither the answer nor the amount of work shows whether a login exists.

These limits do not keep the sign-in available: a flood can still delay new sign-ins with 429 or 503, and attempts on a known login can block it for the rest of a minute. Open sessions continue to work. No limit uses the client address, because the app cannot verify it behind a proxy.

### Sessions

A random token in the same cookie as today, so a browser has either a vehicle session or an account session, and the `binding` of the forms works unchanged. Sign-in always creates a new token. The addresses are `GET` and `POST /sign-in` and `POST /sign-out`. After a successful sign-in, the earlier session of this browser ends, also one of a vehicle. The same applies if the browser opens a vehicle, also with a dropped recording. A failed sign-in or a refused recording changes nothing.

| Sign-in | End in `account_sessions.expires` | Cookie |
| --- | --- | --- |
| Without **Remember me**, the default | 12 hours after the sign-in | Session cookie without `Max-Age`. The browser removes it when it closes. A browser that restores its tabs can keep it, but never longer than the 12 hours on the server |
| With **Remember me** | 30 days after the sign-in | `Max-Age` of 30 days |

The server decides with its stored time, also if a cookie lives longer. Both times are fixed and start at the sign-in. No request and no other use of a session extends one of them. The maintainer decided the 12 hours and, for now, the 30 days on 2026-12-24 (D6). The constant `RememberTTL` in the store is the one place in the code to change the 30 days. The box is off by default, and its text warns about shared devices. A password change or a code opens a session of 12 hours, also in a browser that was remembered.

Each sign-in deletes all rows of `account_sessions` that have ended, as `Unlock` does today. `HttpOnly`, `SameSite=Strict` and `--secure-cookies` apply to both kinds.

| Event | Ends, remembered or not |
| --- | --- |
| Sign-out | This session |
| **Sign out everywhere** on the page **Account** | All sessions of the account, also this one |
| New password, by the user or with a code | All sessions of the account. The browser that made the change gets a new one |
| Changed role | All sessions and the code of the account |
| Deleted account | All sessions and the code of the account |
| Report assigned to another account | All sessions of the previous owner |
| New login | Nothing. The ID stays |
| Restore | All account sessions and codes, see [Backup and restore](accounts-rollout.md#backup-and-restore) |

**Last admin.** The app refuses to delete an admin or to remove the role if no other admin remains who has set a password. The check is in the same transaction as the change.

**Roles.** A user creates, views, changes and deletes their own reports, tests and vehicles. An admin does the same with their own data. In addition, an admin manages accounts, reads all reports, assigns a report to an account, and deletes reports without an owner. An admin cannot edit or delete a report of another account (D7). No route returns the original files, for any role.

### Checks inside the write transaction

`inSession` runs in the transaction of each write, with the time after the wait (`clock`). Without an owner it uses the statement of today and requires that `Vehicle.Owner` is empty. With an owner it uses this one, for a normal and for a remembered session:

```sql
SELECT EXISTS(SELECT 1 FROM account_sessions s JOIN vehicles v ON v.owner=s.account
              WHERE s.digest=? AND s.expires>? AND v.owner=? AND v.id=?)
```

`asAdmin` does the same for the changes that only an admin can make. It needs a live session of an account that has the role `admin` now.

`sessionGate` stays as it is, and `SessionEnd` also looks into `account_sessions`. Each event above deletes the session, so an answer that is still in preparation gets 401 and no data. This includes a PDF, and a page of an admin who lost the role.

### Simultaneous requests

Writes of an account take the lock of the account in `exclusive`, not of the vehicle. SQLite has one writer anyway. `everything` also stops all other writes for a moment, which is acceptable for rare actions. All actions of an admin on accounts take it, because their transaction also checks the account of the admin. A new login takes it, because two accounts can want the same one.

| Race | Lock | Result |
| --- | --- | --- |
| Write against sign-out, here or everywhere, or new password | Account | The write finishes first, or gets `ErrDenied` and changes nothing |
| Write against changed role, deleted account or assignment | `everything` | The same |
| Two admins remove the role from each other | `everything` | One succeeds. The other is refused, because its session ended with the role |
| Sign-in against new password or deletion | Account, `everything` | The session is created only if the checked hash is still stored, as in `Unlock` |
| Sign-in or use of a code against a new login | `everything` | The first one wins. After the change, the old login gives the generic failure, also if another account has it now |
| One code used twice | Account | One succeeds, as in `Enroll` |
| Use of a code against a password change | Account | The first one wins. A finished change has deleted the code. A used code has ended the session |
| Use of a code against the issue of a new one | `everything` | The old code works before the new one exists, never after it |
| Two accounts want the same login | `everything` | One gets it. The other gets a message that the login is taken |
| Two first starts | `everything` | One admin, see [First admin](#first-admin) |
| Assignment against deletion, a change or another assignment of the same report | `everything` | The first one wins. An assignment that no longer finds each selected report in its old place changes nothing |
| Same recording uploaded twice by one account | Account | One report. The second upload opens it. This applies to `.brc` recordings and to archives, as today |
| Same recording uploaded by two accounts | None in common | Two reports |

## Isolation

The owner and the vehicle ID both give the separation. This is the result for A and B with the same VIN:

| Function | Result |
| --- | --- |
| Lists, filter, admin view | My reports selects by the owner. The filter accepts only vehicles of the account. The admin view of all reports is a separate page that names the owner of each report |
| Direct links, edits, deletion, recalculation, PDF | The answer for a report of another account is the 404 for an unknown ID |
| Original files | Each upload stores its own bytes. Accounts share nothing, so a deletion cannot remove the file of another account |
| Archives and held uploads | Bound to the session as today. The vehicle is one of the account. The save checks the owner again |
| Duplicate detection (`imported`, `markCopies`) | Compares only within one vehicle of one owner. B gets a new report and no hint that A has the same file |
| Trends, comparison, tests | Read one vehicle of one owner |
| Profile default | One row per vehicle ID. A new owner starts with the automatic selection |
| New vehicle | Works for each valid VIN. The app never says that another account has it |
| Vehicle password of the VIN | Not read for an account |

**What stays shared.** The limits for held uploads and for Argon2id are for the whole server. A 503 shows that the server is busy, and nothing about whose upload it is.

**New access.** An admin sees all reports in the browser, also those of VIN histories with a vehicle password. Today only a person with access to the host can do that. [Vehicle passwords](passwords.md) must say this in its threat model when accounts are active.

### My reports

`GET /` after sign-in shows the reports and the entered battery tests of all vehicles of the account, newest first, 100 per page, with the upload at the top and a filter for one vehicle. A `.brc` recording, also in a ZIP archive, selects its vehicle by its VIN. All other files have no VIN: TXT, CSV, a ZIP archive with a CSV, and a recording without a valid VIN. For them the user selects a vehicle or adds one with its VIN. A selection that differs from the VIN in a file is refused, and nothing is saved.

**Label of a vehicle.** Two vehicles of one account can have the same VIN ending and can be added on the same day. So each vehicle has a number, and the label always shows it: "Vehicle 2 · VIN ending 0001". The owner can add a name: "Family car · Vehicle 2 · VIN ending 0001". The number stays in the label, because two vehicles can have the same name. All pages and selections use the same label.

- **Number.** Each account counts its vehicles from 1 in the order of creation. In one transaction under the lock of the account, or under `everything` for an assignment, the store increases `accounts.last_vehicle` and writes the result to `vehicles.number`. A VIN that the account already has finds its vehicle and uses no number. Nothing changes a number later.
- **Name.** Optional, in `vehicles.name`, with the [rules for report names](names.md#rules). Only the owner can set, change or clear it, on the vehicle page with `POST /vehicles/{vehicle}/name` in `inSession`.
- **Removed vehicle.** The row with its number and name is deleted. `last_vehicle` stays, so the number is never given again and a gap remains. Only the restore of an older backup also brings back the older count. The same VIN added again is a new vehicle with a new ID and the next number.
- **Assigned reports.** A report shows the label of the vehicle that it belongs to now. The number and the name of the source do not move.
- **Deleted account.** Its vehicles keep number and name for the admins, like the names of reports (D3). Numbers of different former accounts can be equal, so the list of reports without an owner groups by the vehicle ID and shows the report IDs. VIN histories have no number and no name.
- **Who sees it.** Only the owner and an admin. The number and the name appear in no PDF, address, access log or error for another account. The number counts only the vehicles of its own account, so it says nothing about others.

Addresses and the selection use the random vehicle ID, never the number, the name or the VIN. Only the form that adds a vehicle sends its VIN, in the POST body. If the account has more than one vehicle, the selection for a file without a VIN starts empty and must be answered, so that no vehicle is chosen by accident.

The deletion of a report in the browser is new. It has a confirmation page like a battery test and uses `removeReport` in `inSession`. A vehicle without reports and tests can be removed. VIN sessions do not get this function, because everyone who knows the VIN of an unprotected vehicle can have one.

## Access log and privacy

The `request` line of an account session has these fields beside those of today (D10):

| Field | Content |
| --- | --- |
| `session` | The [trace ID](deployment.md#trace-a-session-in-the-log) from the cookie `packtrace_trace`, as today. It stays the same at the sign-in. The sign-out starts a new one, as **Close vehicle** does with `newTrace`. It is independent of the account session and gives no access. A remembered session that continues after the browser was closed gets a new trace ID, because this cookie has no `Max-Age`. The account ID connects the two |
| `account` | The account ID. It stays beside the username, because a username can change, or another account can use it later |
| `username` | The login, read from the store together with the verified session, never from a form |
| `remote_ip` | The client address, as today: always the address of the connection, never a value from a header. Behind a proxy it is the address of the proxy |
| `x_forwarded_for`, `x_real_ip` | Separate fields, as today: the raw headers as the client or the proxy sends them. A client can forge them unless the proxy replaces them. Packtrace never copies them into `remote_ip` |

- No access rule and no limit uses an address. A setting for trusted proxies, which would give the real client address, is possible later work and not part of this design.
- The line of a successful sign-in also has `account` and `username`, after the check.
- A failed sign-in logs only its status and the addresses. It never logs the typed login, because people sometimes type a password there.
- An account session logs no `vin`. Vehicle sessions log `vin` as today, as decided in #40 and #69, and no account fields.
- Codes, passwords, tokens, form values, file names, vehicle names and vehicle numbers are never logged.
- The line `server error` keeps its fields. Its `session` leads to the `request` lines with the account. New routes answer an unexpected error with `fail` and a cause from the fixed list, so the line contains no login.
- Admin actions are visible as method, path with the ID of the account or report, status and the fields of the admin. No second log is necessary.
- [Storage and deployment](deployment.md) must list the new fields with the code. A username can identify a person. The operator is responsible for who can read the logs and how long they are kept.
- A login has 3 to 32 of the characters `a-z`, `0-9`, `.`, `_` and `-`. It needs no real name and no e-mail address, and the page must say so.
- The database links an account to digests of VINs. Somebody with the database can guess the VIN of a digest, so this is personal data. The deletion of an account removes the link.
- `no-store`, the content security policy, the check of the origin and the rule of one replica stay.

## Decisions

The maintainer decided these points on 2026-12-24.

| | Decision | Reason or consequence |
| --- | --- | --- |
| D1 | The owner is a column on each table with report or vehicle data | #98 asks for the account ID on the report, and the owner can become the partition key |
| D2 | In `both`, VIN access works as today | Reports without an owner can still appear, so keep the transition short |
| D3 | Reports of a deleted account stay for admins until assigned or deleted | Nothing is lost by mistake. Data of a former user stays until an admin acts |
| D4 | Only an admin gives an owner to a report without one | A vehicle password is no proof, because a previous owner can know it |
| D5 | A new user sets the first password with a one-time code | The admin never knows the password |
| D6 | A session lasts 12 hours. With **Remember me** it lasts 30 days for now. Use extends neither | Each session ends at the time that the sign-in stored. `RememberTTL` is the one place in the code to change the 30 days |
| D7 | An admin reads all reports and can assign each one to another account, but not edit or delete it | An assignment corrects a mistake. The present owner is not asked |
| D8 | Vehicle passwords end with a later schema version, after at least one release in which the maintainer runs `accounts` and `stats` shows no VIN history | `accounts` is then the only mode |
| D9 | Schema 11 starts with a new database. No conversion and no downgrade | Existing data may be lost at this stage. The operator does the reset, never the app |
| D10 | An account session logs account ID, username and client address, no VIN | This differs from VIN sessions, which log the VIN |
| D11 | A sign-in with the default password has no limits. To change it is the responsibility of the user | See the [risk](#first-admin). The default `admin:admin` stays, and the chart can generate a password |
