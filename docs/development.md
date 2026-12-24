# Development

```sh
pre-commit install
go test -race -timeout 20m ./...
go vet ./...
golangci-lint run
goreleaser check
goreleaser release --snapshot --clean --skip=publish,docker,sign
helm lint --strict charts/packtrace
helm unittest charts/packtrace
```

`go test ./internal/battery -run xxx -fuzz FuzzNative -fuzztime 1m -fuzzminimizetime 10x` tests the decoder for `.brc` files with random input. `FuzzUnpack` does the same for ZIP archives. The tests build such files with `internal/brctest`. Never commit a recording.

`bash scripts/smoke-container.sh IMAGE [PORT]` starts an image read-only and without a temporary directory, uploads 25 synthetic reports and runs the operator commands. CI does this for every pull request. SQLite keeps temporary data in memory, so a statement must not sort or change many large rows at once: `GROUP BY` and `ORDER BY` without an index on the inputs or the result, or one `UPDATE` of all reports, need as much memory as these rows.

## Tests with PostgreSQL

The tests use SQLite and need no service. If `PACKTRACE_TEST_DATABASE_URL` names a PostgreSQL server, the same tests of the packages `store`, `server` and `cmd` use it instead. Each test gets its own schema and drops it at the end. Tests of files, backups and old SQLite schemas stay on SQLite. CI tests every change with SQLite and with PostgreSQL 18 and 19.

```sh
docker run -d --rm --name packtrace-test -e POSTGRES_PASSWORD=test -p 127.0.0.1:55432:5432 postgres:18
export PACKTRACE_TEST_DATABASE_URL='postgres://postgres:test@127.0.0.1:55432/postgres?sslmode=disable'
go test ./...
```

## Schema changes

Both storages have the same tables, columns and version numbers, and share their statements. SQLite has the scripts `001.sql` and later in `internal/store`. PostgreSQL starts with `pg010.sql`, which creates the complete schema of version 10, because no older PostgreSQL database exists. For version N:

1. Add `0NN.sql` to `migrations` in `store.go`. End it with `PRAGMA user_version=N;`.
2. Add `pg0NN.sql` to `pgMigrations` in `postgres.go`. End it with `UPDATE schema_version SET version=N;`. Never change a released script.
3. Use the types `BIGINT` for `INTEGER`, `DOUBLE PRECISION` for `REAL`, `BYTEA` for `BLOB` and `TEXT`. IDs of accounts and reports are `UUID` in PostgreSQL. Keep the names and the order of the columns, and put the key columns first.
4. Add a new table to `copiedTables` in `copy.go`, after the tables that it refers to. If it grants access, add it to `grantTables` instead.

The table `summaries` has what the histories show of a report: `Report.Reduced` in `internal/battery/outline.go`, with the intervals in their own column. `List` and `Past` read only this table and the index `vehicle_history`, because SQLite must follow all pages of the result and the sources to read a column behind them. They close the rows before they decode, because SQLite has one connection. Backup, restore and copy refuse a summary that is not equal to `Reduced` of its report. So each change of `Reduced` needs a new schema version that fills the summaries again, like `addSummaries`. `TestLargeHistoryIsBounded` limits the memory and the time.

Tests fail if a script, a column, an index, a foreign key or a table in the copy is missing. Schema 11 refuses older data in `refuseOldData`. Both storages enforce the foreign keys. Check an ID from an address or a command with `checkUUID`, or with `checkRandomID` for a battery test or a vehicle, because PostgreSQL fails on other text. Statements use `?` or `?1` as placeholders, name the columns in `ON CONFLICT (...) DO UPDATE`, and avoid functions that only one storage has. Every write goes through `inSession`, `inAccount` or `exclusive`. They hold the lock of the account, or of the vehicle if it has no owner. `s.db` can only read, so another write does not compile. Add a new method to `allWrites` in `locks_test.go`. Every statement for a vehicle or a report also checks the owner, with `ofVehicle` or `ofReport` from `owner.go`, and a new row gets the owner of its report or vehicle. A new method of the store needs a case in `owner_test.go`, or a reason why it uses no owner. Compare the end of a session or a setup code with `clock`, because the lock can take a while.

## Pages of a vehicle

A handler gets its vehicle from `subject` in `internal/server/vehicles.go`, or from `bound` for a form. In a vehicle session this is the open vehicle. In an account session it is the vehicle that the address names, or the vehicle of the report or the test in the address, and an ID of another account gives 404. For `/import` it is the vehicle of the upload that waits in the session. `POST /drop` names no vehicle: `deliver` in `internal/server/deliver.go` finds or adds the vehicle for the VIN in the file, within the account, and only if a report is possible. A file without a VIN waits in the session without a vehicle. `GET /import` then asks for the vehicle, and `settle` in `internal/server/choose.go` continues the upload with the answer. Its form must send the `binding` of the session, so a page of an earlier account cannot save into the present one. Links and redirects to pages of the vehicle use `To` in templates and `home` in handlers. Every route needs a case in `webWrites` or `vehicleAnswers`, or a reason why it needs none. These cases run with a vehicle session and with an account session.

## Lists over several vehicles

**My reports** of an account shows the reports and battery tests of all its vehicles, the newest entry first, 100 per page. `Mine` in `internal/store/listing.go` finds the rows of a page first, then loads their summaries, tests and vehicles. A new list needs only its own `selection`, a constant condition with placeholders for its values. SQLite must find the rows in the index `vehicle_history`, which `TestPageReadsOnlyTheIndexOfTheReports` checks. The template `listing` shows the rows and the links to the pages. An unknown vehicle or page gives 404.

## Known vulnerabilities

The workflow **Advisories** runs `govulncheck` every Monday and before each release. It fails if the code reaches a known vulnerability in Go or in a module. It does not run for pull requests, because an advisory can appear without any change of the code. To run the check yourself, use `go run golang.org/x/vuln/cmd/govulncheck@latest ./...`.

## Conventions

See [AGENTS.md](../AGENTS.md) for conventions and the [issue tracker](https://github.com/tamcore/packtrace/issues) for planned work. Tags matching `v*` rerun CI and check for known vulnerabilities before publishing Linux and macOS binaries, checksums, a multi-architecture GHCR image and then the Helm chart. A normal release also moves the image tags `X.Y` and `latest`. A prerelease such as `v1.4.0-rc.1` does not move them. A patch for an older line, for example `v1.2.5` after `v1.3.0`, moves `latest` back. Correct it with `docker buildx imagetools create -t ghcr.io/tamcore/packtrace:latest ghcr.io/tamcore/packtrace:v1.3.0`. Snapshots and pull requests publish nothing. Keep the GHCR package private. Dependency notices are assembled during the build.
