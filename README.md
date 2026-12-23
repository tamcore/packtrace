# Packtrace

Self-hosted battery reports for the 77 kWh Škoda Enyaq. Import Car Scanner exports, inspect cell groups and temperature sensors, and download an A4 PDF. Reopen the history with the same VIN. Recalculate an old report from the archived input without overwriting the original analysis.

**Keep the service private.** Without a vehicle password, anyone who knows a VIN and can reach this instance can read that vehicle's reports and add new ones. A VIN is public and does not prove ownership. The operator can let an owner set a [vehicle password](#vehicle-passwords). For shared use, serve the app over TLS.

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

## Vehicle passwords

Vehicles stay open with the VIN alone until the owner sets a password. Knowledge of a VIN is not sufficient to set one, so a stranger cannot lock out the owner.

1. The operator confirms the owner out of band and runs `packtrace setup-code --data ./data --vin <VIN>`. The command prints a one-time code that is valid for 24 hours. A new code replaces the previous one. It can run while the server runs.
2. The owner selects **Set or reset a password** on the start page, enters the VIN, the code and a password of 12 to 128 characters.
3. The app consumes the code, stores the password hash and ends all sessions of that vehicle, including sessions opened before protection.

After that, history, uploads, original and recalculated reports and PDFs require a session opened with the password. **Vehicle password** on the history page changes or removes the password. Both actions require the current password and end all other sessions. Wrong VIN, password or code combinations get the same message. After 5 failures in one minute, the app blocks password and code attempts for that vehicle for the rest of the minute. A session expires after 30 minutes.

**Recovery:** for a lost password, the operator issues a new setup code with the same command. The owner sets a new password with it, which replaces the old one and ends all sessions. The operator never sees the password.

**Threat model:** the password protects one vehicle's reports from other users of the same instance who know the VIN. It does not protect against the operator, a host compromise, or anyone who can read the database or backups, because reports are not encrypted. The database stores an Argon2id hash (salted, with versioned parameters) and a SHA-256 digest of each setup code, never the plaintext. The app does not log passwords, codes, VINs or session tokens. Throttling is per vehicle in memory, so an attacker can delay the owner by one minute at a time, and a restart resets the counters. Set codes only after you confirm the owner, and send them through a private channel.

**TLS boundary:** passwords and session cookies must not cross an untrusted network in clear text. Terminate TLS at the app or at a reverse proxy on the same host or a trusted network. Behind such a proxy, start the server with `--secure-cookies` so that the browser sends the session cookie over HTTPS only. Cookies are always `HttpOnly` and `SameSite=Strict`. Keep the default plain HTTP only for `127.0.0.1`.

## Storage and deployment

Run one replica with a dedicated writable local volume. The process opens `packtrace.db` in WAL mode with file permissions 0600. The database holds a digest of the uppercased VIN, session digests, password hashes, setup code digests, exact ordered source blobs, analysis JSON and build version. VIN hashing is not encryption. **Original inputs can contain coordinates, identifiers and timestamps.** No raw file download route exists. Use encrypted storage and protect backups. A new import creates a new entry. Data remains until the operator removes it.

Stop the process before copying the whole data directory, including any WAL files. Restore with the process stopped and restrict access to the operating system user. Backups contain the password hashes and active sessions. A restore brings back the passwords that were valid at backup time, so issue setup codes to affected owners if needed. The app upgrades older schemas forward in place at startup and declines newer schema versions. Back up before you upgrade, because a downgrade to a release without passwords cannot open the upgraded database. Avoid network filesystems for SQLite. Health endpoints are `/healthz` and `/readyz`. Preserve the original Host through proxies. Serve HTTPS and pass `--secure-cookies` as described above.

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
