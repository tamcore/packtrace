# PostgreSQL

Packtrace stores its history in SQLite and needs no configuration for that. Use PostgreSQL if you already run a server with backups and monitoring, or if you do not want a volume for the app. The features, the reports and the rules for access are the same. CI tests every change with PostgreSQL 18 and 19.

## Select PostgreSQL

Set exactly one of these environment variables:

| Variable | Value |
| --- | --- |
| `PACKTRACE_DATABASE_URL_FILE` | Path of a file that contains the connection string. Prefer it: other processes of the same user can read an environment. |
| `PACKTRACE_DATABASE_URL` | The connection string itself. |

```sh
umask 077
echo 'postgres://packtrace:PASSWORD@db.example.test/packtrace?sslmode=verify-full&sslrootcert=/etc/packtrace/ca.crt' > url
PACKTRACE_DATABASE_URL_FILE=./url packtrace serve
```

There is no flag, because every local user can read the process list. The setting applies to all commands. `--data` then has no effect, except for [the copy from SQLite](#copy-from-sqlite). An empty value, an unreadable file or both variables together are errors. So a broken secret cannot start a new, empty SQLite history. The first log line of the server names the `storage`, `sqlite` or `postgresql`. Restart the server after you change the connection string.

The string follows the rules of libpq, as a URL or as `key=value` pairs. Use a database or a schema only for Packtrace. For a schema add `&search_path=NAME`. The role needs `CREATE` in the schema at the first start and for upgrades. If a pooler shares connections between transactions, also add `&default_query_exec_mode=exec`.

## Encryption

The `scratch` image has no system CA bundle. For `verify-full` or `verify-ca`, mount the CA certificate or bundle read-only and set `sslrootcert` to its path inside the container. This also applies to publicly issued certificates. Outside the container, Packtrace can use the host's system roots.

For Docker, add these options before the image name. Use the connection string above in `url`. Both files must be readable by UID 65532.

```sh
--mount type=bind,src="$PWD/url",dst=/etc/packtrace/url,readonly \
--mount type=bind,src="$PWD/ca.crt",dst=/etc/packtrace/ca.crt,readonly \
-e PACKTRACE_DATABASE_URL_FILE=/etc/packtrace/url
```

With [Helm](../charts/packtrace/README.md#postgresql), put `ca.crt` in the same Secret as the connection string and use `sslrootcert=/etc/packtrace/postgresql/ca.crt`. Keep `verify-full` enabled so the client checks the server name as well as the certificate chain.

| `sslmode` | Behavior |
| --- | --- |
| `verify-full` | Encrypted. The certificate must be trusted and must belong to the host. Use this over a network. |
| `verify-ca` | Encrypted. The certificate must be trusted, but can belong to another host. |
| `require` | Encrypted, but nobody checks the certificate. An attacker in the network path can read everything. |
| `disable` | Not encrypted. The original inputs, password hashes and VINs cross the network in readable form. Use this only on the same host or in a network that you trust. |
| not set, `prefer`, `allow` | Refused. These modes can fall back to an unencrypted connection without a message. A local socket needs no `sslmode`. |

Errors never contain the connection string, the user, the password or stored values. They contain a short reason and the SQLSTATE code. Look up details in the log of the PostgreSQL server. That log can contain values, so protect it like the database.

## Driver

Packtrace uses [pgx](https://github.com/jackc/pgx) through `database/sql`. It is written in Go, so the binary stays static and needs no `libpq`. It is maintained, supports SCRAM and TLS verification, and transfers bytes and floating-point values in binary form without a conversion. Its license is MIT. The archives and the image contain the license texts of all dependencies.

## Schema and upgrades

The app creates and upgrades the schema at startup, in one transaction. If several instances start together, one does the work and the others wait. The app refuses a schema from a newer release. `/readyz` returns 503 in an old process after a newer one has upgraded the schema. Stop all old processes before you start a new release, and make a dump first. An older release cannot use an upgraded schema. Schema 12 writes a summary for each saved report, see [Upgrade to schema 12](operations.md#upgrade-to-schema-12).

**Schema 11 needs a new database or schema** if the old one has reports or entries. The app then stops with a message and changes nothing. Follow [Start with a new database](operations.md#start-with-a-new-database): make a dump, keep the old schema for the old release, create another schema and select it with `&search_path=NAME`.

## Several processes

Each process opens at most 10 connections. Writes for one vehicle run one after another, also across processes. The check of the session, the search for an equal recording, revisions of battery tests, setup codes and password changes happen under the same lock as the write. Different vehicles do not wait for each other. The clean-up of ended sessions and setup codes concerns all vehicles, so it leaves out the rows that another write holds, and the next one deletes them. Retention, upgrades and the copy wait for all writes and keep out new ones. A write that waits longer than 5 seconds fails, and the user can repeat it. A session or a setup code that ends during the wait is refused. So the operator commands are safe while the server runs.

**Run one server replica.** The database allows several, but these things exist only in the memory of one process:

- An [upload that waits for a decision](import.md#review-page). Another replica does not know it, and the user must upload the file again.
- The limits for wrong passwords and for simultaneous password checks. With N replicas an attacker has N times as many attempts.
- The limit for [simultaneous uploads](deployment.md#memory-and-simultaneous-uploads), which protects the memory of each process.

The Helm chart allows one replica only. If you run several yourself, the proxy must send each browser to the same replica (sticky sessions), and it must limit requests to `/open`, `/drop/open`, `/password` and `/enroll` itself.

## Commands

| Command | With PostgreSQL |
| --- | --- |
| `stats`, `setup-code`, `admin-code`, `delete`, `retention` | The same as with SQLite. |
| `backup`, `restore` | Refused. Use `pg_dump` and `pg_restore`, see below. |
| `copy-to-postgres` | Copies a SQLite database, see below. |
| `/readyz` | Returns 503 if there is no answer within a second, if the server accepts no writes, for example as a standby, or if another release changed the schema. It writes nothing, so it does not detect a full disk of the database server. |

**Free space:** Packtrace refuses imports on a nearly full volume [only with SQLite](deployment.md#free-space-for-imports). With PostgreSQL, watch the disk of the database server yourself.

### Backup and restore

Set `schema` to the schema of this installation. Without `search_path` in the connection string it is `public`.

```sh
schema=public
pg_dump --format=custom --schema="$schema" --file=packtrace.dump "$(cat url)"
```

Stop the server before a restore. `pg_restore` does not create the schema, so create it first in a new database.

```sh
schema=public
pg_restore --clean --if-exists --single-transaction --strict-names --schema="$schema" \
  --dbname="$(cat url)" packtrace.dump &&
psql --set=ON_ERROR_STOP=1 --single-transaction --dbname="$(cat url)" \
  --command="DELETE FROM \"$schema\".account_sessions" \
  --command="DELETE FROM \"$schema\".account_codes"
```

**Start Packtrace only if the last command succeeded.** It deletes the sessions and codes of [accounts](accounts-design.md), because an account can be changed or deleted after the dump. `packtrace restore` does this for SQLite. If the dump has no account, the next start with [accounts](accounts.md#first-admin) creates the first admin again.

These commands show the connection string in the process list. On a shared host use a [password file](https://www.postgresql.org/docs/current/libpq-pgpass.html). The PostgreSQL tools do not accept `default_query_exec_mode` and `search_path` in the connection string. A dump contains the original inputs with coordinates, all reports, password hashes and active sessions with the full VIN. Encrypt it and restrict access. A restore brings back the passwords and sessions from the time of the dump. Test your restore: the checks of `packtrace backup` do not apply to a dump.

### What deletion means

`delete` and `retention` remove rows in one transaction. After that no query of the app finds them. PostgreSQL has no `secure_delete`. The old bytes stay in the data files until `VACUUM` frees the space and new rows overwrite it. They also stay in the write-ahead log, its archive, replicas and dumps until these expire. Use encrypted storage, keep autovacuum on, and limit how long you keep archives and dumps.

## Copy from SQLite

`copy-to-postgres` copies a SQLite history into an empty database or schema that no server has used. It runs offline, once. It is a dry run unless you add `--yes`.

1. Stop the server, so that nobody writes. Keep it stopped until step 5.
2. Make a backup: `packtrace backup --data ./data --out ./before-postgres.db`.
3. Set the connection string and do the dry run. It does the complete copy with all checks and then rolls it back. The target stays as it was.

   ```sh
   export PACKTRACE_DATABASE_URL_FILE=./url
   packtrace copy-to-postgres --data ./data
   ```

4. Copy with `packtrace copy-to-postgres --data ./data --yes`.
5. Start the server with the same setting. Open a vehicle and compare a report. Users must open their vehicles again.

```text
Table                Source  Copied  Present  Payload bytes  SHA-256
accounts             0       0       0        0              e3b0…
vehicles             0       0       0        0              e3b0…
reports              4       4       0        69600          5d1c…
summaries            4       4       0        6700           77ab…
credentials          1       1       0        0              9a0f…
```

`Present` counts rows that the target already had. `SHA-256` covers the keys and the binary columns of the rows as read back from the target: the analysis, its summary and the exact uploaded bytes.

- **The source stays unchanged.** The command opens it read-only. It works on a temporary copy in a directory `restore-*` beside the database, checks it like a [restore](operations.md#restore), and upgrades only this copy. The volume needs free space for it. If the process is killed, delete a leftover `restore-*` directory, because it contains private data.
- **Everything is compared.** The command reads each row back and compares every column with the source.
- **Sessions and codes stay behind**, also those of accounts. Passwords are copied. Issue new setup codes after the move.
- **An interruption leaves nothing.** The copy is one transaction. Run the same command again.
- **A complete copy can be repeated.** The command then compares all rows, reports `already has the same data` and changes nothing.
- **A target that somebody has opened is a conflict.** A session or a setup code in the target would open the copied history without its password. The command refuses such a target, also if all other data is the same. So a repetition works only until the first user opens a vehicle in PostgreSQL.
- **Other data is a conflict.** If the target has any other row, a changed row or only a part of the rows, the command refuses it and changes nothing. It never merges, because it cannot know which side is right, and because it would bring back deleted reports. Use an empty database or schema.
- **A source in use is refused** if the server writes to it during the copy. The command cannot detect a write after its end, so stop the server first.
- **A source from before schema 11 is refused** if it has reports or entries, see [Start with a new database](operations.md#start-with-a-new-database). The same applies to such a target.
- If another tool has left a row without its report, or with another owner than its report or vehicle, the command names the table and stops. A backup and a restore do the same.

| Exit code | Meaning |
| --- | --- |
| 0 | The dry run or the copy succeeded, or the target already has the same data. |
| 1 | Failed. Nothing was copied, unless the message says that the end was not confirmed. Remove the cause and repeat. |
| 2 | Wrong usage or no connection string. |
| 3 | Conflict with other data in the target. A repetition cannot succeed. |

If the connection breaks at the very end, the command cannot know whether the server kept the copy. It then reports a failure. Run it again: it copies or finds the same data.

### Go back to SQLite

The SQLite files are still there. Stop the server, remove the setting and start it again. Changes that users made in PostgreSQL are then missing. There is no copy from PostgreSQL to SQLite. Delete the SQLite files and their backups when you no longer need them. Until then they contain everything that you delete in PostgreSQL.
