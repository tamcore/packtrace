# Storage and deployment

Run one replica with a dedicated writable local volume. The process opens `packtrace.db` in WAL mode with file permissions 0600. The database holds a digest of the uppercased VIN, session information, exact ordered source blobs, analysis JSON and build version. VIN hashing is not encryption. **Original inputs can contain coordinates, identifiers and timestamps.** No raw file download route exists. Use encrypted storage and protect backups. A new import creates a new entry. Data remains until the operator removes it.

Stop the process before copying the whole data directory, including any WAL files. Restore with the process stopped and restrict access to the operating system user. The app declines newer schema versions. Avoid network filesystems for SQLite. Health endpoints are `/healthz` and `/readyz`. Preserve the original Host through proxies. Serve HTTPS and set the Secure attribute on the session cookie at the TLS terminator.

The server writes JSON logs to stdout: one `request` line per request with method, route pattern, status, bytes, duration, protocol, request content length and the client IP from the connection. The headers `X-Forwarded-For`, `X-Real-IP`, `Host`, `User-Agent` and `Referer` are logged raw when present and omitted when empty; browsers usually send no `Referer` because the app sets `Referrer-Policy: no-referrer`. Raw paths, queries, bodies, cookies, file names and tokens are never logged. `POST /open` adds the entered `vin`, and requests within a session add `vehicle`, the first 12 hex characters of the vehicle digest. Health probes are not logged. Client IPs, user agents and VINs are personal data, so treat logs as personal data.

To build a local Linux image on amd64 or arm64 with Docker BuildKit, run from the project root.

```sh
arch=$(go env GOARCH)
CGO_ENABLED=0 GOOS=linux go build -trimpath -o "linux/$arch/packtrace" ./cmd/packtrace
bash scripts/notices.sh
docker build --platform "linux/$arch" -t packtrace:local .
docker run --rm --read-only --cap-drop ALL --security-opt no-new-privileges \
  -p 127.0.0.1:8080:8080 -v packtrace-data:/data packtrace:local
```

Use a volume writable by UID/GID 65532. The Dockerfile only packages a prebuilt binary. For a local bind mount, set ownership on a dedicated empty directory first.

## Kubernetes

The Helm chart in [charts/packtrace](../charts/packtrace) runs one replica with the Recreate strategy, a read-only root filesystem, a ClusterIP Service and a persistent claim. Ingress and the Gateway API HTTPRoute are disabled by default. The chart refuses other replica counts. Each release tag `vX.Y.Z` publishes chart version `X.Y.Z` to `oci://ghcr.io/tamcore/charts/packtrace`. The [chart README](../charts/packtrace/README.md) shows an authenticated TLS endpoint and how to back up and restore the WAL database.
