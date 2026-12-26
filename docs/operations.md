# Operator data lifecycle

Original exports can contain GPS coordinates, the VIN, timestamps and other driver data. A [`.brc` recording](brc.md#private-data-in-the-file) always contains the VIN and the address of the adapter. The `packtrace` binary has operator-only subcommands to inspect, back up, restore and delete this data. An [account](accounts.md) can delete [its own data](#deletion-in-an-account). No route serves the raw uploads.

This page describes SQLite, the default storage. [PostgreSQL](postgresql.md#commands) lists what differs there.

Every command takes `--data DIR` (default `data`). It must be the directory of the server: `/data/packtrace` in the pod of the Helm chart, `/data` in the example with [`docker run`](deployment.md). A command stops with exit code 1 if this directory has no database, so a wrong path never gives an empty list or a backup of nothing. If another process holds the lock of the database for more than five seconds, the command stops with exit code 1 and says that the database is busy. Run it again. Only `restore --yes` creates a database. Commands that change data run as a dry run unless you add `--yes`. Their output never contains VINs, file contents, coordinates or session tokens. Report IDs and byte counts are shown. This applies to the output of these commands only. The HTTP access log of the server is separate and records the username and the client IP on purpose, see [Storage and deployment](deployment.md). The commands do not clean or expire access logs. Set their retention where you collect them.

## Start with a new database

**This version needs a new database.** Schema 11 gives reports another kind of ID and prepares [accounts](accounts-design.md). It does not convert reports, confirmations, dashboard readings, capture dates, remembered profiles or battery tests from older schemas. If the database has any of them, the server and every command stop with a message and change nothing. This applies to SQLite and [PostgreSQL](postgresql.md#schema-and-upgrades).

1. Stop the server. Keep the old release, because only it can open the old database.
2. Make a backup with the **old** release: `packtrace backup --data ./data --out ./before-schema-11.db`. The new release refuses the old database for a backup, too. For PostgreSQL use `pg_dump`.
3. Keep the old data directory. Start the new release with another, empty one, for example `--data ./data-11`. With a container, mount a new volume.

- **To read old reports**, start the old release with the old directory, or restore the backup with it. The new release refuses the backup.
- **To take a report over**, import its original file again. The report gets a new ID and the time of the new import.
- **To go back**, start the old release with the old directory. It does not see the reports from the new one.
- A database without these entries is upgraded.

## Upgrade to schema 12

Schema 12 adds a summary of each report. The vehicle history, the page of a battery test and [Battery over time](trend.md#large-histories) read it instead of the complete results. At the first start, the release writes the summaries of all saved reports, in the same transaction as the change of the schema. Reports and original inputs stay as they are.

- **Time:** 200 reports with 500 intervals each (331 MB) took 9 to 17 seconds in a test, about 0.1 seconds for each report. Reports with a few intervals take milliseconds. The server does not answer before the end. If a supervisor stops a slow start, for example the [startup probe](../charts/packtrace/README.md#backup-and-restore) of the chart, give it more time.
- **Space:** the same database grew by 26 MB (8 %). During the upgrade, the file `packtrace.db-wal` needs the same space again.
- **Failure:** if a stored result is not readable, the start stops with the ID of the report and changes nothing.
- **No way back:** an older release refuses the database. Make a backup before the upgrade.

## Upgrade to schema 13

Schema 13 deletes the passwords, setup codes and sessions of the [earlier access by VIN](accounts.md#upgrade-from-the-access-by-vin). Reports, entries and accounts stay as they are. An older release refuses the database afterwards, so make a backup before the upgrade.

## Upgrade to schema 14

Schema 14 adds a table for [passkeys](passkeys.md) and an empty column to the accounts. All other data stays as it is. An older release refuses the database afterwards, so make a backup before the upgrade.

## Counts and size by age

```sh
packtrace stats --data ./data
```

```text
Imported        Reports  With inputs  Input bytes  Result bytes
under 30 days   4        4            51200        18400
30 to 90 days   0        0            0            0
90 to 365 days  2        1            12800        9200
over 365 days   0        0            0            0

Without an account  Reports  Battery tests
Public reports      0        0
VIN histories       5        2
Deleted accounts    1        0

Accounts: 2
```

`With inputs` counts reports that still have their original files and can be recalculated. The second table counts the reports and the entered battery tests that belong to no account, among them the [public reports](public-reports.md) of visitors.

## Retention

Retention is off by default. Nothing expires until you run the command. Schedule it yourself, for example as a cron job or a Kubernetes CronJob, if you need a fixed period.

```sh
packtrace retention --data ./data --older-than 180d          # dry run
packtrace retention --data ./data --older-than 180d --yes    # apply
```

`--older-than` takes days (`180d`) or a Go duration (`4320h`). Zero, negative and out-of-range ages are refused before the database is opened. Retention removes only the original inputs of reports imported before the cutoff. The saved analysis, the PDF and the history entry stay. The report page then hides **Recalculate**, shows a note that the inputs were removed, and the history marks the entry `inputs removed`. A recalculation request returns HTTP 410. Retention keeps the stored profile, interval confirmations, dashboard readings and the [capture date](trend.md#capture-date) that a user entered. The user entered them, they are not raw exports, and they apply to the kept analysis. Entering dashboard readings on the original view still works. On the recalculated view it returns HTTP 410 like the recalculation. Retention also keeps every [entered battery test](independent-tests.md), whatever its age. The user entered it, and it has no original file.

## Deletion in an account

A person can delete their own data in the browser:

- **Report.** The saved report has the link **Delete report**, with a confirmation page. The deletion removes the same data as `packtrace delete` with the scope `report`: the result, the original files, the stored profile, the confirmations, the dashboard readings and the capture date. With the last report of the vehicle, the remembered profile goes too. Battery tests stay.
- **Vehicle.** **Remove vehicle** on the vehicle page works only without reports and battery tests. It deletes the name and the remembered profile. The number is never used again.
- Only the owner can do this. Reports of other accounts stay, also with the same VIN and the same recording.
- Older backups still contain the data. See [WAL limitations](#wal-limitations) for the traces in the files of the database.

## Delete a report or its sources

An admin deletes reports without an account in the browser, see [Accounts](accounts.md#assign-reports). The command below reaches only the VIN histories of [earlier versions](accounts.md#upgrade-from-the-access-by-vin). List the reports of one of them, then delete with an explicit scope:

```sh
packtrace delete --data ./data --vin TEST0000000000001
packtrace delete --data ./data --vin TEST0000000000001 --report <ID> --scope sources        # dry run
packtrace delete --data ./data --vin TEST0000000000001 --report <ID> --scope sources --yes  # inputs only
packtrace delete --data ./data --vin TEST0000000000001 --report <ID> --yes                  # whole report
packtrace delete --data ./data --vin TEST0000000000001 --scope preference --yes                    # remembered profile
packtrace delete --data ./data --vin TEST0000000000001 --scope tests --yes                         # entered battery tests
```

`--scope report` (default) deletes the report, its original inputs, its [stored profile](profiles.md#profile-stored-with-a-report), its interval confirmations, its dashboard readings and its entered capture date. `--scope sources` deletes only the original inputs and keeps the report, its profile and all entries of the user, like retention. The command matches the full VIN digest and the report ID together. It needs the ID exactly as `packtrace delete` lists it, in lower case. A report of another vehicle with the same last four characters is reported as not found and stays unchanged. Each deletion runs in one transaction. An interrupted run changes nothing.

The [remembered profile](profiles.md#remembered-profile) belongs to the vehicle, not to a report. Deleting the last report of a vehicle also deletes it in the same transaction, so that no vehicle model stays behind. The next import then uses the automatic default. `--scope preference` without `--report` deletes only the remembered profile, also when no report exists. Without `--yes` it prints the profile and changes nothing. Saved reports keep their own profile.

[Entered battery tests](independent-tests.md) also belong to the vehicle. They stay when you delete a report, also the last one, because the user entered them independently of any report. The list of reports ends with the number of entries. `--scope tests` without `--report` deletes all entries of exactly this VIN. Without `--yes` it prints the number and changes nothing. The user deletes a single entry on its page. To remove everything that a vehicle has in the history, delete each report and the entered tests.

**Space and time.** SQLite writes removed data as zeros into its write-ahead log first. The command therefore works in steps of about 16 MiB, each in its own transaction, and frees the log after each step. It needs free space for one or two steps, or for the largest single report. The server can save between two steps, but a save or a page can wait for a moment, so run a large first retention in a quiet time. If another process still reads the database after 5 seconds, for example a backup, the log cannot be freed, and the command stops before the next step. The log can then still contain removed inputs. Repeat the command, also if no report is left, until it reports success. If the command stops, the finished steps stay, and a repetition does the rest. The database file does not get smaller: new imports use the free space in it, also after the server [refused imports](deployment.md#free-space-for-imports) because of a full volume. With PostgreSQL, everything is one transaction.

## Memory of commands beside the server

A command that you run in the container of the server, for example with `kubectl exec` or `docker exec`, shares its memory limit. `packtrace backup` calculates up to three reports again. With originals of nearly 16 MiB, it needs up to about 110 MiB beside the server.

In a container with 384 MiB and [`GOMEMLIMIT=300MiB`](deployment.md#memory-and-simultaneous-uploads), backups during the largest simultaneous uploads and full held uploads reached 335 MiB. With constant password checks in addition, the kernel ended the server and the backup. The same load reached 391 MiB with a limit of 512 MiB.

Run `backup`, `retention` and other commands at a quiet time. If you cannot do that, for example with a scheduled backup on a busy server, set the memory limit to 512 MiB and keep `GOMEMLIMIT` at 300 MiB. If the kernel ends a backup, delete the incomplete output file and do not use it.

## Backup

```sh
packtrace backup --data ./data --out ./packtrace-backup.db
```

The command writes a consistent snapshot with `VACUUM INTO` while the server keeps running. The snapshot includes commits that are still only in the WAL file. The command refuses to overwrite an existing file, creates the file with mode 0600, and then verifies it: `PRAGMA integrity_check`, a complete schema for its version, a readable ID, result and profile for every report, readable and valid entered battery tests, complete references and equal owners between the tables, a rehearsed upgrade on a temporary copy and a recalculation of up to three recent reports from their stored inputs. A report saved by the same build must give the same kind of report again. A report saved by another version can give a different result because the analysis changed. The command counts it and does not fail. A recalculation uses the profile stored with the report. A sampled report whose profile this release does not contain is counted as `profile unknown to this version` and does not fail either. A failed verification deletes the file, and so does Ctrl-C or SIGTERM. The verification needs free space for one more copy of the backup in the folder of `--out`. If the process is killed (SIGKILL) or the host stops, delete the incomplete backup, a file with the same name and `-journal` at its end, and a leftover `restore-*` directory in that folder. They contain private data. The next backup with the same name is refused until then.

The backup contains original inputs, stored and remembered profiles, entered battery tests and capture dates, password hashes and active sessions. Encrypt it and restrict access. An [upload that waits for a decision](import.md#review-page) exists only in memory and is not part of a backup. Data that you delete later stays in older backups until they expire. Delete or rotate them according to your own retention period.

## Restore

```sh
packtrace restore --data ./data --from ./packtrace-backup.db         # verify only
packtrace restore --data ./data --from ./packtrace-backup.db --yes   # replace
```

Stop the server before you use `--yes`. The command never works on the live database until the backup has passed every check:

1. It copies the backup into a private temporary directory `restore-*` inside the data directory. If this directory does not exist, it uses the nearest one above it that exists, and creates the data directory only in step 5.
2. It checks the integrity of the copy and compares all tables, indexes and triggers with the schema of its version. A file with missing or additional parts is refused.
3. It checks the ID and decodes the stored result and profile of every report, compares its summary with them, recalculates up to three recent reports and checks every entered battery test. It also refuses a row whose report is missing, or whose owner is not the one of its report or vehicle. Another tool can cause this in a file.
4. It upgrades the copy to the current schema and repeats the checks.
5. Only then it replaces the live database with that copy and checks it again.

If this version cannot read the live database, because its file is damaged or a newer release has upgraded it, the command moves the file and its log into a new directory after the checks of the backup. It then restores into a new file, and the message names the former one, for example `unreadable-20260102T030405Z-1234567890/packtrace.db`. A repeated restore keeps the databases of earlier ones. Keep the directory if you want to try a repair or the newer release, and delete it later, because it contains private data. The command moves nothing if another process holds the lock, or if the database has data from before schema 11, see [Start with a new database](#start-with-a-new-database).

A refused backup leaves passwords, sessions, reports and original inputs of the live database unchanged. The verify-only run does steps 1 to 4. The verify-only run needs free space for one more copy of the backup. With `--yes`, keep space for two more copies, or three if the live database is new or much smaller than the backup. If the space is not sufficient, the restore fails and the live database stays unchanged.

The temporary directory is removed at the end, also after Ctrl-C or SIGTERM. An interrupt before step 5 leaves the live database unchanged. If the command has already moved an unreadable database aside, run it again. If the process is killed (SIGKILL), delete a leftover `restore-*` directory, because it contains private data.

Restore does not accept a backup with a newer schema, or one from before schema 11 with reports or entries. For these, use the release that made the backup, see [Start with a new database](#start-with-a-new-database). The restore brings back the passwords and sessions that were valid at backup time. [Account](accounts-design.md) sessions and codes are the exception: the restore removes them, because the account can be changed or deleted since then. [Passkeys](passkeys.md#backup-and-restore) come back like passwords, also those revoked since the backup. If the backup has no account, the next start with [accounts](accounts.md#first-admin) creates the first admin again.

## WAL limitations

The database runs in WAL mode. Committed data can be in `packtrace.db-wal` and not yet in `packtrace.db`. Never copy only `packtrace.db` from a running server. Use `packtrace backup`, or stop the server and copy the whole directory. Avoid network filesystems.

Deletion and retention zero freed pages (`secure_delete`) and then try to truncate the WAL. A reader in the running server can delay the truncation until its next checkpoint. Filesystem snapshots, older backups and freed disk blocks can still hold earlier content. Use encrypted storage if that matters.

## Sanitized PDF

Every report page offers **Private PDF** and **Sanitized PDF for sharing**. The text below each button names the fields that the copy contains or omits. The sanitized copy omits the report name, the VIN suffix, the import date, the [capture time](analysis.md#test-conditions) and the odometer, and sets the PDF document dates to a fixed epoch. This applies to the footer of every page too. Measured values, warnings and their explanation stay, but no time of day: the bounds of an interval count from the start of the recording, and an [excluded charge reading](analysis.md#single-wrong-charge-readings) has no time. This also applies to a report that an older version saved. The section **Validation and limits** also stays. It holds only measured values, the vehicle charge channels and dashboard percentages, never a name, identifier, date or mileage. Coordinates are never rendered in any PDF. [Entered battery tests](independent-tests.md) do not appear in any PDF, sanitized or not, so their provider, date and odometer cannot leak.

The file name shows which copy you have:

| Copy | Saved analysis | Recalculated analysis |
| --- | --- | --- |
| Private | `packtrace-private-saved-<report ID>.pdf` | `packtrace-private-recalculated-<report ID>.pdf` |
| Sanitized | `packtrace-sanitized-saved.pdf` | `packtrace-sanitized-recalculated.pdf` |

The report ID is a UUID of version 7, for example `019b4c1e-7d2a-7c3b-9f10-2a6d5e8b4c71`. It shows the approximate time of the import, so a private file name and a report address do, too. It says nothing about the vehicle, is no secret and gives no access. It never changes, also not after a backup and a restore. The name of a sanitized copy is the same for all reports, so nobody can link it to a private copy or to a report address. The browser adds a number if the folder already has a file with this name.
