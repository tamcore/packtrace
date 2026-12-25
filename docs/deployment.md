# Storage and deployment

The default storage is SQLite, which this page describes. An external [PostgreSQL](postgresql.md) server is optional.

Run one replica with a dedicated writable local volume. The process opens `packtrace.db` in WAL mode with file permissions 0600. The database holds a digest of the uppercased VIN, the last four VIN characters in plain text for display, session digests, the full VIN of each session, password hashes, setup code digests, exact ordered source blobs, analysis JSON with interval boundaries and algorithm version, build version, interval confirmations and [entered battery tests](independent-tests.md). With [accounts](accounts.md) it also holds usernames, password hashes, roles, session and code digests, and the vehicles of each account. Closing a vehicle deletes its session row. Expired rows stay until the next vehicle is opened. VIN hashing is not encryption. **Original inputs can contain coordinates, identifiers and timestamps.** No raw file download route exists. An [upload that waits for a decision](import.md#review-page) stays only in memory, up to 32 MiB in total. Use encrypted storage and protect backups. A new import creates a new entry. Data remains until the operator removes it with the commands in [Operator data lifecycle](operations.md). Retention is opt-in.

Use `packtrace backup` for a verified online snapshot, or stop the process and copy the whole data directory, including any WAL files. See [Operator data lifecycle](operations.md) for restore verification and WAL limitations. Restore with the process stopped and restrict access to the operating system user. Backups contain the password hashes and active sessions. A restore brings back the passwords that were valid at backup time, so issue setup codes to affected owners if needed. The app upgrades older schemas forward in place at startup and declines newer schema versions. **Schema 11 is an exception: it needs a new database** if the old one has reports or entries. The app then refuses to start and changes nothing, see [Start with a new database](operations.md#start-with-a-new-database). Back up before you upgrade, because an older release cannot open an upgraded database. To go back, restore the backup with the older release. Reports imported after the upgrade are then missing. Avoid network filesystems for SQLite. Preserve the original Host through proxies. Serve HTTPS and pass `--secure-cookies` as described in [Vehicle passwords](passwords.md).

There are two health endpoints. `/healthz` only shows that the process responds, so a slow or full disk causes no restart loop. `/readyz` returns 503 when a save would fail now: another process holds the database write lock for longer than 0.5 seconds, the data volume is full or read-only, or the database is closed. It takes the write lock for a moment and writes and removes a 4 KiB `ready-*` file in the data directory. A volume with only a little free space can still pass. [Imports stop earlier](#free-space-for-imports), so that they do not fill the volume. The reason for a failure goes to the server log, not to the client.

The server writes JSON logs to stdout: one `request` line per request with method, path, status, bytes, duration, protocol, request content length and the client IP from the connection. The headers `X-Forwarded-For`, `X-Real-IP`, `Host`, `User-Agent` and `Referer` are logged raw when present and omitted when empty. Only the link of a [public report](public-reports.md) is hidden, as `/r/…`, in the path and in `Referer`; browsers usually send no `Referer` because the app sets `Referrer-Policy: no-referrer`. Queries, bodies, file names, tokens and all cookies except the trace ID below are never logged. Requests that open a vehicle or run within its session add the full `vin`. Requests of an [account](accounts.md) session add the account ID in `account` and the username in `username`, and no `vin`. The username comes from the session and never from a form, so a failed sign-in adds neither of them. A session that a [dropped recording](brc.md#drop-a-recording) or archive opens is logged like every other session. From an import, Packtrace writes no other data to the log: the VIN of the file is not logged for the drop itself, for the page that asks for the password, for a wrong password there, or for a rejected or mixed upload, and names from an archive are not logged. The path and the headers named above are logged as the client sends them, so Packtrace does not control their content. Report paths contain the report ID, which opens nothing without a session. Health probes are not logged. Client IPs, user agents, VINs, usernames, account IDs and trace IDs are personal data, so treat logs as personal data.

## Trace a session in the log

Every browser session has a random trace ID of 26 characters, also without an open vehicle. Each `request` line has it in the field `session`. Search for this value to see all requests of one visitor in their order.

- **Cookie:** `packtrace_trace` keeps the ID until the browser ends its session. It has no lifetime of its own, and the same `HttpOnly`, `SameSite=Strict` and `Secure` rules as the other cookies.
- **Duration:** the ID stays the same when a person opens a vehicle, so the steps before an error stay connected. **Close vehicle** starts a new ID. A client without cookies gets a new ID for each request. A visit through a link on another site also starts a new ID, because the browser does not send the cookie then.
- **Meaning:** the ID only connects log lines. It is random, is not derived from a VIN, a session token or a form, and gives no access. The client sends it, so it can also send the ID of another session. The ID therefore proves no identity. Packtrace replaces a value with a wrong format and does not log it.
- **Privacy:** the ID connects the requests of one visitor, so it is personal data like the IP address. Packtrace stores it only in the cookie and the log.

A response with a status from 500 also writes exactly one line `server error` with `session`, `method`, `path`, `status` and `cause`. The page of an unexpected error shows the ID as a reference that a person can send to you. It shows no cause. The level is `ERROR`, or `WARN` if only an overload caused it.

- **Unavailable database:** the status is 500, also if Packtrace cannot check the session. It then never acts as if no vehicle was open. The status is 503 if another write holds the lock for more than 5 seconds or if the server has no free connection. A new attempt can work then.
- **Panic:** the page has status 500 and the reference if the answer did not start yet. Otherwise the connection ends, and `status` is the one that was already sent. The `cause` is `panic` with the type and the place in the code, for example `panic (runtime.boundsError at internal/server.appServer.show:230)`. The text of the panic is not logged, because it can contain input.
- **Cancelled request:** if the client ends the connection first, there is no `server error` line. The `request` line has status 499, which no client receives. An expired time limit of the server is different: it writes the `server error` line with `timeout`.

```sh
kubectl logs deploy/packtrace | grep '"session":"<ID>"'
```

The `cause` names the operation from a fixed list in `internal/server/trace.go`, for example `store: save reports`. The class of the error follows in parentheses: `timeout`, `canceled`, `connection lost`, `no connection`, `volume full` for an import that would use the [reserve](#free-space-for-imports), a SQLite result code such as `sqlite 13`, an `SQLSTATE` code, the name of a template or the Go type. It never contains the text of the error, because this text can quote stored values. The readiness check has its own `not ready` line without a trace ID.

## Free space for imports

With SQLite, every import leaves **64 MiB** of the volume free. An import that needs more space gets HTTP 507, and nothing of it is saved. The page says that the server has no space left. The [log](#trace-a-session-in-the-log) has the cause `store: save reports (volume full)`.

- **What the reserve is for:** SQLite writes each change to its write-ahead log first. The log of the largest import needs up to about 34 MiB, and the log for the deletion of the largest report about 18 MiB. The rest is for sessions, sign-ins and other small entries. Pages, sign-ins, `/readyz` and `packtrace delete` therefore continue to work.
- **What counts as free:** the free bytes of the file system for this process, and the free pages in the database file. Deletions leave such pages, because the file does not get smaller. New imports use them. Data in the log that needs more space in the database file later counts as used. A long reader, for example a backup, keeps such data in the log, so imports can stop earlier until it ends.
- **After a refusal:** [delete reports](operations.md#delete-a-report-or-its-sources), use the [retention](operations.md#retention), or make the volume larger. Imports work again without a restart. An upload that [waits for an answer](import.md#review-page) stays for the rest of its time, and you can repeat the step.
- **Size of the volume:** a new volume of 128 MiB takes the largest import. The chart uses 1 GiB. In a test with files of 16 MiB, 59 imports fitted into 1 GiB and 11 into 256 MiB. If a volume had less than 64 MiB free before an upgrade, deletions can be too little, because the log needs free space outside the database file. Then make the volume larger.
- **What this does not prevent:** everybody who can reach the start page can use the space above the reserve. A small ZIP archive is enough, because Packtrace stores the unpacked content. Then nobody can import until you remove data. Protect a public server with an authenticating proxy. Small entries, for example sessions and battery tests, are not refused and can slowly use the reserve.
- **Unknown free space:** if the system does not tell the free space, imports have no limit. The log says so once.

With PostgreSQL, Packtrace does not check the free space, see [PostgreSQL](postgresql.md#commands).

## Memory and simultaneous uploads

Packtrace reads, unpacks, analyzes and saves an upload in memory. To keep the memory bounded, it works on at most **two uploads at the same time**, and at most one of them can come from a browser without an open vehicle. This includes the last step of an upload that [waited for an answer](import.md#review-page).

- **No free slot:** the answer is 503 and says that nothing was saved. The [log](#trace-a-session-in-the-log) has the cause `overload: work on other uploads`. There is no queue. Packtrace still receives the refused file to its end and keeps nothing of it, because a browser shows the answer only after it sent the file.
- **Slow clients:** an upload ends with 408 if the client sends nothing for 15 seconds, or if the file needs more than 90 seconds. Its slot is free then. The page shows nothing of an open vehicle, because it does not use the database. A refused file that is too slow gets the same page with 503. For 16 MiB in 90 seconds, a client needs about 1.5 Mbit/s.
- **What this does not prevent:** a person without a session can still take the only slot for the start page again and again, so that other visitors get 503. Uploads of open vehicles continue. A person who knows the VIN of a vehicle without a password can open it and use the second slot too. If the server is public, limit the requests to `/drop` and `/reports` at the proxy.

**Memory limit:** give the process 384 MiB and set the environment variable `GOMEMLIMIT` to `300MiB`. The [Helm chart](../charts/packtrace/README.md) does both. `GOMEMLIMIT` tells the Go runtime to collect garbage earlier. It is an addition and does not replace the limit for uploads. Keep it at no more than about 80 % of the memory limit, because SQLite uses more memory beside it, and [commands in the same container](operations.md#memory-of-commands-beside-the-server) do, too.

The peak of the process memory was measured in a container with synthetic files of 16 MiB, six to eight uploads at the same time in several rounds, and held uploads of 32 MiB. The first row also covers archives whose results have almost the [limit of 16 MiB](brc.md#limits-and-rejected-archives), and recordings with very many suspected charge readings:

| Load | `GOMEMLIMIT` | Peak |
| --- | --- | --- |
| Also password checks all the time, SQLite | 300 MiB | 315 MiB |
| Without password checks, PostgreSQL | 300 MiB | 302 MiB |
| Also password checks all the time, SQLite | 200 MiB | 230 MiB, but single requests took up to 10 seconds |
| Also password checks all the time, SQLite | not set | 366 MiB |

With 256 MiB and without `GOMEMLIMIT`, the same load ended the process.

The `scratch` image contains the static Packtrace binary and license notices. For SQLite, mount a writable data volume. Packtrace needs no writable `/tmp`, because SQLite keeps temporary data in memory. The image has no time zone data, so the log times are in UTC, also if you set `TZ`. For [PostgreSQL certificate verification](postgresql.md#encryption), mount the database CA certificate or bundle read-only.

To build a local Linux image on amd64 or arm64 with Docker BuildKit, run from the project root.

```sh
arch=$(go env GOARCH)
CGO_ENABLED=0 GOOS=linux go build -trimpath -o "linux/$arch/packtrace" ./cmd/packtrace
bash scripts/notices.sh
docker build --platform "linux/$arch" -t packtrace:local .
docker run --rm --read-only --cap-drop ALL --security-opt no-new-privileges \
  --memory 384m -e GOMEMLIMIT=300MiB \
  -p 127.0.0.1:8080:8080 -v packtrace-data:/data packtrace:local
```

Behind a TLS proxy, append `serve --listen :8080 --data /data --secure-cookies` to `docker run`. Add `--access both` or `--access accounts` for [accounts](accounts.md), and pass the first admin with `-e PACKTRACE_ADMIN_USER -e PACKTRACE_ADMIN_PASS`, so that the values come from your environment and not from the command line. To issue a setup code, run `docker run --rm -v packtrace-data:/data packtrace:local setup-code --data /data --vin <VIN>`.

At a stop, the server accepts no new connection and waits up to 25 seconds for running uploads. It then closes the other connections, and the browser gets no answer. The server saves an upload completely or not at all. It can have saved the report just before the connection closed, so look at the history before you send the file again. Kubernetes waits 30 seconds by default, but `docker stop` waits only 10. Add `--stop-timeout 30` to `docker run` to use the full time.

The process runs as UID/GID 65532. A new named volume, as in the example, gets this owner from the image. For a bind mount, or a volume that already exists, set the ownership on a dedicated empty directory first.

## Kubernetes

The Helm chart in [charts/packtrace](../charts/packtrace) runs one replica with the Recreate strategy, a read-only root filesystem, a ClusterIP Service and a persistent claim. Ingress and the Gateway API HTTPRoute are disabled by default. The chart refuses other replica counts, also with PostgreSQL. [Several processes](postgresql.md#several-processes) explains why. Each release tag `vX.Y.Z` publishes chart version `X.Y.Z` to `oci://ghcr.io/tamcore/charts/packtrace`. The [chart README](../charts/packtrace/README.md) shows an authenticated TLS endpoint and how to back up and restore the WAL database.
