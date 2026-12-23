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
| [Drive, DC stop, drive](testdata/midtrip.csv) | First field only | Three intervals: 54 kWh discharge with a 77.1 kWh projection, 45.6 kWh recharge, 15.1 kWh discharge |
| [Conflicting duplicates](testdata/duplicates.csv) | First field only | One ambiguous interval that needs confirmation before figures show |

The history shows UTC **import** times. Close the vehicle to end the session. Each new lookup creates a 30-minute session. The report ID alone never opens an export. **Recalculate** runs the current analysis on the saved bytes and lets you download a new PDF. **View original** uses the saved analysis with the current renderer. Packtrace does not archive rendered PDFs.

## Capture a drive

1. Select the Enyaq profile and English sensor names. Compare the displayed SoC channel with the dashboard on a short drive and confirm both signed counters update. Park before using your phone.
2. After charging, unplug and export **All sensors** as text. For a useful cell comparison, capture readings under low, stable load. Check the export for millivolt precision.
3. Drive normally without plugging in. Stop with a comfortable reserve near a charger and repeat the export before charging. Measure a recharge in a separate pair.
4. Alternatively record one continuous session with [Car Scanner data recording](https://www.carscanner.info/records/). Display the three required numeric channels. Disconnect to save, then on iOS swipe left on the recording and choose More → Share → CSV.

### Supported data

UTF-8 TXT snapshots use lines such as `[8C.BMS] DC Battery voltage: 366.5 V`. A long-form CSV starts with `SECONDS;PID;VALUE;UNITS`, with optional extra columns. Comma delimiters and decimal commas in unambiguous fields work too. Use elapsed seconds in nondecreasing order. An epoch forms each time all three key signals have a new sample. Signals more than 30 s apart make the interval ambiguous. Combined request limit is 16 MiB including multipart overhead.

| Channel | Unit | Expected behavior |
| --- | --- | --- |
| `[8C.BMS] State of charge Display` | % | Dashboard charge, 0 to 100 |
| `[8C.BMS] Total accumulated discharge (kWh)` | kWh | Nonpositive, becomes more negative |
| `[8C.BMS] Total accumulated charge (kWh)` | kWh | Nonnegative, increases with regeneration or charging |

One recording can hold several sessions, for example a drive, a DC stop and a return drive. Packtrace splits it into intervals and never treats a mixed interval as one capacity measurement:

- **External charging** is net input while the odometer stands still. **Regeneration** is input while the odometer advanced within the last 120 s. Without an odometer channel the counters set the direction and the interval says so. The Enyaq profile has no verified charging-state channel, so Packtrace does not read one.
- A charge must raise displayed charge by at least 3 percentage points. Shorter input joins the surrounding drive. More than 1 kWh of such input without motion makes the drive ambiguous.
- A counter reset or reversal and more than 10 minutes without samples while parked split the recording. A stationary stretch of 10 minutes or longer becomes its own interval. Shorter stops join a neighbour.
- Each interval passes the same charge, energy and projection checks as a single session. A failed interval stays listed as excluded with its reason. The counter and charge changes of all intervals add up exactly to those of the whole recording.
- Conflicting samples with one timestamp, sparse key signals or a rebound of more than 3 points against the energy flow make an interval ambiguous. Identical duplicates are ignored.

The report opens on the accepted interval with the largest change in displayed charge. Select another interval in the table. An ambiguous interval needs **Confirm and select** first. The confirmation is stored with the interval boundaries and the algorithm version, so it applies again after recalculation only if the boundaries are unchanged. The original analysis is never modified. Coverage is the share of an interval within 60 s of a key sample. A pair of snapshots cannot prove there was no intervening charge. Inspect warnings and repeat under comparable conditions. Missing data stays missing. The example CSV is synthetic, and support for other Car Scanner versions and localized labels is unverified.

### What the numbers mean

- Net output equals the increase in discharge magnitude minus the increase in charge. Input during a drive includes regenerative braking. A net recharge is shown separately.
- A discharge of at least 70 percentage points enables a linear full-window estimate. For example, 64 ÷ 0.90 gives 71.1 kWh. This assumes equal energy per displayed percentage point. The cutoff and sanity limits are heuristics for this pack.
- The gateway's maximum divided by 77 kWh is a reference ratio. Neither that ratio nor a drive projection establishes certified state of health. Temperature, balancing, reserves and load affect comparisons. The pack groups are ordered by channel number.
- No fault clearance, independent certification, fleet benchmark or warranty claim is implied.

## Storage and deployment

Run one replica with a dedicated writable local volume. The process opens `packtrace.db` in WAL mode with file permissions 0600. The database holds a digest of the uppercased VIN, session information, exact ordered source blobs, analysis JSON with interval boundaries and algorithm version, build version and interval confirmations. Schema version 10 adds the confirmations table. It applies on start and cannot be rolled back by an older build. VIN hashing is not encryption. **Original inputs can contain coordinates, identifiers and timestamps.** No raw file download route exists. Use encrypted storage and protect backups. A new import creates a new entry. Data remains until the operator removes it.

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

## Development

```sh
pre-commit install
go test -race ./...
go vet ./...
golangci-lint run
goreleaser check
goreleaser release --snapshot --clean --skip=publish,docker,sign
```

See [AGENTS.md](AGENTS.md) for conventions and the [issue tracker](../../issues) for planned work. Tags matching `v*` rerun CI before publishing Linux and macOS binaries, checksums and a multi-architecture GHCR image. Snapshots publish nothing. Keep the GHCR package private. Dependency notices are assembled during the build.
