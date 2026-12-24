# Vehicle passwords

This page applies to the access by VIN, which is the default. With `--access accounts` a VIN and its password open nothing, see [Accounts](accounts.md).

Vehicles stay open with the VIN alone until the owner sets a password. Knowledge of a VIN is not sufficient to set one, so a stranger cannot lock out the owner.

1. The operator confirms the owner out of band and runs `packtrace setup-code --data ./data --vin <VIN>`. The command prints a one-time code that is valid for 24 hours. A new code replaces the previous one. It can run while the server runs, and also before its first start. It then creates the database and says so, because the code works only for a server with the same `--data`.
2. The owner closes the vehicle if it is open, selects **Set or reset a password** on the start page and enters the VIN, the code and a password of 12 to 128 characters. The page hides the code like a password, because an unused code can replace the password. Upper or lower case and hyphens in the code do not matter.
3. The app consumes the code, stores the password hash and ends all sessions of that vehicle, including sessions opened before protection. The browser that sets the password gets a new session.

After that, history, uploads, the remembered [vehicle profile](profiles.md#remembered-profile), [entered battery tests](independent-tests.md), original and recalculated reports and PDFs require a session opened with the password. **Vehicle password** on the history page shows whether the vehicle has a password. It explains the setup and the recovery, and changes or removes the password in two separate forms. The start page and its error messages do not state whether a vehicle has a password. A form from a tab of an earlier session changes nothing, also if both vehicles have the same password, and gets status 409. A change and a removal require the current password, end all other sessions and invalidate any outstanding setup code of that vehicle. A wrong password or setup code gets the same message for every well-formed VIN, whether it exists or not. A malformed VIN gets a format hint. The password for a [dropped recording](brc.md#drop-a-recording) uses the same check and the same [limits](#limits). The page that asks for it shows only the last four characters of the VIN from the file, and nothing about history, profile, reports or battery tests. A session expires after 30 minutes. Each request that changes data of an open vehicle checks its session again in the transaction of the write. If the vehicle was closed or the password changed while the form was on its way, the app changes nothing and answers with status 401. The app also checks the session again before the first byte of each page, PDF and error message about an open vehicle. An ended session gets the same answer there and no vehicle data. A redirect after a finished change is not checked, because it carries no data and a password change itself ends the old session.

**Without a password,** anyone with the VIN and access to the server can see and add reports, change their names, capture dates and dashboard readings, set the profile for future imports, and add, change and delete entered battery tests. The start page and the history page say this in the same words.

**Recovery:** for a lost password, the operator issues a new setup code with the same command. The owner sets a new password with it, which replaces the old one and ends all sessions. The operator never sees the password.

**Threat model:** the password protects one vehicle's reports from other users of the same instance who know the VIN. It does not protect against the operator, an admin if [accounts](accounts.md) are on, a host compromise, or anyone who can read the database or backups, because reports are not encrypted. The database stores an Argon2id hash (salted, with versioned parameters) and a SHA-256 digest of each setup code, never the plaintext. The app does not log passwords, codes or session tokens. Access logs contain the VIN entered on the start page, see [Storage and deployment](deployment.md). The [limits](#limits) do not keep a protected vehicle available: an attacker who knows the VIN can delay the owner by one minute at a time, and a flood of requests can delay everybody who opens a protected vehicle or uses a setup code. Open sessions continue to work. Set codes only after you confirm the owner, and send them through a private channel.

**TLS boundary:** passwords and session cookies must not cross an untrusted network in clear text. Terminate TLS at the app or at a reverse proxy on the same host or a trusted network. Behind such a proxy, start the server with `--secure-cookies` so that the browser sends the session cookie over HTTPS only. Cookies are always `HttpOnly` and `SameSite=Strict`. Keep the default plain HTTP only for `127.0.0.1`.

## Limits

The app itself enforces these limits. No limit uses the address of the client, because the app cannot verify it behind a proxy.

| Limit | Value | Answer above it |
| --- | --- | --- |
| Attempts with a password | 5 per vehicle in one minute | 429 for the rest of the minute |
| Attempts with a setup code | 5 per vehicle in one minute, with their own counter | 429 for the rest of the minute |
| Counted vehicles | 1,000 at a time in each counter | 429 for a vehicle that is not counted yet, until an entry ends after at most one minute |
| Argon2id operations | 2 at the same time for the whole server, about 40 MiB of memory | The request waits |
| Requests that wait for Argon2id | 16, at most 8 of them without an open vehicle | 503 at once |

- The app counts each attempt before it verifies the password or the code, so parallel requests cannot exceed the limit. A successful attempt resets the counter of the vehicle. An attempt that gets 503 also counts.
- Opening a vehicle, a dropped recording and a setup code count as requests without an open vehicle, also if the browser has one open. Only a change or a removal of the password in an open vehicle can use the other places.
- A setup code is checked before the new password is hashed, so a wrong code needs no Argon2id operation and gets its normal answer, also if 16 requests wait. If a correct code gets 503, it stays valid.
- A cancelled request frees its place. The limits are in memory, so a restart resets them.
- If the line is full, the [log](deployment.md) has the cause `overload: wait for a password check`.
