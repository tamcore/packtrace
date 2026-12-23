# Vehicle passwords

Vehicles stay open with the VIN alone until the owner sets a password. Knowledge of a VIN is not sufficient to set one, so a stranger cannot lock out the owner.

1. The operator confirms the owner out of band and runs `packtrace setup-code --data ./data --vin <VIN>`. The command prints a one-time code that is valid for 24 hours. A new code replaces the previous one. It can run while the server runs.
2. The owner selects **Set or reset a password** on the start page, enters the VIN, the code and a password of 12 to 128 characters.
3. The app consumes the code, stores the password hash and ends all sessions of that vehicle, including sessions opened before protection.

After that, history, uploads, original and recalculated reports and PDFs require a session opened with the password. **Vehicle password** on the history page changes or removes the password. Both actions require the current password and end all other sessions. A wrong password or setup code gets the same message for every well-formed VIN, whether it exists or not. A malformed VIN gets a format hint. After 5 failed passwords in one minute, the app blocks password attempts for that vehicle for the rest of the minute. Setup codes have their own counter with the same limit. A successful attempt resets the counter. The app checks the setup code before it hashes the new password, so invalid codes cost no Argon2id work. A session expires after 30 minutes.

**Recovery:** for a lost password, the operator issues a new setup code with the same command. The owner sets a new password with it, which replaces the old one and ends all sessions. The operator never sees the password.

**Threat model:** the password protects one vehicle's reports from other users of the same instance who know the VIN. It does not protect against the operator, a host compromise, or anyone who can read the database or backups, because reports are not encrypted. The database stores an Argon2id hash (salted, with versioned parameters) and a SHA-256 digest of each setup code, never the plaintext. The app does not log passwords, codes or session tokens. Access logs contain the VIN entered on the start page, see [Storage and deployment](deployment.md). Throttling is per vehicle in memory, so an attacker can delay the owner by one minute at a time, and a restart resets the counters. Set codes only after you confirm the owner, and send them through a private channel.

**TLS boundary:** passwords and session cookies must not cross an untrusted network in clear text. Terminate TLS at the app or at a reverse proxy on the same host or a trusted network. Behind such a proxy, start the server with `--secure-cookies` so that the browser sends the session cookie over HTTPS only. Cookies are always `HttpOnly` and `SameSite=Strict`. Keep the default plain HTTP only for `127.0.0.1`.
