# Choose the vehicle profile at import

Packtrace compares every export with its [profiles](profiles.md) before it saves a report. It uses only the export and the registry in the binary, and only the [newest version](profiles.md#shipped-versions) of each profile. It never looks up a VIN and sends nothing to another service.

## What happens after an upload

| Result of the comparison | What Packtrace does | Stored provenance |
| --- | --- | --- |
| Exactly one variant is detected | Saves the report | `detected` |
| Only the default variant is possible, but the export does not identify the pack | Saves the report and says that nobody confirmed the profile | `default` |
| A [remembered profile](profiles.md#remembered-profile) exists and nothing contradicts it | Saves the report | `confirmed` |
| Every other result, for example two possible variants | Asks. Saves nothing before the answer | `confirmed` for the suggestion, `manual` for another variant, `unknown` for an unknown vehicle |

An export that fits the shipped Škoda Enyaq variant needs no extra step. A full snapshot with all channels is `detected`. A CSV recording has no profile name and a short snapshot has no channels, so both stay `default`. A native [`.brc` recording](brc.md) has a profile name, so it can be `detected` if it contains all channels.

**Vehicle profile** in the upload form changes this for one import. If Packtrace refuses an upload, the form keeps this selection and the report name. Select the file again. **Show matches and ask** always opens the review page. A selected variant or **Unknown** applies directly, with the provenance `manual` or `unknown`, also when it differs from the remembered profile. If the export has more channels than the selected variant, the report shows the [warning about extra channels](profiles.md#vehicle-variants).

The start page takes only `.brc` files and ZIP archives, see [Drop a recording](brc.md#drop-a-recording). A ZIP archive with [one CSV recording](brc.md#a-csv-recording-in-an-archive), as a phone exports it, works too. **New report** in an open vehicle takes one of these: one or two TXT snapshots, one CSV or `.brc` recording, or one ZIP archive with `.brc` recordings of this vehicle or with one CSV recording.

While an upload runs, the page says so and ignores a second submission. It shows no percentage. If the upload fails, the next page gives the reason and has the form for another try. If you stop an upload in the browser, the form is available again. Without support for the Navigation API in the browser, reload the page first. A stopped upload can still be saved. You can repeat a `.brc` file or an archive, because Packtrace does not save an [equal recording twice](brc.md#drop-a-recording). It saves a repeated CSV or TXT export without an archive as a new report, so check the history first.

## Matching rule

A variant is **detected** only if all of these are true:

1. Its mapping reads at least three different signals. All cell groups together count as one signal, and so do all temperature sensors.
2. No known signal has a unit that the mapping does not accept.
3. The highest valid cell group and the highest valid temperature sensor equal the counts that the variant declares.
4. The line `Selected connection profile:` of a snapshot, or the same field of a `.brc` recording, names the model.

A variant is **possible** if its mapping reads at least one signal and the export has no valid channel above the declared counts. Missing channels are not a contradiction.

- One shared signal, the VIN or a capacity value never identifies a pack. The rule does not read the VIN or a capacity.
- **The profile name is a hint.** One name covers many models, and its text changes with app versions. A matching name alone never decides. A name that does not contain the model leads to a question, except for a remembered profile. Packtrace never derives a pack size from it.
- **Detected is not proof.** Another pack can have the same labels, channel counts and name.

A remembered profile is contradicted if it cannot read the export, if the export has more channels than its pack, if the channel counts equal another variant and not the remembered one, or if another variant is detected and the remembered one is not. This can mean that the pack was replaced or that the file belongs to another vehicle.

## Two snapshots

Both files must fit together. Packtrace rejects the pair before it saves or holds anything in two cases: no mapping reads both files, or one file has more channels than a pack whose cell groups the other file matches exactly.

It asks if the files name different connection profiles or end at different cell groups, because a missing reading can also cause this. No selection in the upload form skips this question.

## Review page

The page lists each variant that can read the export, with the reasons for and against it. Nothing is preselected. The choice applies to this report only and does not change the remembered profile.

You do not need to select the file again. The server holds the upload under these rules:

- **Only in memory.** It is never written to the database, a temporary file or a backup. A restart removes it.
- **At most 10 minutes**, and never longer than the session. If one upload needs two answers, for example the vehicle and then the profile, the time counts from the first question. The page shows the minutes that are left.
- **One upload per session.** Another session cannot see it, not even a session for the same VIN or for a VIN with the same last four characters. A new upload that needs a decision replaces the old one.
- **At most 16 uploads and 32 MiB in total** for the server. Uploads for a vehicle without a password, and uploads from the start page that wait for a [VIN or a password](brc.md#drop-a-recording), can use at most half of both together. Everybody can send these, so the other half stays for protected vehicles and for accounts. An upload from the start page belongs to the browser through a separate cookie that opens no vehicle. A [ZIP archive](brc.md#drop-a-zip-archive) counts as one upload with its unpacked size. If this is full, the import stops with HTTP 503. Try again later, or select the profile in the upload form. The 16 MiB limit per request does not change.
- **Removed** when you save, cancel, close the vehicle or open another one. A save needs a session that is still valid. A new, changed or removed password removes the uploads of all sessions of the vehicle.
- **Kept after a failure of the server.** If the save fails, for example because the database is busy or the volume has [no space for imports](deployment.md#free-space-for-imports), the upload waits for the rest of its time. Repeat the step. If the vehicle is already open then, a parked upload needs no password. If the server had saved the report and only its answer was lost, the repeated step opens this report and saves no second one.

If the selected profile cannot analyze the files, the upload stays and you can select another one. In a ZIP archive, you can also confirm that the other recordings are imported without the unusable ones. `packtrace delete` cannot reach a held upload, because it works on the database. The logs contain neither the choice nor the reasons.

## Unknown vehicle

**Unknown** is for a vehicle without a profile. It works for one snapshot, two snapshots and a recording. The report shows the readings that a mapping accepts and stores that mapping, no variant and no capacity. It counts the channels in the export and names no expected number. The PDF continues a large map on the next page.

Matching labels do not prove that a value has the same meaning in another vehicle. Two snapshots and recordings therefore show at most the changes of the counters, without a projection, a percentage or a cross-check. If the readings do not support even that, the report shows the readings and the reason. See [partial reports](analysis.md#partial-reports).

## Errors

- **The upload is larger than 16 MiB:** the limit applies to both snapshots together. The page checks it before it sends a file. Without JavaScript the server checks it, and the browser can show a connection error instead of the message.
- **The server works on other uploads now:** Packtrace works on [two uploads at the same time](deployment.md#memory-and-simultaneous-uploads). Nothing was saved. Send the file again in a moment. If your upload already waits for an answer, it still waits, and you only repeat the answer.
- **This server has no space left for new reports:** the import would use the [reserved space](deployment.md#free-space-for-imports) of the volume. Nothing was saved. The operator must remove data or make the volume larger. An upload that waits for an answer still waits for the rest of its time.
- **The upload took too long:** the file needed more than 90 seconds, or no data came for 15 seconds. Nothing was saved. The page then shows no vehicle, but an open vehicle stays open. Send the file again over a faster connection.
- **This Car Scanner recording (.brc) cannot be imported:** the file is damaged or has an unsupported form. The message gives the [reason](brc.md#how-packtrace-reads-it). Export the recording as CSV, open the vehicle and upload the CSV there.
- **A recording needs no second file:** two recordings, or a recording and a snapshot, never form a pair. Upload one recording alone, or two snapshots.
- **This ZIP archive cannot be imported:** the archive is unsafe, damaged, too large or has no recording. See [limits and rejected archives](brc.md#limits-and-rejected-archives).
- **The result is larger than 1 MiB, or 16 MiB for an archive:** the recording has very many intervals. Nothing of it is saved. See [Size of a result](analysis.md#size-of-a-result).
- **No supported battery readings:** no mapping knows a signal with a valid value. Check the Car Scanner profile and use English sensor names.
- **None in a supported unit:** the signals are known, but every unit differs. The message names one signal and its unit. If only some units differ, a snapshot import continues and the report warns about excluded readings.
- **Invalid charge or counter reading:** the recording has a displayed charge or a kWh counter outside its range, in another unit or without a number. The message names the signal and what it needs. Look for this value in the export, and record again if it is wrong. A displayed charge [slightly above 100 %](analysis.md#displayed-charge-above-100-) is accepted.
- **Too small for a measurement:** the recording shows no contradiction, but [its change is too small](analysis.md#changes-that-are-too-small). Record a longer drive or charge, or export a snapshot of all sensors.
- **Fewer than two complete sets:** displayed charge or one of the kWh counters is missing or has too few samples. Record [only the signals that you need](capture.md#record-only-the-signals-that-you-need).
