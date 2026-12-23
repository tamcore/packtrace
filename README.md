# Packtrace

Self-hosted battery reports for the 77 kWh Škoda Enyaq. Import Car Scanner exports, inspect cell groups and temperature sensors, and download an A4 PDF. Reopen the history with the same VIN. Recalculate an old report from the archived input without overwriting the original analysis.

**Keep the service private.** Anyone who knows a VIN and can reach this instance can read that vehicle's reports and add new ones. The app does not verify ownership. Put it behind an authenticated TLS reverse proxy for shared use. VIN passwords are [planned](../../issues/1).

## Run locally

Requires Go 1.27. SQLite, the UI and the PDF renderer ship in the binary.

```sh
go run ./cmd/packtrace serve --listen 127.0.0.1:8080 --data ./data
```

Open [localhost:8080](http://127.0.0.1:8080/). Try the synthetic identifier `TEST0000000000001` and the files below. Enter your own VIN for real uploads. The VIN comes from the form. Confirm the vehicle before each import because the source may have no VIN.

| Example | Upload | Result |
| --- | --- | --- |
| [Parked snapshot](testdata/snapshot.txt) | First field only | 93 cell groups, 24 temperatures, missing channels and inconsistent charge flagged |
| [Start](testdata/start.txt) and [end](testdata/end.txt) | One TXT per field, in order | 69 kWh out, 5 kWh returned, 64 kWh net |
| [Continuous recording](testdata/drive.csv) | First field only | Same drive, 100% to 10%, estimated 71.1 kWh over a full displayed window |

The history shows UTC **import** times. Close the vehicle to end the session. Each new lookup creates a 30-minute session. The report ID alone never opens an export. **Recalculate** runs the current analysis on the saved bytes and lets you download a new PDF. **View original** uses the saved analysis with the current renderer. Packtrace does not archive rendered PDFs.

## Capture a drive

1. Select the Enyaq profile and English sensor names. Compare the displayed SoC channel with the dashboard on a short drive and confirm both signed counters update. Park before using your phone.
2. After charging, unplug and export **All sensors** as text. For a useful cell comparison, capture readings under low, stable load. Check the export for millivolt precision.
3. Drive normally without plugging in. Stop with a comfortable reserve near a charger and repeat the export before charging. Measure a recharge in a separate pair.
4. Alternatively record one continuous session with [Car Scanner data recording](https://www.carscanner.info/records/). Display the three required numeric channels. Disconnect to save, then on iOS swipe left on the recording and choose More → Share → CSV.

### Supported data

UTF-8 TXT snapshots use lines such as `[8C.BMS] DC Battery voltage: 366.5 V`. A long-form CSV starts with `SECONDS;PID;VALUE;UNITS`, with optional extra columns. Comma delimiters and decimal commas in unambiguous fields work too. Use elapsed seconds in nondecreasing order. The three key signals must be sampled together near each endpoint. Combined request limit is 16 MiB including multipart overhead.

| Channel | Unit | Expected behavior |
| --- | --- | --- |
| `[8C.BMS] State of charge Display` | % | Dashboard charge, 0 to 100 |
| `[8C.BMS] Total accumulated discharge (kWh)` | kWh | Nonpositive, becomes more negative |
| `[8C.BMS] Total accumulated charge (kWh)` | kWh | Nonnegative, increases with regeneration or charging |

Use a single uninterrupted session. Counter reversals, conflicting SoC and pronounced changes of direction can block a report. A pair of snapshots cannot prove there was no intervening charge. Inspect warnings and repeat under comparable conditions. Missing data stays missing. The example CSV is synthetic, and support for other Car Scanner versions and localized labels is unverified.

### What the numbers mean

- Net output equals the increase in discharge magnitude minus the increase in charge. Input during a drive includes regenerative braking. A net recharge is shown separately.
- A discharge of at least 70 percentage points enables a linear full-window estimate. For example, 64 ÷ 0.90 gives 71.1 kWh. This assumes equal energy per displayed percentage point. The cutoff and sanity limits are heuristics for this pack.
- The gateway's maximum divided by 77 kWh is a reference ratio. Neither that ratio nor a drive projection establishes certified state of health. Temperature, balancing, reserves and load affect comparisons. The pack groups are ordered by channel number.
- No fault clearance, independent certification, fleet benchmark or warranty claim is implied.

## Storage and deployment

Run one replica with a dedicated writable local volume. The process opens `packtrace.db` in WAL mode with file permissions 0600. The database holds a digest of the uppercased VIN, session information, exact ordered source blobs, analysis JSON and build version. VIN hashing is not encryption. **Original inputs can contain coordinates, identifiers and timestamps.** No raw file download route exists. Use encrypted storage and protect backups. A new import creates a new entry. Data remains until the operator removes it.

Stop the process before copying the whole data directory, including any WAL files. Restore with the process stopped and restrict access to the operating system user. The app declines newer schema versions. Avoid network filesystems for SQLite. Health endpoints are `/healthz` and `/readyz`. Preserve the original Host through proxies. Serve HTTPS and set the Secure attribute on the session cookie at the TLS terminator.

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

### Kubernetes

The Helm chart in [charts/packtrace](charts/packtrace) runs one replica with the Recreate strategy, a read-only root filesystem, a ClusterIP Service and a persistent claim. Ingress is disabled by default. The chart refuses other replica counts. Each release tag `vX.Y.Z` publishes chart version `X.Y.Z` to `oci://ghcr.io/tamcore/charts/packtrace`. The [chart README](charts/packtrace/README.md) shows an authenticated TLS endpoint and how to back up and restore the WAL database.

## Development

```sh
pre-commit install
go test -race ./...
go vet ./...
golangci-lint run
goreleaser check
goreleaser release --snapshot --clean --skip=publish,docker,sign
bash scripts/chart-test.sh
```

See [AGENTS.md](AGENTS.md) for conventions and the [issue tracker](../../issues) for planned work. Tags matching `v*` rerun CI before publishing Linux and macOS binaries, checksums, a multi-architecture GHCR image and then the Helm chart. Snapshots and pull requests publish nothing. Keep the GHCR package private. Dependency notices are assembled during the build.
