# Packtrace

Packtrace is a self-hosted tool for tracking electric vehicle battery performance over time. Import Car Scanner snapshots or recordings to inspect cell voltages and temperatures, measure energy across a drive or charging session, and download an A4 PDF. Sign in to see the history of your vehicles, or share a single report by its link. You can recalculate reports without overwriting the original analysis.

**Will my export work?** Compatibility depends on the signals your vehicle exposes and how Car Scanner records them. [Check your export](docs/capture.md#vehicle-compatibility) before recording a long drive. The guide lists the current requirements and which vehicles we’ve tested.

**Set the first admin before the server can be reached from a network.** The default username and password are both `admin`, see [Accounts](docs/accounts.md#first-admin). Each account sees only its own vehicles and reports. A VIN gives no access. Everybody who reaches the server can upload a file for a [public report](docs/public-reports.md), which everybody with its link can open. For shared use, serve the app over TLS.

## Run locally

Requires Go 1.27. SQLite, the UI and the PDF renderer ship in the binary.

```sh
go run ./cmd/packtrace serve --listen 127.0.0.1:8080 --data ./data
```

Open [localhost:8080](http://127.0.0.1:8080/). Upload one of the synthetic examples below without an account, or sign in as `admin` with the password `admin` and add a vehicle with the synthetic identifier `TEST0000000000001`. The readings illustrate the calculations. TXT and CSV files contain no VIN, so in an account Packtrace asks for the vehicle. A native [`.brc` recording](docs/brc.md#drop-a-recording) contains the VIN, which selects the vehicle.

| Example | Upload | Result |
| --- | --- | --- |
| [Parked snapshot](testdata/snapshot.txt) | First field only | 93 cell groups, 24 temperatures, missing channels and inconsistent charge flagged |
| [Start](testdata/start.txt) and [end](testdata/end.txt) | One TXT per field, in order, on the page of a vehicle | 69 kWh out, 5 kWh returned, 64 kWh net |
| [Continuous recording](testdata/drive.csv) | First field only | Same drive, 100% to 10%, estimated 71.1 kWh over a full displayed window |
| [Drive, DC stop, drive](testdata/midtrip.csv) | First field only | Three intervals: 54 kWh discharge with a 77.1 kWh projection, 45.6 kWh recharge, 15.1 kWh discharge |
| [DC charge](testdata/charge.csv) | First field only | 24 kWh and 60 Ah in, both currents shown as charging, both cross-checks consistent |
| [Conflicting duplicates](testdata/duplicates.csv) | First field only | One ambiguous interval that needs confirmation before figures show |
| [Contradictory charge channels](testdata/conflict.csv) | First field only | 7 kWh drive, a parked stretch and an unresolved 55.7 kWh drive that accepts dashboard readings |

The history shows UTC **import** times. The ID of a report alone opens nothing. **Recalculate** runs the current analysis on the saved bytes and lets you download a new PDF. This is only a [preview](docs/ui.md#saved-report-and-recalculated-preview). **Back to the saved report** shows the saved analysis with the current renderer. Packtrace does not archive rendered PDFs.

## Documentation

- [Vehicle compatibility and capture](docs/capture.md) covers signal requirements and recording steps
- [Native .brc recordings](docs/brc.md): drop a file or a ZIP archive, support, private data and the observed format
- [Choose the vehicle profile](docs/import.md): automatic matching, review and unknown vehicles
- [What the numbers mean](docs/analysis.md): calculations, estimates and their limits
- [Battery over time](docs/trend.md): compare the reports of a vehicle, capture dates and series
- [Measurement protocol](docs/protocol.md): repeatable capacity tests and energy terms
- [Independent battery tests](docs/independent-tests.md): record a workshop test beside the reports
- [Public reports](docs/public-reports.md): upload without an account and a permanent link
- [Accounts](docs/accounts.md): first admin, roles, assignment of reports, limits, TLS and recovery
- [Passkeys](docs/passkeys.md): sign in without a password, setup, hostname changes and lost devices
- [Storage and deployment](docs/deployment.md): data at rest, backups, container image, Helm chart
- [PostgreSQL](docs/postgresql.md): optional storage, TLS, limits and the copy from SQLite
- [Operator data lifecycle](docs/operations.md): stats, opt-in retention, verified backup and restore, scoped deletion, sanitized PDF
- [Signal mappings and vehicle variants](docs/profiles.md): the registry, adding a profile and the evidence it needs
- [Development](docs/development.md): checks, releases and conventions
- [Themes](docs/ui.md): light, dark and automatic theme selection
- [Report names](docs/names.md): naming, renaming and the rules for names
- [Accounts and report ownership](docs/accounts-design.md): the approved design
