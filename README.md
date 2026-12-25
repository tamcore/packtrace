# Packtrace

Packtrace is a self-hosted tool for tracking electric vehicle battery performance over time. Import Car Scanner snapshots or recordings to inspect cell voltages and temperatures, measure energy across a drive or charging session, and download an A4 PDF. Reopen a vehicle’s history by VIN and recalculate reports without overwriting the original analysis.

**Will my export work?** Compatibility depends on the signals your vehicle exposes and how Car Scanner records them. [Check your export](docs/capture.md#vehicle-compatibility) before recording a long drive. The guide lists the current requirements and which vehicles we’ve tested.

**Keep the service private.** Without a vehicle password, anyone who knows a VIN and can reach this instance can read that vehicle's reports, add new ones, and change or delete entered battery tests. A VIN is public and does not prove ownership. The operator can let an owner set a [vehicle password](docs/passwords.md), or use [accounts](docs/accounts.md) instead of the VIN. With accounts, **set the first admin before the server can be reached from a network**: the default username and password are both `admin`. For shared use, serve the app over TLS.

## Run locally

Requires Go 1.27. SQLite, the UI and the PDF renderer ship in the binary.

```sh
go run ./cmd/packtrace serve --listen 127.0.0.1:8080 --data ./data
```

Open [localhost:8080](http://127.0.0.1:8080/). Try the synthetic identifier `TEST0000000000001` and the synthetic examples below. Their readings illustrate the calculations. Enter your own VIN for real uploads. TXT and CSV files contain no VIN, so confirm the vehicle before each import. A ZIP archive with one CSV, as a phone exports it, works on the start page too. A native `.brc` recording contains the VIN: [drop it on the start page](docs/brc.md#drop-a-recording) to save and open its report.

| Example | Upload | Result |
| --- | --- | --- |
| [Parked snapshot](testdata/snapshot.txt) | First field only | 93 cell groups, 24 temperatures, missing channels and inconsistent charge flagged |
| [Start](testdata/start.txt) and [end](testdata/end.txt) | One TXT per field, in order | 69 kWh out, 5 kWh returned, 64 kWh net |
| [Continuous recording](testdata/drive.csv) | First field only | Same drive, 100% to 10%, estimated 71.1 kWh over a full displayed window |
| [Drive, DC stop, drive](testdata/midtrip.csv) | First field only | Three intervals: 54 kWh discharge with a 77.1 kWh projection, 45.6 kWh recharge, 15.1 kWh discharge |
| [DC charge](testdata/charge.csv) | First field only | 24 kWh and 60 Ah in, both currents shown as charging, both cross-checks consistent |
| [Conflicting duplicates](testdata/duplicates.csv) | First field only | One ambiguous interval that needs confirmation before figures show |
| [Contradictory charge channels](testdata/conflict.csv) | First field only | 7 kWh drive, a parked stretch and an unresolved 55.7 kWh drive that accepts dashboard readings |

The history shows UTC **import** times. Close the vehicle to end the session. Each new lookup creates a 30-minute session. The report ID alone never opens an export. **Recalculate** runs the current analysis on the saved bytes and lets you download a new PDF. This is only a [preview](docs/ui.md#saved-report-and-recalculated-preview). **Back to the saved report** shows the saved analysis with the current renderer. Packtrace does not archive rendered PDFs.

## Documentation

- [Vehicle compatibility and capture](docs/capture.md) covers signal requirements and recording steps
- [Native .brc recordings](docs/brc.md): drop a file or a ZIP archive, support, private data and the observed format
- [Choose the vehicle profile](docs/import.md): automatic matching, review and unknown vehicles
- [What the numbers mean](docs/analysis.md): calculations, estimates and their limits
- [Battery over time](docs/trend.md): compare the reports of a vehicle, capture dates and series
- [Measurement protocol](docs/protocol.md): repeatable capacity tests and energy terms
- [Independent battery tests](docs/independent-tests.md): record a workshop test beside the reports
- [Vehicle passwords](docs/passwords.md): enrollment, recovery, threat model and TLS boundary
- [Public reports](docs/public-reports.md): upload without an account and a permanent link
- [Accounts](docs/accounts.md): sign-in instead of the VIN, first admin, change to accounts and recovery
- [Storage and deployment](docs/deployment.md): data at rest, backups, container image, Helm chart
- [PostgreSQL](docs/postgresql.md): optional storage, TLS, limits and the copy from SQLite
- [Operator data lifecycle](docs/operations.md): stats, opt-in retention, verified backup and restore, scoped deletion, sanitized PDF
- [Signal mappings and vehicle variants](docs/profiles.md): the registry, adding a profile and the evidence it needs
- [Development](docs/development.md): checks, releases and conventions
- [Themes](docs/ui.md): light, dark and automatic theme selection
- [Report names](docs/names.md): naming, renaming and the rules for names
- [Accounts and report ownership](docs/accounts-design.md): the approved design. Accounts are not the default
