# Storage and deployment

Run one replica with a dedicated writable local volume. The process opens `packtrace.db` in WAL mode with file permissions 0600. The database holds a digest of the uppercased VIN, the last four VIN characters in plain text for display, session digests, the full VIN of each session, password hashes, setup code digests, exact ordered source blobs, analysis JSON with interval boundaries and algorithm version, build version and interval confirmations. Schema version 3 adds the confirmations table, version 4 the session VIN, version 5 the marker for reports whose original inputs were removed. Closing a vehicle deletes its session row. Expired rows stay until the next vehicle is opened. VIN hashing is not encryption. **Original inputs can contain coordinates, identifiers and timestamps.** No raw file download route exists. Use encrypted storage and protect backups. A new import creates a new entry. Data remains until the operator removes it with the commands in [Operator data lifecycle](operations.md). Retention is opt-in.

Use `packtrace backup` for a verified online snapshot, or stop the process and copy the whole data directory, including any WAL files. See [Operator data lifecycle](operations.md) for restore verification and WAL limitations. Restore with the process stopped and restrict access to the operating system user. Backups contain the password hashes and active sessions. A restore brings back the passwords that were valid at backup time, so issue setup codes to affected owners if needed. The app upgrades older schemas forward in place at startup and declines newer schema versions. Back up before you upgrade, because a downgrade to a release without passwords cannot open the upgraded database. Avoid network filesystems for SQLite. Preserve the original Host through proxies. Serve HTTPS and pass `--secure-cookies` as described in [Vehicle passwords](passwords.md).

There are two health endpoints. `/healthz` only shows that the process responds, so a slow or full disk causes no restart loop. `/readyz` returns 503 when a save would fail now: another process holds the database write lock for longer than 0.5 seconds, the data volume is full or read-only, or the database is closed. It takes the write lock for a moment and writes and removes a 4 KiB `ready-*` file in the data directory. A volume with only a little free space can still pass. The reason for a failure goes to the server log, not to the client.

The server writes JSON logs to stdout: one `request` line per request with method, path, status, bytes, duration, protocol, request content length and the client IP from the connection. The headers `X-Forwarded-For`, `X-Real-IP`, `Host`, `User-Agent` and `Referer` are logged raw when present and omitted when empty; browsers usually send no `Referer` because the app sets `Referrer-Policy: no-referrer`. Queries, bodies, cookies, file names and tokens are never logged. Requests that open a vehicle or run within its session add the full `vin`. Report paths contain the report ID, which opens nothing without a session. Health probes are not logged. Client IPs, user agents and VINs are personal data, so treat logs as personal data.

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

Use a volume writable by UID/GID 65532. The Dockerfile only packages a prebuilt binary. For a local bind mount, set ownership on a dedicated empty directory first.

## New-pack reference

Relative figures need one attributed reference for the pack in this instance. Pass all of `--reference-name`, `--reference-source` and `--reference-usable-kwh`, and optionally `--reference-gross-kwh`, to `serve`, for example `--reference-name "Example pack" --reference-source "Manufacturer datasheet, 2024" --reference-usable-kwh 77`. Usable energy must be 10–250 kWh, gross at least usable and at most 300 kWh. The server refuses to start with an incomplete or implausible reference. Without the flags, reports show "No benchmark". With the Helm chart, set `reference.name`, `reference.source`, `reference.usableKWh` and `reference.grossKWh`. The reference applies to every vehicle on the instance and to old reports when they are viewed. See [what the numbers mean](analysis.md#reference-and-channel-limits).

## Kubernetes

The Helm chart in [charts/packtrace](../charts/packtrace) runs one replica with the Recreate strategy, a read-only root filesystem, a ClusterIP Service and a persistent claim. Ingress and the Gateway API HTTPRoute are disabled by default. The chart refuses other replica counts. Each release tag `vX.Y.Z` publishes chart version `X.Y.Z` to `oci://ghcr.io/tamcore/charts/packtrace`. The [chart README](../charts/packtrace/README.md) shows an authenticated TLS endpoint and how to back up and restore the WAL database.
