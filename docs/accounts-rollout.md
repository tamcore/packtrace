# Accounts: rollout and operation

**Status: part of the approved [design for accounts and report ownership](accounts-design.md). All numbers of the implementation issues are implemented, except 19 (Helm chart) and 20 (removal of the vehicle passwords), which waits for a release with accounts (D8).** Accounts are not the default. D1 to D11 are the [decisions](accounts-design.md#decisions) there.

## First admin with Helm

The values follow `postgresql.existingSecret`:

| Value | Default | Effect |
| --- | --- | --- |
| `admin.username` | `admin` | `PACKTRACE_ADMIN_USER`, set only together with one of the next two |
| `admin.generateSecret` | `false` | Creates the Secret `<fullname>-admin` with 32 random characters and sets `PACKTRACE_ADMIN_PASS` from it |
| `admin.existingSecret`, `admin.key` | empty, `password` | Sets `PACKTRACE_ADMIN_PASS` from your own Secret. The schema refuses it together with `generateSecret` |

Without them the chart sets no variable, and the default `admin:admin` applies. The app uses the variables only for the first start. **A changed Secret therefore never changes the account.** After a password change in the app, the Secret holds an old value.

- **Read the password** before the first sign-in: `kubectl -n packtrace get secret packtrace-admin -o jsonpath='{.data.password}' | base64 -d`.
- **Upgrade.** The template uses `lookup` to find the Secret of the release and keeps its value. The person who runs Helm needs the right to read Secrets.
- **Limit.** `lookup` finds nothing in `helm template` and in GitOps tools that render without access to the cluster. They create a new random value each time. The account stays as it is, but after the first start the Secret shows a password that does not work. Use `admin.existingSecret` there.
- **Uninstall.** The generated Secret gets `helm.sh/resource-policy: keep`, like the claim. So both stay, and a new installation with the same release name and namespace finds the volume with the account and the Secret with its first password. Delete both to remove all data. If you delete only the Secret, a new one gets a password that the account does not have. Use the recovery then. With PostgreSQL or `persistence.existingClaim` the account also stays after `helm uninstall`.
- **After setup** you can turn the value off and delete the Secret. Turn it off first, or the pod cannot start without its Secret.
- **Who can read it.** Everyone who can read Secrets in the namespace. Helm also stores the generated value in its release data. Your own Secret is not stored there.
- `helm upgrade --reuse-values` can lack the new map, so the templates need the same defaults as for `postgresql`.

## Steps

`serve --access` has three values. The Helm chart gets the same setting.

| Value | VIN and vehicle password | Accounts |
| --- | --- | --- |
| `vin` (default) | As today | No routes. Account sessions are ignored |
| `both` | As today, for VIN histories (D2) | Active |
| `accounts` | No routes. VIN sessions are ignored. Only admins see VIN histories | Active |

| Step | Action | Way back | Cost of the way back |
| --- | --- | --- | --- |
| 1 | Announce that old data is not converted. Stop the server. If you want to keep the old data, make a backup and test its restore with the old release | Start the old release with its database | None |
| 2 | Install the release with schema 11 and a new database. Access stays `vin` | Older release with its own database or backup | Reports since step 2 are lost. Older binaries refuse schema 11 in `migrate` and `upgradePostgres` |
| 3 | Set the variables for the [first admin](accounts-design.md#first-admin), or close the server to the network. Start with `--access both`, sign in and change a default password. Only then open the server to the network | `--access vin` | No data is lost. Reports of accounts are hidden until accounts are active again. They never appear under the VIN |
| 4 | Assign or delete the reports without an owner. `packtrace stats` shows how many are left | Assign the report to the correct account | An assigned report cannot go back to the VIN, because everyone who knows the VIN could then read it. A deleted one is only in the backup |
| 5 | `--access accounts` | `--access both` | None |
| 6 | Later release with another schema version: delete `credentials`, `setup_codes` and `sessions`, and remove the VIN routes (D8) | Older release and a new backup | All changes since that backup are lost |

The new database in step 2 is an action of the operator. The app never deletes old data. Steps 2 to 5 delete no vehicle password.

**Risk in `both`.** The first admin can read all VIN histories, also those with a vehicle password. With an unchanged default password, everyone who reaches the server can do that (D11).

## Reports without an owner

Two kinds exist: reports of VIN histories, and reports whose account was deleted. An admin sees both under `/admin/reports?owner=none` and can assign or delete each report or battery test on its own. One VIN history can contain reports of a previous and of the present owner of the car. So the admin always selects the reports and never moves a whole history unseen. The list shows a VIN history with the first 8 characters of its digest, because the server does not know the VIN.

- **No automatic claim.** No VIN, first sign-in, vehicle password or equal file gives an owner. The admin confirms the owner outside the app, as for a setup code today (D4).
- **VIN histories** store only the digest of the VIN. The admin enters the VIN for the assignment, and the server compares the digest. This prevents a wrong selection and gives the last four characters for the new vehicle.

## Assignment of single reports

The admin selects reports and tests one by one, and then the account. This works for reports without an owner and for reports of another account (D7). The selection opens from a report or a battery test and lists the entries at the same place, at most 500 reports and 500 tests. The confirmation page lists each selected entry and the number of entries that stay behind. The assignment is one atomic move, in one transaction under `everything`:

1. Check the session of the admin with `asAdmin`, and that the target account exists.
2. Find the vehicle of the account with the same `vin_digest`, or create it with the next [number](accounts-design.md#my-reports).
3. Move each selected report, and require exactly one changed row for each:

   ```sql
   UPDATE reports SET owner=?1,vehicle=?2 WHERE id=?3 AND vehicle=?4 AND owner IS NOT DISTINCT FROM ?5
   ```

   `?1` and `?2` are the new owner and vehicle, `?4` and `?5` the old ones.
4. Set the owner of its rows in `confirmations`, `dashboards` and `captures`. Move each selected battery test like a report.
5. If the last report has left the source, delete the remembered profile of the source, like today with the last deletion.
6. End the sessions of the VIN or of the previous owner, also if this is the admin. The sessions of the target account stay.

If one step fails or one entry is not in its old place, nothing changes. At the commit, the foreign keys check the owner of each moved row.

- **Never a whole vehicle.** The assignment does not change `vehicles.owner`. Only the deletion of an account changes it, to `NULL`. All entries that were not selected keep their place and their owner.
- **The account already has this VIN.** The report joins the existing vehicle of the account. Nothing else in that vehicle changes, also not its remembered profile.
- **The account already has the same recording.** Both reports stay, each with its own ID, name, result, original bytes, confirmations, readings and capture date. Nothing is merged, replaced or refused. `imported` runs only for uploads, and no unique index covers the content. The confirmation page tells the admin that the account has an equal recording. [Battery over time](trend.md#same-recording) already counts equal recordings of one vehicle once and shows both. Each one can be deleted alone.
- **Unchanged.** The report ID, and all columns except `owner` and `vehicle`.

## Deleted accounts

The confirmation page shows the number of reports and tests. One transaction under `everything` sets the owner to `NULL` in all seven tables with an owner, deletes the sessions and the code, and then deletes the account. It changes the reports one by one, because SQLite keeps all changed pages of one statement in memory. Only admins see the reports until one of them assigns or deletes them (D3). A new account with the same login has another ID and sees nothing of them. `retention` removes the original files of these reports like all others.

**After you remove an admin**, by deletion or by a new role, issue new codes for all accounts whose code is still open. The removed admin can know these codes, and each one works for up to 24 hours. A new code replaces the old one.

## Backup and restore

- **Consistency check.** `backup`, `restore` and `copy-to-postgres` check the owners: a confirmation, a reading and a capture date have the owner of their report. A report, a test and a profile with an owner have the owner of their vehicle. A difference fails like a malformed result, and the message contains no ID of an account. The tests run the same check on both databases after each kind of write.
- `backup` and `restore` compare the tables through `sameSchema`, as today. Their summary gets the number of accounts and of reports without an owner.
- A backup contains logins, password hashes and roles. The advice to encrypt it stays.
- A restore brings back accounts, roles and passwords that were changed or deleted after the backup. It therefore deletes all rows of `account_sessions` and `account_codes`. Otherwise a deleted user could have an open session, a remembered one for up to 30 days. The admin must repeat later deletions and changes.
- After `pg_restore`, the operator deletes the same rows in the restored schema before the start, with the [documented command](postgresql.md#backup-and-restore).
- A backup from before schema 11 works only with its older release. A restore of a schema 11 backup keeps all IDs and owners.

