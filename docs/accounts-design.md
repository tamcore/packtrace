# Proposal: accounts and report ownership

**Status: proposal for [#98](https://github.com/tamcore/packtrace/issues/98). Nothing on this page is implemented.** The current rules are in [Vehicle passwords](passwords.md). The [open decisions](#open-decisions) belong to the maintainer. Where the text needs one of them, it names the decision, for example (D3). The SQL and route examples illustrate D1(a); D1(b) is now recommended for future distribution and would additionally require the account columns, scoped joins and transactional ownership checks described below.

**The case to solve.** A uploads a report and sells the car. B later uploads a report for the same VIN. Each sees only their own report. The VIN describes the car and gives no access.

**The design in short.** Account and report IDs are UUIDv7; existing pre-account data need not be migrated (maintainer decision, 2026-12-24).

- An account has its own vehicles. Each one has a random ID, and `reports.vehicle` holds this ID instead of the digest of the VIN. Present vehicle-scoped statements already filter by `vehicle`; D1(b), if approved, adds account-scoped predicates and consistency checks.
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

One forward-only migration, `011.sql` and `pg011.sql` (or the next available number). In addition to the account tables below, it changes report IDs and every reference to them to UUIDv7. A fresh database is an acceptable starting point; preservation of pre-account data and old report URLs is not required at this stage. Refuse an incompatible nonempty database with a clear operator-facing reset instruction rather than silently deleting it. This is the SQLite form of the new tables:

```sql
CREATE TABLE accounts (
    id TEXT PRIMARY KEY NOT NULL,       -- UUIDv7, never reused
    login TEXT NOT NULL CHECK (login=lower(login) AND length(login) BETWEEN 3 AND 32),
    role TEXT NOT NULL CHECK (role IN ('admin','user')),
    hash TEXT NOT NULL,                 -- Argon2id, or '' until the first password is set
    bootstrap INTEGER NOT NULL CHECK (bootstrap IN (0,1)), -- 1 while the default password is stored (D11)
    last_vehicle INTEGER NOT NULL CHECK (last_vehicle >= 0), -- the last number given to a vehicle, never decreases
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
    number INTEGER NOT NULL CHECK (number > 0), -- "Vehicle 2", see My reports
    name TEXT CHECK (name IS NULL OR length(name) BETWEEN 1 AND 80),
    created INTEGER NOT NULL
);
CREATE UNIQUE INDEX owner_vehicle ON vehicles(owner, vin_digest);
CREATE UNIQUE INDEX owner_number ON vehicles(owner, number);
PRAGMA user_version=11;
```

- **Owner of a report.** `reports.vehicle` → `vehicles.id` → `vehicles.owner`. The owner is the account ID, so a changed or reused login changes nothing. `independent_tests.vehicle` and `profile_preferences.vehicle` use the same ID, so one row decides about all data (D1).
- **Two owners, one VIN.** They have two rows in `vehicles`. The unique index covers one owner only. Both databases allow several rows with the owner `NULL`.
- **Old histories** have no row in `vehicles`. Their `reports.vehicle` is a digest of 64 characters. A vehicle ID has 48, so the two can never be equal.
- **Lost reference.** `reports.vehicle` cannot have a foreign key, because old histories have no row to refer to. If a row in `vehicles` is missing, only an admin sees the report. The error closes access and does not open it.
- **SQLite does not enforce foreign keys here**, PostgreSQL does. The statements must create and delete in the right order, and the tests must run on both.
- **Unchanged:** `result`, `first_export`, `second_export`, `profile` and `engine`. A new owner or a recalculation never writes them.
- **Copy to PostgreSQL:** `accounts` and `vehicles` go into `copiedTables`, `account_codes` and `account_sessions` into `grantTables`.

### Account and report IDs and PostgreSQL scale-out

Packtrace generates immutable [UUIDv7](https://www.rfc-editor.org/rfc/rfc9562.html#section-5.7) IDs in Go for every account (including the first admin) and every new report, including both legacy-VIN and account-mode uploads and batch imports. Use the same RFC 9562 generator, with cryptographically secure randomness and correct version/variant bits, rather than a database sequence or server-version-specific UUID function. Independent writers need no shared allocator. The millisecond creation-time prefix improves B-tree insert locality over UUIDv4 ([RFC 9562 §6.11](https://www.rfc-editor.org/rfc/rfc9562.html#section-6.11)); it is not a guarantee of strict ordering across nodes, clocks or concurrent inserts. It exposes approximate ID generation time, not the capture time, login, VIN or shard. An ID is not a secret or an access grant; a collision must fail or retry without overwriting or attaching to an existing row.

Use canonical lowercase UUID text in SQLite and native [`uuid`](https://www.postgresql.org/docs/current/datatype-uuid.html) in PostgreSQL: `accounts.id`, `account_codes.account`, `account_sessions.account`, `vehicles.owner`, `reports.id`, and `confirmations.report`, `dashboards.report`, `captures.report` plus any future report references. Recreate affected report tables, keys, constraints and indexes on the empty/reset database in dependency order. Keep report IDs stable on edits, recalculation, assignment, copy, backup, restore and rebalancing; validate route IDs before SQL so old/malformed IDs return the same 404 as an unknown report. Vehicle IDs, independent-test IDs, session tokens and setup codes retain their existing formats; do not change the token generator to UUIDv7. Keep explicit created/capture columns and ordering.

Schema 11 runs on one database. The following changes would prepare PostgreSQL for multiple nodes.

- Keep a global account directory for unique logins, session lookup and the last-admin check. A table [partitioned by account ID](https://www.postgresql.org/docs/current/ddl-partitioning.html#DDL-PARTITIONING-DECLARATIVE-LIMITATIONS) cannot enforce `UNIQUE(login)` on its own.
- Distribute owned data by a hash of the full account UUID, not the time prefix or a report ID, so an account’s vehicles, reports, report children, tests and preferences stay together. Resolve the account from the session and include its ID in queries and joins. The database or router maps partitions to nodes. Moving a partition leaves IDs intact; the UUIDv7 report ID still provides insert locality within each shard.
- Prefer adding the account partition key to owned records and report children at schema 11 (D1 remains a maintainer decision); otherwise add/backfill it from verified ownership before distribution. Partitioned-table unique/primary keys must include the partition key, e.g. `(account_id, id)` for reports and `(account_id, report, …)` for children, with matching foreign keys. A report UUID is designed to be globally unique by generation; resolve access within the account, not by UUID alone. Keep unassigned/legacy data outside the account partitions, with VIN-mode access only where the rollout explicitly allows it and admin-only access otherwise and coordinate reassignment as an atomic move that preserves report IDs and revokes the previous owner’s access.
- Plan cluster-wide coordination for admin changes and transfers before enabling multiple writers. PostgreSQL table partitioning alone does not distribute data across servers.

## Accounts and sessions

### First admin

**Decided by the maintainer on 2026-12-24:** the default `admin:admin` stays, and the Helm chart can [generate a password](#first-admin-with-helm) if its user wants that.

On the first start with `--access both` or `--access accounts` and an empty accounts table, Packtrace creates one admin before accepting requests. No setup command or code is needed.

- With neither variable set, the initial credentials are `admin:admin`. The default is the only exception to the 12 to 128 character rule for new passwords. **Account settings** changes the username and the password.
- To choose the credentials in advance, set both `PACKTRACE_ADMIN_USER` and `PACKTRACE_ADMIN_PASS` in the container environment before that first start. Supply the password through a secret. If either variable is set, both values must be present and valid. Otherwise startup fails with a configuration error. Never print the values or fall back to the default on error.

Store only the Argon2id password hash. The operator can remove the variables after setup.

**Session with the default password (recommended, not decided, D11).** An admin created with the default gets `bootstrap=1`. While it is 1, a sign-in opens a session that can only set a new password or sign out. Every other route of an account answers with the password form or 403: no reports, uploads, accounts, codes, assignments or username change. `inSession` and `asAdmin` check `bootstrap=0` in the write transaction, so a forgotten check in a page cannot write. The new password sets `bootstrap` to 0, ends all sessions of the account and opens a normal one, in one transaction. An admin with a password from the variables has `bootstrap=0` and needs no change. Without this rule, the column `bootstrap` and its checks are not necessary, and the default opens a normal admin session.

| Case | Behavior on SQLite and PostgreSQL |
| --- | --- |
| Restart before the change | The account and its hash stay. The default still works, with D11 only for the password form. The server logs a warning without values at each start |
| Restart after the change | The default no longer works. Nothing is reset |
| Variables added, changed, removed or invalid after an account exists | Ignored. They are not checked and do not stop the start. They cannot replace the default password later |
| Two first starts at the same time | Each process computes its hash, then takes `everything`, and inserts the admin only if `accounts` is empty. Exactly one admin exists. If the variables differ, the first process decides |
| Failure before the commit | No account. The next start tries again |
| Two browsers set the first password at the same time | One succeeds. The other gets 401, because its session ended |
| `--access vin` | Reads no variables and creates no admin |
| Restore of a backup without accounts | The next start with accounts creates the first admin again, by the same rules |

**Remaining risk.** Until the operator has changed the default password, anybody who reaches the server can sign in with it, set their own password and take over the first admin. That person can then read all reports, also those of histories with a vehicle password. The restricted session does not prevent this, because it does not prove who the operator is. So set both variables before the first start, or let only your own computer reach the server until the password is changed. If the default password fails before you changed it, treat it as a takeover: stop the server, use the recovery below, and check all accounts and assignments.

**Recovery.** `packtrace admin-code` on the host lists the logins of the admins. With `--login NAME` it issues a one-time code valid for 24 hours, for an existing admin only. It cannot create an account or promote a user.

### First admin with Helm

That the chart can generate the password is decided. The values follow `postgresql.existingSecret`:

| Value | Default | Effect |
| --- | --- | --- |
| `admin.username` | `admin` | `PACKTRACE_ADMIN_USER`, set only together with one of the next two |
| `admin.generateSecret` | `false` | Creates the Secret `<fullname>-admin` with 32 random characters and sets `PACKTRACE_ADMIN_PASS` from it |
| `admin.existingSecret`, `admin.key` | empty, `password` | Sets `PACKTRACE_ADMIN_PASS` from your own Secret. The schema refuses it together with `generateSecret` |

Without them the chart sets no variable, and the default `admin:admin` applies. The app reads the variables only with `--access both` or `accounts`, and only for the first start. **A changed Secret therefore never changes the account.** After the admin has changed the password, the Secret holds an old value.

- **Read the password** before the first sign-in: `kubectl -n packtrace get secret packtrace-admin -o jsonpath='{.data.password}' | base64 -d`.
- **Upgrade.** The template uses `lookup` to find the Secret of the release and keeps its value. The person who runs Helm needs the right to read Secrets.
- **Limit.** `lookup` finds nothing in `helm template` and in GitOps tools that render without access to the cluster. They create a new random value each time. The account stays as it is, but after the first start the Secret shows a password that does not work. Use `admin.existingSecret` there.
- **Uninstall.** The generated Secret gets `helm.sh/resource-policy: keep`, like the claim. So both stay, and a new installation with the same release name and namespace finds the volume with the account and the Secret with its first password. Delete both to remove all data. If you delete only the Secret, a new one gets a password that the account does not have. Use the recovery then. With PostgreSQL or `persistence.existingClaim` the account also stays after `helm uninstall`.
- **After setup** you can turn the value off and delete the Secret, which `keep` leaves in the cluster. Turn it off first, or the pod cannot start without its Secret.
- **Who can read it.** Everyone who can read Secrets in the namespace. Helm also stores the generated value in its release data. Your own Secret is not stored there.
- `helm upgrade --reuse-values` can lack the new map, so the templates need the same defaults as for `postgresql`.

### Account management and sessions

**Other accounts.** An admin creates an account with a login and a role. The page shows the one-time code once. The admin gives it to the person through a private channel. A forgotten password uses the same way (D5).

**One-time code.** The code has 80 random bits, as in `IssueSetupCode`. Only its SHA-256 digest is stored, and an account has at most one.

| Event | Code |
| --- | --- |
| A new code is issued | Replaces the old one, which stops working at once. The password and the sessions stay until the new code is used |
| The code is used | Deleted in the transaction that stores the new password |
| The user changes the password in the settings | Deleted in the same transaction, as in `SetPassword` |
| The role changes, or the account is deleted | Deleted |
| 24 hours pass | Refused. The time is read after the wait for the lock |
| A wrong code, or a failed or interrupted change | Stays as it was |

**Checks in one transaction.** The slow password check runs before the transaction. The transaction then checks that nothing changed since:

| Request | Condition in the transaction | Then |
| --- | --- | --- |
| Sign-in | The stored hash is still the one that was verified | Insert the session |
| New password in the settings | The session is live, and the stored hash is still the one that was verified | Store the hash, set `bootstrap=0`, delete the code and all sessions, insert a new session |
| Use of a code | Delete exactly one row with this account, this digest and an end in the future | The same |

If a condition fails, nothing changes and the user gets the generic message. The code is also checked before the new password is hashed, as in `claim`, so a wrong code causes no Argon2id work.

**Sign-in and limits.** All account routes reuse `HashPassword`, `VerifyPassword` and the two Argon2id slots. The app itself enforces these limits, without help from a proxy:

| Limit | Value | Reason |
| --- | --- | --- |
| Form | 4 KiB, and a login of the allowed form | Refuses other input before any work |
| Attempts per login | 5 per minute, one counter for passwords and one for codes, counted before the account is looked up | Known and unknown logins get the same answers. Parallel requests cannot exceed it |
| Password change in the settings | 5 per minute and account | A stolen session cannot try passwords |
| Counted logins | 1,000 at a time in each counter. If it is full, a new login gets 429 until an entry ends, after at most one minute | Changing the login each time cannot fill the memory. It also bounds the number of passwords that can be tried on many logins |
| Waiting for an Argon2id slot | 16 requests, at most 8 of them without a session. Others get 503 at once | Today this line has no end. Two operations and 16 small forms are the most that the app holds |

An unknown login, or an account without a password, costs the same Argon2id work on a fixed hash and gets the same message. For codes, known and unknown logins use the same statement. So neither the answer nor the amount of work shows whether a login exists. The accounts have their own counters, so attempts on VINs cannot block them. The line for Argon2id also covers `/open`, `/drop/open`, `/enroll` and `/password`, because they use the same slots.

These limits protect passwords, memory and processor time. They do not keep the sign-in available: a flood can still delay new sign-ins with 429 or 503, and attempts on a known login can block it for the rest of a minute. Open sessions continue to work. The app cannot tell clients apart safely behind a proxy, so a limit per client stays a useful addition there.

**Session.** A random token in the same cookie as today, so a browser has either a vehicle session or an account session, and the `binding` of the forms works unchanged. Sign-in always creates a new token. A session ends after 12 hours (D6), at sign-out, and at each change below. It is never extended.

| Event | Ends |
| --- | --- |
| Sign-out | This session |
| New password, by the user or with a code | All sessions of the account. The browser that made the change gets a new one |
| Changed role | All sessions and the code of the account |
| Deleted account | All sessions and the code of the account |
| Report assigned to another account | All sessions of the previous owner |
| New login | Nothing. The ID stays |
| Restore | All account sessions and codes, see [Backup and restore](#backup-and-restore) |

**Last admin.** The app refuses to delete an admin or to remove the role if no other admin remains who has set a password. The check is in the same transaction as the change.

**Roles.** A user creates, views, changes and deletes their own reports, tests and vehicles. An admin does the same with their own data. In addition, an admin manages accounts, reads all reports, assigns a report to an account, and deletes reports without an owner. An admin cannot edit or delete a report of another account (D7). No route returns the original files, for any role.

### Checks inside the write transaction

`Vehicle` gets the field `Owner`. The signatures of the store methods stay the same. `inSession` accepts a write if one of these is true, in the transaction and with the time after the wait (`clock`):

```sql
SELECT EXISTS(SELECT 1 FROM sessions WHERE digest=?1 AND vehicle=?2 AND expires>?3)
    OR EXISTS(SELECT 1 FROM account_sessions s JOIN accounts a ON a.id=s.account JOIN vehicles v ON v.owner=a.id
              WHERE s.digest=?1 AND v.id=?2 AND s.expires>?3 AND a.bootstrap=0)
```

A second function, `asAdmin`, does the same for the changes that only an admin can make. It needs a live session of an account that has the role `admin` and `bootstrap=0` now.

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
| Use of a code against a password change in the settings | Account | The first one wins. A finished change has deleted the code. A used code has ended the session |
| Use of a code against the issue of a new one | Account | The old code works before the new one exists, never after it |
| Two first starts | `everything` | One admin, see [First admin](#first-admin) |
| Assignment against deletion, a change or another assignment of the same report | `everything` | The first one wins. An assignment that no longer finds each selected report in its old place changes nothing |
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

**Label of a vehicle.** Two vehicles of one account can have the same VIN ending and can be added on the same day. So each vehicle has a number, and the label always shows it: "Vehicle 2 · VIN ending 0001". The owner can add a name: "Family car · Vehicle 2 · VIN ending 0001". The number stays in the label, because two vehicles can have the same name. The list, the filter, the selection for an upload, the review page of a held upload, the vehicle page and the report page use the same label.

- **Number.** Each account counts its vehicles from 1 in the order of creation. In one transaction under the lock of the account, or under `everything` for an assignment, the store increases `accounts.last_vehicle` and writes the result to `vehicles.number`. A VIN that the account already has finds its vehicle and uses no number. Nothing changes a number later.
- **Name.** Optional, in `vehicles.name`, with the [rules for report names](names.md#rules). Only the owner can set, change or clear it, on the vehicle page with `POST /vehicles/{vehicle}/name` in `inSession`.
- **Removed vehicle.** The row with its number and name is deleted. `last_vehicle` stays, so the number is never given again and a gap remains. Only the restore of an older backup also brings back the older count. The same VIN added again is a new vehicle with a new ID and the next number.
- **Assigned reports.** A report shows the label of the vehicle that it belongs to now. The number and the name of the source do not move.
- **Deleted account.** Its vehicles keep number and name for the admins, like the names of reports (D3). Numbers of different former accounts can be equal, so the list of reports without an owner groups by the vehicle ID and shows the report IDs. Histories of a VIN session have no number and no name.
- **Who sees it.** Only the owner and an admin. The number and the name appear in no PDF, address, access log or error for another account. The number counts only the vehicles of its own account, so it says nothing about others.

Addresses and the selection use the random vehicle ID, never the number, the name or the VIN. Only the form that adds a vehicle sends its VIN, in the POST body. If the account has more than one vehicle, the selection for a TXT or CSV upload starts empty and must be answered, so that no vehicle is chosen by accident.

The deletion of a report in the browser is new. It has a confirmation page like a battery test and uses `removeReport` in `inSession`. A vehicle without reports and tests can be removed. VIN sessions do not get this function, because everyone who knows the VIN of an unprotected vehicle can have one.

## Rollout

`serve --access` has three values. The Helm chart gets the same setting, and [values for the first admin](#first-admin-with-helm).

| Value | VIN and vehicle password | Accounts |
| --- | --- | --- |
| `vin` (default) | As today | No routes. Account sessions are ignored |
| `both` | As today, for old histories (D2) | Active |
| `accounts` | No routes. VIN sessions are ignored. Only admins see old histories | Active |

| Step | Action | Way back | Cost of the way back |
| --- | --- | --- | --- |
| 1 | Announce the incompatible ID change. Stop writers and explicitly provision a fresh database (or reset the old database under operator control); optionally retain a backup of the old instance | Restart the old release with its old database/backup | Existing reports, source files, preferences, credentials and links may be lost; accepted at this stage |
| 2 | Install the release with schema 11 on the fresh/empty database. Access stays `vin`; all newly saved reports use UUIDv7 | Older release with its own database/backup, or a fresh database | Older binaries refuse schema 11; no in-place downgrade or lossless conversion required (D9) |
| 3 | Choose [first admin](#first-admin) credentials, start with `--access both`, sign in and replace any default password before opening access | `--access vin` | No data is lost. Reports of accounts are hidden until accounts are active again. They never appear under the VIN |
| 4 | Assign or delete any ownerless reports created during the VIN-mode transition. `packtrace stats` shows how many are left | Assign the report to the correct account | An assigned report cannot go back to the VIN; deletion is final without a backup |
| 5 | `--access accounts` | `--access both` | None |
| 6 | Later release with schema 12: delete `credentials`, `setup_codes` and `sessions`, and remove the VIN routes (D8) | Older release and a new backup | All changes since that backup are lost |

The reset is an explicit operator action, not an automatic migration or a request to erase any running deployment. Steps 2 to 5 retain vehicle passwords created in the new schema. Step 6 needs its own decision.

### Reports without an owner

Two kinds exist: reports of VIN histories created in the transition (pre-schema-11 histories need not be carried over), and reports whose account was deleted. An admin sees both in one list and can assign or delete each report or battery test on its own. One old history can contain reports of a previous and of the present owner of the car. So the admin always selects the reports and never moves a whole history unseen.

- **No automatic claim.** No VIN, first sign-in, vehicle password or equal file gives an owner. The admin confirms the owner outside the app, as for a setup code today (D4).
- **Old histories** store only the digest of the VIN. The admin enters the VIN for the assignment, and the server compares the digest. This prevents a wrong selection and gives the last four characters for the new vehicle.

### Assignment of single reports

The admin selects reports and tests one by one, and then the account. The confirmation page lists each selected entry and the number of entries that stay behind. The assignment is one transaction under `everything`:

1. Check the session of the admin and the target account.
2. Find the vehicle of the account with the same `vin_digest`, or create it with the next [number](#my-reports).
3. For each selected ID, `UPDATE reports SET vehicle=<target> WHERE id=? AND vehicle=<source>`, and the same for `independent_tests`. If one ID is not found there, nothing changes.
4. End the sessions of the VIN or of the previous owner. The sessions of the target account stay.

- **Never a whole vehicle.** The assignment does not change `vehicles.owner`. The only statement that changes it is the deletion of an account, which sets it to `NULL`. All entries that were not selected keep their place and their owner.
- **The account already has this VIN.** The report joins the existing vehicle of the account. Nothing else in that vehicle changes, also not its remembered profile. The profile of the source is never assigned. It is deleted when the last report leaves the source, like today with the last deletion.
- **The account already has the same recording.** Both reports stay, each with its own ID, name, result, original bytes, confirmations, readings and capture date. Nothing is merged, replaced or refused. `imported` runs only for uploads, and no unique index covers the content. The confirmation page tells the admin that the account has an equal recording. [Battery over time](trend.md#same-recording) already counts equal recordings of one vehicle once and shows both. Each one can be deleted alone.
- **Unchanged.** The report ID and all columns except `vehicle`, and all rows that refer to the report.

### Deleted accounts

The confirmation page shows the number of reports and tests. The deletion removes the account, its sessions and its codes, and sets `vehicles.owner` to `NULL`. Only admins see the reports until one of them assigns or deletes them (D3). A new account with the same login has another ID and sees nothing of them. `retention` removes the original files of these reports like all others.

### Backup and restore

- `backup` and `restore` must compare the revised schema through `sameSchema` and handle native UUID values consistently with SQLite text. Their summary gets the number of accounts and of reports without an owner.
- A backup contains logins, password hashes and roles. The advice to encrypt it stays.
- A restore brings back accounts, roles and passwords that were changed or deleted after the backup. It therefore deletes all rows of `account_sessions` and `account_codes`, so that a deleted user has no open session. The admin must repeat later deletions and changes. After `pg_restore`, the operator deletes these rows with SQL before the start. The runbook must contain the statements.
- A backup from before schema 11 is usable with its matching older release only; a lossless conversion to the new ID scheme is out of scope. Restoring a schema 11 backup preserves IDs and references.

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
| Second VIN with the same ending, several vehicles per account | Add `TEST0000000000001` and `TEST0000000010001` to one account on the same day, without names. The labels differ by their number in the list, the filter and the selection for an upload, and no page shows a full VIN. The filter for each one shows only its reports and tests. Upload one TXT and one CSV to each: every report is in the selected vehicle and shows its label. Without a selection, nothing is saved. The same with two equal names |
| Vehicle number and name | Two vehicles added at the same time get different numbers. A VIN that exists uses none. Remove the vehicle with the highest number and add one: the old number does not come back, also not after a restart, a copy and a restore of the present state. An assignment to an account without the VIN uses its next number. Another account cannot read or change the name (404). PDFs and log lines contain neither |
| Same recording from A and B | Two reports, two stored files, no "already saved" for B. The second upload by A finds the report of A |
| A deletes the report | The rows, the files, the PDF and the recalculation of B are unchanged |
| Every route | `webWrites` and `vehicleAnswers` also run with an account session. A new route without a case fails in `TestEveryChangingRouteIsKnown` and `TestEveryAnswerIsKnown` |
| Stale sessions | Each event of the table in [Accounts and sessions](#accounts-and-sessions), and expiry, between the first check and the write or the first byte: 401, no data, no change |
| Write methods and locks | `allWrites` contains the new methods. One test for each row of [Simultaneous requests](#simultaneous-requests) |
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

## Open decisions

D9 is decided in principle by the maintainer (a fresh/reset database and loss of pre-account data are acceptable); D1–D8, D10–D11 remain open. "Recommended" is the opinion of this proposal.

| | Question | Options and consequence | Recommended |
| --- | --- | --- | --- |
| D1 | Where is the owner stored? | **a)** Only in `vehicles.owner`, which each report refers to. One place and no additional owner columns on old tables. A later distribution over several nodes needs a migration that copies the account ID into each table. The source is clear, because each report has exactly one vehicle. **b)** Now also as a column on `reports`, which follows the text of #98 literally, and on the other tables of a vehicle, so that they have a partition key. The account partition key is available from the beginning. Each write and assignment must keep ownership consistent in the same transaction, including report children; test constraints and fail-closed routing on both databases. **c)** Only as a column on `reports`, `independent_tests` and `profile_preferences`, beside the VIN digest. Every statement then needs a second condition, and one that is forgotten shows data of another owner | b, for future horizontal scaling and because the maintainer accepts a fresh database; still for decision |
| D2 | What can VIN access do in `both`? | **a)** Everything as today. No user loses a function, but new reports without an owner can appear. **b)** Read only. The number of old reports only falls, but owners without an account cannot upload | a, with a short transition |
| D3 | What happens to the reports of a deleted account? | **a)** They stay for admins until assigned or deleted. Nothing is lost by mistake, but data of a former user stays until somebody acts. **b)** They are deleted with the account. Best for privacy, but final. **c)** The admin selects a or b at each deletion. One more path to test | a, as suggested in #98 |
| D4 | How does an old report get an owner? | **a)** Only an admin assigns it, one [selected report](#assignment-of-single-reports) at a time or several. Manual work for each history. **b)** Also a signed-in user who knows the vehicle password. Less work, but a previous owner can claim the reports of the present one, and open histories have no password | a |
| D5 | How do accounts after the first admin get their first password? | **a)** One-time code, valid for 24 hours. The admin never knows the password. **b)** The admin sets a password. One step less for the admin, but two people know it, and it can stay unchanged. The table for codes stays, because the recovery needs it | a |
| D6 | How long does an account session last? | **a)** 30 minutes, as for a vehicle. Safe on shared devices, but many sign-ins. **b)** 12 hours, fixed. An open browser on a shared device stays signed in for that time. **c)** Extended with each request. Comfortable, but page views then write to the database | b |
| D7 | What can an admin do with reports of other accounts? | **a)** Read them, and assign [single reports](#assignment-of-single-reports) to another account. This corrects a wrong assignment, but the present owner is not asked and loses the report. **b)** Read only. A wrong assignment can then be corrected only after the deletion of the account. **c)** Also edit and delete. Helps with support, but changes data without the owner | a |
| D8 | When do vehicle passwords end? | **a)** Never. The old code and its tests stay forever. **b)** With schema 12, after at least one release in which the maintainer runs `accounts` and `stats` shows no old history. **c)** Together with schema 11. No transition | b. Then `accounts` also becomes the only mode |
| D9 | How can the operator go back from schema 11 to an older release? | **Decided:** lossless migration or downgrade is not required at this stage. Explicit fresh/reset database, optional old backup for use with its matching release. No silent data deletion, in-place downgrade or rewrite of live data authorized by this design | Fresh database; keep forward-only migrations |
| D10 | What does the log contain for an account session? | **a)** The account ID, no VIN. This differs from the decision for VIN sessions in #40 and #69, which log the full VIN. An operator then finds a vehicle by the IDs in the path and the database. **b)** Also the full VIN, as in #40. One rule for all sessions, but the database must then store the full VIN of each vehicle permanently. Today it does so only for sessions | a, because #40 and #69 were decided before accounts existed. If the same rule must apply, b |
| D11 | What can a session with the default password do? The default itself is [decided](#first-admin) | **a)** Only set a new password. It protects the reports and accounts from everyone who only signs in with the default, and the default cannot stay in use. It does not protect against a takeover: the first person who signs in can set the password and is then the admin. Costs the column `bootstrap` and its checks. **b)** Everything that an admin can do. Less code, but the default can stay in use unnoticed, and everyone who reaches the server can then read all reports | a |
