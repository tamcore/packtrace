# Accounts

Each person signs in with a username and a password and sees only their own vehicles and reports. A VIN describes a vehicle and gives no access. Without an account, a visitor can only upload a file for a [public report](public-reports.md).

This page is for the operator. The [design](accounts-design.md) explains the reasons, and [rollout and operation](accounts-rollout.md) the details of assignment, deletion and backup.

## First admin

On the first start, Packtrace creates one admin before it accepts requests.

| Variables | First admin |
| --- | --- |
| None, with an empty database | Username `admin`, password `admin` |
| None, with reports or battery tests in the database | The server does not start and changes nothing. Set both variables. Otherwise everybody could read these reports with the default password |
| `PACKTRACE_ADMIN_USER` and `PACKTRACE_ADMIN_PASS` | Your values. The username has 3 to 32 of the characters `a-z`, `0-9`, `.`, `_` and `-`, the password 12 to 128 characters. A line break at the end of the password does not count |
| Only one of them, or an invalid or empty value | The server does not start. The message names the variables and never their values |

**Risk of the default password.** Everyone who reaches the server can sign in with it, read all reports, manage accounts and change the password, so that you lose the access. **Before the server can be reached from a network**, set both variables for the first start, or sign in locally and change the password. The default password has no other limitation: it opens a normal session with all rights of an admin, and nothing forces you to change it. The log has a warning at each start while an admin still has it.

- The variables work only for the first start. As soon as an account exists, Packtrace ignores them, also if they are invalid. A changed variable never changes an account.
- If two servers start at the same time with the same database, exactly one admin exists afterwards.
- There is no flag for the password, because every local user can read the process list.
- The Helm chart can create the password or take it from your Secret, see its [README](../charts/packtrace/README.md#accounts).

## Upgrade from the access by VIN

Versions before the first release let people open a history with a VIN and an optional vehicle password. This access, `--access`, `setup-code` and all vehicle passwords are gone.

1. Back up the database, see [Operator data lifecycle](operations.md).
2. Remove `--access` from the command, or `access` from the Helm values. The server and the chart refuse it.
3. Set both variables for the first admin. Without them, the server does not start if the database has reports or battery tests. Start the new version and sign in.
4. Add an account for each person under **Admin**, and give them their one-time code through a private channel. The code is valid for 24 hours, and the person sets the password with it.
5. [Assign](#assign-reports) the reports without an owner to the accounts, or delete them. Only admins see them. A VIN is no proof, so confirm the owner first. `packtrace stats` shows [how many are left](operations.md#counts-and-size-by-age).

**Way back:** the older version with the backup.

## What a person can do

- **My reports** shows the reports and battery tests of all own vehicles. The VIN in a `.brc` file selects the vehicle, or adds it. For a file without a VIN, Packtrace asks for the vehicle. To compare two snapshots, open the vehicle first.
- Two people can have the same VIN, for example before and after a sale. Each one has an own vehicle and sees nothing of the other.
- A person can [delete](operations.md#deletion-in-an-account) own reports, own battery tests and an empty vehicle. This needs no admin.
- If the operator turned on [passkeys](passkeys.md), a person can add them under **Account** and sign in without a username and a password.
- The page **Account** changes the password and the username, both with the present password. **Sign out everywhere** ends all sessions, also the one in this browser.

## What an admin can do

- **Accounts:** add and delete accounts, issue one-time codes, and change usernames and roles. The code appears only once. A person who forgot the password gets a new code in the same way.
- **All reports** and **Reports without an account:** open every report and battery test, but not change it. Only the owner can do that.
- **Present password.** Three actions give a person the access of an admin, so they need the password of the admin who does them: a new account with the role Admin, the role Admin for an existing account, and a code for another admin. So a stolen session is not sufficient. Your own username and password change only on the page **Account**.
- **Last admin.** You cannot delete the last admin who has set a password, or take the role away.
- **After you remove an admin**, by deletion or by a new role, issue new codes for all accounts whose code is still open. The removed admin can know these codes.
- **A deleted account** leaves its reports and battery tests without an owner. Only admins see them. A new account with the same username does not get them back.

### Assign reports

Open a report or a battery test under **Admin** and select the link to assign it. The page lists the entries at the same place, at most 500 reports and 500 tests. Select each entry on its own, because one VIN history can have entries of an earlier and of the present owner.

- For a VIN history of an earlier version, also enter the VIN. The server stores only a digest and compares it with your entry.
- The entries go to the vehicle of the account with the same VIN, or to a new one. All others stay at their place.
- The earlier owner cannot see the entries any more and must sign in again.
- On the same page you can delete entries without an owner. You cannot delete entries of an account.

## Lost access

- **A person forgot the password:** an admin issues a new code on the page of the account.
- **No admin can sign in:** run `packtrace admin-code --data ./data` on the host, with the storage of the server. It lists the usernames of the admins. With `--login NAME` it prints a one-time code for this admin, who enters it on the page `/code`. A used code also revokes the [passkeys](passkeys.md) of the account. The command creates no account and gives nobody the role. It can run while the server runs.
- **Somebody else used the default password:** use the recovery above. Then check all accounts and the owners of the reports.

## Sessions and log

A session ends 12 hours after the sign-in, or 30 days after it with **Remember me**. Use does not extend it. A new password, a changed role and a deleted account end all sessions of the account.

The access log has the account ID and the username for each request of an account, and no VIN. See [Storage and deployment](deployment.md).

## Passwords, limits and TLS

The database stores an Argon2id hash of each password (salted, with versioned parameters) and a SHA-256 digest of each code and session, never the plaintext. The app does not log passwords, codes or session tokens. An account does not protect against the operator, an admin, a host compromise, or anyone who can read the database or a backup, because reports are not encrypted.

**TLS:** passwords and session cookies must not cross an untrusted network in clear text. Terminate TLS at a reverse proxy on the same host or a trusted network, and start the server with `--secure-cookies`, so that the browser sends the session cookie over HTTPS only. Cookies are always `HttpOnly` and `SameSite=Strict`. Keep the default plain HTTP only for `127.0.0.1`.

No limit uses the address of the client, because the app cannot verify it behind a proxy.

| Limit | Value | Answer above it |
| --- | --- | --- |
| Attempts with a password | 5 per username in one minute | 429 for the rest of the minute |
| Attempts with a one-time code | 5 per username in one minute, with their own counter | 429 for the rest of the minute |
| Attempts with the present password in a session | 5 per account in one minute | 429 for the rest of the minute |
| Counted usernames | 1,000 at a time in each counter | 429 for a username that is not counted yet, until an entry ends after at most one minute |
| Argon2id operations | 2 at the same time for the whole server, about 40 MiB of memory | The request waits |
| Requests that wait for Argon2id | 16, at most 8 of them without a session | 503 at once |

- The app counts each attempt before it verifies it, so parallel requests cannot exceed the limit. A successful attempt resets the counter. An attempt that gets 503 also counts.
- Known and unknown usernames get the same answers.
- The limits do not keep the sign-in available: a person who knows a username can delay its owner by one minute at a time, and a flood of requests can delay everybody who signs in. Open sessions continue to work.
- A cancelled request frees its place. The limits are in memory, so a restart resets them.
- If the line is full, the [log](deployment.md) has the cause `overload: wait for a password check`.
