# Storage and deployment

The default storage is SQLite, which this page describes. An external [PostgreSQL](postgresql.md) server is optional.

Run one replica with a dedicated writable local volume. The process opens `packtrace.db` in WAL mode with file permissions 0600. The database holds a digest of the uppercased VIN, the last four VIN characters in plain text for display, session digests, the full VIN of each session, password hashes, setup code digests, exact ordered source blobs, analysis JSON with interval boundaries and algorithm version, build version, interval confirmations and [entered battery tests](independent-tests.md). Schema version 3 adds the confirmations table, version 4 the session VIN, version 5 the marker for reports whose original inputs were removed. Closing a vehicle deletes its session row. Expired rows stay until the next vehicle is opened. VIN hashing is not encryption. **Original inputs can contain coordinates, identifiers and timestamps.** No raw file download route exists. An [upload that waits for a decision](import.md#review-page) stays only in memory, up to 32 MiB in total. Use encrypted storage and protect backups. A new import creates a new entry. Data remains until the operator removes it with the commands in [Operator data lifecycle](operations.md). Retention is opt-in.

Use `packtrace backup` for a verified online snapshot, or stop the process and copy the whole data directory, including any WAL files. See [Operator data lifecycle](operations.md) for restore verification and WAL limitations. Restore with the process stopped and restrict access to the operating system user. Backups contain the password hashes and active sessions. A restore brings back the passwords that were valid at backup time, so issue setup codes to affected owners if needed. The app upgrades older schemas forward in place at startup and declines newer schema versions. Schema 8 marks every existing report as `legacy`, without a vehicle model, see [Profile stored with a report](profiles.md#profile-stored-with-a-report). Back up before you upgrade, because an older release cannot open an upgraded database. To go back, restore the backup with the older release. Reports imported after the upgrade are then missing. Avoid network filesystems for SQLite. Preserve the original Host through proxies. Serve HTTPS and pass `--secure-cookies` as described in [Vehicle passwords](passwords.md).

There are two health endpoints. `/healthz` only shows that the process responds, so a slow or full disk causes no restart loop. `/readyz` returns 503 when a save would fail now: another process holds the database write lock for longer than 0.5 seconds, the data volume is full or read-only, or the database is closed. It takes the write lock for a moment and writes and removes a 4 KiB `ready-*` file in the data directory. A volume with only a little free space can still pass. The reason for a failure goes to the server log, not to the client.

The server writes JSON logs to stdout: one `request` line per request with method, path, status, bytes, duration, protocol, request content length and the client IP from the connection. The headers `X-Forwarded-For`, `X-Real-IP`, `Host`, `User-Agent` and `Referer` are logged raw when present and omitted when empty; browsers usually send no `Referer` because the app sets `Referrer-Policy: no-referrer`. Queries, bodies, cookies, file names and tokens are never logged. Requests that open a vehicle or run within its session add the full `vin`. A session that a [dropped recording](brc.md#drop-a-recording) or archive opens is logged like every other session. From an import, Packtrace writes no other data to the log: the VIN of the file is not logged for the drop itself, for the page that asks for the password, for a wrong password there, or for a rejected or mixed upload, and names from an archive are not logged. The path and the headers named above are logged as the client sends them, so Packtrace does not control their content. Report paths contain the report ID, which opens nothing without a session. Health probes are not logged. Client IPs, user agents and VINs are personal data, so treat logs as personal data.

The `scratch` image contains the static Packtrace binary and license notices. For SQLite, mount a writable data volume. Packtrace needs no writable `/tmp`, because SQLite keeps temporary data in memory. The image has no time zone data, so the log times are in UTC, also if you set `TZ`. For [PostgreSQL certificate verification](postgresql.md#encryption), mount the database CA certificate or bundle read-only.

To build a local Linux image on amd64 or arm64 with Docker BuildKit, run from the project root.

```sh
arch=$(go env GOARCH)
CGO_ENABLED=0 GOOS=linux go build -trimpath -o "linux/$arch/packtrace" ./cmd/packtrace
bash scripts/notices.sh
docker build --platform "linux/$arch" -t packtrace:local .
docker run --rm --read-only --cap-drop ALL --security-opt no-new-privileges \
  -p 127.0.0.1:8080:8080 -v packtrace-data:/data packtrace:local
```

Behind a TLS proxy, append `serve --listen :8080 --data /data --secure-cookies` to `docker run`. To issue a setup code, run `docker run --rm -v packtrace-data:/data packtrace:local setup-code --data /data --vin <VIN>`.

Use a volume writable by UID/GID 65532. For a local bind mount, set ownership on a dedicated empty directory first.

## Kubernetes

The Helm chart in [charts/packtrace](../charts/packtrace) runs one replica with the Recreate strategy, a read-only root filesystem, a ClusterIP Service and a persistent claim. Ingress and the Gateway API HTTPRoute are disabled by default. The chart refuses other replica counts, also with PostgreSQL. [Several processes](postgresql.md#several-processes) explains why. Each release tag `vX.Y.Z` publishes chart version `X.Y.Z` to `oci://ghcr.io/tamcore/charts/packtrace`. The [chart README](../charts/packtrace/README.md) shows an authenticated TLS endpoint and how to back up and restore the WAL database.
